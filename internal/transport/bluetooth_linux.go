package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/bluez"
)

// bluezLimits are the time limits of the steps of a connection attempt.
type bluezLimits struct {
	find     time.Duration
	connect  time.Duration
	services time.Duration
	access   time.Duration
}

var defaultBluezLimits = bluezLimits{
	find:     15 * time.Second,
	connect:  30 * time.Second,
	services: 20 * time.Second,
	access:   20 * time.Second,
}

// bluezDialer connects to a node through BlueZ.
type bluezDialer struct {
	address   string
	adapterID string
	limits    bluezLimits
	logger    *slog.Logger
}

func newBluetoothDialer(address, adapterID string) bluetoothDialer {
	return &bluezDialer{
		address:   address,
		adapterID: adapterID,
		limits:    defaultBluezLimits,
		logger:    transportLogger("bluetooth", "address", address, "adapter", adapterID),
	}
}

func (d *bluezDialer) Dial(ctx context.Context) (bluetoothLink, error) {
	client, err := bluez.Open(ctx)
	if err != nil {
		return nil, err
	}

	link, err := d.dial(ctx, client)
	if err != nil {
		client.Close()

		return nil, err
	}

	return link, nil
}

func (d *bluezDialer) dial(ctx context.Context, client *bluez.Client) (bluetoothLink, error) {
	adapter, err := client.Adapter(ctx, d.adapterID)
	if err != nil {
		return nil, err
	}
	d.logger.Debug("looking for the node", "bluez_adapter", adapter.ID)
	device, err := withTimeout(ctx, d.limits.find, func(ctx context.Context) (*bluez.Device, error) {
		return client.FindDevice(ctx, adapter, d.address)
	})
	if err != nil {
		return nil, err
	}

	d.logger.Debug("connecting device")
	link, err := d.open(ctx, client, device)
	if err != nil {
		// A connected node is invisible to other devices, so don't leave it like that.
		disconnectBluezDevice(ctx, device)

		return nil, err
	}

	return link, nil
}

// open connects to the device and subscribes to its data.
func (d *bluezDialer) open(ctx context.Context, client *bluez.Client, device *bluez.Device) (*bluezLink, error) {
	if err := runWithTimeout(ctx, d.limits.connect, device.Connect); err != nil {
		return nil, describeTimeout(err, "the node doesn't respond to the connection")
	}
	connection, stopWatching := device.Watch()
	link := &bluezLink{
		client:        client,
		device:        device,
		connection:    connection,
		stopWatching:  stopWatching,
		notifications: make(chan struct{}, 1),
	}
	if err := d.subscribe(ctx, link); err != nil {
		stopWatching()

		return nil, err
	}

	return link, nil
}

func (d *bluezDialer) subscribe(ctx context.Context, link *bluezLink) error {
	d.logger.Debug("waiting for services")
	if err := runWithTimeout(ctx, d.limits.services, link.device.WaitForServices); err != nil {
		return describeTimeout(err, "the node didn't list its services in time")
	}
	chars, err := link.device.Characteristics(ctx,
		bluetoothutil.MeshtasticServiceUUID().String(),
		bluetoothutil.MeshtasticToRadioUUID().String(),
		bluetoothutil.MeshtasticFromRadioUUID().String(),
		bluetoothutil.MeshtasticFromNumUUID().String(),
	)
	if err != nil {
		return err
	}
	link.toRadio, link.fromRadio = chars[0], chars[1]
	fromNum := chars[2]

	// FromNum is as protected as the data, but reading it takes nothing from the
	// queue of the node.
	d.logger.Debug("checking access")
	if _, err := withTimeout(ctx, d.limits.access, fromNum.Read); err != nil {
		return describeTimeout(err, "the node didn't answer in time")
	}
	err = runWithTimeout(ctx, d.limits.access, func(ctx context.Context) error {
		return fromNum.Notify(ctx, link.notify)
	})

	return describeTimeout(err, "the node didn't answer in time")
}

func disconnectBluezDevice(ctx context.Context, device *bluez.Device) {
	// ctx may have ended already, which is often the reason to disconnect.
	_ = runWithTimeout(context.WithoutCancel(ctx), bluetoothCloseTimeout, device.Disconnect)
}

// bluezLink is an open connection to the Meshtastic service of a node.
type bluezLink struct {
	client    *bluez.Client
	device    *bluez.Device
	toRadio   *bluez.Characteristic
	fromRadio *bluez.Characteristic

	connection    context.Context
	stopWatching  func()
	notifications chan struct{}
}

func (l *bluezLink) notify() {
	select {
	case l.notifications <- struct{}{}:
	default:
	}
}

func (l *bluezLink) Write(ctx context.Context, payload []byte) error {
	return l.toRadio.Write(ctx, payload)
}

func (l *bluezLink) Read(ctx context.Context) ([]byte, error) {
	return l.fromRadio.Read(ctx)
}

func (l *bluezLink) Notifications() <-chan struct{} {
	return l.notifications
}

func (l *bluezLink) Done() <-chan struct{} {
	return l.connection.Done()
}

func (l *bluezLink) Err() error {
	return context.Cause(l.connection)
}

func (l *bluezLink) Close(ctx context.Context) error {
	defer l.client.Close()
	l.stopWatching()
	err := l.device.Disconnect(ctx)
	if errors.Is(err, bluez.ErrNotRunning) {
		return nil
	}

	return err
}

func withTimeout[T any](ctx context.Context, limit time.Duration, operation func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	return operation(ctx)
}

func runWithTimeout(ctx context.Context, limit time.Duration, operation func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	return operation(ctx)
}

// describeTimeout explains an exceeded time limit in plain words.
func describeTimeout(err error, message string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: check that it is on and in range", message)
	}

	return err
}
