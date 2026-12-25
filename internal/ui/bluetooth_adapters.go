package ui

import "strings"

// BluetoothAdapter is a Bluetooth adapter of this computer.
type BluetoothAdapter struct {
	ID   string
	Name string
}

const automaticAdapterLabel = "Automatic"

// label identifies the adapter in a list. An empty ID means any adapter.
func (a BluetoothAdapter) label() string {
	if a.ID == "" {
		return automaticAdapterLabel
	}
	if name := strings.TrimSpace(a.Name); name != "" {
		return a.ID + " (" + name + ")"
	}

	return a.ID
}
