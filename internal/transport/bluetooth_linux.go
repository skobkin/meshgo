package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/bluez"
)

// bluezLimits are the time limits of the steps of a connection attempt.
type bluezLimits struct {
	find     time.Duration
	pair     time.Duration // includes entering the PIN and service discovery
	forget   time.Duration
	connect  time.Duration
	services time.Duration
	access   time.Duration
}

var defaultBluezLimits = bluezLimits{
	find:     15 * time.Second,
	pair:     90 * time.Second,
	forget:   10 * time.Second,
	connect:  30 * time.Second,
	services: 20 * time.Second,
	access:   20 * time.Second,
}

// passkeyTimeout is how long the node accepts the PIN after BlueZ asks for it.
const passkeyTimeout = 30 * time.Second

// maxLostAccessChecks is how many times in a row a paired node may drop the
// connection during the access check before the pairing is considered broken. A
// single time may be a radio problem.
const maxLostAccessChecks = 2

// lossReasonTimeout is how long a failed operation waits for BlueZ to report that
// the connection was lost, and why.
const lossReasonTimeout = 500 * time.Millisecond

// bluezDialer connects to a node through BlueZ.
type bluezDialer struct {
	address   string
	adapterID string
	prompter  BluetoothPrompter
	limits    bluezLimits
	logger    *slog.Logger

	// interactive is set while questions to the user are allowed.
	interactive atomic.Bool
	// lostAccessChecks is used only by Dial, which never runs twice at once.
	lostAccessChecks int
}

func newBluetoothDialer(address, adapterID string, prompter BluetoothPrompter) bluetoothDialer {
	return &bluezDialer{
		address:   address,
		adapterID: adapterID,
		prompter:  prompter,
		limits:    defaultBluezLimits,
		logger:    transportLogger("bluetooth", "address", address, "adapter", adapterID),
	}
}

func (d *bluezDialer) allowPairing() {
	d.interactive.Store(true)
}

func (d *bluezDialer) canAsk() bool {
	return d.prompter != nil && d.interactive.Load()
}

func (d *bluezDialer) Dial(ctx context.Context) (bluetoothLink, error) {
	client, err := bluez.Open(ctx)
	if err != nil {
		return nil, err
	}

	link, err := d.dial(ctx, client)
	if !isLostDuringAccessCheck(err) {
		d.lostAccessChecks = 0
	}
	if err != nil {
		client.Close()
		if userAction := new(UserActionError); errors.As(err, &userAction) && ctx.Err() == nil {
			// The user has to allow the next questions again.
			d.interactive.Store(false)
		}

		return nil, err
	}
	d.interactive.Store(false)

	return link, nil
}

func (d *bluezDialer) dial(ctx context.Context, client *bluez.Client) (bluetoothLink, error) {
	adapter, err := client.Adapter(ctx, d.adapterID)
	if err != nil {
		return nil, err
	}
	d.logger.Debug("looking for the node", "bluez_adapter", adapter.ID)
	device, err := d.find(ctx, client, adapter)
	if err != nil {
		return nil, err
	}

	link, wasPaired, err := d.pairAndOpen(ctx, client, device)
	if err == nil {
		return link, nil
	}
	if !wasPaired || !d.isPairingBroken(err) {
		return nil, describeRefusedAccess(err)
	}

	d.logger.Warn("the pairing doesn't give access to the node", "error", err)
	if err := d.forget(ctx, device); err != nil {
		return nil, err
	}
	if device, err = d.find(ctx, client, adapter); err != nil {
		return nil, err
	}
	if link, _, err = d.pairAndOpen(ctx, client, device); err != nil {
		return nil, describeRefusedAccess(err)
	}

	return link, nil
}

// describeRefusedAccess handles a node that refuses access although there is no
// old pairing to blame. Trying again doesn't help.
func describeRefusedAccess(err error) error {
	if errors.Is(err, bluez.ErrAccessDenied) {
		return &UserActionError{Err: ErrAccessRefused}
	}

	return err
}

func (d *bluezDialer) find(ctx context.Context, client *bluez.Client, adapter bluez.Adapter) (*bluez.Device, error) {
	return withTimeout(ctx, d.limits.find, func(ctx context.Context) (*bluez.Device, error) {
		return client.FindDevice(ctx, adapter, d.address)
	})
}

// pairAndOpen connects to the device, pairing with it first if necessary. After a
// failure the device is disconnected. wasPaired tells whether the pairing existed
// before.
func (d *bluezDialer) pairAndOpen(
	ctx context.Context, client *bluez.Client, device *bluez.Device,
) (link *bluezLink, wasPaired bool, err error) {
	defer func() {
		if err != nil {
			// A connected node is invisible to other devices, so don't leave it like that.
			disconnectBluezDevice(ctx, device)
		}
	}()

	state, err := device.State(ctx)
	if err != nil {
		return nil, false, err
	}
	wasPaired = state.Paired || state.Bonded
	// Pair before anything else. When a node refuses access, BlueZ starts pairing
	// by itself through the agent of the desktop, which doesn't ask for the PIN and
	// leaves a pairing that is of no use.
	if !wasPaired {
		if err := d.pair(ctx, device, state); err != nil {
			return nil, false, err
		}
	}

	d.logger.Debug("connecting device")
	link, err = d.open(ctx, client, device)

	return link, wasPaired, err
}

func (d *bluezDialer) pair(ctx context.Context, device *bluez.Device, state bluez.DeviceState) error {
	if state.Connected {
		if err := runWithTimeout(ctx, d.limits.connect, device.Disconnect); err != nil {
			return err
		}
	}

	d.logger.Info("pairing")
	node := BluetoothNode{Name: state.Name, Address: d.address}
	err := runWithTimeout(ctx, d.limits.pair, func(ctx context.Context) error {
		return device.Pair(ctx, func(ctx context.Context) (uint32, error) {
			if !d.canAsk() {
				return 0, ErrPairingNeeded
			}
			d.logger.Info("asking for the PIN")

			return d.prompter.RequestPasskey(ctx, node, time.Now().Add(passkeyTimeout))
		})
	})

	unavailable := new(bluez.PairingUnavailableError)
	switch {
	case err == nil:
		d.logger.Info("paired")

		return nil
	case errors.As(err, &unavailable):
		// Normal for a node without a PIN. If it does need a pairing, the access check
		// finds that out.
		d.logger.Info("pairing is not available, connecting without it", "error", err)

		// BlueZ may keep the connection for a while after a refused pairing and close it
		// later, so don't build on it.
		return runWithTimeout(ctx, d.limits.connect, device.Disconnect)
	case errors.Is(err, ErrPairingNeeded), errors.Is(err, ErrPairingCanceled),
		errors.Is(err, bluez.ErrPairingRejected), errors.Is(err, bluez.ErrPairingTimeout):
		return &UserActionError{Err: err}
	default:
		return err
	}
}

// isPairingBroken tells whether err means that the existing pairing doesn't work:
// it was made without a PIN, or the node has forgotten it.
func (d *bluezDialer) isPairingBroken(err error) bool {
	if errors.Is(err, bluez.ErrAccessDenied) {
		return true
	}
	if !isLostDuringAccessCheck(err) {
		return false
	}
	d.lostAccessChecks++

	return d.lostAccessChecks >= maxLostAccessChecks
}

// forget removes the pairing if the user agrees.
func (d *bluezDialer) forget(ctx context.Context, device *bluez.Device) error {
	if !d.canAsk() {
		return &UserActionError{Err: ErrPairingBroken}
	}
	state, err := device.State(ctx)
	if err != nil {
		return err
	}
	if err := d.prompter.ConfirmForget(ctx, BluetoothNode{Name: state.Name, Address: d.address}); err != nil {
		if errors.Is(err, ErrPairingCanceled) {
			return &UserActionError{Err: err}
		}

		return err
	}

	d.logger.Info("forgetting the pairing")
	if err := runWithTimeout(ctx, d.limits.forget, device.Forget); err != nil {
		return &UserActionError{Err: err}
	}
	d.lostAccessChecks = 0

	return nil
}

// isLostDuringAccessCheck tells whether the node ended the access check without an
// answer. A slow answer, a lost radio signal or a problem of this computer says
// nothing about the pairing.
func isLostDuringAccessCheck(err error) bool {
	if checkErr := new(accessCheckError); !errors.As(err, &checkErr) {
		return false
	}
	for _, other := range []error{
		context.DeadlineExceeded, context.Canceled, bluez.ErrNotRunning, bluez.ErrAdapterOff, bluez.ErrDeviceNotFound,
	} {
		if errors.Is(err, other) {
			return false
		}
	}
	if reason := new(bluez.DisconnectError); errors.As(err, reason) {
		return reason.Reason != "Timeout" && reason.Reason != "Suspend"
	}

	return true
}

// accessCheckError is a failure of the first protected read.
type accessCheckError struct {
	err error
}

func (e *accessCheckError) Error() string {
	return e.err.Error()
}

func (e *accessCheckError) Unwrap() error {
	return e.err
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
		return describeTimeout(link.explain(ctx, err), "the node didn't list its services in time")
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
		return describeTimeout(&accessCheckError{err: link.explain(ctx, err)}, "the node didn't answer in time")
	}
	err = runWithTimeout(ctx, d.limits.access, func(ctx context.Context) error {
		return fromNum.Notify(ctx, link.notify)
	})

	return describeTimeout(link.explain(ctx, err), "the node didn't answer in time")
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
	return l.explain(ctx, l.toRadio.Write(ctx, payload))
}

func (l *bluezLink) Read(ctx context.Context) ([]byte, error) {
	payload, err := l.fromRadio.Read(ctx)

	return payload, l.explain(ctx, err)
}

// explain replaces an error caused by a lost connection with the reason of the
// loss. BlueZ fails running operations a little before it reports the reason.
func (l *bluezLink) explain(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, bluez.ErrAccessDenied) {
		return err
	}
	timer := time.NewTimer(lossReasonTimeout)
	defer timer.Stop()
	select {
	case <-l.connection.Done():
		return context.Cause(l.connection)
	case <-ctx.Done():
	case <-timer.C:
	}

	return err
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
