package winble

import (
	"context"
	"errors"
	"fmt"
)

// PasskeyFunc returns the PIN shown by the node. Its context ends when the PIN
// isn't needed anymore.
type PasskeyFunc func(ctx context.Context) (uint32, error)

// Errors of pairing.
var (
	ErrPairingRejected = errors.New("pairing failed: the PIN is probably wrong")
	ErrPairingTimeout  = errors.New("pairing timed out")
	// ErrPairingCanceled means that pairing was canceled before a PIN was
	// requested, probably by the user in a dialog of Windows.
	ErrPairingCanceled   = errors.New("pairing was canceled")
	ErrPairingNotAllowed = errors.New("Windows doesn't allow pairing with the node") //nolint:staticcheck // Windows is a proper name.
)

// PairingUnavailableError means that pairing failed before a PIN was requested.
// That is normal for a node that doesn't support pairing because it has no PIN.
type PairingUnavailableError struct {
	Err error
}

func (e *PairingUnavailableError) Error() string {
	return "pairing without a PIN failed: " + e.Err.Error()
}

func (e *PairingUnavailableError) Unwrap() error {
	return e.Err
}

// pairingStatus is DevicePairingResultStatus.
type pairingStatus int32

const (
	pairingPaired pairingStatus = iota
	pairingNotReadyToPair
	pairingNotPaired
	pairingAlreadyPaired
	pairingConnectionRejected
	pairingTooManyConnections
	pairingHardwareFailure
	pairingAuthenticationTimeout
	pairingAuthenticationNotAllowed
	pairingAuthenticationFailure
	pairingNoSupportedProfiles
	pairingProtectionLevelNotMet
	pairingAccessDenied
	pairingInvalidCeremonyData
	pairingCanceled
	pairingAlreadyInProgress
	pairingHandlerNotRegistered
	pairingRejectedByHandler
	pairingRemoteHasAssociation
	pairingFailed
)

var pairingStatusNames = [...]string{
	"Paired", "NotReadyToPair", "NotPaired", "AlreadyPaired", "ConnectionRejected",
	"TooManyConnections", "HardwareFailure", "AuthenticationTimeout",
	"AuthenticationNotAllowed", "AuthenticationFailure", "NoSupportedProfiles",
	"ProtectionLevelCouldNotBeMet", "AccessDenied", "InvalidCeremonyData", "PairingCanceled",
	"OperationAlreadyInProgress", "RequiredHandlerNotRegistered", "RejectedByHandler",
	"RemoteDeviceHasAssociation", "Failed",
}

func (s pairingStatus) String() string {
	if s >= 0 && int(s) < len(pairingStatusNames) {
		return pairingStatusNames[s]
	}

	return fmt.Sprintf("status %d", int32(s))
}

// pairingResult is everything known about a finished or abandoned attempt.
type pairingResult struct {
	ctxErr error
	// opErr is set if there is no status, because the operation failed.
	opErr  error
	status pairingStatus

	// requested and given tell about the PIN, askErr why it wasn't given.
	requested bool
	given     bool
	askErr    error
}

func (r pairingResult) cause() error {
	if r.opErr != nil {
		return r.opErr
	}

	return fmt.Errorf("Windows reports %s", r.status) //nolint:staticcheck // Windows is a proper name.
}

// pairError turns the result of an attempt into an error. The order of the cases
// matters. An error of the PIN question which isn't a context error is returned
// unchanged.
func pairError(r pairingResult) error {
	switch {
	case r.opErr == nil && (r.status == pairingPaired || r.status == pairingAlreadyPaired):
		return nil
	case r.ctxErr != nil && !errors.Is(r.ctxErr, context.DeadlineExceeded):
		return r.ctxErr
	case errors.Is(r.opErr, ErrAdapterOff):
		return ErrAdapterOff
	case r.askErr != nil && !isContextError(r.askErr):
		return r.askErr
	case r.given && r.ctxErr == nil:
		return fmt.Errorf("%w (%w)", ErrPairingRejected, r.cause())
	case r.requested:
		return ErrPairingTimeout
	case r.ctxErr != nil:
		return &timeoutError{
			text:   "the node doesn't respond to pairing: check that it is on and in range",
			causes: []error{r.ctxErr},
		}
	case r.opErr != nil:
		return fmt.Errorf("pair with the node: %w", r.opErr)
	}

	switch r.status {
	// Windows reports the generic Failed when a node refuses to pair. The node was
	// heard just before, so an unreachable one still fails when connecting.
	case pairingAuthenticationNotAllowed, pairingAuthenticationFailure, pairingNoSupportedProfiles,
		pairingNotReadyToPair, pairingHandlerNotRegistered, pairingFailed, pairingProtectionLevelNotMet:
		return &PairingUnavailableError{Err: r.cause()}
	case pairingAccessDenied:
		return ErrPairingNotAllowed
	case pairingCanceled:
		return ErrPairingCanceled
	default:
		return fmt.Errorf("pair with the node: %w", r.cause())
	}
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// PairingNotStartedError is a failure to open the device for pairing, so Windows
// can't have shown a dialog. Later failures may be permanent, so they aren't one.
type PairingNotStartedError struct {
	Err error
}

func (e *PairingNotStartedError) Error() string {
	return e.Err.Error()
}

func (e *PairingNotStartedError) Unwrap() error {
	return e.Err
}
