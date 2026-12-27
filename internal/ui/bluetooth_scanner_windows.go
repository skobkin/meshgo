package ui

import "github.com/skobkin/meshgo/internal/winble"

func newPlatformBluetoothScanner() BluetoothScanner {
	return newWinBLEBluetoothScanner(winble.Scan)
}
