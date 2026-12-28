//go:build linux

package platform

import "os/exec"

type linuxSystemActions struct{}

func prepareCommand(*exec.Cmd) {}

func newSystemActions() SystemActions {
	return linuxSystemActions{}
}

func (linuxSystemActions) OpenBluetoothSettings() error {
	return openBluetoothSettingsForOS("linux", startCommandDetached)
}
