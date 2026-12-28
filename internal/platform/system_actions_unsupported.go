//go:build !linux && !windows

package platform

import (
	"os/exec"
	"runtime"
)

type unsupportedSystemActions struct{}

func prepareCommand(*exec.Cmd) {}

func newSystemActions() SystemActions {
	return unsupportedSystemActions{}
}

func (unsupportedSystemActions) OpenBluetoothSettings() error {
	return openBluetoothSettingsForOS(runtime.GOOS, startCommandDetached)
}
