package ui

import (
	"context"
	"sort"
	"strings"
)

// DiscoveredBluetoothDevice represents a discovered BLE device entry for UI selection.
type DiscoveredBluetoothDevice struct {
	Name    string
	Address string
	// RSSI is 0 if unknown, which is the case for a device that is already connected.
	RSSI                 int
	HasMeshtasticService bool
}

// BluetoothScanner scans nearby BLE devices.
type BluetoothScanner interface {
	// Scan reports devices until ctx ends, the same device many times. It may call
	// onDevice from another goroutine, but never after it has returned. Reaching the
	// deadline of ctx is not an error.
	Scan(ctx context.Context, adapterID string, onDevice func(DiscoveredBluetoothDevice)) error
}

func mergeBluetoothScanDevice(existing, next DiscoveredBluetoothDevice) DiscoveredBluetoothDevice {
	merged := existing

	if len(strings.TrimSpace(next.Name)) > len(strings.TrimSpace(merged.Name)) {
		merged.Name = next.Name
	}
	if next.RSSI != 0 {
		merged.RSSI = next.RSSI
	}
	merged.HasMeshtasticService = merged.HasMeshtasticService || next.HasMeshtasticService

	return merged
}

func sortBluetoothScanDevices(devices []DiscoveredBluetoothDevice) {
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].HasMeshtasticService != devices[j].HasMeshtasticService {
			return devices[i].HasMeshtasticService
		}
		if devices[i].RSSI != devices[j].RSSI {
			return devices[i].RSSI > devices[j].RSSI
		}

		leftName := strings.ToLower(strings.TrimSpace(devices[i].Name))
		rightName := strings.ToLower(strings.TrimSpace(devices[j].Name))
		if leftName != rightName {
			return leftName < rightName
		}

		return devices[i].Address < devices[j].Address
	})
}

func normalizeBluetoothAddress(address string) string {
	return strings.ToUpper(strings.TrimSpace(address))
}
