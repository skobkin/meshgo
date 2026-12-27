//go:build linux || windows

package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/winble"
)

func TestWinBLEBluetoothScannerDevices(t *testing.T) {
	service := bluetoothutil.MeshtasticServiceUUID().String()
	tests := []struct {
		name  string
		heard winble.Advertisement
		want  DiscoveredBluetoothDevice
	}{
		{
			name:  "node",
			heard: winble.Advertisement{Address: " aa:bb:cc:dd:ee:ff ", Name: " T-Echo ", RSSI: -60, Services: []string{"other", strings.ToUpper(service)}},
			want:  DiscoveredBluetoothDevice{Address: "AA:BB:CC:DD:EE:FF", Name: "T-Echo", RSSI: -60, HasMeshtasticService: true},
		},
		{
			name:  "other device",
			heard: winble.Advertisement{Address: "AA:BB:CC:DD:EE:00", Services: []string{"0000180f-0000-1000-8000-00805f9b34fb"}},
			want:  DiscoveredBluetoothDevice{Address: "AA:BB:CC:DD:EE:00"},
		},
	}
	for _, tc := range tests {
		scanner := newWinBLEBluetoothScanner(func(_ context.Context, onAdvertisement func(winble.Advertisement)) error {
			onAdvertisement(tc.heard)

			return nil
		})
		var got []DiscoveredBluetoothDevice
		err := scanner.Scan(t.Context(), "", func(device DiscoveredBluetoothDevice) { got = append(got, device) })
		if err != nil || len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: got %+v, %v, want %+v", tc.name, got, err, tc.want)
		}
	}
}

func TestWinBLEBluetoothScannerErrors(t *testing.T) {
	broken := errors.New("broken")
	waitForEnd := func(ctx context.Context) error {
		<-ctx.Done()

		return ctx.Err()
	}
	tests := []struct {
		name   string
		scan   func(context.Context) error
		cancel bool // instead of reaching the deadline
		want   error
	}{
		{name: "deadline is not an error", scan: waitForEnd},
		{name: "canceled", scan: waitForEnd, cancel: true, want: context.Canceled},
		{name: "failure", scan: func(context.Context) error { return broken }, want: broken},
		{
			name: "adapter turned off",
			scan: func(context.Context) error { return fmt.Errorf("search for devices: %w", winble.ErrAdapterOff) },
			want: errBluetoothOff,
		},
		{
			// The dialog shows the text of the error.
			name: "Windows is too old",
			scan: func(context.Context) error { return winble.ErrUnsupportedWindows },
			want: winble.ErrUnsupportedWindows,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				if tc.cancel {
					time.AfterFunc(time.Second, cancel)
				}
				scanner := newWinBLEBluetoothScanner(func(ctx context.Context, _ func(winble.Advertisement)) error {
					return tc.scan(ctx)
				})
				if err := scanner.Scan(ctx, "", func(DiscoveredBluetoothDevice) {}); !errors.Is(err, tc.want) {
					t.Fatalf("got error %v, want %v", err, tc.want)
				}
			})
		})
	}
}
