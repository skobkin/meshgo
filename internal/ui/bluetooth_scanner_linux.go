package ui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/bluez"
	"github.com/skobkin/meshgo/internal/transport"
)

// bluezBluetoothScanner is a BluetoothScanner for Linux, backed by bluez.
type bluezBluetoothScanner struct{}

func newPlatformBluetoothScanner() BluetoothScanner {
	return bluezBluetoothScanner{}
}

// Scan picks the same adapter as the connection does.
func (bluezBluetoothScanner) Scan(ctx context.Context, adapterID string, onDevice func(DiscoveredBluetoothDevice)) error {
	client, err := bluez.Open(ctx)
	if err != nil {
		return err
	}
	defer client.Close()

	adapter, err := client.Adapter(ctx, strings.TrimSpace(adapterID))
	if err == nil {
		err = client.Scan(ctx, adapter, func(advertisement bluez.Advertisement) {
			onDevice(scanDeviceFromBlueZ(advertisement))
		})
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, bluez.ErrAdapterOff):
		return errBluetoothOff
	default:
		return err
	}
}

func scanDeviceFromBlueZ(advertisement bluez.Advertisement) DiscoveredBluetoothDevice {
	service := bluetoothutil.MeshtasticServiceUUID().String()

	return DiscoveredBluetoothDevice{
		Name:    strings.TrimSpace(advertisement.Name),
		Address: transport.NormalizeBluetoothAddress(advertisement.Address),
		RSSI:    advertisement.RSSI,
		HasMeshtasticService: slices.ContainsFunc(advertisement.Services, func(uuid string) bool {
			return strings.EqualFold(uuid, service)
		}),
	}
}
