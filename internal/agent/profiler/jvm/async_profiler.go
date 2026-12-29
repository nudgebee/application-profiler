package jvm

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/nudgebee/application-profiler/api"
	"github.com/nudgebee/application-profiler/internal/agent/config"
	"github.com/nudgebee/application-profiler/internal/agent/job"
	"github.com/nudgebee/application-profiler/internal/agent/profiler/common"
	"github.com/nudgebee/application-profiler/internal/agent/util"
	executil "github.com/nudgebee/application-profiler/internal/agent/util/exec"
	"github.com/nudgebee/application-profiler/internal/agent/util/publish"
	"github.com/nudgebee/application-profiler/pkg/util/file"
	"github.com/nudgebee/application-profiler/pkg/util/log"
	"github.com/pkg/errors"
)

const (
	// asyncProfilerImageDir holds what we execute, as root in a privileged pod.
	// It must never move to the target's /tmp: the target could replace the
	// files and run its own code as root on the node.
	asyncProfilerImageDir = "/app/async-profiler"
	profilerSh            = asyncProfilerImageDir + "/profiler.sh"
	// The image ships the glibc build of the library under the default name and
	// the musl build beside it.
	profilerImageLib     = asyncProfilerImageDir + "/build/libasyncProfiler.so"
	profilerImageLibMusl = asyncProfilerImageDir + "/build/libasyncProfiler-musl.so"

	// asyncProfilerDir is in the target's /tmp and holds only the library.
	asyncProfilerDir = "/tmp/async-profiler"
	// profilerLib is the path profiler.sh hands to the target JVM to dlopen. Only
	// the target may load it: once staged, the target can control its content.
	profilerLib = asyncProfilerDir + "/build/libasyncProfiler.so"

	asyncProfilerDelayBetweenJobs = 2 * time.Second
)

var asyncProfilerCommand = func(commander executil.Commander, job *job.ProfilingJob, pid string, fileName string) *exec.Cmd {
	interval := strconv.Itoa(int(job.Interval.Seconds()))
	event := string(job.Event)
	output := string(job.OutputType)
	if job.OutputType == api.Raw {
		// overrides to collapsed type since it is the type defined be async-profiler, which it is what we want
		output = string(api.Collapsed)
	}
	args := []string{"-o", output, "-d", interval, "-f", fileName, "-e", event, "--fdtransfer", pid}
	return commander.Command(profilerSh, args...)
}

var asyncProfilerStopCommand = func(commander executil.Commander, job *job.ProfilingJob, pid string) *exec.Cmd {
	return commander.Command(profilerSh, "stop", pid)
}

type AsyncProfiler struct {
	targetPIDs []string
	delay      time.Duration
	AsyncProfilerManager
}

type AsyncProfilerManager interface {
	removeTmpDir() error
	linkTmpDirToTargetTmpDir(string) error
	copyProfilerToTmpDir() error
	selectProfilerLibrary(string) error
	invoke(*job.ProfilingJob, string) (error, time.Duration)
	cleanUp(*job.ProfilingJob, string)
}

type asyncProfilerManager struct {
	commander executil.Commander
	publisher publish.Publisher
}

func NewAsyncProfiler(commander executil.Commander, publisher publish.Publisher) *AsyncProfiler {
	return &AsyncProfiler{
		delay: asyncProfilerDelayBetweenJobs,
		AsyncProfilerManager: &asyncProfilerManager{
			commander: commander,
			publisher: publisher,
		},
	}
}

func (j *AsyncProfiler) SetUp(job *job.ProfilingJob) error {
	// PIDs first: everything below is staged through the target's own mount
	// namespace, which we can only reach via one of its PIDs.
	if stringUtils.IsNotBlank(job.PID) {
		j.targetPIDs = []string{job.PID}
	} else {
		pids, err := util.GetCandidatePIDs(job)
		if err != nil {
			return err
		}
		log.DebugLogLn(fmt.Sprintf("The PIDs to be profiled: %s", pids))
		j.targetPIDs = pids
	}

	// Every PID of a container shares its mount namespace, so any of them
	// resolves the same filesystem.
	targetFs := util.TargetRootFS(j.targetPIDs[0])
	log.DebugLogLn(fmt.Sprintf("The target filesystem is: %s", targetFs))

	if err := j.removeTmpDir(); err != nil {
		return err
	}

	targetTmpDir := filepath.Join(targetFs, "tmp")
	// remove previous files from a previous profiling
	file.RemoveAll(targetTmpDir, config.ProfilingPrefix+string(job.OutputType))

	if err := j.linkTmpDirToTargetTmpDir(targetTmpDir); err != nil {
		return err
	}

	if err := j.copyProfilerToTmpDir(); err != nil {
		return err
	}

	// The staged files stay owned by root on purpose, also for a non-root
	// target: we run profiler.sh and jattach from that directory as root, so
	// the target must not be able to replace them. It only has to read the
	// library, which is world-readable, and it writes its output to /tmp.
	return j.selectProfilerLibrary(targetFs)
}

// targetUsesMusl reports whether the target container's root filesystem is
// musl-based (alpine and friends), by looking for the musl dynamic loader.
func targetUsesMusl(targetFs string) bool {
	// An empty root would make the patterns below relative to our own
	// working directory rather than the target. Treat "unknown" as the shipped default (glibc).
	if targetFs == "" {
		return false
	}
	for _, dir := range []string{"lib", "usr/lib"} {
		if matches, _ := filepath.Glob(filepath.Join(targetFs, dir, "ld-musl-*.so.1")); len(matches) > 0 {
			return true
		}
	}
	return false
}

func (j *asyncProfilerManager) removeTmpDir() error {
	return os.RemoveAll(common.TmpDir())
}

func (j *asyncProfilerManager) linkTmpDirToTargetTmpDir(targetTmpDir string) error {
	return os.Symlink(targetTmpDir, common.TmpDir())
}

// copyProfilerToTmpDir stages the library for the target JVM. install replaces an
// existing file instead of writing over it. A JVM profiled before still has
// libasyncProfiler.so mapped, and writing another build into that file crashes it.
func (j *asyncProfilerManager) copyProfilerToTmpDir() error {
	cmd := j.commander.Command("install", "-D", "-m", "0755", profilerImageLib, profilerLib)
	return cmd.Run()
}

// selectProfilerLibrary points libasyncProfiler.so at the build matching the
// target's libc. The library is dlopen'd by the target JVM rather than by us,
// so a mismatch fails the attach with "libc.musl-x86_64.so.1: cannot open
// shared object file" — and the profile comes back empty with no clue why.
// The image ships the glibc build under the default name, so only musl
// targets need the swap.
func (j *asyncProfilerManager) selectProfilerLibrary(targetFs string) error {
	if !targetUsesMusl(targetFs) {
		return nil
	}
	log.DebugLogLn("The target is musl-based; using the musl build of libasyncProfiler.so")
	cmd := j.commander.Command("install", "-D", "-m", "0755", profilerImageLibMusl, profilerLib)
	return cmd.Run()
}

func (j *AsyncProfiler) Invoke(job *job.ProfilingJob) (error, time.Duration) {
	start := time.Now()
	err := common.ProfilePIDs(j.targetPIDs, j.delay, func(pid string) error {
		err, _ := j.invoke(job, pid)
		return err
	})
	return err, time.Since(start)
}

func (j *asyncProfilerManager) invoke(job *job.ProfilingJob, pid string) (error, time.Duration) {
	start := time.Now()
	var out bytes.Buffer
	var stderr bytes.Buffer

	resultFileName := common.GetResultFile(common.TmpDir(), job.Tool, job.OutputType, pid, job.Iteration)
	cmd := asyncProfilerCommand(j.commander, job, pid, resultFileName)
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		log.ErrorLogLn(out.String())
		return errors.Wrapf(err, "could not launch profiler: %s", stderr.String()), time.Since(start)
	}
	log.DebugLogLn(out.String())

	return j.publisher.Do(job.Compressor, resultFileName, job.OutputType), time.Since(start)
}

func (j *AsyncProfiler) CleanUp(job *job.ProfilingJob) error {
	for _, pid := range j.targetPIDs {
		j.cleanUp(job, pid)
	}

	err := os.RemoveAll(asyncProfilerDir)
	if err != nil {
		log.WarningLogLn(fmt.Sprintf("async-profiler folder could not be removed: %s", err))
	}
	file.RemoveAll(common.TmpDir(), config.ProfilingPrefix+string(job.OutputType))

	return nil
}

func (j *asyncProfilerManager) cleanUp(job *job.ProfilingJob, pid string) {
	var out bytes.Buffer
	var stderr bytes.Buffer
	cmd := asyncProfilerStopCommand(j.commander, job, pid)
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		log.WarningLogLn(stderr.String())
	}
	_, _ = fmt.Fprint(io.Discard, out.String())
}
