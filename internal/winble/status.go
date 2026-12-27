package winble

import (
	"errors"
	"fmt"
)

// The values of these types are the ones of the WinRT enumerations.

// gattStatus is GattCommunicationStatus.
type gattStatus int32

const (
	gattSuccess       gattStatus = 0
	gattUnreachable   gattStatus = 1
	gattProtocolError gattStatus = 2
	gattAccessDenied  gattStatus = 3
)

// gattError explains the result of a GATT operation. attCode is nil if Windows
// didn't report one.
func gattError(status gattStatus, attCode *uint8) error {
	switch status {
	case gattSuccess:
		return nil
	case gattUnreachable:
		return ErrUnreachable
	case gattProtocolError:
		if attCode != nil {
			return attError(*attCode, nil)
		}

		return errors.New("the node reported a protocol error")
	case gattAccessDenied:
		return fmt.Errorf("%w (GATT status AccessDenied)", ErrAccessDenied)
	default:
		return fmt.Errorf("GATT status %d", status)
	}
}

// gattDiscoveryError is gattError for listing services and characteristics, where
// a denial is not about the pairing.
func gattDiscoveryError(status gattStatus, attCode *uint8) error {
	if status == gattAccessDenied {
		return fmt.Errorf("%w (GATT status AccessDenied)", ErrServiceAccessDenied)
	}

	return gattError(status, attCode)
}

// unpairStatus is DeviceUnpairingResultStatus.
type unpairStatus int32

const (
	unpairUnpaired          unpairStatus = 0
	unpairAlreadyUnpaired   unpairStatus = 1
	unpairAlreadyInProgress unpairStatus = 2
	unpairAccessDenied      unpairStatus = 3
	unpairFailed            unpairStatus = 4
)

// unpairError explains the result of unpairing. Success is checked afterwards, so
// an unpairing which is already running is not an error.
func unpairError(status unpairStatus) error {
	switch status {
	case unpairUnpaired, unpairAlreadyUnpaired, unpairAlreadyInProgress:
		return nil
	case unpairAccessDenied:
		return errors.New("Windows doesn't allow removing the pairing") //nolint:staticcheck // Windows is a proper name.
	case unpairFailed:
		return errors.New("the old pairing could not be removed (status Failed)")
	default:
		return fmt.Errorf("the old pairing could not be removed (status %d)", status)
	}
}

// radioError is BluetoothError, which tells why scanning or a session stopped.
type radioError int32

const (
	radioSuccess          radioError = 0
	radioNotAvailable     radioError = 1
	radioDisabledByPolicy radioError = 5
	radioDisabledByUser   radioError = 7
)

var radioErrorNames = [...]string{
	"Success", "RadioNotAvailable", "ResourceInUse", "DeviceNotConnected", "OtherError",
	"DisabledByPolicy", "NotSupported", "DisabledByUser", "ConsentRequired", "TransportNotSupported",
}

func (e radioError) String() string {
	if e >= 0 && int(e) < len(radioErrorNames) {
		return radioErrorNames[e]
	}

	return fmt.Sprintf("error %d", int32(e))
}

func watcherError(code radioError) error {
	switch code {
	case radioSuccess:
		return errors.New("the search for devices stopped unexpectedly")
	case radioNotAvailable, radioDisabledByUser:
		return fmt.Errorf("%w (BluetoothError %s)", ErrAdapterOff, code)
	case radioDisabledByPolicy:
		return errors.New("Bluetooth is disabled by a Windows policy") //nolint:staticcheck // Bluetooth is a proper name.
	default:
		return fmt.Errorf("the search for devices failed (BluetoothError %s)", code)
	}
}
