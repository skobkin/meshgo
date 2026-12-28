//go:build linux || windows

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/transport"
	"github.com/skobkin/meshgo/internal/winble"
)

// winBLEBluetoothScanner is a BluetoothScanner for Windows, backed by winble.
type winBLEBluetoothScanner struct {
	// scan is winble.Scan, which builds only on Windows.
	scan func(ctx context.Context, onAdvertisement func(winble.Advertisement)) error
}

func newWinBLEBluetoothScanner(
	scan func(ctx context.Context, onAdvertisement func(winble.Advertisement)) error,
) *winBLEBluetoothScanner {
	return &winBLEBluetoothScanner{scan: scan}
}

// Scan ignores the adapter, because Windows offers no choice. Scans don't share
// any state, so they may run at the same time.
func (s *winBLEBluetoothScanner) Scan(ctx context.Context, _ string, onDevice func(DiscoveredBluetoothDevice)) error {
	err := s.scan(ctx, func(advertisement winble.Advertisement) {
		onDevice(scanDeviceFromAdvertisement(advertisement))
	})
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, winble.ErrAdapterOff):
		return errBluetoothOff
	default:
		return err
	}
}

func scanDeviceFromAdvertisement(advertisement winble.Advertisement) DiscoveredBluetoothDevice {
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
