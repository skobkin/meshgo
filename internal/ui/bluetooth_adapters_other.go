//go:build !linux

package ui

import "context"

// The Bluetooth library can't choose an adapter here.
var listBluetoothAdapters func(ctx context.Context) ([]BluetoothAdapter, error)

func resolveBluetoothAdapterID(_ context.Context, id string) (string, error) {
	return id, nil
}
