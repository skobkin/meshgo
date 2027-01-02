//go:build linux

package bluez

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	agentManagerInterface = "org.bluez.AgentManager1"
	agentManagerPath      = dbus.ObjectPath("/org/bluez")
	agentInterface        = "org.bluez.Agent1"
	agentPath             = dbus.ObjectPath("/meshgo/agent")

	// A node that shows its PIN pairs without one if we declare no keyboard, which
	// is what desktop agents do.
	agentCapability = "KeyboardDisplay"

	// passkeyTimeout is how long the kernel waits for the PIN.
	passkeyTimeout = 30 * time.Second
)

// Errors of a pairing that did ask for a PIN.
var (
	ErrPairingRejected = errors.New("pairing failed: the PIN is probably wrong")
	ErrPairingTimeout  = errors.New("pairing timed out")
)

// ErrPairingFailed means that pairing failed before a PIN was requested.
var ErrPairingFailed = errors.New("pairing failed before the PIN was requested")

const (
	errorAlreadyExists   = "org.bluez.Error.AlreadyExists"
	errorCanceled        = "org.bluez.Error.Canceled"
	errorRejected        = "org.bluez.Error.Rejected"
	errorAttemptFailed   = "org.bluez.Error.ConnectionAttemptFailed"
	errorAuthTimeout     = "org.bluez.Error.AuthenticationTimeout"
	errorInProgress      = "org.bluez.Error.InProgress"
	errorUnknownIface    = "org.freedesktop.DBus.Error.UnknownInterface"
	errorInvalidDBusArgs = "org.freedesktop.DBus.Error.InvalidArgs"
)

// PasskeyFunc returns the PIN shown by the node. Its context ends when BlueZ
// doesn't need the PIN anymore.
type PasskeyFunc func(ctx context.Context) (uint32, error)

// Pair pairs with the device. The device must be disconnected: since BlueZ 5.81,
// pairing over an open connection ignores the capability of our agent. An error
// returned by ask is returned unchanged.
func (d *Device) Pair(ctx context.Context, ask PasskeyFunc) error {
	agent := newAgent(ctx, d.path, ask)
	defer agent.cancel()
	if err := d.client.registerAgent(ctx, agent); err != nil {
		return err
	}
	defer d.client.unregisterAgent(ctx)

	err := d.waitPaired(ctx)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		_ = d.client.call(cleanupCtx, d.path, deviceInterface+".CancelPairing").Err
	}

	return pairError(ctx, err, agent)
}

// waitPaired calls Pair and waits for its reply or for the resulting state,
// because some BlueZ versions are reported to never reply.
func (d *Device) waitPaired(ctx context.Context) error {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	reply := make(chan error, 1)
	go func() { reply <- d.client.call(callCtx, d.path, deviceInterface+".Pair").Err }()
	paired := make(chan error, 1)
	go func() {
		paired <- d.client.waitFor(callCtx, func() (bool, error) {
			state, err := d.State(callCtx)

			return (state.Paired || state.Bonded) && state.Connected && state.ServicesResolved, err
		})
	}()

	select {
	case err := <-reply:
		if isErrorName(err, errorAlreadyExists) {
			return nil
		}

		return err
	case err := <-paired:
		return err
	}
}

func pairError(ctx context.Context, err error, agent *agent) error {
	requested, given, askErr := agent.outcome()
	switch {
	case ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ctx.Err()
	case errors.Is(err, ErrNotRunning), isErrorName(err, errorNoReply):
		// BlueZ has stopped, which says nothing about the PIN.
		return ErrNotRunning
	case errors.Is(err, dbus.ErrClosed), isErrorName(err, errorServiceUnknown, errorNameHasNoOwner, errorNotReady):
		return describeError("pair with the node", err)
	case askErr != nil && !errors.Is(askErr, context.Canceled) && !errors.Is(askErr, context.DeadlineExceeded):
		return askErr
	case given && ctx.Err() == nil:
		return fmt.Errorf("%w (%w)", ErrPairingRejected, err)
	case requested:
		return ErrPairingTimeout
	case ctx.Err() != nil, isErrorName(err, errorAttemptFailed, errorAuthTimeout, errorFailed):
		// BlueZ reports a lost connection as Failed, and a refused pairing by other names.
		return fmt.Errorf("the node doesn't respond to pairing: check that it is on and in range (%w)", err)
	case errors.Is(err, ErrDeviceNotFound), isGone(err):
		return ErrDeviceNotFound
	case isErrorName(err, errorInProgress):
		// For example the desktop is pairing with the node right now.
		return fmt.Errorf("pair with the node: %w (%w)", ErrBusy, err)
	default:
		// AuthenticationCanceled also stands for a link lost during pairing, which its
		// name doesn't tell apart, so it is a failed pairing like the others.
		//
		// A node without a PIN pairs too, so the caller has no reason to connect
		// without a pairing. That is dangerous: BlueZ 5.88 keeps a freed read
		// operation if the link of an unpaired node ends while a protected read is
		// unanswered, and later reads fail or crash it.
		return fmt.Errorf("%w (%w)", ErrPairingFailed, err)
	}
}

// Forget removes the device and its pairing from BlueZ and checks that they are
// really gone.
func (d *Device) Forget(ctx context.Context) error {
	err := d.client.call(ctx, d.adapter.path, adapterInterface+".RemoveDevice", d.path).Err
	if err != nil && !isGone(err) {
		return describeError("forget the pairing", err)
	}
	err = d.client.waitFor(ctx, func() (bool, error) {
		state, err := d.State(ctx)
		if errors.Is(err, ErrDeviceNotFound) {
			return true, nil
		}

		// A node that is announced again right away is fine without the pairing.
		return err == nil && !state.Paired && !state.Bonded, err
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the old pairing could not be removed")
	}

	return err
}

func (c *Client) registerAgent(ctx context.Context, agent *agent) error {
	if err := c.conn.Export(agent, agentPath, agentInterface); err != nil {
		return fmt.Errorf("export pairing agent: %w", err)
	}
	if err := c.call(ctx, agentManagerPath, agentManagerInterface+".RegisterAgent", agentPath, agentCapability).Err; err != nil {
		_ = c.conn.Export(nil, agentPath, agentInterface)

		return describeError("register pairing agent", err)
	}

	return nil
}

func (c *Client) unregisterAgent(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	_ = c.call(ctx, agentManagerPath, agentManagerInterface+".UnregisterAgent", agentPath).Err
	_ = c.conn.Export(nil, agentPath, agentInterface)
}

// agent answers the questions of BlueZ during one pairing. Its exported methods
// are the org.bluez.Agent1 interface. BlueZ uses it only for pairing started on
// our bus connection, because it isn't registered as the default agent.
type agent struct {
	device dbus.ObjectPath
	ask    PasskeyFunc
	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	requested bool
	given     bool
	askErr    error
}

func newAgent(ctx context.Context, device dbus.ObjectPath, ask PasskeyFunc) *agent {
	ctx, cancel := context.WithCancel(ctx)

	return &agent{device: device, ask: ask, ctx: ctx, cancel: cancel}
}

// outcome tells whether the PIN was requested and given, and why it wasn't.
func (a *agent) outcome() (requested, given bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.requested, a.given, a.askErr
}

func (a *agent) RequestPasskey(device dbus.ObjectPath) (uint32, *dbus.Error) {
	if device != a.device {
		return 0, rejected()
	}
	a.mu.Lock()
	a.requested = true
	a.mu.Unlock()

	ctx, cancel := context.WithTimeout(a.ctx, passkeyTimeout)
	defer cancel()
	passkey, err := a.ask(ctx)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.given = err == nil
	a.askErr = err
	if err != nil {
		return 0, dbus.NewError(errorCanceled, []any{"canceled"})
	}

	return passkey, nil
}

// RequestAuthorization is called for pairing without a PIN.
func (a *agent) RequestAuthorization(device dbus.ObjectPath) *dbus.Error {
	if device != a.device {
		return rejected()
	}

	return nil
}

// Cancel is called when BlueZ stops waiting for an answer.
func (a *agent) Cancel() *dbus.Error {
	a.cancel()

	return nil
}

func (a *agent) Release() *dbus.Error {
	return nil
}

// The remaining methods belong to devices that pair in other ways than a node.

func (a *agent) RequestPinCode(_ dbus.ObjectPath) (string, *dbus.Error) {
	return "", rejected()
}

func (a *agent) DisplayPinCode(_ dbus.ObjectPath, _ string) *dbus.Error {
	return rejected()
}

func (a *agent) DisplayPasskey(_ dbus.ObjectPath, _ uint32, _ uint16) *dbus.Error {
	return nil
}

func (a *agent) RequestConfirmation(_ dbus.ObjectPath, _ uint32) *dbus.Error {
	return rejected()
}

func (a *agent) AuthorizeService(_ dbus.ObjectPath, _ string) *dbus.Error {
	return rejected()
}

func rejected() *dbus.Error {
	return dbus.NewError(errorRejected, []any{"rejected"})
}
