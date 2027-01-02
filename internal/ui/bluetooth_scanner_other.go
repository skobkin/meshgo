//go:build !linux && !windows

package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/transport"
	"tinygo.org/x/bluetooth"
)

const (
	bluetoothScanRestartDelay = 500 * time.Millisecond
	bluetoothScanStopInterval = 50 * time.Millisecond
	// maxBusyBluetoothScans is how many times in a row the system may refuse a scan
	// because another one is running.
	maxBusyBluetoothScans = 5
)

func newPlatformBluetoothScanner() BluetoothScanner {
	return NewTinyGoBluetoothScanner()
}

// TinyGoBluetoothScanner is a BluetoothScanner backed by tinygo.org/x/bluetooth.
type TinyGoBluetoothScanner struct {
	mu sync.Mutex
}

func NewTinyGoBluetoothScanner() *TinyGoBluetoothScanner {
	return &TinyGoBluetoothScanner{}
}

func (s *TinyGoBluetoothScanner) Scan(ctx context.Context, adapterID string, onDevice func(DiscoveredBluetoothDevice)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	adapterID, err := resolveBluetoothAdapterID(ctx, adapterID)
	if err != nil {
		return err
	}
	adapter := bluetoothutil.ResolveAdapter(adapterID)
	if err := adapter.Enable(); err != nil {
		return fmt.Errorf("enable bluetooth adapter: %w", err)
	}
	if err := bluetoothutil.StopScan(adapter); err != nil {
		return fmt.Errorf("reset bluetooth scan state: %w", err)
	}

	return scanUntilDone(ctx, func(ctx context.Context) error {
		bluetoothutil.StopStaleDiscovery(ctx, adapterID)

		return scanBluetoothOnce(ctx, adapter, onDevice)
	})
}

// scanUntilDone keeps scanning when a scan is interrupted, which happens when a
// connection is being made at the same time.
func scanUntilDone(ctx context.Context, scan func(context.Context) error) error {
	busy := 0
	for {
		err := scan(ctx)
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil
			}

			return ctx.Err()
		}
		if bluetoothutil.IsAdapterOffError(err) {
			return errBluetoothOff
		}
		if bluetoothutil.IsScanAlreadyInProgressError(err) {
			busy++
		} else {
			busy = 0
		}
		if err != nil && !bluetoothutil.IsScanInterruptedError(err) && (busy == 0 || busy >= maxBusyBluetoothScans) {
			return fmt.Errorf("scan bluetooth devices: %w", err)
		}

		select {
		case <-ctx.Done():
		case <-time.After(bluetoothScanRestartDelay):
		}
	}
}

func scanBluetoothOnce(ctx context.Context, adapter *bluetooth.Adapter, onDevice func(DiscoveredBluetoothDevice)) error {
	result := make(chan error, 1)
	go func() {
		result <- adapter.Scan(func(_ *bluetooth.Adapter, result bluetooth.ScanResult) {
			if device := scanDeviceFromResult(result); device.Address != "" {
				onDevice(device)
			}
		})
	}()

	select {
	case err := <-result:
		return err
	case <-ctx.Done():
	}
	// Stopping has no effect if the scan hasn't really started yet, so repeat it.
	for {
		if err := bluetoothutil.StopScan(adapter); err != nil {
			return fmt.Errorf("stop bluetooth scan: %w", err)
		}
		select {
		case err := <-result:
			return err
		case <-time.After(bluetoothScanStopInterval):
		}
	}
}

func scanDeviceFromResult(result bluetooth.ScanResult) DiscoveredBluetoothDevice {
	return DiscoveredBluetoothDevice{
		Name:                 strings.TrimSpace(result.LocalName()),
		Address:              transport.NormalizeBluetoothAddress(result.Address.String()),
		RSSI:                 int(result.RSSI),
		HasMeshtasticService: result.HasServiceUUID(bluetoothutil.MeshtasticServiceUUID()),
	}
}
