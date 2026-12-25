//go:build !linux

package transport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"tinygo.org/x/bluetooth"
)

const (
	defaultBluetoothReadBufferSize = 4096
	defaultBluetoothSubscribeWait  = 8 * time.Second
)

// tinygoBluetoothDialer connects to a node through tinygo.org/x/bluetooth.
type tinygoBluetoothDialer struct {
	address   string
	adapterID string
}

// newBluetoothDialer ignores the prompter: pairing is not implemented here.
func newBluetoothDialer(address, adapterID string, _ BluetoothPrompter) bluetoothDialer {
	return &tinygoBluetoothDialer{address: address, adapterID: adapterID}
}

func (d *tinygoBluetoothDialer) Dial(ctx context.Context) (bluetoothLink, error) {
	logger := transportLogger("bluetooth", "address", d.address, "adapter", d.adapterID)

	addr, err := parseBluetoothAddress(d.address)
	if err != nil {
		return nil, err
	}

	adapter := bluetoothutil.ResolveAdapter(d.adapterID)
	if err := bluetoothutil.EnableAdapter(adapter); err != nil {
		return nil, fmt.Errorf("enable bluetooth adapter: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	logger.Debug("connecting device")
	device, err := adapter.Connect(addr, bluetooth.ConnectionParams{})
	if err != nil {
		return nil, fmt.Errorf("connect bluetooth device %q: %w", d.address, err)
	}
	logger.Debug("device connected")

	link, err := newTinygoBluetoothLink(ctx, device)
	if err != nil {
		_ = device.Disconnect()

		return nil, err
	}

	return link, nil
}

// tinygoBluetoothLink is an open connection to the Meshtastic GATT service.
type tinygoBluetoothLink struct {
	device    bluetooth.Device
	toRadio   bluetooth.DeviceCharacteristic
	fromRadio bluetooth.DeviceCharacteristic
	fromNum   *bluetooth.DeviceCharacteristic

	notifications chan struct{}
}

func newTinygoBluetoothLink(ctx context.Context, device bluetooth.Device) (*tinygoBluetoothLink, error) {
	services, err := device.DiscoverServices([]bluetooth.UUID{bluetoothutil.MeshtasticServiceUUID()})
	if err != nil {
		return nil, fmt.Errorf("discover meshtastic service: %w", err)
	}
	if len(services) == 0 {
		return nil, errors.New("meshtastic BLE service is not available")
	}

	chars, err := services[0].DiscoverCharacteristics([]bluetooth.UUID{
		bluetoothutil.MeshtasticToRadioUUID(),
		bluetoothutil.MeshtasticFromRadioUUID(),
		bluetoothutil.MeshtasticFromNumUUID(),
	})
	if err != nil {
		return nil, fmt.Errorf("discover meshtastic characteristics: %w", err)
	}
	toRadioIdx, fromRadioIdx, fromNumIdx, err := resolveMeshtasticCharacteristicIndices(characteristicUUIDs(chars))
	if err != nil {
		return nil, err
	}

	link := &tinygoBluetoothLink{
		device:        device,
		toRadio:       chars[toRadioIdx],
		fromRadio:     chars[fromRadioIdx],
		fromNum:       &chars[fromNumIdx],
		notifications: make(chan struct{}, 1),
	}
	if err := enableBluetoothNotificationsWithTimeout(ctx, device, link.fromNum, func(_ []byte) {
		select {
		case link.notifications <- struct{}{}:
		default:
		}
	}, defaultBluetoothSubscribeWait); err != nil {
		return nil, fmt.Errorf("subscribe to FromNum notifications: %w", err)
	}

	return link, nil
}

func (l *tinygoBluetoothLink) Write(_ context.Context, payload []byte) error {
	// Nodes declare only writes with response, so a rejected write is reported.
	written, err := l.toRadio.Write(payload)
	if err != nil {
		return fmt.Errorf("write to ToRadio: %w", err)
	}
	if written != len(payload) {
		return fmt.Errorf("short write to ToRadio: wrote %d of %d", written, len(payload))
	}

	return nil
}

func (l *tinygoBluetoothLink) Read(_ context.Context) ([]byte, error) {
	payload, err := readBluetoothCharacteristic(l.fromRadio, defaultBluetoothReadBufferSize)
	if err != nil {
		return nil, fmt.Errorf("read FromRadio: %w", err)
	}

	return payload, nil
}

func (l *tinygoBluetoothLink) Notifications() <-chan struct{} {
	return l.notifications
}

// Done returns nil: tinygo doesn't report that the remote side disconnected.
func (l *tinygoBluetoothLink) Done() <-chan struct{} {
	return nil
}

func (l *tinygoBluetoothLink) Err() error {
	return nil
}

func (l *tinygoBluetoothLink) Close(_ context.Context) error {
	var closeErr error
	if err := l.fromNum.EnableNotifications(nil); err != nil {
		closeErr = errors.Join(closeErr, fmt.Errorf("disable FromNum notifications: %w", err))
	}
	if err := l.device.Disconnect(); err != nil {
		closeErr = errors.Join(closeErr, fmt.Errorf("disconnect bluetooth device: %w", err))
	}

	return closeErr
}

func readBluetoothCharacteristic(char bluetooth.DeviceCharacteristic, bufferSize int) ([]byte, error) {
	if bufferSize <= 0 {
		return nil, errors.New("buffer size must be positive")
	}

	buf := make([]byte, bufferSize)
	n, err := char.Read(buf)
	if err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, nil
	}
	if n > len(buf) {
		return nil, fmt.Errorf("payload length %d exceeds buffer size %d", n, len(buf))
	}

	payload := make([]byte, n)
	copy(payload, buf[:n])

	return payload, nil
}

func characteristicUUIDs(chars []bluetooth.DeviceCharacteristic) []bluetooth.UUID {
	uuids := make([]bluetooth.UUID, 0, len(chars))
	for _, char := range chars {
		uuids = append(uuids, char.UUID())
	}

	return uuids
}

func resolveMeshtasticCharacteristicIndices(uuids []bluetooth.UUID) (int, int, int, error) {
	toRadioUUID := bluetoothutil.MeshtasticToRadioUUID()
	fromRadioUUID := bluetoothutil.MeshtasticFromRadioUUID()
	fromNumUUID := bluetoothutil.MeshtasticFromNumUUID()

	toRadioIdx := -1
	fromRadioIdx := -1
	fromNumIdx := -1

	for idx, uuid := range uuids {
		switch uuid {
		case toRadioUUID:
			if toRadioIdx != -1 {
				return 0, 0, 0, fmt.Errorf("duplicate ToRadio characteristic %s", toRadioUUID.String())
			}
			toRadioIdx = idx
		case fromRadioUUID:
			if fromRadioIdx != -1 {
				return 0, 0, 0, fmt.Errorf("duplicate FromRadio characteristic %s", fromRadioUUID.String())
			}
			fromRadioIdx = idx
		case fromNumUUID:
			if fromNumIdx != -1 {
				return 0, 0, 0, fmt.Errorf("duplicate FromNum characteristic %s", fromNumUUID.String())
			}
			fromNumIdx = idx
		}
	}

	missing := make([]string, 0, 3)
	if toRadioIdx == -1 {
		missing = append(missing, "ToRadio")
	}
	if fromRadioIdx == -1 {
		missing = append(missing, "FromRadio")
	}
	if fromNumIdx == -1 {
		missing = append(missing, "FromNum")
	}
	if len(missing) > 0 {
		return 0, 0, 0, fmt.Errorf("meshtastic characteristic(s) not found: %s", strings.Join(missing, ", "))
	}

	return toRadioIdx, fromRadioIdx, fromNumIdx, nil
}

func enableBluetoothNotificationsWithTimeout(
	ctx context.Context,
	device bluetooth.Device,
	char *bluetooth.DeviceCharacteristic,
	callback func([]byte),
	wait time.Duration,
) error {
	if wait <= 0 {
		wait = defaultBluetoothSubscribeWait
	}

	done := make(chan error, 1)
	go func() {
		done <- char.EnableNotifications(callback)
	}()

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = device.Disconnect()
		select {
		case err := <-done:
			if err != nil {
				transportLogger("bluetooth").Debug("enable notifications aborted after cancel", "error", err)
			}
		case <-time.After(2 * time.Second):
		}

		return ctx.Err()
	case <-timer.C:
		_ = device.Disconnect()
		select {
		case err := <-done:
			if err != nil {
				return fmt.Errorf("timed out after %s (abort returned: %w)", wait, err)
			}
		case <-time.After(2 * time.Second):
		}

		return fmt.Errorf("timed out after %s", wait)
	}
}

func parseBluetoothAddress(address string) (bluetooth.Address, error) {
	mac, err := bluetooth.ParseMAC(strings.ToUpper(address))
	if err != nil {
		return bluetooth.Address{}, fmt.Errorf("invalid bluetooth address %q: %w", address, err)
	}

	return bluetooth.Address{MACAddress: bluetooth.MACAddress{MAC: mac}}, nil
}
