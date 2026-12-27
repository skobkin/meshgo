//go:build linux

package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
)

// dialerLimits are the time limits of the steps of a connection attempt.
type dialerLimits struct {
	find     time.Duration
	pair     time.Duration // includes entering the PIN and service discovery
	forget   time.Duration
	connect  time.Duration
	services time.Duration
	access   time.Duration
}

// passkeyTimeout is how long the node accepts the PIN after it is asked for.
const passkeyTimeout = 30 * time.Second

// bluetoothErrorClass is what an error of the platform means for the flow.
type bluetoothErrorClass int

const (
	bluetoothErrorOther bluetoothErrorClass = iota
	// bluetoothErrorAccessDenied: the node refused access without a valid pairing.
	bluetoothErrorAccessDenied
	// bluetoothErrorLostDuringSetup: the node dropped a new connection, which may be
	// the fault of the pairing.
	bluetoothErrorLostDuringSetup
	// bluetoothErrorPairingUnavailable: pairing failed before a PIN was requested.
	bluetoothErrorPairingUnavailable
	// bluetoothErrorPairingNeedsUser: pairing with a PIN failed, so trying again
	// without the user doesn't help.
	bluetoothErrorPairingNeedsUser
)

// bluetoothBackend is the Bluetooth stack of the platform.
type bluetoothBackend interface {
	openSession(ctx context.Context) (bluetoothSession, error)
	// classify is also called with nil after a success, and with errors wrapped in
	// UserActionError. The pairing classes win over access denied. Cancellation and
	// time limits are never a loss.
	classify(err error) bluetoothErrorClass
	// lossLimit is how many times in a row a paired node may drop the connection
	// during setup before the pairing is considered broken.
	lossLimit() int
}

// bluetoothSession holds the resources of one connection attempt. After a
// successful attempt the link owns them, otherwise the dialer closes the session.
type bluetoothSession interface {
	// prepare gets the adapter ready. It is not part of the time limit of find.
	prepare(ctx context.Context) error
	find(ctx context.Context, address string) (bluetoothDevice, error)
	close()
}

type bluetoothDevice interface {
	state(ctx context.Context) (bluetoothDeviceState, error)
	// pair returns an error of ask unchanged, except that a context error becomes the
	// pairing timeout of the platform (needs the user), unless the attempt itself was
	// canceled.
	pair(ctx context.Context, ask func(context.Context) (uint32, error)) error
	forget(ctx context.Context) error
	// open connects and subscribes to the data of the node.
	open(ctx context.Context, limits dialerLimits) (bluetoothLink, error)
	// disconnect leaves the device usable: open, state and forget may follow. After
	// forget the old device gets no further disconnect, so the session or the link
	// releases what is left.
	disconnect(ctx context.Context) error
}

type bluetoothDeviceState struct {
	Name      string
	Paired    bool
	Connected bool
}

// pairingDialer connects to a node, pairing with it if necessary.
type pairingDialer struct {
	address  string
	prompter BluetoothPrompter
	limits   dialerLimits
	logger   *slog.Logger
	backend  bluetoothBackend

	// interactive is set while questions to the user are allowed.
	interactive atomic.Bool
	// losses is used only by Dial, which never runs twice at once.
	losses int
}

func newPairingDialer(
	address string, prompter BluetoothPrompter, limits dialerLimits, logger *slog.Logger, backend bluetoothBackend,
) *pairingDialer {
	return &pairingDialer{address: address, prompter: prompter, limits: limits, logger: logger, backend: backend}
}

func (d *pairingDialer) allowPairing() {
	d.interactive.Store(true)
}

func (d *pairingDialer) canAsk() bool {
	return d.prompter != nil && d.interactive.Load()
}

func (d *pairingDialer) Dial(ctx context.Context) (bluetoothLink, error) {
	session, err := d.backend.openSession(ctx)
	if err != nil {
		return nil, err
	}

	link, err := d.dial(ctx, session)
	if d.backend.classify(err) != bluetoothErrorLostDuringSetup {
		d.losses = 0
	}
	if err != nil {
		session.close()
		if userAction := new(UserActionError); errors.As(err, &userAction) && ctx.Err() == nil {
			// The user has to allow the next questions again.
			d.interactive.Store(false)
		}

		return nil, err
	}
	d.interactive.Store(false)

	return link, nil
}

func (d *pairingDialer) dial(ctx context.Context, session bluetoothSession) (bluetoothLink, error) {
	if err := session.prepare(ctx); err != nil {
		return nil, err
	}
	device, err := d.find(ctx, session)
	if err != nil {
		return nil, err
	}

	link, wasPaired, err := d.pairAndOpen(ctx, device)
	if err == nil {
		return link, nil
	}
	if !wasPaired || !d.isPairingBroken(err) {
		return nil, d.describeRefusedAccess(err)
	}

	d.logger.Warn("the pairing doesn't give access to the node", "error", err)
	if err := d.forget(ctx, device); err != nil {
		return nil, err
	}
	if device, err = d.find(ctx, session); err != nil {
		return nil, err
	}
	if link, _, err = d.pairAndOpen(ctx, device); err != nil {
		return nil, d.describeRefusedAccess(err)
	}

	return link, nil
}

// describeRefusedAccess handles a node that refuses access although there is no
// old pairing to blame. Trying again doesn't help.
func (d *pairingDialer) describeRefusedAccess(err error) error {
	if d.backend.classify(err) == bluetoothErrorAccessDenied {
		return &UserActionError{Err: ErrAccessRefused}
	}

	return err
}

func (d *pairingDialer) find(ctx context.Context, session bluetoothSession) (bluetoothDevice, error) {
	return withTimeout(ctx, d.limits.find, func(ctx context.Context) (bluetoothDevice, error) {
		return session.find(ctx, d.address)
	})
}

// pairAndOpen connects to the device, pairing with it first if necessary. After a
// failure the device is disconnected. wasPaired tells whether the pairing existed
// before.
func (d *pairingDialer) pairAndOpen(
	ctx context.Context, device bluetoothDevice,
) (link bluetoothLink, wasPaired bool, err error) {
	defer func() {
		if err != nil {
			// A connected node is invisible to other devices, so don't leave it like that.
			disconnectDevice(ctx, device)
		}
	}()

	state, err := device.state(ctx)
	if err != nil {
		return nil, false, err
	}
	wasPaired = state.Paired
	// Pair before anything else. When a node refuses access, BlueZ starts pairing
	// by itself through the agent of the desktop, which doesn't ask for the PIN and
	// leaves a pairing that is of no use.
	if !wasPaired {
		if err := d.pair(ctx, device, state); err != nil {
			return nil, false, err
		}
	}

	d.logger.Debug("connecting device")
	link, err = device.open(ctx, d.limits)

	return link, wasPaired, err
}

func (d *pairingDialer) pair(ctx context.Context, device bluetoothDevice, state bluetoothDeviceState) error {
	if state.Connected {
		if err := runWithTimeout(ctx, d.limits.connect, device.disconnect); err != nil {
			return err
		}
	}

	d.logger.Info("pairing")
	node := BluetoothNode{Name: state.Name, Address: d.address}
	err := runWithTimeout(ctx, d.limits.pair, func(ctx context.Context) error {
		return device.pair(ctx, func(ctx context.Context) (uint32, error) {
			if !d.canAsk() {
				return 0, ErrPairingNeeded
			}
			d.logger.Info("asking for the PIN")

			return d.prompter.RequestPasskey(ctx, node, time.Now().Add(passkeyTimeout))
		})
	})
	if err == nil {
		d.logger.Info("paired")

		return nil
	}

	switch class := d.backend.classify(err); {
	case class == bluetoothErrorPairingUnavailable:
		// Normal for a node without a PIN. If it does need a pairing, the access check
		// finds that out.
		d.logger.Info("pairing is not available, connecting without it", "error", err)

		// BlueZ may keep the connection for a while after a refused pairing and close it
		// later, so don't build on it.
		return runWithTimeout(ctx, d.limits.connect, device.disconnect)
	case class == bluetoothErrorPairingNeedsUser,
		errors.Is(err, ErrPairingNeeded), errors.Is(err, ErrPairingCanceled):
		return &UserActionError{Err: err}
	default:
		return err
	}
}

// isPairingBroken tells whether err means that the existing pairing doesn't work:
// it was made without a PIN, or the node has forgotten it.
func (d *pairingDialer) isPairingBroken(err error) bool {
	switch d.backend.classify(err) {
	case bluetoothErrorAccessDenied:
		return true
	case bluetoothErrorLostDuringSetup:
		d.losses++

		return d.losses >= d.backend.lossLimit()
	default:
		return false
	}
}

// forget removes the pairing if the user agrees.
func (d *pairingDialer) forget(ctx context.Context, device bluetoothDevice) error {
	if !d.canAsk() {
		return &UserActionError{Err: ErrPairingBroken}
	}
	state, err := device.state(ctx)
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
	if err := runWithTimeout(ctx, d.limits.forget, device.forget); err != nil {
		return &UserActionError{Err: err}
	}
	d.losses = 0

	return nil
}

func disconnectDevice(ctx context.Context, device bluetoothDevice) {
	// ctx may have ended already, which is often the reason to disconnect.
	_ = runWithTimeout(context.WithoutCancel(ctx), bluetoothCloseTimeout, device.disconnect)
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
