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

// Errors that describe why pairing needs the user.
var (
	ErrPairingNeeded   = errors.New("the node needs to be paired: connect again and enter the PIN it shows")
	ErrPairingCanceled = errors.New("pairing was canceled")
	ErrPairingBroken   = errors.New("the saved Bluetooth pairing doesn't work: connect again to replace it")
	ErrAccessRefused   = errors.New("the node refuses access to its data: check its Bluetooth settings")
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
