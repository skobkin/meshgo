package winble

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"github.com/saltosystems/winrt-go/windows/devices/bluetooth"
	gatt "github.com/saltosystems/winrt-go/windows/devices/bluetooth/genericattributeprofile"
	"github.com/saltosystems/winrt-go/windows/foundation"
)

// statusInterval is how often the state is read while waiting for the link, in
// case its event is missed.
const statusInterval = 500 * time.Millisecond

// Connection is a connection to a device. The methods of it and of its
// characteristics may be called concurrently.
type Connection struct {
	life *lifetime

	// These are set before the connection is shared and released by release.
	device   *bluetooth.BluetoothLEDevice
	session  *gatt.GattSession
	removers []func() // of the event handlers of device and session

	mu            sync.Mutex // guards the lists
	services      []*gatt.GattDeviceService
	chars         []*gatt.GattCharacteristic
	subscriptions []func() // removers of the value handlers
}

// listenTimeout is how long the node is listened for after a connection timed out.
const listenTimeout = 3 * time.Second

// Connect connects to the device and waits until the link is up.
func (d *Device) Connect(ctx context.Context) (*Connection, error) {
	device, err := openDevice(ctx, d.address)
	if err != nil {
		return nil, explainConnectError(ctx, err, false, Scan, formatAddress(d.address), listenTimeout)
	}
	connection := &Connection{device: device}
	connection.life = newLifetime(connection.release)
	if err := connection.open(ctx); err != nil {
		linkUp := connection.life.wasUp()
		connection.life.close()
		explained := explainConnectError(ctx, err, linkUp, Scan, formatAddress(d.address), listenTimeout)
		if explained != err { //nolint:errorlint // Whether it was replaced.
			return nil, explained
		}

		return nil, fmt.Errorf("connect to the node: %w", err)
	}

	return connection, nil
}

func (c *Connection) open(ctx context.Context) error {
	// The handlers must not capture the device or the session, only the Go state.
	life := c.life
	handler := newEventHandler(
		eventIID(bluetooth.SignatureBluetoothLEDevice, "cinterface(IInspectable)"),
		func(sender, _ unsafe.Pointer) {
			status, err := (*bluetooth.BluetoothLEDevice)(sender).GetConnectionStatus()
			if err != nil {
				_ = windowsError("read the changed connection status", err)

				return
			}
			logger().Debug("connection status changed", "status", status)
			life.report(status == bluetooth.BluetoothConnectionStatusConnected)
		},
	)
	remove, err := connectionStatusEvent.subscribe(c.device, handler)
	if err != nil {
		return err
	}
	c.removers = append(c.removers, remove)

	id, err := c.device.GetBluetoothDeviceId()
	if err != nil || id == nil {
		return errors.Join(errors.New("no Bluetooth device ID"), windowsError("read the device ID", err))
	}
	defer id.Release()

	result, err := awaitObject(ctx, "open the GATT session", gatt.SignatureGattSession, func() (*foundation.IAsyncOperation, error) {
		return gatt.GattSessionFromDeviceIdAsync(id)
	})
	if err != nil {
		return err
	}
	if result == nil {
		return errors.New("Windows gave no GATT session") //nolint:staticcheck // Windows is a proper name.
	}
	c.session = (*gatt.GattSession)(result)
	// A loss followed by a quick reconnect is visible only in the events of the
	// session, which carry their own status.
	remove, err = sessionStatusEvent.subscribe(c.session, sessionStatusHandler(life))
	if err != nil {
		return err
	}
	c.removers = append(c.removers, remove)
	// The session may be active already, so that no event follows.
	status, err := c.session.GetSessionStatus()
	if err == nil && status == gatt.GattSessionStatusActive {
		life.reportSession(true)
	}
	canMaintain, canMaintainErr := c.session.GetCanMaintainConnection()
	logger().Debug("GATT session created", "status", status, "can_maintain_connection", canMaintain)
	_ = windowsError("read the session status", err)
	_ = windowsError("read CanMaintainConnection", canMaintainErr)
	// Windows has no call to connect. It connects while a session asks for it.
	if err := c.session.SetMaintainConnection(true); err != nil {
		return windowsError("set MaintainConnection", err)
	}

	return c.waitConnected(ctx)
}

// sessionStatusHandler reports the loss of the link, see reportSession.
func sessionStatusHandler(life *lifetime) uintptr {
	return newEventHandler(
		eventIID(gatt.SignatureGattSession, gatt.SignatureGattSessionStatusChangedEventArgs),
		func(_, args unsafe.Pointer) {
			event := (*gatt.GattSessionStatusChangedEventArgs)(args)
			status, err := event.GetStatus()
			if err != nil {
				_ = windowsError("read the changed session status", err)

				return
			}
			code, _ := event.GetError()
			logger().Debug("GATT session status changed", "status", status, "bluetooth_error", radioError(code).String())
			life.reportSession(status == gatt.GattSessionStatusActive)
		},
	)
}

func (c *Connection) waitConnected(ctx context.Context) error {
	ticker := time.NewTicker(statusInterval)
	defer ticker.Stop()
	first := true
	for {
		connected, err := c.isConnected()
		if err != nil {
			return err
		}
		if first {
			logger().Debug("waiting for the link", "connected", connected)
			first = false
		}
		// Only "connected" is reported here, because an old "disconnected" could
		// overwrite a newer event and count as a loss.
		if connected {
			c.life.report(true)
		}
		select {
		case <-c.life.connected:
			// A loss right after the link came up may have been ignored.
			connected, err := c.isConnected()
			if err != nil {
				return err
			}
			logger().Debug("link is up", "connected", connected)
			c.life.report(connected)

			return context.Cause(c.life.lost)
		case <-c.life.lost.Done():
			return context.Cause(c.life.lost)
		case <-ctx.Done():
			return contextError(ctx)
		case <-ticker.C:
		}
	}
}

func (c *Connection) isConnected() (bool, error) {
	status, err := c.device.GetConnectionStatus()
	if err != nil {
		return false, windowsError("read the connection status", err)
	}

	return status == bluetooth.BluetoothConnectionStatusConnected, nil
}

// Lost returns a context that ends with the connection. Its cause is
// ErrDisconnected.
func (c *Connection) Lost() context.Context {
	return c.life.lost
}

// Close releases the connection. It doesn't wait for the radio link to drop.
func (c *Connection) Close() error {
	c.life.close()

	return nil
}

// release is called once, when nothing uses the objects anymore.
func (c *Connection) release() {
	logger().Debug("releasing the connection")
	for _, remove := range c.removers {
		remove()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	for _, remove := range c.subscriptions {
		remove()
	}
	for _, char := range c.chars {
		char.Release()
	}
	for _, service := range c.services {
		closeService(service)
	}
	if c.session != nil {
		_ = windowsError("clear MaintainConnection", c.session.SetMaintainConnection(false))
		_ = windowsError("close the session", c.session.Close())
		c.session.Release()
	}
	closeDevice(c.device)
}

func closeService(service *gatt.GattDeviceService) {
	_ = windowsError("close a service", service.Close())
	service.Release()
}
