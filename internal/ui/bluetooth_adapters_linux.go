//go:build linux

package ui

import (
	"context"
	"errors"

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

// resolveBluetoothAdapterID picks the same adapter as the connection does.
func resolveBluetoothAdapterID(ctx context.Context, id string) (string, error) {
	client, err := bluez.Open(ctx)
	if err != nil {
		return "", err
	}
	defer client.Close()

	adapter, err := client.Adapter(ctx, id)
	if errors.Is(err, bluez.ErrAdapterOff) {
		return "", errBluetoothOff
	}
	if err != nil {
		return "", err
	}

	return adapter.ID, nil
}
