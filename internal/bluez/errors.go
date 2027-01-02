//go:build linux

package bluez

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Errors with a clear meaning for the user.
var (
	ErrNotRunning     = errors.New("the Bluetooth service (BlueZ) is not running")
	ErrNoAdapter      = errors.New("no Bluetooth adapter found")
	ErrAdapterOff     = errors.New("Bluetooth is turned off") //nolint:staticcheck // Bluetooth is a proper name.
	ErrDeviceNotFound = errors.New("the node was not found nearby: check that it is on, in range and not connected to another device")
	ErrDisconnected   = errors.New("the node disconnected")
	// ErrAccessDenied means that the node wants a pairing it doesn't have.
	ErrAccessDenied = errors.New("the node refused access without a valid pairing")
	// ErrRequestNotSupported says nothing about the pairing.
	ErrRequestNotSupported = errors.New("the node doesn't support this Bluetooth request")
	// ErrBusy says nothing about the pairing either.
	ErrBusy = errors.New("Bluetooth on this computer is still busy with an earlier request") //nolint:staticcheck // Bluetooth is a proper name.
)

// DisconnectError is ErrDisconnected with the reason reported by BlueZ 5.83 and
// later, for example "Timeout".
type DisconnectError struct {
	Reason string
}

func (e DisconnectError) Error() string {
	switch e.Reason {
	case "Timeout":
		return "the connection was lost: the node stopped responding"
	case "Remote":
		return "the node ended the connection"
	case "Local":
		return "this computer ended the connection"
	case "Suspend":
		return "the connection was closed because the computer is going to sleep"
	case "Authentication":
		return "the connection was closed because authentication failed"
	default:
		return fmt.Sprintf("%s (reason: %s)", ErrDisconnected, e.Reason)
	}
}

func (e DisconnectError) Unwrap() error {
	return ErrDisconnected
}

const (
	errorServiceUnknown = "org.freedesktop.DBus.Error.ServiceUnknown"
	errorNameHasNoOwner = "org.freedesktop.DBus.Error.NameHasNoOwner"
	errorUnknownObject  = "org.freedesktop.DBus.Error.UnknownObject"
	errorUnknownMethod  = "org.freedesktop.DBus.Error.UnknownMethod"
	// errorNoReply is sent by the bus when BlueZ exits during a call.
	errorNoReply = "org.freedesktop.DBus.Error.NoReply"

	errorNotReady         = "org.bluez.Error.NotReady"
	errorFailed           = "org.bluez.Error.Failed"
	errorNotConnected     = "org.bluez.Error.NotConnected"
	errorAlreadyConnected = "org.bluez.Error.AlreadyConnected"
	errorNotPermitted     = "org.bluez.Error.NotPermitted"
	errorNotAuthorized    = "org.bluez.Error.NotAuthorized"
	errorDoesNotExist     = "org.bluez.Error.DoesNotExist"
	errorNotSupported     = "org.bluez.Error.NotSupported"
)

// attAccessErrors are the ATT errors that BlueZ reports only as a number:
// insufficient authentication, authorization, key size and encryption.
var attAccessErrors = []string{"0x05", "0x08", "0x0c", "0x0f"}

func errorName(err error) string {
	var value dbus.Error
	if errors.As(err, &value) {
		return value.Name
	}
	var pointer *dbus.Error
	if errors.As(err, &pointer) && pointer != nil {
		return pointer.Name
	}

	return ""
}

func isErrorName(err error, names ...string) bool {
	got := errorName(err)
	if got == "" {
		return false
	}
	for _, name := range names {
		if got == name {
			return true
		}
	}

	return false
}

// isGone reports that the object a call was made to doesn't exist.
func isGone(err error) bool {
	return isErrorName(err, errorUnknownObject, errorUnknownMethod, errorDoesNotExist)
}

// describeError replaces D-Bus errors that have a clear meaning for the user.
func describeError(operation string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", operation, err)
	case errors.Is(err, dbus.ErrClosed), isErrorName(err, errorServiceUnknown, errorNameHasNoOwner):
		return ErrNotRunning
	case isErrorName(err, errorNotReady):
		return ErrAdapterOff
	case isErrorName(err, errorNotConnected):
		return ErrDisconnected
	case isErrorName(err, errorNotPermitted, errorNotAuthorized) && !isAcquired(err):
		return fmt.Errorf("%s: %w (%w)", operation, ErrAccessDenied, err)
	case isErrorName(err, errorFailed) && (hasATTAccessError(err) || isKeyMissing(err)):
		return fmt.Errorf("%s: %w (%w)", operation, ErrAccessDenied, err)
	default:
		return fmt.Errorf("%s: %w", operation, err)
	}
}

// isAcquired recognizes "Notify acquired" and "Write acquired": another program on
// this computer holds the characteristic, which says nothing about the pairing.
func isAcquired(err error) bool {
	return strings.Contains(err.Error(), " acquired")
}

// isKeyMissing recognizes a failed connection to a paired device that has forgotten
// the pairing. BlueZ encrypts such a connection before Connect returns.
func isKeyMissing(err error) bool {
	return strings.Contains(err.Error(), "connection-key-missing")
}

// isRequestNotSupported recognizes ATT Request Not Supported. BlueZ reports it
// with a D-Bus error of its own, which only for a characteristic means that.
func isRequestNotSupported(err error) bool {
	return isErrorName(err, errorNotSupported) ||
		isErrorName(err, errorFailed) && strings.HasPrefix(attErrorCode(err), "0x06")
}

// attErrorCode returns the text after the ATT error of err, empty without one.
func attErrorCode(err error) string {
	_, code, _ := strings.Cut(strings.ToLower(err.Error()), "att error: ")

	return code
}

func hasATTAccessError(err error) bool {
	code := attErrorCode(err)
	for _, accessError := range attAccessErrors {
		if strings.HasPrefix(code, accessError) {
			return true
		}
	}

	return false
}
