//go:build !linux && !windows

package ui

import (
	"context"

	"github.com/skobkin/meshgo/internal/transport"
)

type unsupportedBluetoothScanner struct{}

func newPlatformBluetoothScanner() BluetoothScanner {
	return unsupportedBluetoothScanner{}
}

func (unsupportedBluetoothScanner) Scan(context.Context, string, func(DiscoveredBluetoothDevice)) error {
	return transport.ErrBluetoothUnsupported
}
