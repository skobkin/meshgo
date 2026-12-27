package ui

import "context"

const bluetoothEnabled = false

// Windows offers no choice of adapters.
var listBluetoothAdapters func(ctx context.Context) ([]BluetoothAdapter, error)
