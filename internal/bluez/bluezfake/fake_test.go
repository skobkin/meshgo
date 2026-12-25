//go:build linux

package bluezfake

import (
	"os"
	"testing"
)

func TestStartBusLeavesNoFiles(t *testing.T) {
	// The path of t.TempDir can be too long for a socket.
	dir, err := os.MkdirTemp("", "bus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
	t.Run("bus", func(t *testing.T) { StartBus(t) })

	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("files left after the test: %v", left)
	}
}
