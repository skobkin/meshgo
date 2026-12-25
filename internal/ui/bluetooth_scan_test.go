package ui

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestMergeBluetoothScanDevice(t *testing.T) {
	known := DiscoveredBluetoothDevice{Name: "T-Echo", Address: "AA:BB:CC:DD:EE:FF", RSSI: -60, HasMeshtasticService: true}
	tests := []struct {
		name string
		next DiscoveredBluetoothDevice
		want DiscoveredBluetoothDevice
	}{
		{
			name: "newer signal wins even if weaker",
			next: DiscoveredBluetoothDevice{Name: "T-Echo", Address: known.Address, RSSI: -80, HasMeshtasticService: true},
			want: DiscoveredBluetoothDevice{Name: "T-Echo", Address: known.Address, RSSI: -80, HasMeshtasticService: true},
		},
		{name: "missing data keeps what is known", next: DiscoveredBluetoothDevice{Address: known.Address}, want: known},
	}
	for _, tc := range tests {
		if got := mergeBluetoothScanDevice(known, tc.next); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestScanUntilDone(t *testing.T) {
	broken := errors.New("broken")
	interrupted := errors.New("bluetooth: scan was stopped unexpectedly")
	inProgress := errors.New("org.bluez.Error.InProgress: Operation already in progress")
	waitForEnd := func(ctx context.Context) error {
		<-ctx.Done()

		return nil
	}
	tests := []struct {
		name   string
		scans  []func(context.Context) error
		cancel bool // instead of reaching the deadline
		want   error
	}{
		{name: "deadline is not an error", scans: []func(context.Context) error{waitForEnd}},
		{name: "canceled", scans: []func(context.Context) error{waitForEnd}, cancel: true, want: context.Canceled},
		{name: "failure", scans: []func(context.Context) error{func(context.Context) error { return broken }}, want: broken},
		{
			name:  "adapter turned off",
			scans: []func(context.Context) error{func(context.Context) error { return errors.New("bluetooth: adaptor is not powered") }},
			want:  errBluetoothOff,
		},
		{
			name: "system stays busy",
			scans: slices.Repeat(
				[]func(context.Context) error{func(context.Context) error { return inProgress }}, maxBusyBluetoothScans,
			),
			want: inProgress,
		},
		{
			name: "interrupted scan is repeated",
			scans: []func(context.Context) error{
				func(context.Context) error { return interrupted },
				func(context.Context) error { return interrupted },
				waitForEnd,
			},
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
				calls := 0
				err := scanUntilDone(ctx, func(ctx context.Context) error {
					calls++

					return tc.scans[calls-1](ctx)
				})
				if !errors.Is(err, tc.want) || calls != len(tc.scans) {
					t.Fatalf("got error %v after %d scans, want %v after %d", err, calls, tc.want, len(tc.scans))
				}
			})
		})
	}
}

func TestSortBluetoothScanDevices(t *testing.T) {
	devices := []DiscoveredBluetoothDevice{
		{Name: "Gamma", Address: "00:00:00:00:00:03", RSSI: -50, HasMeshtasticService: false},
		{Name: "Beta", Address: "00:00:00:00:00:02", RSSI: -90, HasMeshtasticService: true},
		{Name: "Alpha", Address: "00:00:00:00:00:01", RSSI: -60, HasMeshtasticService: true},
	}

	sortBluetoothScanDevices(devices)

	if devices[0].Name != "Alpha" {
		t.Fatalf("expected first device Alpha, got %q", devices[0].Name)
	}
	if devices[1].Name != "Beta" {
		t.Fatalf("expected second device Beta, got %q", devices[1].Name)
	}
	if devices[2].Name != "Gamma" {
		t.Fatalf("expected third device Gamma, got %q", devices[2].Name)
	}
}
