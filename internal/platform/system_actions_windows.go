//go:build windows

package platform

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

type windowsSystemActions struct{}

// prepareCommand keeps a console program, such as cmd, from showing a window:
// release builds have no console which it could use.
func prepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func newSystemActions() SystemActions {
	return windowsSystemActions{}
}

func (windowsSystemActions) OpenBluetoothSettings() error {
	return openBluetoothSettingsForOS("windows", startCommandDetached)
}
