package profiler

import (
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/nudgebee/application-profiler/api"
	"github.com/nudgebee/application-profiler/internal/agent/job"
	"github.com/nudgebee/application-profiler/internal/agent/profiler/common"
	executil "github.com/nudgebee/application-profiler/internal/agent/util/exec"
	"github.com/nudgebee/application-profiler/internal/agent/util/publish"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test_pprofScrapeError uses the stderr curl (what the images ship) prints with
// -sS for each failure.
func Test_pprofScrapeError(t *testing.T) {
	exitErr := errors.New("exit status 1")
	const url = "http://127.0.0.1:6060/debug/pprof/profile?seconds=30"
	tests := []struct {
		name   string
		stderr string
		want   string
	}{
		{
			name:   "401 asks for credentials",
			stderr: "curl: (22) The requested URL returned error: 401 Unauthorized\n",
			want:   "the pprof endpoint on :6060 requires authentication",
		},
		{
			name:   "403 is treated the same",
			stderr: "curl: (22) The requested URL returned error: 403 Forbidden\n",
			want:   "the pprof endpoint on :6060 requires authentication",
		},
		{
			name:   "404 means pprof is not registered on that port",
			stderr: "curl: (22) The requested URL returned error: 404 Not Found\n",
			want:   "no /debug/pprof handler on :6060 (is net/http/pprof registered?)",
		},
		{
			name:   "connection refused means nothing listens there",
			stderr: "curl: (7) Failed to connect to 127.0.0.1 port 6060: Connection refused\n",
			want:   "nothing listening on :6060",
		},
		{
			name:   "anything else is passed through",
			stderr: "curl: (22) The requested URL returned error: 500 Internal Server Error\n",
			want: `failed to nsenter+curl "` + url + `" error curl: (22) The requested URL returned error: ` +
				`500 Internal Server Error: exit status 1`,
		},
		{
			name:   "a port that does not speak HTTP/1.1",
			stderr: "curl: (1) Received HTTP/0.9 when not allowed\n",
			want: `failed to nsenter+curl "` + url + `" error error getting response: ` +
				`Received HTTP/0.9 when not allowed: exit status 1`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.EqualError(t, pprofScrapeError("6060", url, tt.stderr, exitErr), tt.want)
		})
	}
}

// ssOutput fakes `ss -tulnp` run in the target's network namespace.
func ssOutput(lines ...string) *exec.Cmd {
	args := append([]string{"%s\n", "Netid State  Recv-Q Send-Q Local Address:Port Peer Address:Port Process"}, lines...)
	return exec.Command("printf", args...)
}

// curlFailing fakes curl failing with the given stderr.
func curlFailing(stderr string) *exec.Cmd {
	return exec.Command("sh", "-c", "printf '%s\\n' \"$1\" >&2; exit 1", "sh", stderr)
}

const listeningOn6060 = `tcp   LISTEN 0      4096       *:6060            *:*    users:(("server",pid=42,fd=3))`

func Test_goPprofManager_fetchProfileFromPID(t *testing.T) {
	setup := func(t *testing.T, output api.OutputType, cmds ...*exec.Cmd) (*goPprofManager, publish.FakePublisher, *job.ProfilingJob) {
		t.Helper()
		tmp := t.TempDir()
		oldTmp := common.TmpDir
		common.TmpDir = func() string { return tmp }
		t.Cleanup(func() { common.TmpDir = oldTmp })

		commander := executil.NewFakeCommander()
		for _, c := range cmds {
			commander.On("Command").Return(c)
		}
		publisher := publish.NewFakePublisher()
		publisher.On("Do").Return(nil)
		j := &job.ProfilingJob{Tool: api.PProf, OutputType: output, Interval: 30 * time.Second, Iteration: 1, PID: "42"}
		return &goPprofManager{commander: commander, publisher: publisher}, publisher, j
	}

	t.Run("an endpoint behind auth says so", func(t *testing.T) {
		m, publisher, j := setup(t, api.Pprof,
			ssOutput(listeningOn6060), curlFailing("curl: (22) The requested URL returned error: 401 Unauthorized"))

		err := m.fetchProfileFromPID(j)

		assert.EqualError(t, err, "failed to fetch CPU profile: the pprof endpoint on :6060 requires authentication")
		assert.Equal(t, 0, publisher.On("Do").InvokedTimes())
	})

	t.Run("a heap profile without pprof registered says so", func(t *testing.T) {
		m, publisher, j := setup(t, api.HeapDump,
			ssOutput(listeningOn6060), curlFailing("curl: (22) The requested URL returned error: 404 Not Found"))

		err := m.fetchProfileFromPID(j)

		assert.EqualError(t, err,
			"failed to fetch heap profile: no /debug/pprof handler on :6060 (is net/http/pprof registered?)")
		assert.Equal(t, 0, publisher.On("Do").InvokedTimes())
	})

	t.Run("an undetected port says the default was a guess", func(t *testing.T) {
		m, publisher, j := setup(t, api.Pprof,
			ssOutput(), curlFailing("curl: (7) Failed to connect to 127.0.0.1 port 6060: Connection refused"))

		err := m.fetchProfileFromPID(j)

		assert.EqualError(t, err, "could not detect the listening port (no listening port found for PID), "+
			"so tried the default :8080: failed to fetch CPU profile: nothing listening on :8080")
		assert.Equal(t, 0, publisher.On("Do").InvokedTimes())
	})

	t.Run("an undetected port still profiles the default when it answers", func(t *testing.T) {
		m, publisher, j := setup(t, api.Pprof, ssOutput(), exec.Command("true"))

		require.NoError(t, m.fetchProfileFromPID(j))
		assert.Equal(t, 1, publisher.On("Do").InvokedTimes())
	})

	// A service whose API port takes a token serves pprof on a loopback port of
	// its own. ss lists the API port first; the loopback one is probed first and
	// is the one scraped.
	t.Run("of several listeners, the loopback pprof port is scraped", func(t *testing.T) {
		m, publisher, j := setup(t, api.HeapDump,
			ssOutput(
				`tcp   LISTEN 0      4096       *:8000            *:*    users:(("server",pid=42,fd=3))`,
				`tcp   LISTEN 0      4096       127.0.0.1:6060    *:*    users:(("server",pid=42,fd=7))`,
			),
			exec.Command("true"), // probe :6060/debug/pprof/ answers
			exec.Command("true"), // heap scrape on :6060
		)

		require.NoError(t, m.fetchProfileFromPID(j))
		assert.Equal(t, 1, publisher.On("Do").InvokedTimes())
	})

	t.Run("of several listeners, the first that serves pprof is scraped", func(t *testing.T) {
		m, publisher, j := setup(t, api.HeapDump,
			ssOutput(
				`tcp   LISTEN 0      4096       *:8000            *:*    users:(("server",pid=42,fd=3))`,
				`tcp   LISTEN 0      4096       *:9090            *:*    users:(("server",pid=42,fd=5))`,
			),
			curlFailing("curl: (22) The requested URL returned error: 401 Unauthorized"), // :8000
			exec.Command("true"), // :9090 serves pprof
			exec.Command("true"), // heap scrape on :9090
		)

		require.NoError(t, m.fetchProfileFromPID(j))
		assert.Equal(t, 1, publisher.On("Do").InvokedTimes())
	})

	t.Run("several listeners and none serves pprof says why for each", func(t *testing.T) {
		m, publisher, j := setup(t, api.HeapDump,
			ssOutput(
				`tcp   LISTEN 0      4096       *:8000            *:*    users:(("server",pid=42,fd=3))`,
				`tcp   LISTEN 0      4096       *:9090            *:*    users:(("server",pid=42,fd=5))`,
			),
			curlFailing("curl: (22) The requested URL returned error: 401 Unauthorized"),
			curlFailing("curl: (22) The requested URL returned error: 404 Not Found"),
		)

		err := m.fetchProfileFromPID(j)

		assert.EqualError(t, err, "none of the listening ports serves /debug/pprof: "+
			"the pprof endpoint on :8000 requires authentication; "+
			"no /debug/pprof handler on :9090 (is net/http/pprof registered?)")
		assert.Equal(t, 0, publisher.On("Do").InvokedTimes())
	})
}

// TestGoPprofProfiler_Invoke — the reason reaches the run's error under its
// PID, and the shared job is left alone (each PID works on its own copy).
func TestGoPprofProfiler_Invoke(t *testing.T) {
	tmp := t.TempDir()
	oldTmp := common.TmpDir
	common.TmpDir = func() string { return tmp }
	t.Cleanup(func() { common.TmpDir = oldTmp })

	commander := executil.NewFakeCommander()
	commander.On("Command").
		Return(ssOutput()).
		Return(curlFailing("curl: (7) Failed to connect to 127.0.0.1 port 6060: Connection refused"))
	publisher := publish.NewFakePublisher()
	publisher.On("Do").Return(nil)
	p := NewGoPprofProfiler(commander, publisher)
	p.delay = 0
	p.targetPIDs = []string{"42"}
	j := &job.ProfilingJob{Tool: api.PProf, OutputType: api.Pprof, Interval: 30 * time.Second, Iteration: 1}

	err, _ := p.Invoke(j)

	assert.EqualError(t, err, "PID 42: could not detect the listening port (no listening port found for PID), "+
		"so tried the default :8080: failed to fetch CPU profile: nothing listening on :8080")
	assert.Empty(t, j.PID)
}

func Test_listeningPortsForPID(t *testing.T) {
	commander := executil.NewFakeCommander()
	commander.On("Command").Return(ssOutput(
		`tcp   LISTEN 0      4096       *:8000            *:*    users:(("server",pid=42,fd=3))`,
		`tcp   LISTEN 0      4096       [::]:8000         [::]:*    users:(("server",pid=42,fd=4))`,
		`tcp   LISTEN 0      4096       [::1]:6060        [::]:*    users:(("server",pid=42,fd=7))`,
		`tcp   LISTEN 0      4096       *:9999            *:*    users:(("other",pid=7,fd=3))`,
		`tcp   LISTEN 0      4096       *:7777            *:*    users:(("other",pid=242,fd=3))`,
		`tcp   LISTEN 0      4096       *:7778            *:*    users:(("other",pid=420,fd=3))`,
	))

	ports, err := listeningPortsForPID(commander, "42")

	require.NoError(t, err)
	assert.Equal(t, []string{"6060", "8000"}, ports, "loopback first, each port once, other PIDs (including 242 and 420) ignored")
}
