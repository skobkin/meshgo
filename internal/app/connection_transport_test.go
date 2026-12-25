package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/transport"
)

func TestNewTransportForConnection(t *testing.T) {
	tests := []struct {
		name    string
		cfg     config.ConnectionConfig
		want    string
		wantErr bool
	}{
		{
			name: "ip",
			cfg: config.ConnectionConfig{
				Transport: config.TransportIP,
				Host:      "127.0.0.1",
			},
			want: "ip",
		},
		{
			name: "serial",
			cfg: config.ConnectionConfig{
				Transport:  config.TransportSerial,
				SerialPort: "/dev/ttyACM0",
				SerialBaud: 115200,
			},
			want: "serial",
		},
		{
			name: "bluetooth",
			cfg: config.ConnectionConfig{
				Transport:        config.TransportBluetooth,
				BluetoothAddress: "AA:BB:CC:DD:EE:FF",
			},
			want: "bluetooth",
		},
	}

	for _, tc := range tests {
		tr, err := NewTransportForConnection(tc.cfg)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}

			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if tr.Name() != tc.want {
			t.Fatalf("%s: expected transport %q, got %q", tc.name, tc.want, tr.Name())
		}
	}
}

func TestConnectionTransportApplySwitchesImplementation(t *testing.T) {
	initial := config.ConnectionConfig{
		Transport: config.TransportIP,
		Host:      "192.168.1.10",
	}
	connTr, err := NewConnectionTransport(initial)
	if err != nil {
		t.Fatalf("new connection transport: %v", err)
	}

	if connTr.Name() != "ip" {
		t.Fatalf("expected initial transport ip, got %q", connTr.Name())
	}

	next := config.ConnectionConfig{
		Transport:  config.TransportSerial,
		SerialPort: "COM3",
		SerialBaud: 115200,
	}
	if err := connTr.Apply(next); err != nil {
		t.Fatalf("apply serial config: %v", err)
	}
	if connTr.Name() != "serial" {
		t.Fatalf("expected switched transport serial, got %q", connTr.Name())
	}

	gotCfg := connTr.Config()
	if gotCfg.Transport != config.TransportSerial {
		t.Fatalf("expected serial config, got %q", gotCfg.Transport)
	}
}

func TestConnectionTransportApplyKeepsCurrentOnError(t *testing.T) {
	initial := config.ConnectionConfig{
		Transport: config.TransportIP,
		Host:      "192.168.1.10",
	}
	connTr, err := NewConnectionTransport(initial)
	if err != nil {
		t.Fatalf("new connection transport: %v", err)
	}

	err = connTr.Apply(config.ConnectionConfig{
		Transport: config.TransportType("usb"),
	})
	if err == nil {
		t.Fatalf("expected apply error for unknown transport")
	}
	if connTr.Name() != "ip" {
		t.Fatalf("expected transport to remain ip after failed apply, got %q", connTr.Name())
	}
}

func TestConnectionTransportImplementsTransportInterface(t *testing.T) {
	initial := config.ConnectionConfig{
		Transport: config.TransportIP,
		Host:      "192.168.1.10",
	}
	connTr, err := NewConnectionTransport(initial)
	if err != nil {
		t.Fatalf("new connection transport: %v", err)
	}

	var _ transport.Transport = connTr
}

func TestConnectionTransportStatusTarget(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.ConnectionConfig
		want string
	}{
		{
			name: "ip",
			cfg: config.ConnectionConfig{
				Transport: config.TransportIP,
				Host:      "192.168.1.10",
			},
			want: "192.168.1.10:4403",
		},
		{
			name: "serial",
			cfg: config.ConnectionConfig{
				Transport:  config.TransportSerial,
				SerialPort: "/dev/ttyACM0",
				SerialBaud: 115200,
			},
			want: "/dev/ttyACM0",
		},
		{
			name: "bluetooth",
			cfg: config.ConnectionConfig{
				Transport:        config.TransportBluetooth,
				BluetoothAddress: "AA:BB:CC:DD:EE:FF",
			},
			want: "AA:BB:CC:DD:EE:FF",
		},
		{
			name: "bluetooth with a name",
			cfg: config.ConnectionConfig{
				Transport:        config.TransportBluetooth,
				BluetoothAddress: "AA:BB:CC:DD:EE:FF",
				BluetoothName:    "Meshtastic_1a2b",
			},
			want: "Meshtastic_1a2b",
		},
	}

	for _, tc := range tests {
		connTr, err := NewConnectionTransport(tc.cfg)
		if err != nil {
			t.Fatalf("%s: new connection transport: %v", tc.name, err)
		}
		if got := connTr.StatusTarget(); got != tc.want {
			t.Fatalf("%s: expected status target %q, got %q", tc.name, tc.want, got)
		}
	}
}

// replacedTransport is swapped out by a settings change while it connects.
type replacedTransport struct {
	transport.Transport
	onConnect func()
	closes    int
}

func (r *replacedTransport) Connect(context.Context) error {
	r.onConnect()

	return nil
}

func (r *replacedTransport) Close() error {
	r.closes++

	return nil
}

func TestConnectionTransportClosesTransportReplacedWhileConnecting(t *testing.T) {
	old := &replacedTransport{}
	tr := &SwitchableTransport{transport: old}
	old.onConnect = func() {
		if err := tr.Apply(config.ConnectionConfig{Transport: config.TransportIP, Host: "192.0.2.1"}); err != nil {
			t.Fatalf("apply: %v", err)
		}
		old.closes = 0
	}
	if err := tr.Connect(t.Context()); !errors.Is(err, transport.ErrReplaced) {
		t.Fatalf("unexpected error for a replaced transport: %v", err)
	}
	if old.closes != 1 {
		t.Fatalf("replaced transport closed %d times after connecting, want 1", old.closes)
	}
}

// slowTransport takes time to close.
type slowTransport struct {
	transport.Transport
	closing chan struct{}
	release chan struct{}
}

func (s *slowTransport) Close() error {
	close(s.closing)
	<-s.release

	return nil
}

func TestConnectionTransportConnectsAfterThePreviousIsClosed(t *testing.T) {
	old := &slowTransport{closing: make(chan struct{}), release: make(chan struct{})}
	tr := &SwitchableTransport{transport: old}
	applied := make(chan error, 1)
	go func() { applied <- tr.Apply(config.ConnectionConfig{Transport: config.TransportIP}) }()
	<-old.closing

	// The new transport has no host, so connecting fails right away.
	connected := make(chan error, 1)
	go func() { connected <- tr.Connect(t.Context()) }()
	select {
	case <-connected:
		t.Fatal("connected before the previous transport was closed")
	case <-time.After(50 * time.Millisecond):
	}
	close(old.release)
	if err := <-applied; err != nil {
		t.Fatal(err)
	}
	if err := <-connected; err == nil {
		t.Fatal("expected an error without a host")
	}
}

func TestConnectionTransportCloseWaitsForApply(t *testing.T) {
	old := &slowTransport{closing: make(chan struct{}), release: make(chan struct{})}
	tr := &SwitchableTransport{transport: old}
	applied := make(chan error, 1)
	go func() { applied <- tr.Apply(config.ConnectionConfig{Transport: config.TransportIP}) }()
	<-old.closing

	closed := make(chan error, 1)
	go func() { closed <- tr.Close() }()
	select {
	case <-closed:
		t.Fatal("closed while the previous transport was still connected")
	case <-time.After(50 * time.Millisecond):
	}
	close(old.release)
	if err := <-applied; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}
