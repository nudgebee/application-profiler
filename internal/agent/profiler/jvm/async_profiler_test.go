package jvm

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nudgebee/application-profiler/api"
	"github.com/nudgebee/application-profiler/internal/agent/config"
	"github.com/nudgebee/application-profiler/internal/agent/job"
	"github.com/nudgebee/application-profiler/internal/agent/profiler/common"
	executil "github.com/nudgebee/application-profiler/internal/agent/util/exec"
	"github.com/nudgebee/application-profiler/internal/agent/util/publish"
	"github.com/nudgebee/application-profiler/pkg/util/compressor"
	"github.com/nudgebee/application-profiler/pkg/util/file"
	"github.com/nudgebee/application-profiler/pkg/util/log"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAsyncProfiler_SetUp(t *testing.T) {
	type fields struct {
		AsyncProfiler *AsyncProfiler
	}
	type args struct {
		job *job.ProfilingJob
	}
	tests := []struct {
		name  string
		given func() (fields, args)
		when  func(fields, args) error
		then  func(t *testing.T, err error, fields fields)
	}{
		{
			name: "should setup",
			given: func() (fields, args) {
				m := newFakeAsyncProfilerManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageLibrary").Return(nil)
				return fields{&AsyncProfiler{AsyncProfilerManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.AsyncProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.Nil(t, err)
				m := f.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 1, m.On("stageLibrary").InvokedTimes())
			},
		},
		{
			name: "should setup when PID is given",
			given: func() (fields, args) {
				m := newFakeAsyncProfilerManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageLibrary").Return(nil)
				return fields{&AsyncProfiler{AsyncProfilerManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID", PID: "PID_ContainerID"}}
			},
			when: func(f fields, a args) error { return f.AsyncProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.Nil(t, err)
				m := f.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 1, m.On("stageLibrary").InvokedTimes())
			},
		},
		{
			name: "should fail when the container runtime is unknown",
			given: func() (fields, args) {
				m := newFakeAsyncProfilerManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageLibrary").Return(nil)
				return fields{&AsyncProfiler{AsyncProfilerManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: "other", ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.AsyncProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager)
				assert.Equal(t, 0, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 0, m.On("stageLibrary").InvokedTimes())
			},
		},
		{
			name: "should fail when the container PID is not found",
			given: func() (fields, args) {
				m := newFakeAsyncProfilerManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageLibrary").Return(nil)
				return fields{&AsyncProfiler{AsyncProfilerManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainerWithPIDResultError, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.AsyncProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager)
				assert.Equal(t, 0, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 0, m.On("stageLibrary").InvokedTimes())
			},
		},
		{
			name: "should fail when removing old results fails",
			given: func() (fields, args) {
				m := newFakeAsyncProfilerManager()
				m.On("removeOldResults").Return(errors.New("fake error"))
				m.On("stageLibrary").Return(nil)
				return fields{&AsyncProfiler{AsyncProfilerManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.AsyncProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 0, m.On("stageLibrary").InvokedTimes())
			},
		},
		{
			name: "should fail when staging the library fails",
			given: func() (fields, args) {
				m := newFakeAsyncProfilerManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageLibrary").Return(errors.New("fake error"))
				return fields{&AsyncProfiler{AsyncProfilerManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.AsyncProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 1, m.On("stageLibrary").InvokedTimes())
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, args := tt.given()
			err := tt.when(fields, args)
			tt.then(t, err, fields)
		})
	}
}

func TestAsyncProfiler_Invoke(t *testing.T) {
	type fields struct {
		AsyncProfiler AsyncProfiler
	}
	type args struct {
		job *job.ProfilingJob
	}
	tests := []struct {
		name  string
		given func() (fields, args)
		when  func(fields, args) (error, time.Duration)
		then  func(t *testing.T, err error, fields fields)
	}{
		{
			name: "should publish result",
			given: func() (fields, args) {
				asyncProfilerManager := newFakeAsyncProfilerManager()
				asyncProfilerManager.On("invoke").
					Return(nil, time.Duration(0)).
					Return(nil, time.Duration(0))

				return fields{
						AsyncProfiler: AsyncProfiler{
							AsyncProfilerManager: asyncProfilerManager,
						},
					}, args{
						job: &job.ProfilingJob{
							Duration:         0,
							ContainerRuntime: api.FakeContainer,
							ContainerID:      "ContainerID",
						},
					}
			},
			when: func(fields fields, args args) (error, time.Duration) {
				fields.AsyncProfiler.delay = 0
				fields.AsyncProfiler.targetPIDs = []string{"1000", "2000"}
				return fields.AsyncProfiler.Invoke(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				assert.Nil(t, err)
				assert.Equal(t, 2, fields.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager).On("invoke").InvokedTimes())
			},
		},
		{
			name: "should invoke fail when invoke fails for every PID",
			given: func() (fields, args) {
				asyncProfilerManager := newFakeAsyncProfilerManager()
				asyncProfilerManager.On("invoke").
					Return(errors.New("fake invoke error"), time.Duration(0)).
					Return(errors.New("fake invoke error"), time.Duration(0))

				return fields{
						AsyncProfiler: AsyncProfiler{
							AsyncProfilerManager: asyncProfilerManager,
						},
					}, args{
						job: &job.ProfilingJob{
							Duration:         0,
							ContainerRuntime: api.FakeContainer,
							ContainerID:      "ContainerID",
							OutputType:       api.FlameGraph,
						},
					}
			},
			when: func(fields fields, args args) (error, time.Duration) {
				fields.AsyncProfiler.delay = 0
				fields.AsyncProfiler.targetPIDs = []string{"1000", "2000"}
				return fields.AsyncProfiler.Invoke(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				require.Error(t, err)
				assert.EqualError(t, err, "PID 1000: fake invoke error; PID 2000: fake invoke error")
				assert.Equal(t, 2, fields.AsyncProfiler.AsyncProfilerManager.(FakeAsyncProfilerManager).On("invoke").InvokedTimes())
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given
			fields, args := tt.given()

			// When
			err, _ := tt.when(fields, args)

			// Then
			tt.then(t, err, fields)
		})
	}
}

func TestAsyncProfiler_CleanUp(t *testing.T) {
	type fields struct {
		AsyncProfiler AsyncProfiler
	}
	type args struct {
		job *job.ProfilingJob
	}
	tests := []struct {
		name  string
		given func() (fields, args)
		when  func(fields, args) error
		then  func(t *testing.T, err error, fields fields)
	}{
		{
			name: "should clean up",
			given: func() (fields, args) {
				f := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"flamegraph.html")
				_, _ = os.Create(f)
				_, _ = os.Create(f + compressor.GetExtensionFileByCompressor[compressor.Gzip])
				return fields{
						AsyncProfiler: AsyncProfiler{
							AsyncProfilerManager: newFakeAsyncProfilerManager(),
						},
					}, args{
						job: &job.ProfilingJob{
							UID:              "UID",
							Duration:         0,
							ContainerRuntime: api.FakeContainer,
							ContainerID:      "ContainerID",
							Compressor:       compressor.Gzip,
							Tool:             api.AsyncProfiler,
							OutputType:       api.FlameGraph,
						},
					}
			},
			when: func(fields fields, args args) error {
				return fields.AsyncProfiler.CleanUp(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				f := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"flamegraph.html")
				g := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"flamegraph.html"+
					compressor.GetExtensionFileByCompressor[compressor.Gzip])
				assert.False(t, file.Exists(f))
				assert.False(t, file.Exists(g))
				assert.Nil(t, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Given
			fields, args := tt.given()

			// When
			err := tt.when(fields, args)

			// Then
			tt.then(t, err, fields)
		})
	}
}

// Test_asyncProfilerManager_stageLibrary — the library is the only file placed
// in the target's /tmp, written through the symlink-safe helper. The right libc
// build must win, and a symlink the target plants on the staging path must be
// refused rather than followed out of the target (CWE-59).
func Test_asyncProfilerManager_stageLibrary(t *testing.T) {
	origGlibc, origMusl := profilerImageLib, profilerImageLibMusl
	t.Cleanup(func() { profilerImageLib, profilerImageLibMusl = origGlibc, origMusl })
	img := t.TempDir()
	profilerImageLib = filepath.Join(img, "glibc.so")
	profilerImageLibMusl = filepath.Join(img, "musl.so")
	require.NoError(t, os.WriteFile(profilerImageLib, []byte("GLIBC"), 0o644))
	require.NoError(t, os.WriteFile(profilerImageLibMusl, []byte("MUSL"), 0o644))

	a := NewAsyncProfiler(executil.NewFakeCommander(), publish.NewFakePublisher())

	stageInto := func(t *testing.T, loader string) string {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "lib"), 0o755))
		_, err := os.Create(filepath.Join(root, "lib", loader))
		require.NoError(t, err)
		require.NoError(t, a.stageLibrary(root))
		got, err := os.ReadFile(filepath.Join(root, asyncProfilerLibRel))
		require.NoError(t, err)
		return string(got)
	}

	t.Run("glibc target gets the default build", func(t *testing.T) {
		assert.Equal(t, "GLIBC", stageInto(t, "ld-linux-x86-64.so.2"))
	})
	t.Run("musl target gets the musl build", func(t *testing.T) {
		assert.Equal(t, "MUSL", stageInto(t, "ld-musl-x86_64.so.1"))
	})
	t.Run("a symlink on the staging path is refused", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp"), 0o777))
		require.NoError(t, os.Symlink(outside, filepath.Join(root, "tmp", "async-profiler")))
		require.Error(t, a.stageLibrary(root))
		_, statErr := os.Stat(filepath.Join(outside, "build", "libasyncProfiler.so"))
		assert.True(t, os.IsNotExist(statErr), "staging escaped through a symlink")
	})
}

// Test_asyncProfilerCommands_runTheImageScript — the agent runs profiler.sh as root
// in a privileged pod. Run from the target's /tmp, the target could replace it.
func Test_asyncProfilerCommands_runTheImageScript(t *testing.T) {
	commander := executil.NewCommander()
	j := &job.ProfilingJob{OutputType: api.FlameGraph, Event: api.Itimer}

	start := asyncProfilerCommand(commander, j, "1000", "/tmp/agent-flamegraph.html")
	stop := asyncProfilerStopCommand(commander, j, "1000")

	assert.Equal(t, "/app/async-profiler/profiler.sh", start.Path)
	assert.Equal(t, "/app/async-profiler/profiler.sh", stop.Path)
}

// Test_targetUsesMusl — libasyncProfiler.so is dlopen'd by the target JVM, so
// getting this wrong fails the attach with "libc.musl-x86_64.so.1: cannot open
// shared object file" and the profile comes back empty.
func Test_targetUsesMusl(t *testing.T) {
	tests := []struct {
		name   string
		create string // file to create under the fake target rootfs
		want   bool
	}{
		{name: "alpine target", create: "lib/ld-musl-x86_64.so.1", want: true},
		{name: "alpine target on arm", create: "lib/ld-musl-aarch64.so.1", want: true},
		{name: "musl loader under usr/lib", create: "usr/lib/ld-musl-x86_64.so.1", want: true},
		{name: "glibc target", create: "lib/ld-linux-x86-64.so.2", want: false},
		{name: "empty rootfs", create: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.create != "" {
				p := filepath.Join(root, tt.create)
				require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
				_, err := os.Create(p)
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, targetUsesMusl(root))
		})
	}

	// An unresolved root must not make the glob relative to our own working
	// directory: this image is alpine, so that would report every target as
	// musl-based.
	t.Run("empty target root", func(t *testing.T) {
		assert.False(t, targetUsesMusl(""))
	})
}

func Test_asyncProfilerManager_invoke(t *testing.T) {
	// stageResult writes the profile the target JVM would have produced into the
	// target's /tmp, at the name invoke expects to read back.
	stageResult := func(t *testing.T, targetFs string, j *job.ProfilingJob, pid string) {
		name := filepath.Base(common.GetResultFile(common.TmpDir(), j.Tool, j.OutputType, pid, j.Iteration))
		require.NoError(t, os.MkdirAll(filepath.Join(targetFs, "tmp"), 0o777))
		require.NoError(t, os.WriteFile(filepath.Join(targetFs, "tmp", name), []byte("profile"), 0o644))
	}
	cleanupAgent := func(j *job.ProfilingJob, pid string) {
		_ = file.Remove(common.GetResultFile(common.TmpDir(), j.Tool, j.OutputType, pid, j.Iteration))
	}

	t.Run("should invoke and copy the result back from the target", func(t *testing.T) {
		log.SetPrintLogs(true)
		j := &job.ProfilingJob{OutputType: api.FlameGraph, Tool: api.AsyncProfiler, Compressor: compressor.None}
		targetFs := t.TempDir()
		stageResult(t, targetFs, j, "1000")

		commander := executil.NewFakeCommander()
		commander.On("Command").Return(exec.Command("true"))
		publisher := publish.NewFakePublisher()
		publisher.On("Do").Return(nil)
		a := NewAsyncProfiler(commander, publisher)

		err, _ := a.invoke(j, "1000", targetFs)
		assert.Nil(t, err)
		// The result was copied into the agent's own /tmp before publishing.
		assert.True(t, file.Exists(common.GetResultFile(common.TmpDir(), j.Tool, j.OutputType, "1000", j.Iteration)))
		assert.Equal(t, 1, a.AsyncProfilerManager.(*asyncProfilerManager).publisher.(*publish.Fake).On("Do").InvokedTimes())
		cleanupAgent(j, "1000")
	})

	t.Run("should fail when the profiler command fails", func(t *testing.T) {
		commander := executil.NewFakeCommander()
		commander.On("Command").Return(&exec.Cmd{})
		publisher := publish.NewFakePublisher()
		publisher.On("Do").Return(nil)
		a := NewAsyncProfiler(commander, publisher)

		err, _ := a.invoke(&job.ProfilingJob{OutputType: api.FlameGraph, Tool: api.AsyncProfiler}, "1000", t.TempDir())
		require.Error(t, err)
		assert.Equal(t, 0, a.AsyncProfilerManager.(*asyncProfilerManager).publisher.(*publish.Fake).On("Do").InvokedTimes())
	})

	t.Run("should fail safely when the result path is a symlink out of the target", func(t *testing.T) {
		j := &job.ProfilingJob{OutputType: api.FlameGraph, Tool: api.AsyncProfiler, Compressor: compressor.None}
		targetFs := t.TempDir()
		outside := t.TempDir()
		secret := filepath.Join(outside, "secret")
		require.NoError(t, os.WriteFile(secret, []byte("agent secret"), 0o600))
		name := filepath.Base(common.GetResultFile(common.TmpDir(), j.Tool, j.OutputType, "1000", j.Iteration))
		require.NoError(t, os.MkdirAll(filepath.Join(targetFs, "tmp"), 0o777))
		require.NoError(t, os.Symlink(secret, filepath.Join(targetFs, "tmp", name)))

		commander := executil.NewFakeCommander()
		commander.On("Command").Return(exec.Command("true"))
		publisher := publish.NewFakePublisher()
		publisher.On("Do").Return(nil)
		a := NewAsyncProfiler(commander, publisher)

		err, _ := a.invoke(j, "1000", targetFs)
		require.Error(t, err)
		assert.Equal(t, 0, a.AsyncProfilerManager.(*asyncProfilerManager).publisher.(*publish.Fake).On("Do").InvokedTimes())
		cleanupAgent(j, "1000")
	})

	t.Run("should fail when publishing fails", func(t *testing.T) {
		log.SetPrintLogs(true)
		j := &job.ProfilingJob{OutputType: api.FlameGraph, Tool: api.AsyncProfiler, Compressor: compressor.None}
		targetFs := t.TempDir()
		stageResult(t, targetFs, j, "1000")

		commander := executil.NewFakeCommander()
		commander.On("Command").Return(exec.Command("true"))
		publisher := publish.NewFakePublisher()
		publisher.On("Do").Return(errors.New("fake publisher with error"))
		a := NewAsyncProfiler(commander, publisher)

		err, _ := a.invoke(j, "1000", targetFs)
		require.Error(t, err)
		assert.ErrorContains(t, err, "fake publisher with error")
		assert.Equal(t, 1, a.AsyncProfilerManager.(*asyncProfilerManager).publisher.(*publish.Fake).On("Do").InvokedTimes())
		cleanupAgent(j, "1000")
	})
}

func Test_asyncProfilerManager_cleanUp(t *testing.T) {
	commander := executil.NewFakeCommander()
	commander.On("Command").Return(exec.Command("ls", common.TmpDir()))
	publisher := publish.NewFakePublisher()
	a := NewAsyncProfiler(commander, publisher)
	a.cleanUp(&job.ProfilingJob{
		Duration:         0,
		ContainerRuntime: api.FakeContainer,
		ContainerID:      "ContainerID",
		OutputType:       api.FlameGraph,
		Language:         api.FakeLang,
		Tool:             api.AsyncProfiler,
		Compressor:       compressor.None,
	}, "1000")
	assert.True(t, commander.(*executil.Fake).On("Command").InvokedTimes() == 1)

	commander = executil.NewFakeCommander()
	commander.On("Command").Return(&exec.Cmd{})
	a = NewAsyncProfiler(commander, publisher)
	a.cleanUp(&job.ProfilingJob{
		Duration:         0,
		ContainerRuntime: api.FakeContainer,
		ContainerID:      "ContainerID",
		OutputType:       api.FlameGraph,
		Language:         api.FakeLang,
		Tool:             api.AsyncProfiler,
		Compressor:       compressor.None,
	}, "1000")
	assert.True(t, commander.(*executil.Fake).On("Command").InvokedTimes() == 1)
}
