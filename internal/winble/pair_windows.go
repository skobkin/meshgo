package winble

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"github.com/saltosystems/winrt-go/windows/devices/enumeration"
	"github.com/saltosystems/winrt-go/windows/foundation"
)

const (
	// passkeyTimeout is how long the node accepts the PIN after it was asked for.
	// The pairing flow in internal/transport has its own of the same value.
	passkeyTimeout = 30 * time.Second
	// abandonedTimeout is how long the objects of a pairing are kept for an
	// operation which ignores being canceled.
	abandonedTimeout = 2 * time.Minute
)

// Pair pairs with the device. An error returned by ask is returned unchanged,
// unless it is a context error.
func (d *Device) Pair(ctx context.Context, ask PasskeyFunc) error {
	objects, err := openPairing(ctx, d.address)
	if err != nil {
		return &PairingNotStartedError{Err: err}
	}
	custom, err := objects.pairing.GetCustom()
	if err == nil && custom == nil {
		err = errors.New("no custom pairing")
	}
	if err != nil {
		objects.close()

		return fmt.Errorf("pair with the node: %w", windowsError("get custom pairing", err))
	}

	paired, err := objects.pairing.GetIsPaired()
	_ = windowsError("read IsPaired", err)
	canPair, err := objects.pairing.GetCanPair()
	_ = windowsError("read CanPair", err)
	logger().Debug("pairing", "is_paired", paired, "can_pair", canPair)

	attempt := newPairingAttempt(ctx, ask, passkeyTimeout)
	// The handler must not use custom, which may be released when it runs.
	handler := newEventHandler(
		eventIID(
			enumeration.SignatureDeviceInformationCustomPairing,
			enumeration.SignatureDevicePairingRequestedEventArgs,
		),
		func(_, args unsafe.Pointer) {
			handlePairingRequest((*enumeration.DevicePairingRequestedEventArgs)(args), attempt)
		},
	)
	remove, err := pairingRequestedEvent.subscribe(custom, handler)
	if err != nil {
		attempt.end()
		custom.Release()
		objects.close()

		return fmt.Errorf("pair with the node: %w", err)
	}
	release := func() {
		remove()
		custom.Release()
		objects.close()
	}

	result, running := pairOnce(ctx, custom, enumeration.DevicePairingProtectionLevelEncryptionAndAuthentication)
	// A node without a PIN can't authenticate.
	requested, _, _ := attempt.outcome()
	if running == nil && !requested && result.opErr == nil && result.status == pairingProtectionLevelNotMet {
		logger().Info("pairing again with encryption only, without authentication")
		result, running = pairOnce(ctx, custom, enumeration.DevicePairingProtectionLevelEncryption)
	}
	// Read before ending the question, which would add an error of its own.
	result.requested, result.given, result.askErr = attempt.outcome()
	result.ctxErr = ctx.Err()
	attempt.end()

	if running == nil {
		release()
	} else {
		// The operation is still running. Its objects are released when it ends, and
		// until then the handler declines every request.
		go func() {
			select {
			case <-running.ended:
				logger().Debug("abandoned pairing ended")
			case <-time.After(abandonedTimeout):
				logger().Debug("abandoned pairing didn't end", "after", abandonedTimeout)
			}
			running.operation.Release()
			release()
		}()
	}

	return pairError(result)
}

// runningPairing is an operation which didn't end in time.
type runningPairing struct {
	operation *foundation.IAsyncOperation
	ended     <-chan struct{}
}

// pairOnce runs one pairing operation. running is not nil if it was abandoned.
func pairOnce(
	ctx context.Context,
	custom *enumeration.DeviceInformationCustomPairing,
	level enumeration.DevicePairingProtectionLevel,
) (result pairingResult, running *runningPairing) {
	if err := contextError(ctx); err != nil {
		return pairingResult{opErr: err}, nil
	}
	logger().Debug("pairing started", "protection_level", level)
	operation, err := custom.PairWithProtectionLevelAsync(
		enumeration.DevicePairingKindsConfirmOnly|enumeration.DevicePairingKindsProvidePin, level,
	)
	if err != nil {
		return pairingResult{opErr: windowsError("pair", err)}, nil
	}
	ended, err := startOperation("pair", operation, enumeration.SignatureDevicePairingResult)
	if err != nil {
		operation.Release()

		return pairingResult{opErr: err}, nil
	}
	over, err := waitOperation(ctx, "pair", operation, ended)
	if !over {
		return pairingResult{opErr: err}, &runningPairing{operation: operation, ended: ended.done}
	}
	defer operation.Release()
	if err != nil {
		return pairingResult{opErr: err}, nil
	}

	status, err := pairingOperationStatus(operation, level)
	if err != nil {
		return pairingResult{opErr: err}, nil
	}

	return pairingResult{status: status}, nil
}

func pairingOperationStatus(
	operation *foundation.IAsyncOperation, level enumeration.DevicePairingProtectionLevel,
) (pairingStatus, error) {
	if err := operationError("pair", operation); err != nil {
		return 0, err
	}
	pointer, err := operation.GetResults()
	if err != nil {
		return 0, windowsError("pair", err)
	}
	if pointer == nil {
		return 0, errors.New("no result of pairing")
	}
	result := (*enumeration.DevicePairingResult)(pointer)
	defer result.Release()

	status, err := result.GetStatus()
	if err != nil {
		return 0, windowsError("read the pairing status", err)
	}
	used, _ := result.GetProtectionLevelUsed()
	logger().Debug("pairing finished",
		"status", pairingStatus(status).String(), "protection_level", level, "protection_level_used", used)

	return pairingStatus(status), nil
}

// handlePairingRequest answers a request. args are valid only until it returns,
// unless a reference is added.
func handlePairingRequest(args *enumeration.DevicePairingRequestedEventArgs, attempt *pairingAttempt) {
	kind, err := args.GetPairingKind()
	if err != nil {
		_ = windowsError("read the pairing kind", err)

		return
	}
	logger().Debug("pairing requested", "kind", kind)

	switch kind {
	case enumeration.DevicePairingKindsConfirmOnly:
		if attempt.ended() {
			logger().Debug("pairing request declined after the end")

			return
		}
		if err := args.Accept(); err != nil {
			_ = windowsError("accept the pairing", err)

			return
		}
		logger().Debug("pairing confirmed")
	case enumeration.DevicePairingKindsProvidePin:
		// The deferral lets the answer come after the handler has returned.
		deferral, err := args.GetDeferral()
		if err != nil || deferral == nil {
			logger().Debug("no deferral for the pairing request")
			_ = windowsError("get the deferral", err)

			return
		}
		args.AddRef()
		attempt.requestPIN(func(pin string, ok bool) {
			defer args.Release()
			defer deferral.Release()
			// The PIN itself is never logged.
			logger().Debug("answering the pairing request", "pin_given", ok)
			if ok {
				if err := args.AcceptWithPin(pin); err != nil {
					_ = windowsError("AcceptWithPin", err)
				} else {
					logger().Debug("PIN sent")
				}
			}
			// Completing without accepting declines the pairing.
			if err := deferral.Complete(); err != nil {
				_ = windowsError("complete the pairing request", err)
			} else {
				logger().Debug("pairing request completed")
			}
		})
	}
}
