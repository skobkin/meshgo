package ui

import "testing"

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
