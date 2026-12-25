//go:build !linux

package bluetoothutil

import (
	"context"

	"tinygo.org/x/bluetooth"
)

func ResolveAdapter(_ string) *bluetooth.Adapter {
	// tinygo.org/x/bluetooth exposes custom adapter IDs via NewAdapter only on Linux.
	// On non-Linux platforms, use the default adapter.
	return bluetooth.DefaultAdapter
}

// StopStaleDiscovery is needed only on Linux.
func StopStaleDiscovery(context.Context, string) {}
