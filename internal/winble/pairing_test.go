package winble

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

type pairOutcome int

const (
	outcomeOK pairOutcome = iota
	outcomeUnavailable
	outcomeNotAllowed
	outcomePlain
	outcomeRejected
	outcomeTimeout
	outcomeCanceled
	outcomeAsk
	outcomeAdapterOff
	outcomeDeclined
)

var errAsk = errors.New("the user declined")

func checkPairError(t *testing.T, name string, input pairingResult, want pairOutcome) {
	t.Helper()
	err := pairError(input)

	got := outcomePlain
	var unavailable *PairingUnavailableError
	switch {
	case err == nil:
		got = outcomeOK
	case errors.As(err, &unavailable):
		got = outcomeUnavailable
	case errors.Is(err, ErrPairingNotAllowed):
		got = outcomeNotAllowed
	case errors.Is(err, ErrPairingRejected):
		got = outcomeRejected
	case errors.Is(err, ErrPairingCanceled):
		got = outcomeDeclined
	case errors.Is(err, ErrPairingTimeout):
		got = outcomeTimeout
	case errors.Is(err, context.Canceled):
		got = outcomeCanceled
	case err == errAsk: //nolint:errorlint // It must be returned unchanged.
		got = outcomeAsk
	case errors.Is(err, ErrAdapterOff):
		got = outcomeAdapterOff
	}
	if got != want {
		t.Errorf("%s: got %d (%v), want %d", name, got, err, want)
	}
}

func TestPairErrorStatuses(t *testing.T) {
	// The outcome without a PIN question.
	statuses := map[pairingStatus]pairOutcome{
		pairingPaired:                   outcomeOK,
		pairingNotReadyToPair:           outcomeUnavailable,
		pairingNotPaired:                outcomePlain,
		pairingAlreadyPaired:            outcomeOK,
		pairingConnectionRejected:       outcomePlain,
		pairingTooManyConnections:       outcomePlain,
		pairingHardwareFailure:          outcomePlain,
		pairingAuthenticationTimeout:    outcomePlain,
		pairingAuthenticationNotAllowed: outcomeUnavailable,
		pairingAuthenticationFailure:    outcomeUnavailable,
		pairingNoSupportedProfiles:      outcomeUnavailable,
		pairingProtectionLevelNotMet:    outcomeUnavailable,
		pairingAccessDenied:             outcomeNotAllowed,
		pairingInvalidCeremonyData:      outcomePlain,
		pairingCanceled:                 outcomeDeclined,
		pairingAlreadyInProgress:        outcomePlain,
		pairingHandlerNotRegistered:     outcomeUnavailable,
		pairingRejectedByHandler:        outcomePlain,
		pairingRemoteHasAssociation:     outcomePlain,
		pairingFailed:                   outcomeUnavailable,
		99:                              outcomePlain,
	}
	for status := range pairingStatus(len(pairingStatusNames)) {
		if _, ok := statuses[status]; !ok {
			t.Errorf("no case for %s", status)
		}
	}

	for status, want := range statuses {
		success := want == outcomeOK
		pick := func(failure pairOutcome) pairOutcome {
			if success {
				return outcomeOK
			}

			return failure
		}
		name := func(what string) string { return fmt.Sprintf("%s, %s", status, what) }

		checkPairError(t, name("no PIN"), pairingResult{status: status}, want)
		checkPairError(t, name("PIN given"),
			pairingResult{status: status, requested: true, given: true}, pick(outcomeRejected))
		checkPairError(t, name("PIN pending"),
			pairingResult{status: status, requested: true}, pick(outcomeTimeout))
		checkPairError(t, name("declined"),
			pairingResult{status: status, requested: true, askErr: errAsk}, pick(outcomeAsk))
		for _, askErr := range []error{context.Canceled, context.DeadlineExceeded} {
			checkPairError(t, name("question ended: "+askErr.Error()),
				pairingResult{status: status, requested: true, askErr: askErr}, pick(outcomeTimeout))
		}
		checkPairError(t, name("canceled"),
			pairingResult{status: status, ctxErr: context.Canceled, requested: true, given: true},
			pick(outcomeCanceled))
		checkPairError(t, name("deadline"),
			pairingResult{status: status, ctxErr: context.DeadlineExceeded}, pick(outcomePlain))
		checkPairError(t, name("deadline after PIN"),
			pairingResult{status: status, ctxErr: context.DeadlineExceeded, requested: true, given: true},
			pick(outcomeTimeout))
	}
}

func TestPairErrorWithoutStatus(t *testing.T) {
	adapterOff := hresultError(hresultDeviceNotReady)
	failed := hresultError(0x80004005)

	tests := []struct {
		name  string
		input pairingResult
		want  pairOutcome
	}{
		{"adapter off", pairingResult{opErr: adapterOff}, outcomeAdapterOff},
		{"adapter off after PIN", pairingResult{opErr: adapterOff, requested: true, given: true}, outcomeAdapterOff},
		{"canceled", pairingResult{opErr: context.Canceled, ctxErr: context.Canceled}, outcomeCanceled},
		{"canceled and declined", pairingResult{opErr: context.Canceled, ctxErr: context.Canceled, askErr: errAsk}, outcomeCanceled},
		{"deadline", pairingResult{opErr: context.DeadlineExceeded, ctxErr: context.DeadlineExceeded}, outcomePlain},
		{"deadline with question", pairingResult{opErr: context.DeadlineExceeded, ctxErr: context.DeadlineExceeded, requested: true}, outcomeTimeout},
		{"failed operation", pairingResult{opErr: failed}, outcomePlain},
		{"failed operation after PIN", pairingResult{opErr: failed, requested: true, given: true}, outcomeRejected},
		{"failed operation, declined", pairingResult{opErr: failed, requested: true, askErr: errAsk}, outcomeAsk},
	}
	for _, test := range tests {
		checkPairError(t, test.name, test.input, test.want)
	}
}

func TestPairingStatusNames(t *testing.T) {
	if got := pairingFailed.String(); got != "Failed" {
		t.Errorf("got %q", got)
	}
	if got := pairingStatus(-1).String(); got != "status -1" {
		t.Errorf("got %q", got)
	}
}
