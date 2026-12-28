//go:build linux || windows

// The Windows backend of the pairing flow. Only winble's Windows types are left to
// bluetooth_windows.go, so that the decisions here are tested on Linux too.
package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"github.com/skobkin/meshgo/internal/winble"
)

var defaultWinbleLimits = dialerLimits{
	find:     winble.FindTimeout,
	pair:     90 * time.Second,
	forget:   10 * time.Second,
	connect:  30 * time.Second,
	services: 20 * time.Second,
	access:   20 * time.Second,
	state:    10 * time.Second,
}

// maxWinbleLostSetups is how many times in a row a paired node may drop the
// connection during setup before the pairing is considered broken. Windows gives
// no reason for a loss, so it takes more than one to tell it from a radio problem.
const maxWinbleLostSetups = 3

// Windows drops the radio link a little after the last handle is closed. Pairing
// or connecting over a dying link fails, so disconnect waits for that. A canceled
// operation may take 2 s to end, and both must fit into bluetoothCloseTimeout.
const (
	winbleDisconnectWait = 2500 * time.Millisecond
	winbleDisconnectPoll = 500 * time.Millisecond
)

// winbleResetHint is for a paired node which doesn't answer.
const winbleResetHint = "if the node was reset, removing it in the Windows Bluetooth settings may help"

// winbleNode is a winble.Device.
type winbleNode interface {
	State(ctx context.Context) (bluetoothDeviceState, error)
	Pair(ctx context.Context, ask winble.PasskeyFunc) error
	Forget(ctx context.Context) error
	Connect(ctx context.Context) (winbleConnection, error)
}

// winbleConnection is a winble.Connection.
type winbleConnection interface {
	Characteristics(ctx context.Context, service string, uuids ...string) ([]winbleCharacteristic, error)
	// Lost ends with the connection, its cause is the reason.
	Lost() context.Context
	Close() error
}

// winbleCharacteristic is a winble.Characteristic.
type winbleCharacteristic interface {
	Read(ctx context.Context) ([]byte, error)
	Write(ctx context.Context, value []byte) error
	Notify(ctx context.Context, callback func()) error
}

// winbleFinder is winble.FindDevice.
type winbleFinder func(ctx context.Context, address string) (winbleNode, error)

func newWinbleDialer(address, adapterID string, prompter BluetoothPrompter, find winbleFinder) *pairingDialer {
	logger := transportLogger("bluetooth", "address", address)
	if adapterID != "" {
		logger.Debug("the Bluetooth adapter can't be chosen on Windows, using the default one", "adapter", adapterID)
	}

	return newPairingDialer(address, prompter, defaultWinbleLimits, logger,
		&winbleBackend{find: find, logger: logger})
}

// winbleBackend connects to nodes through WinRT. It is its own session, because
// winble has nothing to open or close.
type winbleBackend struct {
	find   winbleFinder
	logger *slog.Logger
}

func (b *winbleBackend) openSession(context.Context) (bluetoothSession, error) {
	return &winbleSession{backend: b}, nil
}

func (b *winbleBackend) classify(err error) bluetoothErrorClass {
	unavailable := new(winble.PairingUnavailableError)
	denied := new(accessCheckError)
	switch {
	case errors.As(err, &unavailable):
		return bluetoothErrorPairingUnavailable
	case errors.Is(err, winble.ErrPairingRejected), errors.Is(err, winble.ErrPairingTimeout),
		errors.Is(err, winble.ErrPairingNotAllowed):
		return bluetoothErrorPairingNeedsUser
	// Listing services needs no pairing, so only the access check tells about one.
	case errors.As(err, &denied) && errors.Is(err, winble.ErrAccessDenied):
		return bluetoothErrorAccessDenied
	case isLostDuringSetup(err):
		return bluetoothErrorLostDuringSetup
	default:
		return bluetoothErrorOther
	}
}

func (b *winbleBackend) lossLimit() int {
	return maxWinbleLostSetups
}

// A node at the edge of the range loses connections too, and an unattended app
// has to keep trying.
func (b *winbleBackend) keepsRetryingAfterLosses() bool {
	return true
}

// Windows may show a consent dialog for custom pairing, which an unattended app
// must not cause again and again.
func (b *winbleBackend) needsFreshRequest() bool {
	return true
}

type winbleSession struct {
	backend *winbleBackend
}

func (s *winbleSession) prepare(context.Context) error {
	return nil
}

func (s *winbleSession) find(ctx context.Context, address string) (bluetoothDevice, error) {
	s.backend.logger.Debug("looking for the node")
	node, err := s.backend.find(ctx, address)
	if err != nil {
		s.backend.logger.Debug("looking for the node failed", "error", err)
		// Retrying never helps.
		if errors.Is(err, winble.ErrUnsupportedWindows) {
			return nil, &UserActionError{Err: err}
		}

		return nil, err
	}

	return &winbleDevice{node: node, logger: s.backend.logger}, nil
}

func (s *winbleSession) close() {}

type winbleDevice struct {
	node   winbleNode
	logger *slog.Logger
	// paired is the last state read, to explain a failure to connect.
	paired bool
	// lingering is set if a paired node was connected before the attempt, usually
	// by our own link which was closed a moment ago.
	lingering bool
	// unavailable is set if pairing failed before a PIN was requested.
	unavailable *winble.PairingUnavailableError
}

func (d *winbleDevice) state(ctx context.Context) (bluetoothDeviceState, error) {
	state, err := d.node.State(ctx)
	if err != nil {
		d.logger.Debug("reading the state of the node failed", "error", err)

		return bluetoothDeviceState{}, err
	}
	d.paired = state.Paired
	d.lingering = state.Paired && state.Connected
	d.logger.Debug("state of the node", "paired", state.Paired, "connected", state.Connected)

	return state, nil
}

func (d *winbleDevice) pair(ctx context.Context, ask func(context.Context) (uint32, error)) error {
	err := d.node.Pair(ctx, ask)
	if unavailable := new(winble.PairingUnavailableError); errors.As(err, &unavailable) {
		d.unavailable = unavailable
	}
	if errors.Is(err, winble.ErrPairingCanceled) {
		return ErrPairingCanceled
	}
	if notStarted := new(winble.PairingNotStartedError); errors.As(err, &notStarted) {
		return &pairingNotStartedError{err: err}
	}

	return err
}

func (d *winbleDevice) forget(ctx context.Context) error {
	return d.node.Forget(ctx)
}

// disconnect only waits for the radio link to drop: open closes its connection
// when it fails, and after a success the link owns it.
func (d *winbleDevice) disconnect(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, winbleDisconnectWait)
	defer cancel()
	for {
		state, err := d.node.State(ctx)
		if errors.Is(err, winble.ErrDeviceNotFound) || err == nil && !state.Connected {
			return nil
		}
		select {
		case <-ctx.Done():
			d.logger.Debug("not waiting for the node to disconnect anymore")

			return nil
		case <-time.After(winbleDisconnectPoll):
		}
	}
}

// setupError is a failure after the link came up and before the access check
// ended.
type setupError struct {
	err error
}

func (e *setupError) Error() string {
	return e.err.Error()
}

func (e *setupError) Unwrap() error {
	return e.err
}

// isLostDuringSetup tells whether the node dropped a new connection, or stopped
// answering on it. A plain time limit says nothing about the pairing.
func isLostDuringSetup(err error) bool {
	if setup := new(setupError); !errors.As(err, &setup) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, winble.ErrAdapterOff) {
		return false
	}

	return errors.Is(err, winble.ErrDisconnected) || errors.Is(err, winble.ErrUnreachable)
}

// duringSetup marks err, unless the user canceled the attempt.
func duringSetup(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return err
	}

	return &setupError{err: err}
}

// describedError has its own text for the user. The details of err stay out of
// it, so log them.
type describedError struct {
	text string
	err  error
}

func (e *describedError) Error() string {
	return e.text
}

func (e *describedError) Unwrap() error {
	return e.err
}

// describeSetupError explains err in plain words. message tells what an
// unresponsive node didn't do.
func describeSetupError(err error, message string) error {
	switch {
	case errors.Is(err, winble.ErrAdapterOff):
		return &describedError{text: winble.ErrAdapterOff.Error(), err: err}
	case errors.Is(err, winble.ErrUnreachable):
		return &describedError{text: message + ": check that it is on and in range", err: err}
	case errors.Is(err, winble.ErrDisconnected):
		return &describedError{text: winble.ErrDisconnected.Error(), err: err}
	case errors.Is(err, winble.ErrServiceAccessDenied):
		return &describedError{text: winble.ErrServiceAccessDenied.Error(), err: err}
	default:
		return describeTimeout(err, message)
	}
}

// pairingFailedError means that the node can't be used without the pairing which
// failed. It wraps nothing, so that it isn't classified as what caused it.
type pairingFailedError struct {
	reason string
}

func (e *pairingFailedError) Error() string {
	return fmt.Sprintf("pairing failed (%s): connect again to retry", e.reason)
}

// onLink marks a failure after the link came up which may come from a missing
// pairing. Turning Bluetooth off, a service which is taken or missing, or a
// request which the node doesn't support says nothing about that.
func onLink(err error) error {
	missing := new(winble.MissingAttributeError)
	if errors.Is(err, winble.ErrAdapterOff) || errors.Is(err, winble.ErrServiceAccessDenied) ||
		errors.Is(err, winble.ErrRequestNotSupported) || errors.As(err, &missing) {
		return err
	}

	return &linkError{err: err}
}

// open connects to the node and subscribes to its data.
func (d *winbleDevice) open(ctx context.Context, limits dialerLimits) (bluetoothLink, error) {
	// Closing a link doesn't wait for the radio, see winbleLink.Close. An unpaired
	// node was waited for before pairing, or instead of it.
	if d.lingering {
		d.logger.Debug("waiting for the previous connection to drop")
		if err := d.disconnect(ctx); err != nil {
			return nil, err
		}
	}
	connection, err := withTimeout(ctx, limits.connect, d.node.Connect)
	if err != nil {
		d.logger.Info("connecting failed", "error", err)

		return nil, d.describeConnectError(ctx, err)
	}
	link := &winbleLink{connection: connection, notifications: make(chan struct{}, 1)}
	if err := d.subscribe(ctx, limits, link); err != nil {
		_ = connection.Close()

		return nil, onLink(err)
	}

	return link, nil
}

func (d *winbleDevice) describeConnectError(ctx context.Context, err error) error {
	const message = "the node doesn't respond to the connection"
	switch {
	// Not heard at all: it is off, away or held by another device.
	case errors.Is(err, winble.ErrDeviceNotFound):
		return err
	// A connection reports a loss only if its link was up before.
	case errors.Is(err, winble.ErrDisconnected):
		return onLink(describeSetupError(duringSetup(ctx, err), message))
	// Heard nearby, but it doesn't connect. winble has said so in plain words.
	case errors.Is(err, winble.ErrUnreachable) && errors.Is(err, context.DeadlineExceeded):
		return d.withResetHint(duringSetup(ctx, err))
	case errors.Is(err, winble.ErrUnreachable):
		return d.withResetHint(describeSetupError(duringSetup(ctx, err), message))
	case errors.Is(err, context.DeadlineExceeded):
		return d.withResetHint(describeTimeout(err, message))
	default:
		return err
	}
}

func (d *winbleDevice) withResetHint(err error) error {
	if !d.paired {
		return err
	}

	return &hintedError{err: err, hint: winbleResetHint}
}

func (d *winbleDevice) subscribe(ctx context.Context, limits dialerLimits, link *winbleLink) error {
	fail := func(err error, step, timeout string) error {
		err = link.explain(ctx, err)
		d.logger.Info("setting up the connection failed", "step", step, "error", err)

		return describeSetupError(duringSetup(ctx, err), timeout)
	}

	d.logger.Debug("waiting for services")
	chars, err := withTimeout(ctx, limits.services, func(ctx context.Context) ([]winbleCharacteristic, error) {
		return link.connection.Characteristics(ctx,
			bluetoothutil.MeshtasticServiceUUID().String(),
			bluetoothutil.MeshtasticToRadioUUID().String(),
			bluetoothutil.MeshtasticFromRadioUUID().String(),
			bluetoothutil.MeshtasticFromNumUUID().String(),
		)
	})
	if err != nil {
		return fail(err, "services", "the node didn't list its services in time")
	}
	link.toRadio, link.fromRadio = chars[0], chars[1]
	fromNum := chars[2]

	// FromNum is as protected as the data, but reading it takes nothing from the
	// queue of the node.
	d.logger.Debug("checking access")
	failCheck := func(err error, step string) error {
		timedOut := errors.Is(err, context.DeadlineExceeded)
		refused := errors.Is(err, winble.ErrAccessDenied)
		err = fail(&accessCheckError{err: err}, step, "the node didn't answer in time")
		switch {
		// Every retry could make Windows show its own pairing notification. A time
		// limit alone may just mean a weak link, so it doesn't stop the retries.
		case d.unavailable != nil && refused:
			return &UserActionError{Err: &pairingFailedError{reason: d.unavailable.Err.Error()}}
		case timedOut:
			return d.withResetHint(err)
		default:
			return err
		}
	}
	if _, err := withTimeout(ctx, limits.access, fromNum.Read); err != nil {
		return failCheck(err, "read FromNum")
	}
	d.logger.Debug("subscribing")
	if err := runWithTimeout(ctx, limits.access, func(ctx context.Context) error {
		return fromNum.Notify(ctx, link.notify)
	}); err != nil {
		return failCheck(err, "subscribe to FromNum")
	}

	return nil
}

// winbleLink is an open connection to the Meshtastic service of a node.
type winbleLink struct {
	connection winbleConnection
	toRadio    winbleCharacteristic
	fromRadio  winbleCharacteristic

	notifications chan struct{}
}

func (l *winbleLink) notify() {
	select {
	case l.notifications <- struct{}{}:
	default:
	}
}

func (l *winbleLink) explain(ctx context.Context, err error) error {
	return explainLoss(ctx, l.connection.Lost(), err, winble.ErrAccessDenied)
}

func (l *winbleLink) Write(ctx context.Context, payload []byte) error {
	return l.explain(ctx, l.toRadio.Write(ctx, payload))
}

func (l *winbleLink) Read(ctx context.Context) ([]byte, error) {
	payload, err := l.fromRadio.Read(ctx)

	return payload, l.explain(ctx, err)
}

func (l *winbleLink) Notifications() <-chan struct{} {
	return l.notifications
}

func (l *winbleLink) Done() <-chan struct{} {
	return l.connection.Lost().Done()
}

func (l *winbleLink) Err() error {
	return context.Cause(l.connection.Lost())
}

// Close releases the connection. winble doesn't wait for the radio link to drop,
// the next open does.
func (l *winbleLink) Close(context.Context) error {
	return l.connection.Close()
}
