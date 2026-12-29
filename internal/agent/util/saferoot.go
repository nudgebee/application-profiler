package util

import (
	"io"
	"os"
	"path"
	"strings"

	"github.com/nudgebee/application-profiler/pkg/util/log"
	"github.com/pkg/errors"
	"golang.org/x/sys/unix"
)

// Staging files for a profile means the agent — root, in a privileged pod —
// writing into and reading back from the *target* container's filesystem,
// which the target owns and can change while we work. A plain path such as
// filepath.Join(targetFs, "tmp", "async-profiler", ...) is unsafe: the target
// can replace any component with a symlink, and the kernel resolves an absolute
// symlink against the agent's own root, so root ends up reading or writing
// somewhere in the agent — arbitrary file write and host compromise (CWE-59).
//
// The helpers below confine every access to within root. They walk the path one
// component at a time from a directory handle, opening each with O_NOFOLLOW, so
// a symlink anywhere on the path is an error rather than something we follow out
// of the target. Because each step opens relative to the previous handle rather
// than re-resolving from "/", a component swapped after we opened its parent
// cannot redirect us either.

// openRoot opens root as a directory handle. root is expected to be a target's
// /proc/<pid>/root, itself a magic symlink the kernel resolves to the target's
// mount namespace; O_DIRECTORY follows that one, deliberately, to the root dir.
func openRoot(root string) (int, error) {
	fd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.Wrapf(err, "could not open target root %s", root)
	}
	return fd, nil
}

// walkToDir returns a handle on root/rel, creating intermediate directories when
// create is set. Every component is opened with O_NOFOLLOW: a symlink planted by
// the target stops the walk with an error instead of escaping root.
func walkToDir(rootFd int, rel string, create bool) (int, error) {
	dirFd, err := unix.Openat(rootFd, ".", unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, name := range splitClean(rel) {
		if create {
			if err := unix.Mkdirat(dirFd, name, 0o755); err != nil && err != unix.EEXIST {
				unix.Close(dirFd)
				return -1, errors.Wrapf(err, "could not create %q in target root", name)
			}
		}
		next, err := unix.Openat(dirFd, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(dirFd)
		if err != nil {
			// ELOOP here means the component is a symlink: the target tried to
			// redirect us out of its own filesystem.
			return -1, errors.Wrapf(err, "could not enter %q in target root (symlink?)", name)
		}
		dirFd = next
	}
	return dirFd, nil
}

// splitClean breaks a relative path into its non-empty components, rejecting any
// "." or ".." so a caller (or data folded into a path) cannot climb out.
func splitClean(rel string) []string {
	var out []string
	for _, p := range strings.Split(path.Clean("/"+rel), "/") {
		if p == "" || p == "." || p == ".." {
			continue
		}
		out = append(out, p)
	}
	return out
}

// WriteFileInRoot writes src to root/rel, creating parent directories, with none
// of root/rel's components followed through a symlink. The final file is opened
// O_NOFOLLOW|O_TRUNC, so a symlink left in its place is refused rather than
// written through.
func WriteFileInRoot(root, rel string, perm os.FileMode, src io.Reader) error {
	rootFd, err := openRoot(root)
	if err != nil {
		return err
	}
	defer unix.Close(rootFd)

	dir, base := path.Split(path.Clean("/" + rel))
	dirFd, err := walkToDir(rootFd, dir, true)
	if err != nil {
		return err
	}
	defer unix.Close(dirFd)

	fd, err := unix.Openat(dirFd, base,
		unix.O_WRONLY|unix.O_CREAT|unix.O_TRUNC|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm.Perm()))
	if err != nil {
		return errors.Wrapf(err, "could not create %s in target root (symlink?)", rel)
	}
	f := os.NewFile(uintptr(fd), rel)
	defer f.Close()
	if _, err := io.Copy(f, src); err != nil {
		return errors.Wrapf(err, "could not write %s in target root", rel)
	}
	return f.Close()
}

// OpenFileInRoot opens root/rel for reading with no component followed through a
// symlink. The caller closes the returned file.
func OpenFileInRoot(root, rel string) (*os.File, error) {
	rootFd, err := openRoot(root)
	if err != nil {
		return nil, err
	}
	defer unix.Close(rootFd)

	dir, base := path.Split(path.Clean("/" + rel))
	dirFd, err := walkToDir(rootFd, dir, false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dirFd)

	fd, err := unix.Openat(dirFd, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.Wrapf(err, "could not open %s in target root (symlink?)", rel)
	}
	return os.NewFile(uintptr(fd), rel), nil
}

// RemoveMatchingInRoot unlinks the entries of root/dir whose name begins with
// prefix. The directory is reached with the same symlink-safe walk, and entries
// are removed with unlinkat, which removes the name itself and never follows it,
// so a symlink among them is simply unlinked. Missing paths are not an error:
// cleanup runs even when setup never created them.
func RemoveMatchingInRoot(root, dir, prefix string) error {
	rootFd, err := openRoot(root)
	if err != nil {
		return err
	}
	defer unix.Close(rootFd)

	pathFd, err := walkToDir(rootFd, dir, false)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	// walkToDir hands back an O_PATH handle, which cannot be used for readdir;
	// reopen the same directory (".", never a symlink) as a readable handle.
	dirFd, err := unix.Openat(pathFd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	unix.Close(pathFd)
	if err != nil {
		return errors.Wrapf(err, "could not open %s in target root", dir)
	}

	f := os.NewFile(uintptr(dirFd), dir)
	names, err := f.Readdirnames(-1)
	if err != nil {
		return errors.Wrapf(err, "could not list %s in target root", dir)
	}
	for _, name := range names {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if err := unix.Unlinkat(int(f.Fd()), name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			if err := unix.Unlinkat(int(f.Fd()), name, unix.AT_REMOVEDIR); err != nil && !errors.Is(err, unix.ENOENT) {
				log.WarningLogLn("could not remove " + path.Join(dir, name) + " in target root: " + err.Error())
			}
		}
	}
	return nil
}
