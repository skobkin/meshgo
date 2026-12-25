//go:build linux

package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

func TestTinyGoScannerContinuesAfterInterruption(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("tinygo.org/x/bluetooth stops a scan without synchronization")
	}
	service := bluezfake.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	found := make(chan DiscoveredBluetoothDevice, 100)
	result := make(chan error, 1)
	go func() {
		result <- NewTinyGoBluetoothScanner().Scan(ctx, "", func(device DiscoveredBluetoothDevice) { found <- device })
	}()
	expect := func(name, address string) {
		t.Helper()
		service.AddNode(&bluezfake.Node{Name: name, Address: address, Hidden: true})
		select {
		case device := <-found:
			if device.Name != name || device.Address != address || !device.HasMeshtasticService {
				t.Fatalf("unexpected device: %+v", device)
			}
		case err := <-result:
			t.Fatalf("the scan ended: %v", err)
		case <-ctx.Done():
			t.Fatalf("%s was not found", name)
		}
	}
	waitForScan := func(count int) {
		t.Helper()
		for service.Calls("StartDiscovery") < count {
			select {
			case err := <-result:
				t.Fatalf("the scan ended: %v", err)
			case <-ctx.Done():
				t.Fatalf("scan %d didn't start", count)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}

	waitForScan(1)
	expect("first", "AA:00:00:00:00:01")
	service.InterruptDiscovery()
	waitForScan(2)
	expect("second", "AA:00:00:00:00:02")

	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
}
