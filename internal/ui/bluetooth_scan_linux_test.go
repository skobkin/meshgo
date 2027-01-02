//go:build linux

package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

func TestLinuxScannerReportsNodes(t *testing.T) {
	service := bluezfake.Start(t)
	node := &bluezfake.Node{Name: " T-Echo ", Address: "AA:00:00:00:00:01", RSSI: -55, Hidden: true}
	service.AddNode(node)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	var found []DiscoveredBluetoothDevice
	if err := newPlatformBluetoothScanner().Scan(ctx, "", func(device DiscoveredBluetoothDevice) {
		found = append(found, device)
	}); err != nil {
		t.Fatalf("reaching the deadline is not an error: %v", err)
	}
	want := DiscoveredBluetoothDevice{Name: "T-Echo", Address: node.Address, RSSI: -55, HasMeshtasticService: true}
	if len(found) == 0 || found[0] != want {
		t.Fatalf("got %+v, want %+v", found, want)
	}
}

func TestLinuxScannerUsesChosenAdapter(t *testing.T) {
	service := bluezfake.Start(t)
	service.AddAdapter("hci1")
	service.AddNode(&bluezfake.Node{Name: "first", Address: "AA:00:00:00:00:01", Hidden: true})
	service.AddNode(&bluezfake.Node{Name: "second", Address: "AA:00:00:00:00:02", Hidden: true, Adapter: "hci1"})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	var found []string
	if err := newPlatformBluetoothScanner().Scan(ctx, "hci1", func(device DiscoveredBluetoothDevice) {
		found = append(found, device.Name)
	}); err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 || found[0] != "second" {
		t.Fatalf("unexpected devices: %v", found)
	}
}

func TestLinuxScannerErrors(t *testing.T) {
	scan := func(ctx context.Context) error {
		return newPlatformBluetoothScanner().Scan(ctx, "", func(DiscoveredBluetoothDevice) {})
	}
	t.Run("turned off", func(t *testing.T) {
		bluezfake.Start(t).SetPowered(false)
		if err := scan(t.Context()); !errors.Is(err, errBluetoothOff) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("turned off while scanning", func(t *testing.T) {
		service := bluezfake.Start(t)
		result := make(chan error, 1)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		go func() { result <- scan(ctx) }()
		for service.Calls("StartDiscovery") == 0 && ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		service.SetPowered(false)
		if err := <-result; !errors.Is(err, errBluetoothOff) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		bluezfake.Start(t)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(200*time.Millisecond, cancel)
		if err := scan(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
