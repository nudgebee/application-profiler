//go:build !linux

package util

import (
	"io"
	"os"

	"github.com/pkg/errors"
)

// These helpers confine file access to within a target container's root using
// Linux-only primitives (/proc/<pid>/root, openat with O_NOFOLLOW). The agent
// only ever runs on Linux; the stubs keep the package building on other systems
// (developer machines, cross-compile checks) without pretending to be safe.

var errUnsupported = errors.New("target-root file access is only supported on Linux")

func WriteFileInRoot(string, string, os.FileMode, io.Reader) error { return errUnsupported }

func OpenFileInRoot(string, string) (*os.File, error) { return nil, errUnsupported }

func RemoveMatchingInRoot(string, string, string) error { return errUnsupported }
