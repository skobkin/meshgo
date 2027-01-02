//go:build !linux && !windows

package ui

import "context"

const bluetoothEnabled = false

// There are no adapters to choose from without Bluetooth support.
var listBluetoothAdapters func(ctx context.Context) ([]BluetoothAdapter, error)
