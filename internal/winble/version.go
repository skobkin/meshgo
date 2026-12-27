package winble

import (
	"errors"
	"fmt"
)

// minimumBuild is Windows 10 version 1709, the first with
// BluetoothLEDevice.BluetoothDeviceId. winrt-go panics where it is missing.
const minimumBuild = 16299

// ErrUnsupportedWindows means that this Windows lacks what winble uses.
var ErrUnsupportedWindows = errors.New("Bluetooth needs Windows 10 version 1709 (build 16299) or later: update Windows") //nolint:staticcheck // Bluetooth is a proper name.

func checkBuild(build uint32) error {
	if build < minimumBuild {
		return fmt.Errorf("%w (this is build %d)", ErrUnsupportedWindows, build)
	}

	return nil
}
