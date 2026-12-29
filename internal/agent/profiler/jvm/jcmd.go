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
	"github.com/nudgebee/application-profiler/pkg/util/compressor"
	"github.com/nudgebee/application-profiler/pkg/util/file"
	"github.com/nudgebee/application-profiler/pkg/util/log"
	"github.com/pkg/errors"
)

const (
	jfr                      = "/opt/jdk/bin/jfr"
	jcmd                     = "/opt/jdk/bin/jcmd"
	jfrSettingsImageFilePath = "/app/jfr/settings/jfr-profile.jfc"
	jfrSettingsTmpFilePath   = "/tmp/jfr-profile.jfc"
	jfrSettingsTmpRel        = "tmp/jfr-profile.jfc"
	invocationName           = "name=pid_%s_%d_%s"
	jcmdDelayBetweenJobs     = 2 * time.Second
)

var silentJcmdCommander = executil.NewSilentCommander()

var recordingPIDs chan string

var jcmdCommand = func(commander executil.Commander, job *job.ProfilingJob, pid string, fileName string) *exec.Cmd {
	switch job.OutputType {
	case api.ThreadDump:
		args := []string{pid, "Thread.print"}
		return commander.Command(jcmd, args...)
	case api.HeapDump:
		args := []string{pid, "GC.heap_dump", fileName}
		return commander.Command(jcmd, args...)
	case api.HeapHistogram:
		args := []string{pid, "GC.class_histogram"}
		return commander.Command(jcmd, args...)
	}

	// default api.Jfr
	interval := strconv.Itoa(int(job.Interval.Seconds()))
	name := fmt.Sprintf(invocationName, pid, job.Iteration, string(job.OutputType))
	args := []string{pid, "JFR.start", "duration=" + interval + "s", "filename=" + fileName, name, "settings=" + jfrSettingsTmpFilePath}
	return commander.Command(jcmd, args...)
}

var jcmdStopCommand = func(commander executil.Commander, job *job.ProfilingJob, pid string) *exec.Cmd {
	name := fmt.Sprintf(invocationName, pid, job.Iteration, string(job.OutputType))
	return commander.Command(jcmd, pid, "JFR.stop", name)
}

type JcmdProfiler struct {
	targetPIDs []string
	targetFs   string
	delay      time.Duration
	JcmdManager
}

type JcmdManager interface {
	removeOldResults(targetFs, pattern string) error
	stageJfrSettings(targetFs string) error
	invoke(profilingJob *job.ProfilingJob, pid, targetFs string) (error, time.Duration)
	handleProfilingResult(job *job.ProfilingJob, fileName string, out bytes.Buffer, targetPID, targetFs string) error
	handleJcmdRecording(targetPID string, iteration int, outputType string)
	publishResult(compressor compressor.Type, fileName string, outputType api.OutputType, heapDumpSplitInChunkSize, targetFs string) error
	cleanUp(*job.ProfilingJob, string)
}

type jcmdManager struct {
	commander executil.Commander
	publisher publish.Publisher
}

func NewJcmdProfiler(commander executil.Commander, publisher publish.Publisher) *JcmdProfiler {
	return &JcmdProfiler{
		delay: jcmdDelayBetweenJobs,
		JcmdManager: &jcmdManager{
			commander: commander,
			publisher: publisher,
		}}
}

func (j *JcmdProfiler) SetUp(job *job.ProfilingJob) error {
	// PIDs first: the tmp dir below is the target's own, reachable only
	// through one of its PIDs.
	if stringUtils.IsNotBlank(job.PID) {
		j.targetPIDs = []string{job.PID}
		recordingPIDs = make(chan string, 1)
	} else {
		pids, err := util.GetCandidatePIDs(job)
		if err != nil {
			return err
		}
		log.DebugLogLn(fmt.Sprintf("The PIDs to be profiled: %s", pids))
		j.targetPIDs = pids
		recordingPIDs = make(chan string, len(pids))
	}

	// The JVM writes heap dumps and JFR recordings itself, into a path in its
	// own mount namespace, and reads the JFR settings from there too. We reach
	// that namespace through /proc/<pid>/root (any PID of the container shares
	// it) and never symlink the agent's /tmp to the target's: the target owns
	// its /tmp and could plant a symlink that redirects our root-level writes
	// and reads out of it (CWE-59). Everything target-side goes through
	// util.*InRoot instead.
	j.targetFs = util.TargetRootFS(j.targetPIDs[0])
	log.DebugLogLn(fmt.Sprintf("The target filesystem is: %s", j.targetFs))

	// Remove results a previous profiling left in the target's /tmp.
	if err := j.removeOldResults(j.targetFs, config.ProfilingPrefix+string(job.OutputType)); err != nil {
		return err
	}

	return j.stageJfrSettings(j.targetFs)
}

// removeOldResults deletes results a previous run left in the target's /tmp,
// safely: a symlink among them is unlinked, never followed.
func (j *jcmdManager) removeOldResults(targetFs, pattern string) error {
	return util.RemoveMatchingInRoot(targetFs, "tmp", pattern)
}

// stageJfrSettings writes the JFR settings the target JVM reads into the
// target's own /tmp through the symlink-safe helper, so a symlink the target
// plants on the path is refused rather than followed out of the target (CWE-59).
func (j *jcmdManager) stageJfrSettings(targetFs string) error {
	in, err := os.Open(jfrSettingsImageFilePath)
	if err != nil {
		return errors.Wrapf(err, "could not read %s from the image", jfrSettingsImageFilePath)
	}
	defer in.Close()
	return util.WriteFileInRoot(targetFs, jfrSettingsTmpRel, 0o644, in)
}

func (j *JcmdProfiler) Invoke(job *job.ProfilingJob) (error, time.Duration) {
	start := time.Now()
	err := common.ProfilePIDs(j.targetPIDs, j.delay, func(pid string) error {
		err, _ := j.invoke(job, pid, j.targetFs)
		return err
	})
	return err, time.Since(start)
}

func (j *jcmdManager) invoke(job *job.ProfilingJob, pid, targetFs string) (error, time.Duration) {
	start := time.Now()
	var out bytes.Buffer
	var stderr bytes.Buffer

	resultFileName := common.GetResultFile(common.TmpDir(), job.Tool, job.OutputType, pid, job.Iteration)
	cmd := jcmdCommand(j.commander, job, pid, resultFileName)
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		log.ErrorLogLn(out.String())
		return errors.Wrapf(err, "could not launch profiler: %s", stderr.String()), time.Since(start)
	}

	err = j.handleProfilingResult(job, resultFileName, out, pid, targetFs)
	if err != nil {
		return err, time.Since(start)
	}

	return j.publishResult(job.Compressor, resultFileName, job.OutputType, job.HeapDumpSplitInChunkSize, targetFs), time.Since(start)
}

func (j *jcmdManager) handleProfilingResult(job *job.ProfilingJob, fileName string, out bytes.Buffer, pid, targetFs string) error {
	switch job.OutputType {
	case api.Jfr:
		j.handleJcmdRecording(pid, job.Iteration, string(job.OutputType))
		// The JVM wrote the recording into its own /tmp; copy it back safely.
		return copyResultFromTarget(targetFs, fileName)
	case api.ThreadDump, api.HeapHistogram:
		// These come from jcmd's stdout, which the agent captured; it writes the
		// result into its own /tmp, so no target file is involved.
		if err := os.WriteFile(fileName, out.Bytes(), 0644); err != nil {
			return errors.Wrap(err, "could not save dump to file")
		}
	case api.HeapDump:
		// GC.heap_dump made the JVM write the dump into the target's /tmp;
		// publishResult streams it straight from there into gzip+split, so we
		// do not copy the raw dump into the agent here.
	case api.Raw:
		j.handleJcmdRecording(pid, job.Iteration, string(job.OutputType))
		if err := copyResultFromTarget(targetFs, fileName); err != nil {
			return err
		}
		rawOutput, err := j.handleJFRFile(pid, fileName, string(job.OutputType))
		if err != nil {
			return errors.Wrap(err, "error while converting JFR file to raw output")
		}
		file.Write(fileName, rawOutput)
	default:
		log.DebugLogLn(out.String())
	}

	return nil
}

func (j *jcmdManager) handleJFRFile(pid string, fileName string, outputType string) (string, error) {
	log.DebugLogLn(fmt.Sprintf("Converting JFr file to json raw for %s", pid))
	var out bytes.Buffer
	var stderr bytes.Buffer
	cmd := silentJcmdCommander.Command(jfr, "summary", fileName)
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		log.ErrorLogLn(stderr.String())
		return "", err
	}
	outputTxt := out.String()
	return outputTxt, nil
}

func (j *jcmdManager) handleJcmdRecording(pid string, iteration int, outputType string) {
	done := make(chan bool)

	go func(pid string) {
		log.DebugLogLn(fmt.Sprintf("Jcmd recording started for PID %s", pid))
		for {
			select {
			case currentPID := <-recordingPIDs:
				if currentPID == pid {
					log.WarningLogLn(fmt.Sprintf("Stopping is detected. Ignoring jcmd recording for PID %s", pid))
					return
				}
			default:
				var out bytes.Buffer
				var stderr bytes.Buffer
				name := fmt.Sprintf(invocationName, pid, iteration, outputType)
				cmd := silentJcmdCommander.Command(jcmd, pid, "JFR.check", name)
				cmd.Stdout = &out
				cmd.Stderr = &stderr
				err := cmd.Run()
				if err != nil {
					log.ErrorLogLn(stderr.String())
					done <- true
					return
				}
				outputTxt := out.String()
				if !stringUtils.Contains(outputTxt, "running") && !stringUtils.Contains(outputTxt, "delayed") {
					printErrorIfStopped(outputTxt)
					done <- true
					return
				}

			}
			time.Sleep(1 * time.Second)
		}
	}(pid)

	<-done
}

func printErrorIfStopped(outputTxt string) {
	// fix: in case of any error in a previous profiling which made that jcmd remains stopped
	if stringUtils.Contains(outputTxt, "stopped") {
		log.ErrorLogLn("Jcmd remains stopped for unknown reason, please restart the pod to be profiled")
	}
}

func (j *jcmdManager) publishResult(c compressor.Type, fileName string, outputType api.OutputType, heapDumpSplitInChunkSize, targetFs string) error {
	if outputType == api.HeapDump {
		// Stream the dump straight from the target's /tmp into gzip+split: the
		// raw dump never lands in the agent, so a huge or sparse dump cannot
		// fill the node. OpenFileInRoot refuses a symlink or FIFO the target
		// planted on the path.
		src, err := util.OpenFileInRoot(targetFs, filepath.Join("tmp", filepath.Base(fileName)))
		if err != nil {
			return errors.Wrap(err, "could not read the heap dump from the target")
		}
		defer src.Close()
		if err := j.publisher.DoStreamGzipAndSplit(src, fileName, heapDumpSplitInChunkSize, outputType); err != nil {
			return err
		}
		_ = src.Close()
		if err := util.RemoveMatchingInRoot(targetFs, "tmp", filepath.Base(fileName)); err != nil {
			log.WarningLogLn(fmt.Sprintf("could not remove the target's heap dump: %s", err))
		}
		return nil
	}
	return j.publisher.Do(c, fileName, outputType)
}

func (j *JcmdProfiler) CleanUp(job *job.ProfilingJob) error {
	if recordingPIDs != nil && job.OutputType == api.Jfr {
		defer close(recordingPIDs)
		for _, pid := range j.targetPIDs {
			j.cleanUp(job, pid)
		}
	}

	file.RemoveAll(common.TmpDir(), config.ProfilingPrefix+string(job.OutputType))

	// Best-effort removal of what we staged and produced in the target's /tmp,
	// through the symlink-safe helper; leaving it behind is harmless.
	if j.targetFs != "" {
		if err := util.RemoveMatchingInRoot(j.targetFs, "tmp", config.ProfilingPrefix+string(job.OutputType)); err != nil {
			log.WarningLogLn(fmt.Sprintf("target profile results could not be removed: %s", err))
		}
		if err := util.RemoveMatchingInRoot(j.targetFs, "tmp", "jfr-profile.jfc"); err != nil {
			log.WarningLogLn(fmt.Sprintf("staged jfr settings could not be removed: %s", err))
		}
	}

	return nil
}

func (j *jcmdManager) cleanUp(job *job.ProfilingJob, pid string) {
	recordingPIDs <- pid
	time.Sleep(1 * time.Second)
	cmd := jcmdStopCommand(j.commander, job, pid)
	if cmd != nil {
		var out bytes.Buffer
		var stderr bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &stderr
		err := cmd.Run()
		if err != nil {
			log.WarningLogLn(stderr.String())
		}
		_, _ = fmt.Fprint(io.Discard, out.String())
	}
}
