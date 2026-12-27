package winble

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/saltosystems/winrt-go/windows/devices/bluetooth"
	"github.com/saltosystems/winrt-go/windows/devices/enumeration"
	"github.com/saltosystems/winrt-go/windows/foundation"
)

const (
	// nameTimeout is how long the search waits for the name after a first packet
	// without one.
	nameTimeout    = time.Second
	unpairInterval = 200 * time.Millisecond
)

// Device is a remote device. It holds no Windows objects.
type Device struct {
	address uint64
	// name is the advertised one, empty if the device wasn't searched for.
	name string
}

// FindDevice returns the device with the given address. A device which is neither
// paired nor connected must be heard advertising first. If it isn't before the
// deadline of ctx, the result is ErrDeviceNotFound.
func FindDevice(ctx context.Context, address string) (*Device, error) {
	value, err := parseAddress(address)
	if err != nil {
		return nil, err
	}
	device := &Device{address: value}
	if device.name, err = discover(ctx, formatAddress(value), device.State, Scan, nameTimeout); err != nil {
		return nil, err
	}

	return device, nil
}

// openDevice returns a new object for the device, which the caller closes with
// closeDevice. Pairing information isn't updated in an existing one.
func openDevice(ctx context.Context, address uint64) (*bluetooth.BluetoothLEDevice, error) {
	if err := ensureRuntime(); err != nil {
		return nil, err
	}
	result, err := awaitObject(ctx, "open the device", bluetooth.SignatureBluetoothLEDevice, func() (*foundation.IAsyncOperation, error) {
		return bluetooth.BluetoothLEDeviceFromBluetoothAddressAsync(address)
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		logger().Debug("Windows doesn't know the device", "operation", "FromBluetoothAddress")

		return nil, ErrDeviceNotFound
	}

	return (*bluetooth.BluetoothLEDevice)(result), nil
}

func closeDevice(device *bluetooth.BluetoothLEDevice) {
	_ = windowsError("close the device", device.Close())
	device.Release()
}

// pairingObjects are the objects of a device which deal with pairing.
type pairingObjects struct {
	device      *bluetooth.BluetoothLEDevice
	information *enumeration.DeviceInformation
	pairing     *enumeration.DeviceInformationPairing
}

func openPairing(ctx context.Context, address uint64) (*pairingObjects, error) {
	device, err := openDevice(ctx, address)
	if err != nil {
		return nil, err
	}
	objects := &pairingObjects{device: device}
	objects.information, err = device.GetDeviceInformation()
	if err == nil && objects.information != nil {
		objects.pairing, err = objects.information.GetPairing()
	}
	if err == nil && objects.pairing == nil {
		err = errors.New("Windows has no pairing information for the node") //nolint:staticcheck // Windows is a proper name.
	}
	if err != nil {
		objects.close()

		return nil, fmt.Errorf("read device information: %w", windowsError("read device information", err))
	}

	return objects, nil
}

func (o *pairingObjects) close() {
	if o.pairing != nil {
		o.pairing.Release()
	}
	if o.information != nil {
		o.information.Release()
	}
	closeDevice(o.device)
}

// State reads the current state of the device.
func (d *Device) State(ctx context.Context) (DeviceState, error) {
	objects, err := openPairing(ctx, d.address)
	if err != nil {
		return DeviceState{}, err
	}
	defer objects.close()

	status, err := objects.device.GetConnectionStatus()
	if err != nil {
		return DeviceState{}, windowsError("read the connection status", err)
	}
	paired, err := objects.pairing.GetIsPaired()
	if err != nil {
		return DeviceState{}, windowsError("read IsPaired", err)
	}
	name := d.name
	if name == "" {
		name, err = objects.information.GetName()
		_ = windowsError("read the device name", err)
	}

	return DeviceState{
		Name:      name,
		Connected: status == bluetooth.BluetoothConnectionStatusConnected,
		Paired:    paired,
	}, nil
}

// Forget removes the pairing and checks that it is really gone.
func (d *Device) Forget(ctx context.Context) error {
	if err := d.unpair(ctx); err != nil {
		return err
	}
	for {
		state, err := d.State(ctx)
		switch {
		case errors.Is(err, ErrDeviceNotFound) || err == nil && !state.Paired:
			return nil
		case errors.Is(err, context.DeadlineExceeded):
			return errors.New("the old pairing could not be removed")
		case err != nil:
			return err
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errors.New("the old pairing could not be removed")
			}

			return ctx.Err()
		case <-time.After(unpairInterval):
		}
	}
}

func (d *Device) unpair(ctx context.Context) error {
	objects, err := openPairing(ctx, d.address)
	if errors.Is(err, ErrDeviceNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer objects.close()

	result, err := awaitObject(ctx, "unpair", enumeration.SignatureDeviceUnpairingResult, objects.pairing.UnpairAsync)
	if err != nil {
		return fmt.Errorf("forget the pairing: %w", err)
	}
	if result == nil {
		return errors.New("forget the pairing: no result")
	}
	unpairing := (*enumeration.DeviceUnpairingResult)(result)
	defer unpairing.Release()

	status, err := unpairing.GetStatus()
	if err != nil {
		return fmt.Errorf("forget the pairing: %w", windowsError("read the unpairing status", err))
	}
	logger().Debug("unpairing finished", "status", status)

	return unpairError(unpairStatus(status))
}
