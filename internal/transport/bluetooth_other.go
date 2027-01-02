//go:build !linux && !windows

package transport

import (
	"context"
	"errors"
)

// ErrBluetoothUnsupported is returned on systems without Bluetooth support.
var ErrBluetoothUnsupported = errors.New("Bluetooth is not supported on this system") //nolint:staticcheck // Bluetooth is a proper name.

type unsupportedBluetoothDialer struct{}

func newBluetoothDialer(string, string, BluetoothPrompter) bluetoothDialer {
	return unsupportedBluetoothDialer{}
}

func (unsupportedBluetoothDialer) Dial(context.Context) (bluetoothLink, error) {
	// Trying again can't help.
	return nil, &UserActionError{Err: ErrBluetoothUnsupported}
}
