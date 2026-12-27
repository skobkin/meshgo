package winble

import (
	"context"
	"fmt"
	"unsafe"

	"github.com/saltosystems/winrt-go/windows/devices/bluetooth/advertisement"
)

// scanQueue is how many advertisements may wait for the callback.
const scanQueue = 256

// Scan calls callback for every advertisement heard until ctx ends, and returns
// the error of ctx. The callback runs on the calling goroutine.
func Scan(ctx context.Context, callback func(Advertisement)) error {
	if err := ensureRuntime(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	watcher, err := advertisement.NewBluetoothLEAdvertisementWatcher()
	if err != nil {
		return windowsError("create the watcher", err)
	}
	defer watcher.Release()
	if err := watcher.SetScanningMode(advertisement.BluetoothLEScanningModeActive); err != nil {
		return windowsError("set the scanning mode", err)
	}

	heard := make(chan Advertisement, scanQueue)
	stopped := make(chan error, 1)

	received := newEventHandler(
		eventIID(
			advertisement.SignatureBluetoothLEAdvertisementWatcher,
			advertisement.SignatureBluetoothLEAdvertisementReceivedEventArgs,
		),
		func(_, args unsafe.Pointer) {
			value, ok := readAdvertisement((*advertisement.BluetoothLEAdvertisementReceivedEventArgs)(args))
			if !ok {
				return
			}
			select {
			case heard <- value:
			default: // Devices repeat their advertisements.
			}
		},
	)
	removeReceived, err := advertisementReceivedEvent.subscribe(watcher, received)
	if err != nil {
		return err
	}
	defer removeReceived()

	aborted := newEventHandler(
		eventIID(
			advertisement.SignatureBluetoothLEAdvertisementWatcher,
			advertisement.SignatureBluetoothLEAdvertisementWatcherStoppedEventArgs,
		),
		func(_, args unsafe.Pointer) {
			code, err := (*advertisement.BluetoothLEAdvertisementWatcherStoppedEventArgs)(args).GetError()
			var reason error
			if err != nil {
				reason = fmt.Errorf("the search for devices was stopped: %w", windowsError("read why the search stopped", err))
			} else {
				logger().Debug("advertisement watcher stopped", "bluetooth_error", radioError(code).String())
				reason = watcherError(radioError(code))
			}
			select {
			case stopped <- reason:
			default:
			}
		},
	)
	removeAborted, err := watcherStoppedEvent.subscribe(watcher, aborted)
	if err != nil {
		return err
	}
	defer removeAborted()

	if err := watcher.Start(); err != nil {
		return fmt.Errorf("search for devices: %w", windowsError("start the watcher", err))
	}
	logger().Debug("scan started")
	defer func() {
		_ = windowsError("stop the watcher", watcher.Stop())
		logger().Debug("scan stopped")
	}()

	cache := advertisementCache{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-stopped:
			return err
		case value := <-heard:
			if ctx.Err() == nil {
				callback(cache.merge(value))
			}
		}
	}
}

// readAdvertisement copies what args hold, which are valid only in the handler.
func readAdvertisement(args *advertisement.BluetoothLEAdvertisementReceivedEventArgs) (Advertisement, bool) {
	address, err := args.GetBluetoothAddress()
	if err != nil {
		return Advertisement{}, false
	}
	result := Advertisement{Address: formatAddress(address)}
	if rssi, err := args.GetRawSignalStrengthInDBm(); err == nil {
		result.RSSI = int(rssi)
	}

	content, err := args.GetAdvertisement()
	if err != nil || content == nil {
		return result, true
	}
	defer content.Release()
	result.Name, _ = content.GetLocalName()

	services, err := content.GetServiceUuids()
	if err != nil || services == nil {
		return result, true
	}
	defer services.Release()
	size, err := services.GetSize()
	if err != nil {
		return result, true
	}
	for i := range size {
		if value, err := guidVectorAt(services, i); err == nil {
			result.Services = append(result.Services, uuidText(value))
		}
	}

	return result, true
}
