//go:build windows

package platform

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrepareCommandHidesTheConsole(t *testing.T) {
	cmd := exec.Command("cmd")
	prepareCommand(cmd)

	attr := cmd.SysProcAttr
	if attr == nil || !attr.HideWindow || attr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("unexpected process attributes: %+v", attr)
	}
}
