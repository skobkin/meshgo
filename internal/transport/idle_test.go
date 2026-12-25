package transport

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"go.bug.st/serial"
)

var idleCases = []struct {
	name     string
	received []byte
	wantIdle bool
}{
	{name: "nothing", wantIdle: true},
	{name: "text log only", received: []byte("INFO booting\r\n"), wantIdle: true},
	{name: "broken header then text", received: []byte{0x94, 'x', 'y'}, wantIdle: true},
	{name: "first header byte", received: []byte{0x94}},
	{name: "header only", received: []byte{0x94, 0xC3}},
	{name: "partial length", received: []byte{0x94, 0xC3, 0x00}},
	{name: "partial payload", received: []byte{0x94, 0xC3, 0x00, 0x04, 0x01}},
}

func TestIPReadFrameTellsIdleFromAPartialFrame(t *testing.T) {
	for _, tc := range idleCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				local, remote := net.Pipe()
				defer func() { _ = local.Close(); _ = remote.Close() }()
				tr := &IPTransport{conn: local}
				go func() { _, _ = remote.Write(tc.received) }()

				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				_, err := tr.ReadFrame(ctx)
				if err == nil || errors.Is(err, ErrIdle) != tc.wantIdle {
					t.Fatalf("got %v, want idle %t", err, tc.wantIdle)
				}
			})
		})
	}
}

// quietSerialPort returns the given bytes and then times out like a real port
// with a read timeout.
type quietSerialPort struct {
	serial.Port
	received []byte
}

func (p *quietSerialPort) Read(buf []byte) (int, error) {
	if len(p.received) == 0 {
		time.Sleep(defaultSerialReadTimeout)

		return 0, nil
	}
	n := copy(buf, p.received)
	p.received = p.received[n:]

	return n, nil
}

func TestSerialReadFrameTellsIdleFromAPartialFrame(t *testing.T) {
	for _, tc := range idleCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr := &SerialTransport{port: &quietSerialPort{received: tc.received}}

				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				_, err := tr.ReadFrame(ctx)
				if err == nil || errors.Is(err, ErrIdle) != tc.wantIdle {
					t.Fatalf("got %v, want idle %t", err, tc.wantIdle)
				}
			})
		})
	}
}

func TestReadFrameCancellationIsNotIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	tr := &SerialTransport{port: &quietSerialPort{}}
	if _, err := tr.ReadFrame(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrIdle) {
		t.Fatalf("serial: got %v", err)
	}
	bt := connectFakeNode(t, newFakeBluetoothNode())
	if _, err := bt.ReadFrame(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrIdle) {
		t.Fatalf("bluetooth: got %v", err)
	}
}

func TestBluetoothReadFrameTimeoutIsIdle(t *testing.T) {
	bt := connectFakeNode(t, newFakeBluetoothNode())
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	if _, err := bt.ReadFrame(ctx); !errors.Is(err, ErrIdle) {
		t.Fatalf("got %v, want idle", err)
	}
}
