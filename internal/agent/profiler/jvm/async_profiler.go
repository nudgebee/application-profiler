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

	// asyncProfilerLibRel is where the library the target JVM dlopens is staged,
	// relative to the target's own root; asyncProfilerDirRel is the directory to
	// clean up. profiler.sh hands the JVM the matching absolute path in the
	// target's namespace (/tmp/async-profiler/build/libasyncProfiler.so). The
	// staging write goes through util.WriteFileInRoot so a symlink the target
	// plants on the path cannot redirect root out of the target (CWE-59).
	asyncProfilerLibRel = "tmp/async-profiler/build/libasyncProfiler.so"
	asyncProfilerDirRel = "tmp/async-profiler"

	asyncProfilerDelayBetweenJobs = 2 * time.Second

	// maxResultBytes bounds a single result we copy out of the target's /tmp
	// (flamegraph, jfr, collapsed, raw). These are far smaller in practice; the
	// cap only stops a hostile target from handing us a huge or sparse file that
	// would fill the agent's disk. Heap dumps do not use this path — they stream
	// straight into gzip (publish.DoStreamGzipAndSplit), where sparse/zero data
	// compresses away.
	maxResultBytes = 4 << 30 // 4 GiB
)

// Which build of the library the image ships, as vars so tests can point them
// at fixtures. The glibc build is the default name; the musl build is swapped
// in for a musl target.
var (
	profilerImageLib     = asyncProfilerImageDir + "/build/libasyncProfiler.so"
	profilerImageLibMusl = asyncProfilerImageDir + "/build/libasyncProfiler-musl.so"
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
	targetFs   string
	delay      time.Duration
	AsyncProfilerManager
}

type AsyncProfilerManager interface {
	removeOldResults(targetFs, pattern string) error
	stageLibrary(targetFs string) error
	invoke(profilingJob *job.ProfilingJob, pid, targetFs string) (error, time.Duration)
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
	// resolves the same filesystem. We do NOT symlink the agent's /tmp to the
	// target's: the target owns its /tmp and could plant a symlink that
	// redirects our root-level writes and reads out of the target (CWE-59).
	// Everything target-side goes through util.*InRoot instead.
	j.targetFs = util.TargetRootFS(j.targetPIDs[0])
	log.DebugLogLn(fmt.Sprintf("The target filesystem is: %s", j.targetFs))

	// Remove results a previous profiling left in the target's /tmp.
	if err := j.removeOldResults(j.targetFs, config.ProfilingPrefix+string(job.OutputType)); err != nil {
		return err
	}

	// Stage the one library the target JVM will dlopen; profiler.sh and jattach
	// run from the image, which the target cannot write.
	return j.stageLibrary(j.targetFs)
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

// removeOldResults deletes results a previous run left in the target's /tmp,
// safely: a symlink among them is unlinked, never followed.
func (j *asyncProfilerManager) removeOldResults(targetFs, pattern string) error {
	return util.RemoveMatchingInRoot(targetFs, "tmp", pattern)
}

// stageLibrary writes the library the target JVM dlopens into the target's own
// /tmp through util.WriteFileInRoot, so a symlink the target plants on the
// staging path is refused rather than followed out of the target (CWE-59). It
// replaces any existing file rather than writing over it: a JVM profiled before
// still has the old libasyncProfiler.so mapped, and writing into that file
// would crash it (WriteFileInRoot opens the destination with O_TRUNC on a fresh
// handle, not in place).
func (j *asyncProfilerManager) stageLibrary(targetFs string) error {
	src := profilerImageLib
	if targetUsesMusl(targetFs) {
		log.DebugLogLn("The target is musl-based; staging the musl build of libasyncProfiler.so")
		src = profilerImageLibMusl
	}
	in, err := os.Open(src)
	if err != nil {
		return errors.Wrapf(err, "could not read %s from the image", src)
	}
	defer in.Close()
	return util.WriteFileInRoot(targetFs, asyncProfilerLibRel, 0o755, in)
}

func (j *AsyncProfiler) Invoke(job *job.ProfilingJob) (error, time.Duration) {
	start := time.Now()
	err := common.ProfilePIDs(j.targetPIDs, j.delay, func(pid string) error {
		err, _ := j.invoke(job, pid, j.targetFs)
		return err
	})
	return err, time.Since(start)
}

func (j *asyncProfilerManager) invoke(job *job.ProfilingJob, pid, targetFs string) (error, time.Duration) {
	start := time.Now()
	var out bytes.Buffer
	var stderr bytes.Buffer

	// The JVM writes the profile to this path inside its own /tmp (the -f path,
	// interpreted in the target's namespace).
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

	// Read the result back from the target's /tmp and copy it into the agent's
	// own /tmp before publishing. OpenFileInRoot refuses to follow a symlink the
	// target may have planted on the result path, so root never reads a file
	// outside the target (CWE-59).
	if err := copyResultFromTarget(targetFs, resultFileName); err != nil {
		return err, time.Since(start)
	}

	return j.publisher.Do(job.Compressor, resultFileName, job.OutputType), time.Since(start)
}

// copyResultFromTarget copies target:/tmp/<base> to the agent's own
// resultFileName (same base, in the agent's private /tmp), reading the target
// side through the symlink-safe helper.
func copyResultFromTarget(targetFs, resultFileName string) error {
	src, err := util.OpenFileInRoot(targetFs, filepath.Join("tmp", filepath.Base(resultFileName)))
	if err != nil {
		return errors.Wrap(err, "could not read the profile from the target")
	}
	defer src.Close()
	dst, err := os.Create(resultFileName)
	if err != nil {
		return errors.Wrapf(err, "could not create %s", resultFileName)
	}
	defer dst.Close()
	// Bound the copy: a hostile target could present a huge or sparse result.
	n, err := io.Copy(dst, io.LimitReader(src, maxResultBytes+1))
	if err != nil {
		return errors.Wrapf(err, "could not copy the profile to %s", resultFileName)
	}
	if n > maxResultBytes {
		return errors.Errorf("profile from the target exceeds the %d-byte limit", int64(maxResultBytes))
	}
	if err := dst.Close(); err != nil {
		return err
	}
	// Drop the target's copy now that we hold our own, so a large result (a heap
	// dump especially) is not stored twice — in the target and in the agent —
	// until CleanUp runs.
	_ = src.Close()
	if err := util.RemoveMatchingInRoot(targetFs, "tmp", filepath.Base(resultFileName)); err != nil {
		log.WarningLogLn(fmt.Sprintf("could not remove the target's copy of %s: %s", filepath.Base(resultFileName), err))
	}
	return nil
}

func (j *AsyncProfiler) CleanUp(job *job.ProfilingJob) error {
	for _, pid := range j.targetPIDs {
		j.cleanUp(job, pid)
	}

	// Agent-local copies of the published results.
	file.RemoveAll(common.TmpDir(), config.ProfilingPrefix+string(job.OutputType))

	// Best-effort removal of what we staged and produced in the target's /tmp,
	// through the symlink-safe helpers. Leaving these behind is harmless (they
	// sit in the target's own /tmp), so failures are only logged.
	if j.targetFs != "" {
		if err := util.RemoveMatchingInRoot(j.targetFs, "tmp", config.ProfilingPrefix+string(job.OutputType)); err != nil {
			log.WarningLogLn(fmt.Sprintf("target profile results could not be removed: %s", err))
		}
		if err := util.RemoveMatchingInRoot(j.targetFs, asyncProfilerDirRel+"/build", "libasyncProfiler"); err != nil {
			log.WarningLogLn(fmt.Sprintf("staged library could not be removed: %s", err))
		}
	}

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
