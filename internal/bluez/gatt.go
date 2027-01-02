//go:build linux

package bluez

import (
	"context"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Characteristic is a GATT characteristic of a connected device.
type Characteristic struct {
	client *Client
	path   dbus.ObjectPath
}

// Characteristics finds characteristics of one service, in the order of the
// given UUIDs. The services must be resolved.
func (d *Device) Characteristics(ctx context.Context, serviceUUID string, uuids ...string) ([]*Characteristic, error) {
	all, err := d.client.objects(ctx)
	if err != nil {
		return nil, err
	}

	servicePath, ok := findService(all, d.path, serviceUUID)
	if !ok {
		return nil, fmt.Errorf("the device has no service %s: it may not be a Meshtastic node", serviceUUID)
	}

	found := make(map[string]dbus.ObjectPath)
	for path, interfaces := range all {
		props, ok := interfaces[characteristicIface]
		if !ok {
			continue
		}
		if service, _ := props["Service"].Value().(dbus.ObjectPath); service == servicePath {
			found[strings.ToLower(textProperty(props, "UUID"))] = path
		}
	}

	result := make([]*Characteristic, 0, len(uuids))
	for _, uuid := range uuids {
		path, ok := found[strings.ToLower(uuid)]
		if !ok {
			return nil, fmt.Errorf("the node has no characteristic %s", uuid)
		}
		result = append(result, &Characteristic{client: d.client, path: path})
	}

	return result, nil
}

func findService(all objects, device dbus.ObjectPath, uuid string) (dbus.ObjectPath, bool) {
	for path, interfaces := range all {
		props, ok := interfaces[serviceInterface]
		if !ok || !strings.EqualFold(textProperty(props, "UUID"), uuid) {
			continue
		}
		if owner, _ := props["Device"].Value().(dbus.ObjectPath); owner == device {
			return path, true
		}
	}

	return "", false
}

// Read returns the current value.
func (c *Characteristic) Read(ctx context.Context) ([]byte, error) {
	var value []byte
	if err := c.client.call(ctx, c.path, characteristicIface+".ReadValue", map[string]any{}).Store(&value); err != nil {
		return nil, gattError("read from the node", err)
	}

	return value, nil
}

// Write writes the value and waits until the device accepts it.
func (c *Characteristic) Write(ctx context.Context, value []byte) error {
	options := map[string]any{"type": "request"}

	return gattError("write to the node", c.client.call(ctx, c.path, characteristicIface+".WriteValue", value, options).Err)
}

// Notify subscribes to value changes. The subscription ends with the connection
// or the client. The callback must not block.
func (c *Characteristic) Notify(ctx context.Context, callback func()) error {
	remove := c.client.handle(func(signal *dbus.Signal) {
		if signal.Path != c.path {
			return
		}
		if name, changed, ok := changedProperties(signal); ok && name == characteristicIface {
			if _, hasValue := changed["Value"]; hasValue {
				callback()
			}
		}
	})
	if err := c.client.call(ctx, c.path, characteristicIface+".StartNotify").Err; err != nil {
		remove()

		return gattError("subscribe to the node", err)
	}

	return nil
}

// gattError treats a missing characteristic as a lost connection, because BlueZ
// removes the objects of an unpaired device when it disconnects.
func gattError(operation string, err error) error {
	if isGone(err) {
		return ErrDisconnected
	}
	if isRequestNotSupported(err) {
		return fmt.Errorf("%s: %w (%w)", operation, ErrRequestNotSupported, err)
	}

	if isErrorName(err, errorInProgress) {
		return fmt.Errorf("%s: %w (%w)", operation, ErrBusy, err)
	}

	return describeError(operation, err)
}
