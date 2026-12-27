package winble

import (
	"context"
	"errors"
	"fmt"
)

// Errors with a clear meaning for the user.
var (
	ErrAdapterOff     = errors.New("Bluetooth is turned off") //nolint:staticcheck // Bluetooth is a proper name.
	ErrDeviceNotFound = errors.New("the node was not found nearby: check that it is on, in range and not connected to another device")
	ErrDisconnected   = errors.New("the node disconnected")
	ErrUnreachable    = errors.New("the node is unreachable")
	// ErrAccessDenied means that the node wants a pairing it doesn't have.
	ErrAccessDenied = errors.New("the node refused access without a valid pairing")
	// ErrRequestNotSupported says nothing about the pairing.
	ErrRequestNotSupported = errors.New("the node doesn't support this Bluetooth request")
	// ErrWindowsAccessDenied means that Windows itself refused an operation, which
	// says nothing about the pairing.
	ErrWindowsAccessDenied = errors.New("Windows denied access to Bluetooth") //nolint:staticcheck // Windows is a proper name.
	// ErrServiceAccessDenied means that Windows doesn't give us the services or
	// characteristics of the node, which says nothing about the pairing.
	ErrServiceAccessDenied = errors.New("Windows denied access to the node's Bluetooth service: another program may be using it") //nolint:staticcheck // Windows is a proper name.
)

const (
	hresultAccessDenied   uint32 = 0x80070005
	hresultClosed         uint32 = 0x80000013
	hresultDeviceNotReady uint32 = 0x800710DF

	// These come from operations of a connected device whose link is gone.
	hresultAborted      uint32 = 0x80004004
	hresultGenFailure   uint32 = 0x8007001F
	hresultNotConnected uint32 = 0x8007048F
	hresultCancelled    uint32 = 0x800704C7

	// facilityATT is the upper half of an HRESULT that carries an ATT error.
	facilityATT uint32 = 0x8065
)

// MissingAttributeError means that the device lacks a service or characteristic
// which is needed. That says nothing about the pairing.
type MissingAttributeError struct {
	Text string
}

func (e *MissingAttributeError) Error() string {
	return e.Text
}

// HResultError is a Windows error code without a more specific meaning.
type HResultError uint32

func (e HResultError) Error() string {
	return fmt.Sprintf("Windows error 0x%08X", uint32(e))
}

// hresultError explains a failed HRESULT. The code stays in the text.
func hresultError(code uint32) error {
	raw := HResultError(code)
	switch {
	case code>>16 == facilityATT:
		return attError(uint8(code&0xff), raw)
	case code == hresultDeviceNotReady:
		return fmt.Errorf("%w (%w)", ErrAdapterOff, raw)
	case code == hresultAccessDenied:
		return fmt.Errorf("%w (%w)", ErrWindowsAccessDenied, raw)
	case code == hresultClosed:
		// Windows also closes objects when the services are listed again, so this
		// says nothing about the link. A real loss is reported by the lifetime.
		return fmt.Errorf("a Bluetooth object was closed (%w)", raw)
	default:
		return raw
	}
}

// connectedError explains an error of an operation on a connected device:
// discovery, reading, writing or subscribing. ctx is the one of the operation.
func connectedError(ctx context.Context, err error) error {
	var raw HResultError
	if !errors.As(err, &raw) {
		return err
	}
	switch uint32(raw) {
	case hresultAborted, hresultGenFailure, hresultNotConnected, hresultCancelled:
		if ctx.Err() != nil {
			return contextError(ctx)
		}

		return fmt.Errorf("%w (%w)", ErrUnreachable, raw)
	default:
		return err
	}
}

// characteristicError explains an error of reading, writing or subscribing to a
// characteristic. Only there a denial by Windows means that the node wants a
// pairing.
func characteristicError(ctx context.Context, err error) error {
	var raw HResultError
	if errors.Is(err, ErrWindowsAccessDenied) && errors.As(err, &raw) {
		return fmt.Errorf("%w (%w)", ErrAccessDenied, raw)
	}

	return connectedError(ctx, err)
}

// discoveryError explains an error of listing services or characteristics. A
// denial by Windows says nothing about the pairing there.
func discoveryError(ctx context.Context, err error) error {
	var raw HResultError
	if errors.Is(err, ErrWindowsAccessDenied) && errors.As(err, &raw) {
		return fmt.Errorf("%w (%w)", ErrServiceAccessDenied, raw)
	}

	return connectedError(ctx, err)
}

// attError explains an error of the Attribute Protocol. cause may be nil.
func attError(code uint8, cause error) error {
	raw := fmt.Errorf("ATT error 0x%02x", code)
	if cause != nil {
		raw = fmt.Errorf("ATT error 0x%02x, %w", code, cause)
	}
	switch code {
	// Insufficient authentication, authorization, encryption key size and encryption.
	case 0x05, 0x08, 0x0c, 0x0f:
		return fmt.Errorf("%w (%w)", ErrAccessDenied, raw)
	// Request not supported.
	case 0x06:
		return fmt.Errorf("%w (%w)", ErrRequestNotSupported, raw)
	default:
		return raw
	}
}
