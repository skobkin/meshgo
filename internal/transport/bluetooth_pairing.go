package transport

import (
	"context"
	"errors"
	"time"
)

// UserActionError means that connecting again makes no sense until the user does
// something, so automatic reconnecting has to pause.
type UserActionError struct {
	Err error
}

func (e *UserActionError) Error() string {
	return e.Err.Error()
}

func (e *UserActionError) Unwrap() error {
	return e.Err
}

// ErrNotConfigured means that there is no address to connect to.
var ErrNotConfigured = errors.New("no node address is set")

// Errors that describe why pairing needs the user.
var (
	ErrPairingNeeded   = errors.New("the node needs to be paired: connect again and enter the PIN it shows")
	ErrPairingCanceled = errors.New("pairing was canceled")
	ErrPairingBroken   = errors.New("the saved Bluetooth pairing doesn't work: connect again to replace it")
	ErrAccessRefused   = errors.New("the node refuses access to its data: check its Bluetooth settings")
	// ErrPairingKeepsFailing is for a stack which may be stuck.
	ErrPairingKeepsFailing = errors.New("pairing keeps failing before the PIN can be entered: " +
		"move closer to the node, or turn Bluetooth on this computer off and on, then connect again")
	// ErrPairingMayBeBroken comes with a failure which doesn't pause reconnecting,
	// although connecting at the user's request may offer to replace the pairing.
	ErrPairingMayBeBroken = errors.New("the pairing may be broken: connect again to be able to replace it")
	// ErrPairingMayBeNeeded is like ErrPairingMayBeBroken, for a node which isn't
	// paired and fails after connecting without pairing.
	ErrPairingMayBeNeeded = errors.New("the node may need pairing: connect again to pair with it")
)

// BluetoothNode identifies a node in questions to the user.
type BluetoothNode struct {
	Name    string
	Address string
}

// BluetoothPrompter asks the user what pairing needs to know. Both methods return
// ErrPairingCanceled if the user declines, and give up when ctx ends.
type BluetoothPrompter interface {
	// RequestPasskey asks for the PIN shown by the node. After the deadline the PIN
	// is of no use.
	RequestPasskey(ctx context.Context, node BluetoothNode, deadline time.Time) (uint32, error)
	// ConfirmForget asks whether to replace a pairing that doesn't work.
	ConfirmForget(ctx context.Context, node BluetoothNode) error
}

// AllowPairing lets the next connection ask the user questions. Call it only in
// response to a user's action: automatic reconnects must not open dialogs.
func (t *BluetoothTransport) AllowPairing() {
	if dialer, ok := t.dialer.(interface{ allowPairing() }); ok {
		dialer.allowPairing()
	}
}
