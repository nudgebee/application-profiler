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
	"github.com/nudgebee/application-profiler/internal/agent/testdata"
	executil "github.com/nudgebee/application-profiler/internal/agent/util/exec"
	"github.com/nudgebee/application-profiler/internal/agent/util/publish"
	"github.com/nudgebee/application-profiler/pkg/util/compressor"
	"github.com/nudgebee/application-profiler/pkg/util/file"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJcmdProfiler_SetUp(t *testing.T) {
	type fields struct {
		JcmdProfiler *JcmdProfiler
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
				m := newFakeJcmdManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageJfrSettings").Return(nil)
				return fields{&JcmdProfiler{JcmdManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.JcmdProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.Nil(t, err)
				m := f.JcmdProfiler.JcmdManager.(FakeJcmdManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 1, m.On("stageJfrSettings").InvokedTimes())
			},
		},
		{
			name: "should setup when PID is given",
			given: func() (fields, args) {
				m := newFakeJcmdManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageJfrSettings").Return(nil)
				return fields{&JcmdProfiler{JcmdManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID", PID: "PID_ContainerID"}}
			},
			when: func(f fields, a args) error { return f.JcmdProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.Nil(t, err)
				m := f.JcmdProfiler.JcmdManager.(FakeJcmdManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 1, m.On("stageJfrSettings").InvokedTimes())
			},
		},
		{
			name: "should fail when the container runtime is unknown",
			given: func() (fields, args) {
				m := newFakeJcmdManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageJfrSettings").Return(nil)
				return fields{&JcmdProfiler{JcmdManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: "other", ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.JcmdProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.JcmdProfiler.JcmdManager.(FakeJcmdManager)
				assert.Equal(t, 0, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 0, m.On("stageJfrSettings").InvokedTimes())
			},
		},
		{
			name: "should fail when the container PID is not found",
			given: func() (fields, args) {
				m := newFakeJcmdManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageJfrSettings").Return(nil)
				return fields{&JcmdProfiler{JcmdManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainerWithPIDResultError, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.JcmdProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.JcmdProfiler.JcmdManager.(FakeJcmdManager)
				assert.Equal(t, 0, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 0, m.On("stageJfrSettings").InvokedTimes())
			},
		},
		{
			name: "should fail when removing old results fails",
			given: func() (fields, args) {
				m := newFakeJcmdManager()
				m.On("removeOldResults").Return(errors.New("fake error"))
				m.On("stageJfrSettings").Return(nil)
				return fields{&JcmdProfiler{JcmdManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.JcmdProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.JcmdProfiler.JcmdManager.(FakeJcmdManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 0, m.On("stageJfrSettings").InvokedTimes())
			},
		},
		{
			name: "should fail when staging the jfr settings fails",
			given: func() (fields, args) {
				m := newFakeJcmdManager()
				m.On("removeOldResults").Return(nil)
				m.On("stageJfrSettings").Return(errors.New("fake error"))
				return fields{&JcmdProfiler{JcmdManager: m}},
					args{&job.ProfilingJob{Duration: 0, ContainerRuntime: api.FakeContainer, ContainerID: "ContainerID"}}
			},
			when: func(f fields, a args) error { return f.JcmdProfiler.SetUp(a.job) },
			then: func(t *testing.T, err error, f fields) {
				assert.NotNil(t, err)
				m := f.JcmdProfiler.JcmdManager.(FakeJcmdManager)
				assert.Equal(t, 1, m.On("removeOldResults").InvokedTimes())
				assert.Equal(t, 1, m.On("stageJfrSettings").InvokedTimes())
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

func TestJcmdProfiler_Invoke(t *testing.T) {
	type fields struct {
		JcmdProfiler JcmdProfiler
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
				jcmdManager := newFakeJcmdManager()
				jcmdManager.On("invoke").
					Return(nil, time.Duration(0)).
					Return(nil, time.Duration(0))

				return fields{
						JcmdProfiler: JcmdProfiler{
							JcmdManager: jcmdManager,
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
				fields.JcmdProfiler.delay = 0
				fields.JcmdProfiler.targetPIDs = []string{"1000", "2000"}
				return fields.JcmdProfiler.Invoke(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				assert.Nil(t, err)
				assert.Equal(t, 2, fields.JcmdProfiler.JcmdManager.(FakeJcmdManager).On("invoke").InvokedTimes())
			},
		},
		{
			name: "should invoke fail when invoke fails for every PID",
			given: func() (fields, args) {
				jcmdManager := newFakeJcmdManager()
				jcmdManager.On("invoke").
					Return(errors.New("fake invoke error"), time.Duration(0)).
					Return(errors.New("fake invoke error"), time.Duration(0))

				return fields{
						JcmdProfiler: JcmdProfiler{
							JcmdManager: jcmdManager,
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
				fields.JcmdProfiler.delay = 0
				fields.JcmdProfiler.targetPIDs = []string{"1000", "2000"}
				return fields.JcmdProfiler.Invoke(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				require.Error(t, err)
				assert.EqualError(t, err, "PID 1000: fake invoke error; PID 2000: fake invoke error")
				assert.Equal(t, 2, fields.JcmdProfiler.JcmdManager.(FakeJcmdManager).On("invoke").InvokedTimes())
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

func TestJcmdProfiler_CleanUp(t *testing.T) {
	type fields struct {
		JcmdProfiler JcmdProfiler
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
				recordingPIDs = make(chan string, 2)
				f := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"jfr.jfr")
				_, _ = os.Create(f)
				_, _ = os.Create(f + compressor.GetExtensionFileByCompressor[compressor.Gzip])

				jcmdManager := newFakeJcmdManager()
				jcmdManager.On("cleanUp").Return(nil)

				return fields{
						JcmdProfiler: JcmdProfiler{
							targetPIDs:  []string{"1000", "2000"},
							delay:       0,
							JcmdManager: jcmdManager,
						},
					}, args{
						job: &job.ProfilingJob{
							Duration:            0,
							ContainerRuntime:    api.FakeContainer,
							ContainerID:         "ContainerID",
							Compressor:          compressor.Gzip,
							OutputType:          api.Jfr,
							AdditionalArguments: map[string]string{"settings": "contprof"},
						},
					}
			},
			when: func(fields fields, args args) error {
				return fields.JcmdProfiler.CleanUp(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				f := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"jfr.jfr")
				g := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"jfr.jfr"+
					compressor.GetExtensionFileByCompressor[compressor.Gzip])
				assert.False(t, file.Exists(f))
				assert.False(t, file.Exists(g))
				assert.Nil(t, err)
				assert.Equal(t, 2, fields.JcmdProfiler.JcmdManager.(FakeJcmdManager).On("cleanUp").InvokedTimes())
			},
		},
		{
			name: "should clean up when not jfr output type",
			given: func() (fields, args) {
				recordingPIDs = make(chan string, 2)
				f := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"heapdump.hprof")
				_, _ = os.Create(f)
				_, _ = os.Create(f + compressor.GetExtensionFileByCompressor[compressor.Gzip])

				jcmdManager := newFakeJcmdManager()
				jcmdManager.On("cleanUp").Return(nil)

				return fields{
						JcmdProfiler: JcmdProfiler{
							targetPIDs:  []string{"1000", "2000"},
							delay:       0,
							JcmdManager: jcmdManager,
						},
					}, args{
						job: &job.ProfilingJob{
							Duration:            0,
							ContainerRuntime:    api.FakeContainer,
							ContainerID:         "ContainerID",
							Compressor:          compressor.Gzip,
							OutputType:          api.HeapDump,
							AdditionalArguments: map[string]string{"settings": "contprof"},
						},
					}
			},
			when: func(fields fields, args args) error {
				return fields.JcmdProfiler.CleanUp(args.job)
			},
			then: func(t *testing.T, err error, fields fields) {
				f := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"heapdump.hprof")
				g := filepath.Join(common.TmpDir(), config.ProfilingPrefix+"heapdump.hprof"+
					compressor.GetExtensionFileByCompressor[compressor.Gzip])
				assert.False(t, file.Exists(f))
				assert.False(t, file.Exists(g))
				assert.Nil(t, err)
				assert.Equal(t, 0, fields.JcmdProfiler.JcmdManager.(FakeJcmdManager).On("cleanUp").InvokedTimes())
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

func Test_jcmdManager_publishResult(t *testing.T) {
	type fields struct {
		JcmdProfiler JcmdProfiler
	}
	type args struct {
		c          compressor.Type
		fileName   string
		outputType api.OutputType
		targetFs   string
	}
	tests := []struct {
		name      string
		given     func() (fields, args)
		when      func(fields, args) error
		then      func(t *testing.T, err error, a args)
		afterEach func()
	}{
		{
			name: "should stream and publish a heap dump from the target",
			given: func() (fields, args) {
				// The dump lives in the target's /tmp; publishResult streams it
				// straight into gzip+split and never materialises the raw dump in
				// the agent.
				targetFs := t.TempDir()
				_ = os.MkdirAll(filepath.Join(targetFs, "tmp"), 0o777)
				cmd := exec.Command("cp", filepath.Join(testdata.ResultTestDataDir(), "heapdump.hprof"), filepath.Join(targetFs, "tmp"))
				_ = cmd.Run()
				return fields{
						JcmdProfiler: *NewJcmdProfiler(executil.NewCommander(), publish.NewPublisher()),
					}, args{
						c:          compressor.None,
						fileName:   filepath.Join(common.TmpDir(), "heapdump.hprof"),
						outputType: api.HeapDump,
						targetFs:   targetFs,
					}
			},
			when: func(fields fields, args args) error {
				return fields.JcmdProfiler.JcmdManager.publishResult(args.c, args.fileName, args.outputType, "10M", args.targetFs)
			},
			then: func(t *testing.T, err error, a args) {
				assert.Nil(t, err)
				// The raw dump is never written into the agent's /tmp, and the
				// intermediate .gz is removed once split.
				assert.False(t, file.Exists(filepath.Join(common.TmpDir(), "heapdump.hprof")))
				assert.False(t, file.Exists(filepath.Join(common.TmpDir(), "heapdump.hprof.gz")))
				// The target's copy is removed once streamed.
				assert.False(t, file.Exists(filepath.Join(a.targetFs, "tmp", "heapdump.hprof")))
				// At least one gzipped chunk was produced.
				assert.NotEmpty(t, file.List(filepath.Join(common.TmpDir(), "heapdump.hprof.gz.*")))
			},
			afterEach: func() {
				file.RemoveAll(common.TmpDir(), "heapdump.hprof.gz.*")
			},
		},
		{
			name: "should publish other output type",
			given: func() (fields, args) {
				return fields{
						JcmdProfiler: *NewJcmdProfiler(executil.NewCommander(), publish.NewPublisher()),
					}, args{
						c:          compressor.None,
						fileName:   testdata.ResultTestDataDir() + "/flamegraph.svg",
						outputType: api.FlameGraph,
					}
			},
			when: func(fields fields, args args) error {
				return fields.JcmdProfiler.JcmdManager.publishResult(args.c, args.fileName, args.outputType, "", args.targetFs)
			},
			then: func(t *testing.T, err error, a args) {
				assert.Nil(t, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, args := tt.given()
			err := tt.when(fields, args)
			tt.then(t, err, args)
			if tt.afterEach != nil {
				tt.afterEach()
			}
		})
	}
}

func Test_jcmdManager_cleanUp(t *testing.T) {
	recordingPIDs = make(chan string, 2)

	commander := executil.NewFakeCommander()
	commander.On("Command").Return(exec.Command("ls", common.TmpDir()))
	publisher := publish.NewFakePublisher()
	a := NewJcmdProfiler(commander, publisher)
	a.cleanUp(&job.ProfilingJob{
		Duration:         0,
		ContainerRuntime: api.FakeContainer,
		ContainerID:      "ContainerID",
		OutputType:       api.Jfr,
		Language:         api.FakeLang,
		Tool:             api.Jcmd,
		Compressor:       compressor.None,
	}, "1000")
	assert.True(t, commander.(*executil.Fake).On("Command").InvokedTimes() == 1)

	commander = executil.NewFakeCommander()
	commander.On("Command").Return(&exec.Cmd{})
	a = NewJcmdProfiler(commander, publisher)
	a.cleanUp(&job.ProfilingJob{
		Duration:         0,
		ContainerRuntime: api.FakeContainer,
		ContainerID:      "ContainerID",
		OutputType:       api.Jfr,
		Language:         api.FakeLang,
		Tool:             api.Jcmd,
		Compressor:       compressor.None,
	}, "1000")
	assert.True(t, commander.(*executil.Fake).On("Command").InvokedTimes() == 1)
}
