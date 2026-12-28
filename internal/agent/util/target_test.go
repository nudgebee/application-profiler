package util

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestTargetRootFS locks the path we reach the target through. The runtime's
// overlay directory is NOT equivalent: anything mounted over the container's
// root (an emptyDir at /tmp is the common one) resolves differently inside the
// container, and a file staged through the overlay is invisible to it.
func TestTargetRootFS(t *testing.T) {
	assert.Equal(t, "/proc/1234/root", TargetRootFS("1234"))
	assert.Equal(t, "/proc/1234/root/tmp", filepath.Join(TargetRootFS("1234"), "tmp"))
}
