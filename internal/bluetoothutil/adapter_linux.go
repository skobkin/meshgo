//go:build linux

package bluetoothutil

import (
	"context"
	"strings"

	"github.com/godbus/dbus/v5"
	"tinygo.org/x/bluetooth"
)

func ResolveAdapter(adapterID string) *bluetooth.Adapter {
	trimmed := strings.TrimSpace(adapterID)
	if trimmed == "" {
		return bluetooth.DefaultAdapter
	}

	return bluetooth.NewAdapter(trimmed)
}

// StopStaleDiscovery ends a discovery that tinygo.org/x/bluetooth has left running.
// Its scan doesn't stop the discovery when it is interrupted, and BlueZ then
// refuses to start another one for the same bus connection.
func StopStaleDiscovery(ctx context.Context, adapterID string) {
	// The library uses this shared connection, too.
	conn, err := dbus.SystemBus()
	if err != nil {
		return
	}
	// It fails when there is nothing to stop, which is the normal case.
	_ = conn.Object("org.bluez", dbus.ObjectPath("/org/bluez/"+adapterID)).
		CallWithContext(ctx, "org.bluez.Adapter1.StopDiscovery", dbus.FlagNoAutoStart).Err
}
