//go:build linux

package util

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// The target owns the filesystem we stage into and can plant a symlink on any
// component of the path. These tests lock the one property that matters: the
// agent, which is root, never reads or writes outside the root it was given,
// however the target rigs the path (CWE-59).

func TestWriteFileInRoot_staysInsideRoot(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, WriteFileInRoot(root, "tmp/async-profiler/build/lib.so", 0o755, strings.NewReader("payload")))

	got, err := os.ReadFile(filepath.Join(root, "tmp/async-profiler/build/lib.so"))
	require.NoError(t, err)
	assert.Equal(t, "payload", string(got))
}

func TestWriteFileInRoot_refusesSymlinkedDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir() // stands in for somewhere in the agent, e.g. /etc

	// The target pre-creates the staging directory as a symlink out of root.
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp"), 0o777))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "tmp", "async-profiler")))

	err := WriteFileInRoot(root, "tmp/async-profiler/build/lib.so", 0o755, strings.NewReader("payload"))
	require.Error(t, err)

	// Nothing was written through the symlink into the outside directory.
	_, statErr := os.Stat(filepath.Join(outside, "build", "lib.so"))
	assert.True(t, os.IsNotExist(statErr), "root write escaped through a symlink")
}

func TestWriteFileInRoot_doesNotFollowSymlinkedDestination(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim")
	require.NoError(t, os.WriteFile(victim, []byte("original"), 0o644))

	require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp/async-profiler/build"), 0o777))
	require.NoError(t, os.Symlink(victim, filepath.Join(root, "tmp/async-profiler/build/lib.so")))

	// The planted symlink is unlinked and a fresh file is created in its place:
	// the write succeeds, but the victim it pointed at is never touched.
	require.NoError(t, WriteFileInRoot(root, "tmp/async-profiler/build/lib.so", 0o755, strings.NewReader("payload")))
	got, _ := os.ReadFile(victim)
	assert.Equal(t, "original", string(got), "root write followed a symlinked destination")
	staged, _ := os.ReadFile(filepath.Join(root, "tmp/async-profiler/build/lib.so"))
	assert.Equal(t, "payload", string(staged))
}

// Re-staging must not rewrite the old file in place: a JVM that still has the
// previous libasyncProfiler.so mapped keeps reading the old bytes, so a handle
// opened before re-staging still sees them (an in-place O_TRUNC would not).
func TestWriteFileInRoot_doesNotRewriteInPlace(t *testing.T) {
	root := t.TempDir()
	rel := "tmp/async-profiler/build/lib.so"
	require.NoError(t, WriteFileInRoot(root, rel, 0o755, strings.NewReader("old-mapped")))

	// Someone (the JVM) still holds the first file open.
	held, err := os.Open(filepath.Join(root, rel))
	require.NoError(t, err)
	defer held.Close()

	require.NoError(t, WriteFileInRoot(root, rel, 0o755, strings.NewReader("new")))

	buf, err := io.ReadAll(held)
	require.NoError(t, err)
	assert.Equal(t, "old-mapped", string(buf), "re-staging truncated the file a consumer still had open")
	onDisk, _ := os.ReadFile(filepath.Join(root, rel))
	assert.Equal(t, "new", string(onDisk))
}

// A FIFO the target plants on the write path is replaced by a fresh regular
// file, not opened (which could block this root process forever).
func TestWriteFileInRoot_replacesFifo(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp/async-profiler/build"), 0o777))
	require.NoError(t, unix.Mkfifo(filepath.Join(root, "tmp/async-profiler/build/lib.so"), 0o644))

	done := make(chan error, 1)
	go func() {
		done <- WriteFileInRoot(root, "tmp/async-profiler/build/lib.so", 0o755, strings.NewReader("payload"))
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("WriteFileInRoot blocked on a FIFO")
	}
	st, err := os.Lstat(filepath.Join(root, "tmp/async-profiler/build/lib.so"))
	require.NoError(t, err)
	assert.True(t, st.Mode().IsRegular(), "destination is still a FIFO")
}

func TestWriteFileInRoot_neutralisesTraversal(t *testing.T) {
	root := t.TempDir()
	// A leading ".." is cleaned against root rather than followed out of it, so
	// the write lands inside root and nothing appears in the parent.
	require.NoError(t, WriteFileInRoot(root, "../escape", 0o644, strings.NewReader("x")))
	_, statErr := os.Stat(filepath.Join(filepath.Dir(root), "escape"))
	assert.True(t, os.IsNotExist(statErr), "traversal escaped root")
	assert.FileExists(t, filepath.Join(root, "escape"))
}

func TestOpenFileInRoot_refusesSymlinkOut(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	require.NoError(t, os.WriteFile(secret, []byte("agent secret"), 0o600))

	require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp"), 0o777))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "tmp", "result")))

	_, err := OpenFileInRoot(root, "tmp/result")
	require.Error(t, err, "root read followed a symlink out of the target")
}

func TestOpenFileInRoot_readsRealFile(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp"), 0o777))
	require.NoError(t, os.WriteFile(filepath.Join(root, "tmp", "result"), []byte("profile"), 0o644))

	f, err := OpenFileInRoot(root, "tmp/result")
	require.NoError(t, err)
	defer f.Close()
	buf := make([]byte, 16)
	n, _ := f.Read(buf)
	assert.Equal(t, "profile", string(buf[:n]))
}

// A FIFO on the read path must be refused immediately, never block the root
// process waiting for a writer.
func TestOpenFileInRoot_refusesFifoWithoutBlocking(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "tmp"), 0o777))
	require.NoError(t, unix.Mkfifo(filepath.Join(root, "tmp", "result"), 0o644))

	done := make(chan error, 1)
	go func() {
		f, err := OpenFileInRoot(root, "tmp/result")
		if f != nil {
			f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		require.Error(t, err, "a FIFO was accepted as a result file")
	case <-time.After(5 * time.Second):
		t.Fatal("OpenFileInRoot blocked on a FIFO")
	}
}

func TestRemoveMatchingInRoot(t *testing.T) {
	root := t.TempDir()
	tmp := filepath.Join(root, "tmp")
	require.NoError(t, os.MkdirAll(tmp, 0o777))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "agent-flamegraph-1-1.html"), nil, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "keep.txt"), nil, 0o644))

	require.NoError(t, RemoveMatchingInRoot(root, "tmp", "agent-flamegraph"))
	assert.NoFileExists(t, filepath.Join(tmp, "agent-flamegraph-1-1.html"))
	assert.FileExists(t, filepath.Join(tmp, "keep.txt"))
}

func TestRemoveMatchingInRoot_missingDirIsNoError(t *testing.T) {
	assert.NoError(t, RemoveMatchingInRoot(t.TempDir(), "tmp/nope", "agent"))
}

// A symlinked entry is unlinked, not followed: the file it points at survives.
func TestRemoveMatchingInRoot_unlinksSymlinkItself(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "agent-victim")
	require.NoError(t, os.WriteFile(victim, []byte("keep"), 0o644))

	tmp := filepath.Join(root, "tmp")
	require.NoError(t, os.MkdirAll(tmp, 0o777))
	require.NoError(t, os.Symlink(victim, filepath.Join(tmp, "agent-flamegraph-1-1.html")))

	require.NoError(t, RemoveMatchingInRoot(root, "tmp", "agent-flamegraph"))
	assert.NoFileExists(t, filepath.Join(tmp, "agent-flamegraph-1-1.html"))
	assert.FileExists(t, victim)
}
