//go:build !linux && !windows

package ui

import "context"

// Connecting is not reliable enough here yet, and pairing is not implemented.
const bluetoothEnabled = false

// The Bluetooth library can't choose an adapter here.
var listBluetoothAdapters func(ctx context.Context) ([]BluetoothAdapter, error)

func resolveBluetoothAdapterID(_ context.Context, id string) (string, error) {
	return id, nil
}
