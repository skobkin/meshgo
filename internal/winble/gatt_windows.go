package winble

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unsafe"

	"github.com/saltosystems/winrt-go/windows/devices/bluetooth"
	gatt "github.com/saltosystems/winrt-go/windows/devices/bluetooth/genericattributeprofile"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"github.com/saltosystems/winrt-go/windows/foundation/collections"
	"github.com/saltosystems/winrt-go/windows/storage/streams"
)

// retryInterval is the pause before an unreachable node is asked again.
const retryInterval = 500 * time.Millisecond

// Characteristic is a GATT characteristic of a connected device.
type Characteristic struct {
	connection *Connection
	char       *gatt.GattCharacteristic
}

// Characteristics finds characteristics of one service, in the order of the given
// UUIDs.
func (c *Connection) Characteristics(ctx context.Context, service string, uuids ...string) ([]*Characteristic, error) {
	var result []*Characteristic
	err := c.life.run(ctx, func(ctx context.Context) error {
		found, err := c.findService(ctx, service)
		if err != nil {
			return err
		}
		result, err = c.findCharacteristics(ctx, found, uuids)

		return err
	})

	return result, err
}

func (c *Connection) findService(ctx context.Context, uuid string) (*gatt.GattDeviceService, error) {
	var found *gatt.GattDeviceService
	err := retryUnreachable(ctx, "list services", retryInterval, func() error {
		pointer, err := awaitObject(ctx, "list services", gatt.SignatureGattDeviceServicesResult, func() (*foundation.IAsyncOperation, error) {
			return c.device.GetGattServicesWithCacheModeAsync(bluetooth.BluetoothCacheModeUncached)
		})
		if err != nil {
			return discoveryError(ctx, err)
		}
		if pointer == nil {
			return errors.New("no result")
		}
		result := (*gatt.GattDeviceServicesResult)(pointer)
		defer result.Release()

		status, err := result.GetStatus()
		if err != nil {
			return windowsError("list services", err)
		}
		if err := resultError("list services", gattDiscoveryError, int32(status), result); err != nil {
			return err
		}
		list, err := result.GetServices()
		if err != nil {
			return windowsError("list services", err)
		}

		return forEach("list services", list, func(item unsafe.Pointer) {
			service := (*gatt.GattDeviceService)(item)
			value, err := service.GetUuid()
			_ = windowsError("read a service UUID", err)
			if err == nil && found == nil && strings.EqualFold(uuidText(value), uuid) {
				found = service

				return
			}
			closeService(service)
		})
	})
	if found != nil {
		c.mu.Lock()
		c.services = append(c.services, found)
		c.mu.Unlock()
	}
	if err != nil {
		return nil, fmt.Errorf("list the services of the node: %w", err)
	}
	if found == nil {
		return nil, &MissingAttributeError{
			Text: fmt.Sprintf("the device has no service %s: it may not be a Meshtastic node", uuid),
		}
	}

	return found, nil
}

func (c *Connection) findCharacteristics(
	ctx context.Context, service *gatt.GattDeviceService, uuids []string,
) ([]*Characteristic, error) {
	found := make([]*Characteristic, len(uuids))
	err := retryUnreachable(ctx, "list characteristics", retryInterval, func() error {
		pointer, err := awaitObject(ctx, "list characteristics", gatt.SignatureGattCharacteristicsResult, func() (*foundation.IAsyncOperation, error) {
			return service.GetCharacteristicsWithCacheModeAsync(bluetooth.BluetoothCacheModeUncached)
		})
		if err != nil {
			return discoveryError(ctx, err)
		}
		if pointer == nil {
			return errors.New("no result")
		}
		result := (*gatt.GattCharacteristicsResult)(pointer)
		defer result.Release()

		status, err := result.GetStatus()
		if err != nil {
			return windowsError("list characteristics", err)
		}
		if err := resultError("list characteristics", gattDiscoveryError, int32(status), result); err != nil {
			return err
		}
		list, err := result.GetCharacteristics()
		if err != nil {
			return windowsError("list characteristics", err)
		}

		return forEach("list characteristics", list, func(item unsafe.Pointer) {
			char := (*gatt.GattCharacteristic)(item)
			value, err := char.GetUuid()
			_ = windowsError("read a characteristic UUID", err)
			index := -1
			if err == nil {
				index = slices.IndexFunc(uuids, func(uuid string) bool { return strings.EqualFold(uuidText(value), uuid) })
			}
			if index < 0 || found[index] != nil {
				char.Release()

				return
			}
			c.mu.Lock()
			c.chars = append(c.chars, char)
			c.mu.Unlock()
			found[index] = &Characteristic{connection: c, char: char}
		})
	})
	if err != nil {
		return nil, fmt.Errorf("list the characteristics of the node: %w", err)
	}
	for i, char := range found {
		if char == nil {
			return nil, &MissingAttributeError{Text: fmt.Sprintf("the node has no characteristic %s", uuids[i])}
		}
	}

	return found, nil
}

// forEach passes every element of the list to use, which takes over its
// reference, and releases the list.
func forEach(name string, list *collections.IVectorView, use func(unsafe.Pointer)) error {
	if list == nil {
		return nil
	}
	defer list.Release()
	size, err := list.GetSize()
	if err != nil {
		return windowsError(name, err)
	}
	logger().Debug("elements found", "operation", name, "count", size)
	for i := range size {
		item, err := list.GetAt(i)
		if err != nil {
			return windowsError(name, err)
		}
		if item != nil {
			use(item)
		}
	}

	return nil
}

// Read returns the current value of the device, not a cached one.
func (c *Characteristic) Read(ctx context.Context) ([]byte, error) {
	var value []byte
	err := c.connection.life.run(ctx, func(ctx context.Context) error {
		pointer, err := awaitObject(ctx, "read", gatt.SignatureGattReadResult, func() (*foundation.IAsyncOperation, error) {
			return c.char.ReadValueWithCacheModeAsync(bluetooth.BluetoothCacheModeUncached)
		})
		if err != nil {
			return characteristicError(ctx, err)
		}
		if pointer == nil {
			return errors.New("no result")
		}
		result := (*gatt.GattReadResult)(pointer)
		defer result.Release()

		status, err := result.GetStatus()
		if err != nil {
			return windowsError("read", err)
		}
		if err := resultError("read", gattError, int32(status), result); err != nil {
			return err
		}
		var buffer *streams.IBuffer
		if buffer, err = result.GetValue(); err != nil {
			return windowsError("read", err)
		}
		if buffer != nil {
			defer buffer.Release()
		}
		value, err = bufferBytes(buffer)

		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read from the node: %w", err)
	}

	return value, nil
}

// Write writes the value and waits until the device accepts it.
func (c *Characteristic) Write(ctx context.Context, value []byte) error {
	err := c.connection.life.run(ctx, func(ctx context.Context) error {
		buffer, err := newBuffer(value)
		if err != nil {
			return err
		}
		defer buffer.Release()

		status, err := awaitEnum(ctx, "write", gatt.SignatureGattCommunicationStatus, func() (*foundation.IAsyncOperation, error) {
			return c.char.WriteValueWithOptionAsync(buffer, gatt.GattWriteOptionWriteWithResponse)
		})
		if err != nil {
			return characteristicError(ctx, err)
		}
		if status != int32(gattSuccess) {
			logger().Debug("GATT operation failed", "operation", "write", "gatt_status", status)
		}

		return gattError(gattStatus(status), nil)
	})
	if err != nil {
		return fmt.Errorf("write to the node: %w", err)
	}

	return nil
}

// Notify subscribes to value changes until the connection is closed. The callback
// must not block.
func (c *Characteristic) Notify(ctx context.Context, callback func()) error {
	connection := c.connection
	err := connection.life.run(ctx, func(ctx context.Context) error {
		lost := connection.life.lost
		handler := newEventHandler(
			eventIID(gatt.SignatureGattCharacteristic, gatt.SignatureGattValueChangedEventArgs),
			func(_, _ unsafe.Pointer) {
				if lost.Err() == nil {
					callback()
				}
			},
		)
		remove, err := valueChangedEvent.subscribe(c.char, handler)
		if err != nil {
			return characteristicError(ctx, err)
		}

		status, err := awaitEnum(ctx, "subscribe", gatt.SignatureGattCommunicationStatus, func() (*foundation.IAsyncOperation, error) {
			return c.char.WriteClientCharacteristicConfigurationDescriptorAsync(
				gatt.GattClientCharacteristicConfigurationDescriptorValueNotify,
			)
		})
		if err == nil && status != int32(gattSuccess) {
			logger().Debug("GATT operation failed", "operation", "subscribe", "gatt_status", status)
			err = gattError(gattStatus(status), nil)
		}
		if err != nil {
			remove()

			return characteristicError(ctx, err)
		}
		connection.mu.Lock()
		connection.subscriptions = append(connection.subscriptions, remove)
		connection.mu.Unlock()

		return nil
	})
	if err != nil {
		return fmt.Errorf("subscribe to the node: %w", err)
	}

	return nil
}
