//go:build linux

package ui

import (
	"context"

	"github.com/skobkin/meshgo/internal/bluez"
)

const bluetoothEnabled = true

var listBluetoothAdapters = func(ctx context.Context) ([]BluetoothAdapter, error) {
	client, err := bluez.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	found, err := client.Adapters(ctx)
	if err != nil {
		return nil, err
	}
	adapters := make([]BluetoothAdapter, 0, len(found))
	for _, adapter := range found {
		adapters = append(adapters, BluetoothAdapter{ID: adapter.ID, Name: adapter.Name})
	}

	return adapters, nil
}
