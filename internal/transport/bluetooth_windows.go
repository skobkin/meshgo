package transport

import (
	"context"

	"github.com/skobkin/meshgo/internal/winble"
)

func newBluetoothDialer(address, adapterID string, prompter BluetoothPrompter) bluetoothDialer {
	return newWinbleDialer(address, adapterID, prompter, findWinbleNode)
}

func findWinbleNode(ctx context.Context, address string) (winbleNode, error) {
	device, err := winble.FindDevice(ctx, address)
	if err != nil {
		return nil, err
	}

	return windowsNode{device}, nil
}

type windowsNode struct {
	*winble.Device
}

func (n windowsNode) State(ctx context.Context) (bluetoothDeviceState, error) {
	state, err := n.Device.State(ctx)
	if err != nil {
		return bluetoothDeviceState{}, err
	}

	return bluetoothDeviceState{Name: state.Name, Paired: state.Paired, Connected: state.Connected}, nil
}

func (n windowsNode) Connect(ctx context.Context) (winbleConnection, error) {
	connection, err := n.Device.Connect(ctx)
	if err != nil {
		return nil, err
	}

	return windowsConnection{connection}, nil
}

type windowsConnection struct {
	*winble.Connection
}

func (c windowsConnection) Characteristics(
	ctx context.Context, service string, uuids ...string,
) ([]winbleCharacteristic, error) {
	found, err := c.Connection.Characteristics(ctx, service, uuids...)
	if err != nil {
		return nil, err
	}
	chars := make([]winbleCharacteristic, len(found))
	for i, char := range found {
		chars[i] = char
	}

	return chars, nil
}
