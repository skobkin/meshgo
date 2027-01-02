//go:build linux || windows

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
	state    time.Duration
}

// passkeyTimeout is how long the node accepts the PIN after it is asked for.
// winble has its own of the same value for the Windows pairing request.
const passkeyTimeout = 30 * time.Second

// lossReasonTimeout is how long a failed operation waits for the platform to
// report that the connection was lost, and why.
const lossReasonTimeout = 500 * time.Millisecond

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
	// bluetoothErrorPairingFailedEarly: like bluetoothErrorPairingUnavailable, where
	// connecting without pairing is not an option. Repeating it in a row means that
	// the system needs the user.
	bluetoothErrorPairingFailedEarly
)

// maxEarlyPairingFailures is how many times in a row pairing may fail before a
// PIN is requested until the user is asked to help.
const maxEarlyPairingFailures = 2

// bluetoothBackend is the Bluetooth stack of the platform.
type bluetoothBackend interface {
	openSession(ctx context.Context) (bluetoothSession, error)
	// classify is also called with nil after a success, and with errors wrapped in
	// UserActionError. The pairing classes win over access denied. A cancellation or
	// a plain time limit is never a loss, but an unreachable node which was retried
	// until the limit may be one.
	classify(err error) bluetoothErrorClass
	// lossLimit is how many times in a row a paired node may drop the connection
	// during setup before the pairing is considered broken. It is also how many
	// attempts which skipped pairing may fail on the link before pairing is offered.
	lossLimit() int
	// keepsRetryingAfterLosses is set where losses are weak evidence: reaching the
	// limit then doesn't pause automatic reconnecting.
	keepsRetryingAfterLosses() bool
	// needsFreshRequest is set where the system may show a pairing dialog of its
	// own. There a pairing needs a request of the user which no earlier attempt has
	// used for one, and replacing a pairing needs a request made for this attempt.
	needsFreshRequest() bool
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
	// canceled. A failure before the system started to pair is a
	// pairingNotStartedError.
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

// accessCheckError is a failure of the access check, the first use of the
// protected data.
type accessCheckError struct {
	err error
}

func (e *accessCheckError) Error() string {
	return e.err.Error()
}

func (e *accessCheckError) Unwrap() error {
	return e.err
}

// linkError is a failure of open after the link came up, up to the access check.
// A node which lost its pairing may fail like that too.
type linkError struct {
	err error
}

func (e *linkError) Error() string {
	return e.err.Error()
}

func (e *linkError) Unwrap() error {
	return e.err
}

// pairingNotStartedError is a failure of pair before the system started to pair,
// so it can't have shown a dialog.
type pairingNotStartedError struct {
	err error
}

func (e *pairingNotStartedError) Error() string {
	return e.err.Error()
}

func (e *pairingNotStartedError) Unwrap() error {
	return e.err
}

// pairingNeededError is ErrPairingNeeded with the number of requests which were
// known when it was decided.
type pairingNeededError struct {
	requests int64
}

func (e *pairingNeededError) Error() string {
	return ErrPairingNeeded.Error()
}

func (e *pairingNeededError) Unwrap() error {
	return ErrPairingNeeded
}

// hintedError adds advice for the user to an error.
type hintedError struct {
	err  error
	hint string
}

func (e *hintedError) Error() string {
	return e.err.Error() + "; " + e.hint
}

func (e *hintedError) Unwrap() error {
	return e.err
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
	// requests counts the calls of allowPairing.
	requests atomic.Int64
	// The fields below are used only by Dial, which never runs twice at once.

	// served is how many requests earlier attempts have served.
	served int64
	// pairedFor is how many requests earlier pairing attempts have used up.
	pairedFor int64
	losses    int
	// skippedFailures counts the attempts in a row which skipped pairing and then
	// failed on the link.
	skippedFailures int
	// earlyFailures counts the attempts in a row in which pairing failed before a
	// PIN was requested. Attempts which didn't get to pairing don't change it.
	earlyFailures int
}

func newPairingDialer(
	address string, prompter BluetoothPrompter, limits dialerLimits, logger *slog.Logger, backend bluetoothBackend,
) *pairingDialer {
	return &pairingDialer{address: address, prompter: prompter, limits: limits, logger: logger, backend: backend}
}

// allowPairing allows before it counts, so that whoever sees the new count also
// sees the permission. It allows again after, so that Dial, which takes the
// permission back before it reads the count, can't lose it.
func (d *pairingDialer) allowPairing() {
	d.interactive.Store(true)
	d.requests.Add(1)
	d.interactive.Store(true)
}

func (d *pairingDialer) canAsk() bool {
	return d.prompter != nil && d.interactive.Load()
}

// canAskNow is canAsk for a question which only an attempt started by the user may
// ask. The permission of canAsk outlasts attempts which failed for other reasons.
func (d *pairingDialer) canAskNow() bool {
	return d.canAsk() && d.requests.Load() > d.served
}

func (d *pairingDialer) Dial(ctx context.Context) (bluetoothLink, error) {
	session, err := d.backend.openSession(ctx)
	if err != nil {
		return nil, err
	}

	requests := d.requests.Load()
	link, err := d.dial(ctx, session)
	if ctx.Err() == nil {
		// A request made during the attempt may have come too late for it, so it also
		// counts for the next one.
		d.served = requests
	}
	// ErrPairingBroken is what losses end in, so it keeps them: one more after the
	// user connects again is enough to ask.
	if d.backend.classify(err) != bluetoothErrorLostDuringSetup && !errors.Is(err, ErrPairingBroken) {
		d.losses = 0
	}
	if err != nil {
		session.close()
		if userAction := new(UserActionError); errors.As(err, &userAction) && ctx.Err() == nil {
			// The user has to allow the next questions again.
			d.interactive.Store(false)
			// Unless a request came too late for this attempt to see it.
			if needed := new(pairingNeededError); errors.As(err, &needed) && d.requests.Load() > needed.requests {
				d.interactive.Store(true)
			}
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
		d.skippedFailures = 0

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
	if !d.canAskNow() && d.backend.needsFreshRequest() && d.backend.classify(err) == bluetoothErrorAccessDenied {
		return nil, &UserActionError{Err: ErrPairingBroken}
	}
	if !d.canAskNow() && d.backend.keepsRetryingAfterLosses() &&
		d.backend.classify(err) == bluetoothErrorLostDuringSetup {
		// One piece of advice is enough.
		return nil, fmt.Errorf("%w; %w", withoutHint(err), ErrPairingMayBeBroken)
	}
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

// withoutHint drops the advice of a hintedError, where other advice is added.
func withoutHint(err error) error {
	if hinted := new(hintedError); errors.As(err, &hinted) {
		return hinted.err
	}

	return err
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
	// dropped is set once the device was disconnected and waited for.
	dropped := false
	defer func() {
		if err != nil && !dropped {
			// A connected node is invisible to other devices, so don't leave it like that.
			disconnectDevice(ctx, device)
		}
	}()

	// Only attempts in a row count, so every other outcome starts over.
	skippedFailures := d.skippedFailures
	d.skippedFailures = 0

	state, err := d.readState(ctx, device)
	if err != nil {
		return nil, false, err
	}
	wasPaired = state.Paired
	if wasPaired {
		d.earlyFailures = 0
	} else {
		// Losses of a pairing which is gone say nothing about the next one.
		d.losses = 0
	}

	// Pair before anything else if allowed. When a node refuses access, the system
	// may step in by itself: BlueZ pairs through the agent of the desktop, which
	// doesn't ask for the PIN and leaves a useless pairing, and Windows shows a
	// notification.
	skipped := !wasPaired && d.skipsPairing()
	link, err = d.open(ctx, device, state, skipped)
	// requests is how many were known when pairing was last skipped.
	var requests int64
	if skipped && d.backend.classify(err) == bluetoothErrorAccessDenied {
		// The link may take seconds to drop, so wait before the check below. Unlike
		// the final disconnect, this ends when the attempt is canceled.
		disconnectErr := runWithTimeout(ctx, bluetoothCloseTimeout, device.disconnect)
		// A canceled wait ends early, so the last disconnect has to wait again.
		dropped = disconnectErr == nil && ctx.Err() == nil
		// The user may have asked while this attempt ran.
		requests = d.requests.Load()
		if !d.skipsPairing() {
			skipped, dropped = false, false
			// The wait may have given up.
			state.Connected = true
			link, err = d.open(ctx, device, state, skipped)
		}
	}
	if !skipped || err == nil {
		return link, wasPaired, err
	}

	switch failed := new(linkError); {
	case d.backend.classify(err) == bluetoothErrorAccessDenied:
		err = &UserActionError{Err: &pairingNeededError{requests: requests}}
	case errors.As(err, &failed) && ctx.Err() == nil:
		d.skippedFailures = skippedFailures + 1
		if d.skippedFailures >= d.backend.lossLimit() {
			err = fmt.Errorf("%w; %w", withoutHint(err), ErrPairingMayBeNeeded)
		}
	}

	return nil, wasPaired, err
}

// skipsPairing tells whether an unpaired node is connected without pairing, which
// needs a new request of the user there: a node without a PIN works, and the
// access check tells about one with a PIN.
func (d *pairingDialer) skipsPairing() bool {
	return d.backend.needsFreshRequest() && (!d.canAsk() || d.requests.Load() <= d.pairedFor)
}

// open connects to the device, pairing with it first unless it is paired or skip
// is set.
func (d *pairingDialer) open(
	ctx context.Context, device bluetoothDevice, state bluetoothDeviceState, skip bool,
) (bluetoothLink, error) {
	var err error
	switch {
	case state.Paired:
	case !skip:
		err = d.pair(ctx, device, state)
	case state.Connected:
		err = runWithTimeout(ctx, d.limits.connect, device.disconnect)
	}
	if err != nil {
		return nil, err
	}

	d.logger.Debug("connecting device")

	return device.open(ctx, d.limits)
}

// readState reads the state of the device, which the system may never answer.
func (d *pairingDialer) readState(ctx context.Context, device bluetoothDevice) (bluetoothDeviceState, error) {
	state, err := withTimeout(ctx, d.limits.state, device.state)
	// The state is a local query, so this says nothing about the node.
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		err = errors.New("the Bluetooth service of the system doesn't respond")
	}

	return state, err
}

func (d *pairingDialer) pair(ctx context.Context, device bluetoothDevice, state bluetoothDeviceState) error {
	if state.Connected {
		if err := runWithTimeout(ctx, d.limits.connect, device.disconnect); err != nil {
			return err
		}
	}

	d.logger.Info("pairing")
	requests := d.requests.Load()
	node := BluetoothNode{Name: state.Name, Address: d.address}
	var asked atomic.Bool
	err := runWithTimeout(ctx, d.limits.pair, func(ctx context.Context) error {
		return device.pair(ctx, func(ctx context.Context) (uint32, error) {
			asked.Store(true)
			known := d.requests.Load()
			if !d.canAsk() {
				return 0, &pairingNeededError{requests: known}
			}
			d.logger.Info("asking for the PIN")

			return d.prompter.RequestPasskey(ctx, node, time.Now().Add(passkeyTimeout))
		})
	})
	// A request is used up only if there could have been a dialog.
	if notStarted := new(pairingNotStartedError); !errors.As(err, &notStarted) && ctx.Err() == nil {
		d.pairedFor = requests
	}
	if err == nil || asked.Load() {
		d.earlyFailures = 0
	}
	if err == nil {
		d.logger.Info("paired")
		// Losses of an old pairing say nothing about this one.
		d.losses = 0

		return nil
	}

	switch class := d.backend.classify(err); {
	case class == bluetoothErrorPairingUnavailable:
		// Normal on Windows for a node without a PIN. If it does need a pairing, the access check
		// finds that out.
		d.logger.Info("pairing is not available, connecting without it", "error", err)

		// The system may keep the connection for a while after a refused pairing and
		// close it later, so don't build on it.
		return runWithTimeout(ctx, d.limits.connect, device.disconnect)
	case class == bluetoothErrorPairingFailedEarly && ctx.Err() == nil:
		d.earlyFailures++
		if d.earlyFailures < maxEarlyPairingFailures {
			return err
		}
		d.earlyFailures = 0
		d.logger.Warn("pairing keeps failing before the PIN is requested", "error", err)

		return &UserActionError{Err: ErrPairingKeepsFailing}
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
	state, err := d.readState(ctx, device)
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
	// The user has just agreed to pair again.
	d.pairedFor = 0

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

// explainLoss replaces an error caused by a lost connection with the reason of
// the loss, which connection gets as its cause. The platform may fail running
// operations a little before it reports the loss. A time limit and denied access
// are answers of their own, so they don't wait.
func explainLoss(ctx, connection context.Context, err, denied error) error {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, denied) {
		return err
	}
	timer := time.NewTimer(lossReasonTimeout)
	defer timer.Stop()
	select {
	case <-connection.Done():
		return context.Cause(connection)
	case <-ctx.Done():
	case <-timer.C:
	}

	return err
}
