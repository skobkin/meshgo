//go:build linux

package bluez

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// cleanupTimeout limits calls that undo something after ctx has ended.
const cleanupTimeout = 2 * time.Second

const (
	// watchInterval is how often Watch asks for the state, which catches a loss that
	// no signal has reported. watchLimit limits one such request.
	watchInterval = 5 * time.Second
	watchLimit    = 5 * time.Second
	// watchSignalWait is how long the signal which tells the reason of a loss may
	// come after a check has found the loss.
	watchSignalWait = 500 * time.Millisecond
)

// Device is a remote device known to BlueZ.
type Device struct {
	client  *Client
	adapter Adapter
	path    dbus.ObjectPath
}

// DeviceState is a snapshot of the device properties.
type DeviceState struct {
	Name             string
	Connected        bool
	Paired           bool
	Bonded           bool
	ServicesResolved bool
}

// FindDevice returns the device with the given address. If BlueZ doesn't know it,
// the device is searched for until ctx ends.
func (c *Client) FindDevice(ctx context.Context, adapter Adapter, address string) (*Device, error) {
	device := &Device{
		client:  c,
		adapter: adapter,
		path: dbus.ObjectPath(fmt.Sprintf(
			"%s/dev_%s", adapter.path, strings.ReplaceAll(strings.ToUpper(address), ":", "_"),
		)),
	}
	known, err := device.exists(ctx)
	if err != nil || known {
		return device, err
	}

	stop, err := c.startDiscovery(ctx, adapter)
	if err != nil {
		return nil, err
	}
	defer stop()

	err = c.waitFor(ctx, func() (bool, error) { return device.exists(ctx) })
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrDeviceNotFound
	}
	if err != nil {
		return nil, err
	}

	return device, nil
}

func (c *Client) startDiscovery(ctx context.Context, adapter Adapter) (stop func(), err error) {
	filter := map[string]any{"Transport": "le"}
	if err := c.call(ctx, adapter.path, adapterInterface+".SetDiscoveryFilter", filter).Err; err != nil {
		return nil, describeError("set up the search for devices", err)
	}
	if err := c.call(ctx, adapter.path, adapterInterface+".StartDiscovery").Err; err != nil {
		return nil, describeError("search for devices", err)
	}

	return func() { c.stopDiscovery(ctx, adapter) }, nil
}

// stopDiscovery also works after ctx has ended. It fails if there is nothing to
// stop, which does no harm.
func (c *Client) stopDiscovery(ctx context.Context, adapter Adapter) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	_ = c.call(cleanupCtx, adapter.path, adapterInterface+".StopDiscovery").Err
}

func (d *Device) exists(ctx context.Context) (bool, error) {
	_, err := d.State(ctx)
	if errors.Is(err, ErrDeviceNotFound) {
		return false, nil
	}

	return err == nil, err
}

// State reads the current device properties.
func (d *Device) State(ctx context.Context) (DeviceState, error) {
	var props properties
	err := d.client.call(ctx, d.path, propertiesInterface+".GetAll", deviceInterface).Store(&props)
	if isGone(err) || isErrorName(err, errorUnknownIface, errorInvalidDBusArgs) {
		return DeviceState{}, ErrDeviceNotFound
	}
	if err != nil {
		return DeviceState{}, describeError("read device state", err)
	}

	return DeviceState{
		Name:             textProperty(props, "Alias"),
		Connected:        flagProperty(props, "Connected"),
		Paired:           flagProperty(props, "Paired"),
		Bonded:           flagProperty(props, "Bonded"),
		ServicesResolved: flagProperty(props, "ServicesResolved"),
	}, nil
}

// Connect connects to the device. If ctx ends first, the attempt is aborted in
// BlueZ as well.
func (d *Device) Connect(ctx context.Context) error {
	err := d.client.call(ctx, d.path, deviceInterface+".Connect").Err
	if err == nil || isErrorName(err, errorAlreadyConnected) {
		return nil
	}
	if ctx.Err() != nil {
		d.abort(ctx)
	}
	if isGone(err) {
		return ErrDeviceNotFound
	}

	return describeError("connect to the node", err)
}

// abort stops a connection attempt after its context has ended.
func (d *Device) abort(ctx context.Context) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	_ = d.client.call(cleanupCtx, d.path, deviceInterface+".Disconnect").Err
}

// Disconnect disconnects the device and waits until BlueZ confirms it.
func (d *Device) Disconnect(ctx context.Context) error {
	err := d.client.call(ctx, d.path, deviceInterface+".Disconnect").Err
	if err != nil {
		if isGone(err) || isErrorName(err, errorNotConnected) {
			return nil
		}

		return describeError("disconnect from the node", err)
	}

	return d.client.waitFor(ctx, func() (bool, error) {
		state, err := d.State(ctx)
		if errors.Is(err, ErrDeviceNotFound) {
			return true, nil
		}

		return !state.Connected, err
	})
}

// WaitForServices waits until BlueZ has discovered the services of the device.
func (d *Device) WaitForServices(ctx context.Context) error {
	return d.client.waitFor(ctx, func() (bool, error) {
		state, err := d.State(ctx)
		if err != nil {
			return false, err
		}
		if !state.Connected {
			return false, ErrDisconnected
		}

		return state.ServicesResolved, nil
	})
}

// Watch returns a context that ends when the connection does. Its cause is the
// reason. It relies on signals, and checks the state now and then in case one is
// missing. Call stop to end watching.
func (d *Device) Watch() (connection context.Context, stop func()) {
	connection, cancel := context.WithCancelCause(context.Background())
	remove := d.client.handle(func(signal *dbus.Signal) {
		if err := d.disconnectReason(signal); err != nil {
			cancel(err)
		}
	})
	stopBusWatch := context.AfterFunc(d.client.conn.Context(), func() { cancel(ErrNotRunning) })
	go d.check(connection, cancel)

	return connection, func() {
		remove()
		stopBusWatch()
		cancel(context.Canceled)
	}
}

// check ends the connection if BlueZ says that it is gone. It returns when the
// connection has ended.
func (d *Device) check(connection context.Context, lost context.CancelCauseFunc) {
	ticker := time.NewTicker(d.client.watchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-connection.Done():
			return
		case <-ticker.C:
		}

		ctx, cancel := context.WithTimeout(connection, d.client.watchLimit)
		state, err := d.State(ctx)
		cancel()
		// Another error, like a busy BlueZ, says nothing about the connection.
		removed := errors.Is(err, ErrDeviceNotFound)
		if !removed && (err != nil || state.Connected) {
			continue
		}

		// BlueZ sends the reason before it changes Connected, but our handler may run
		// after the reply.
		select {
		case <-connection.Done():
			return
		case <-time.After(watchSignalWait):
		}
		slog.Warn("no signal from BlueZ about the lost connection", "component", "bluez", "device_removed", removed)
		lost(ErrDisconnected)

		return
	}
}

func (d *Device) disconnectReason(signal *dbus.Signal) error {
	switch signal.Name {
	case signalNameOwnerChanged:
		return ErrNotRunning
	case signalDisconnected:
		// BlueZ sends it before it changes Connected, which has no reason.
		var reason, message string
		if signal.Path == d.path && dbus.Store(signal.Body, &reason, &message) == nil {
			return DisconnectError{Reason: strings.TrimPrefix(reason, "org.bluez.Reason.")}
		}
	case signalInterfacesRemoved:
		if path, interfaces, ok := removedInterfaces(signal); ok && path == d.path && slices.Contains(interfaces, deviceInterface) {
			return ErrDisconnected
		}
	case signalPropertiesChanged:
		name, changed, ok := changedProperties(signal)
		if !ok {
			return nil
		}
		if signal.Path == d.path && name == deviceInterface && turnedOff(changed, "Connected") {
			return ErrDisconnected
		}
		if signal.Path == d.adapter.path && name == adapterInterface && turnedOff(changed, "Powered") {
			return ErrAdapterOff
		}
	}

	return nil
}

func changedProperties(signal *dbus.Signal) (name string, changed properties, ok bool) {
	if signal.Name != signalPropertiesChanged || len(signal.Body) < 2 {
		return "", nil, false
	}

	err := dbus.Store(signal.Body[:2], &name, &changed)

	return name, changed, err == nil
}

func removedInterfaces(signal *dbus.Signal) (path dbus.ObjectPath, interfaces []string, ok bool) {
	err := dbus.Store(signal.Body, &path, &interfaces)

	return path, interfaces, err == nil
}

func turnedOff(p properties, name string) bool {
	value, ok := p[name].Value().(bool)

	return ok && !value
}
