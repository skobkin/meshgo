package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bluez"
	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

func newBluezNode() *bluezfake.Node {
	return &bluezfake.Node{
		Address: bluetoothTestAddress,
		Name:    "Meshtastic_eeff",
		OnWrite: func(payload []byte) [][]byte { return [][]byte{append([]byte("re:"), payload...)} },
	}
}

func newBluezTransport(limits bluezLimits) *BluetoothTransport {
	tr := NewBluetoothTransport(bluetoothTestAddress, "")
	dialer, _ := tr.dialer.(*bluezDialer)
	dialer.limits = limits

	return tr
}

func TestBluezTransportExchangesData(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.Hidden = true
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}

	if err := tr.WriteFrame(t.Context(), []byte("want_config")); err != nil {
		t.Fatalf("write: %v", err)
	}
	expectFrames(t, tr, [][]byte{[]byte("re:want_config")})
	service.Queue(node, []byte("message"))
	expectFrames(t, tr, [][]byte{[]byte("message")})

	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if service.Flag(node, "Connected") {
		t.Fatal("the node is still connected after close")
	}
}

func TestBluezTransportReconnectsAfterDisconnect(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)

	for range 3 {
		if err := tr.Connect(t.Context()); err != nil {
			t.Fatalf("connect: %v", err)
		}
		service.Drop(node)
		if _, err := readBluetoothFrame(t, tr); !errors.Is(err, bluez.ErrDisconnected) {
			t.Fatalf("unexpected read error: %v", err)
		}
		_ = tr.Close()
	}
}

func TestBluezTransportConnectFailures(t *testing.T) {
	short := bluezLimits{find: 200 * time.Millisecond, connect: 200 * time.Millisecond, services: time.Second, access: time.Second}
	tests := []struct {
		name  string
		setup func(service *bluezfake.Service, node *bluezfake.Node)
		want  error
	}{
		{name: "not nearby", want: bluez.ErrDeviceNotFound, setup: func(_ *bluezfake.Service, n *bluezfake.Node) { n.Unreachable = true }},
		{name: "doesn't respond", setup: func(_ *bluezfake.Service, n *bluezfake.Node) { n.ConnectHangs = true }},
		{name: "access refused", want: bluez.ErrAccessDenied, setup: func(_ *bluezfake.Service, n *bluezfake.Node) { n.Refuse = true }},
		{name: "turned off", want: bluez.ErrAdapterOff, setup: func(s *bluezfake.Service, _ *bluezfake.Node) { s.SetPowered(false) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newBluezNode()
			tc.setup(service, node)
			service.AddNode(node)

			err := newBluezTransport(short).Connect(t.Context())
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			if service.Flag(node, "Connected") {
				t.Fatal("the node was left connected")
			}
		})
	}
}

func TestBluezTransportCloseWhileConnecting(t *testing.T) {
	service := bluezfake.Start(t)
	node := newBluezNode()
	node.ConnectHangs = true
	service.AddNode(node)
	tr := newBluezTransport(defaultBluezLimits)

	result := make(chan error, 1)
	go func() { result <- tr.Connect(context.Background()) }()
	waitUntil(t, "the connection attempt", func() bool { return service.Calls("Connect") > 0 })
	started := time.Now()
	_ = tr.Close()
	if err := <-result; !errors.Is(err, errBluetoothTransportClosed) {
		t.Fatalf("unexpected connect error: %v", err)
	}
	if elapsed := time.Since(started); elapsed > bluetoothCloseTimeout {
		t.Fatalf("close took %s", elapsed)
	}
}
