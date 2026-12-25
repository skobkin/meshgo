package bluetoothutil

import (
	"strings"

	"tinygo.org/x/bluetooth"
)

func StopScan(adapter *bluetooth.Adapter) error {
	err := adapter.StopScan()
	if err != nil && !IsBenignStopScanError(err) {
		return err
	}

	return nil
}

func NormalizeScanError(err error) error {
	if err == nil || IsBenignStopScanError(err) {
		return nil
	}

	return err
}

// IsScanInterruptedError tells whether the scan was ended by something else than
// StopScan. tinygo.org/x/bluetooth doesn't export the error.
func IsScanInterruptedError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "scan was stopped unexpectedly")
}

// IsAdapterOffError recognizes another error that tinygo.org/x/bluetooth doesn't
// export.
func IsAdapterOffError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "adaptor is not powered")
}
