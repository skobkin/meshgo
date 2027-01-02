package transport

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/bluez"
)

var defaultBluezLimits = dialerLimits{
	find:     15 * time.Second,
	pair:     90 * time.Second,
	forget:   10 * time.Second,
	connect:  30 * time.Second,
	services: 20 * time.Second,
	access:   20 * time.Second,
	state:    10 * time.Second,
}

// maxLostAccessChecks is how many times in a row a paired node may drop the
// connection during the access check before the pairing is considered broken. A
// single time may be a radio problem.
const maxLostAccessChecks = 2

func newBluetoothDialer(address, adapterID string, prompter BluetoothPrompter) bluetoothDialer {
	logger := transportLogger("bluetooth", "address", address, "adapter", adapterID)

	return newPairingDialer(address, prompter, defaultBluezLimits, logger,
		&bluezBackend{adapterID: adapterID, logger: logger})
}

// bluezBackend connects to nodes through BlueZ.
type bluezBackend struct {
	adapterID string
	logger    *slog.Logger
}

func (b *bluezBackend) openSession(ctx context.Context) (bluetoothSession, error) {
	client, err := bluez.Open(ctx)
	if err != nil {
		return nil, err
	}

	return &bluezSession{backend: b, client: client}, nil
}

func (b *bluezBackend) classify(err error) bluetoothErrorClass {
	switch {
	case errors.Is(err, bluez.ErrPairingFailed):
		return bluetoothErrorPairingFailedEarly
	case errors.Is(err, bluez.ErrPairingRejected), errors.Is(err, bluez.ErrPairingTimeout):
		return bluetoothErrorPairingNeedsUser
	case errors.Is(err, bluez.ErrAccessDenied):
		return bluetoothErrorAccessDenied
	case isLostDuringAccessCheck(err):
		return bluetoothErrorLostDuringSetup
	default:
		return bluetoothErrorOther
	}
}

func (b *bluezBackend) lossLimit() int {
	return maxLostAccessChecks
}

func (b *bluezBackend) keepsRetryingAfterLosses() bool {
	return false
}

// The app is the pairing agent, so BlueZ shows no dialog of its own.
func (b *bluezBackend) needsFreshRequest() bool {
	return false
}

type bluezSession struct {
	backend *bluezBackend
	client  *bluez.Client
	adapter bluez.Adapter
}

func (s *bluezSession) prepare(ctx context.Context) error {
	adapter, err := s.client.Adapter(ctx, s.backend.adapterID)
	if err != nil {
		return err
	}
	s.adapter = adapter
	s.backend.logger.Debug("looking for the node", "bluez_adapter", adapter.ID)

	return nil
}

func (s *bluezSession) find(ctx context.Context, address string) (bluetoothDevice, error) {
	device, err := s.client.FindDevice(ctx, s.adapter, address)
	if err != nil {
		return nil, err
	}

	return &bluezDevice{session: s, device: device}, nil
}

func (s *bluezSession) close() {
	s.client.Close()
}

type bluezDevice struct {
	session *bluezSession
	device  *bluez.Device
}

func (d *bluezDevice) state(ctx context.Context) (bluetoothDeviceState, error) {
	state, err := d.device.State(ctx)
	if err != nil {
		return bluetoothDeviceState{}, err
	}

	return bluetoothDeviceState{Name: state.Name, Paired: state.Paired || state.Bonded, Connected: state.Connected}, nil
}

func (d *bluezDevice) pair(ctx context.Context, ask func(context.Context) (uint32, error)) error {
	return d.device.Pair(ctx, ask)
}

func (d *bluezDevice) forget(ctx context.Context) error {
	return d.device.Forget(ctx)
}

func (d *bluezDevice) disconnect(ctx context.Context) error {
	return d.device.Disconnect(ctx)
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
		// The node has answered.
		bluez.ErrRequestNotSupported,
		bluez.ErrBusy,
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

// open connects to the device and subscribes to its data. The link owns the client
// of the session.
func (d *bluezDevice) open(ctx context.Context, limits dialerLimits) (bluetoothLink, error) {
	if err := runWithTimeout(ctx, limits.connect, d.device.Connect); err != nil {
		return nil, describeTimeout(err, "the node doesn't respond to the connection")
	}
	connection, stopWatching := d.device.Watch()
	link := &bluezLink{
		client:        d.session.client,
		device:        d.device,
		connection:    connection,
		stopWatching:  stopWatching,
		notifications: make(chan struct{}, 1),
	}
	if err := d.subscribe(ctx, limits, link); err != nil {
		stopWatching()

		return nil, err
	}

	return link, nil
}

func (d *bluezDevice) subscribe(ctx context.Context, limits dialerLimits, link *bluezLink) error {
	d.session.backend.logger.Debug("waiting for services")
	if err := runWithTimeout(ctx, limits.services, link.device.WaitForServices); err != nil {
		return describeTimeout(link.explain(ctx, err), "the node didn't list its services in time")
	}
	chars, err := link.device.Characteristics(ctx,
		bluetoothutil.MeshtasticServiceUUID,
		bluetoothutil.MeshtasticToRadioUUID,
		bluetoothutil.MeshtasticFromRadioUUID,
		bluetoothutil.MeshtasticFromNumUUID,
	)
	if err != nil {
		return err
	}
	link.toRadio, link.fromRadio = chars[0], chars[1]
	fromNum := chars[2]

	// FromNum is as protected as the data, but reading it takes nothing from the
	// queue of the node.
	d.session.backend.logger.Debug("checking access")
	if _, err := withTimeout(ctx, limits.access, fromNum.Read); err != nil {
		return describeTimeout(&accessCheckError{err: link.explain(ctx, err)}, "the node didn't answer in time")
	}
	err = runWithTimeout(ctx, limits.access, func(ctx context.Context) error {
		return fromNum.Notify(ctx, link.notify)
	})

	return describeTimeout(link.explain(ctx, err), "the node didn't answer in time")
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
	linked, cancel := l.whileConnected(ctx)
	defer cancel()

	return l.explain(ctx, l.toRadio.Write(linked, payload))
}

func (l *bluezLink) Read(ctx context.Context) ([]byte, error) {
	linked, cancel := l.whileConnected(ctx)
	defer cancel()
	payload, err := l.fromRadio.Read(linked)

	return payload, l.explain(ctx, err)
}

// whileConnected returns a context for one operation which also ends with the
// connection, because BlueZ may never answer what is open on a lost one. Give
// explain the context of the caller, or it takes the loss for a cancellation.
//
// Closing on purpose cancels the context of the connection without another cause.
// BlueZ still answers then, and may yet deliver a write.
func (l *bluezLink) whileConnected(ctx context.Context) (context.Context, func()) {
	linked, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.connection, func() {
		if !errors.Is(context.Cause(l.connection), context.Canceled) {
			cancel()
		}
	})

	return linked, func() {
		stop()
		cancel()
	}
}

// explain replaces an error caused by a lost connection with the reason of the
// loss.
func (l *bluezLink) explain(ctx context.Context, err error) error {
	// The loss must not hide that BlueZ was busy, which says nothing about the
	// pairing.
	if errors.Is(err, bluez.ErrBusy) {
		return err
	}

	return explainLoss(ctx, l.connection, err, bluez.ErrAccessDenied)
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
