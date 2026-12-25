package transport

import (
	"bytes"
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

// timedChunk is data which arrives at the given time after the port was made.
type timedChunk struct {
	at   time.Duration
	data []byte
}

// writeChunks delivers chunks to a socket.
func writeChunks(conn net.Conn, chunks []timedChunk) {
	started := time.Now()
	for _, chunk := range chunks {
		time.Sleep(chunk.at - time.Since(started))
		if _, err := conn.Write(chunk.data); err != nil {
			return
		}
	}
}

type timedSerialPort struct {
	serial.Port
	started time.Time
	chunks  []timedChunk
}

func (p *timedSerialPort) Read(buf []byte) (int, error) {
	if len(p.chunks) == 0 || time.Since(p.started) < p.chunks[0].at {
		time.Sleep(defaultSerialReadTimeout)

		return 0, nil
	}
	n := copy(buf, p.chunks[0].data)
	p.chunks[0].data = p.chunks[0].data[n:]
	if len(p.chunks[0].data) == 0 {
		p.chunks = p.chunks[1:]
	}

	return n, nil
}

var timedTransports = []struct {
	name string
	// open returns a transport which receives the chunks, and closes it.
	open func(t *testing.T, chunks []timedChunk) (Transport, func())
}{
	{name: "ip", open: func(_ *testing.T, chunks []timedChunk) (Transport, func()) {
		local, remote := net.Pipe()
		go writeChunks(remote, chunks)

		return &IPTransport{conn: local}, func() { _ = local.Close(); _ = remote.Close() }
	}},
	{name: "serial", open: func(_ *testing.T, chunks []timedChunk) (Transport, func()) {
		return &SerialTransport{port: &timedSerialPort{started: time.Now(), chunks: chunks}}, func() {}
	}},
}

func TestReadFrameFinishesAFrameAfterTheDeadline(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		chunks  []timedChunk
	}{
		{
			name:    "frame straddles the deadline",
			timeout: 10 * time.Second,
			chunks: []timedChunk{
				{at: 9 * time.Second, data: []byte{0x94}},
				{at: 11 * time.Second, data: []byte{0xC3, 0x00}},
				{at: 12 * time.Second, data: []byte{0x02, 0x01, 0x02}},
			},
		},
		{
			name:    "false start keeps the long deadline",
			timeout: 30 * time.Second,
			chunks: []timedChunk{
				{at: time.Second, data: []byte{0x94, 'x'}},
				{at: 20 * time.Second, data: []byte{0x94, 0xC3, 0x00, 0x02, 0x01, 0x02}},
			},
		},
	}
	for _, device := range timedTransports {
		for _, tc := range tests {
			t.Run(device.name+" "+tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					tr, closeDevice := device.open(t, tc.chunks)
					defer closeDevice()
					ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
					defer cancel()

					payload, err := tr.ReadFrame(ctx)
					if err != nil || !bytes.Equal(payload, []byte{0x01, 0x02}) {
						t.Fatalf("got %x, %v", payload, err)
					}
				})
			})
		}
	}
}

func TestReadFrameGivesUpAStalledFrame(t *testing.T) {
	for _, device := range timedTransports {
		t.Run(device.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tr, closeDevice := device.open(t, []timedChunk{{at: time.Second, data: []byte{0x94, 0xC3, 0x00}}})
				defer closeDevice()
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()

				started := time.Now()
				_, err := tr.ReadFrame(ctx)
				took := time.Since(started)
				if err == nil || errors.Is(err, ErrIdle) {
					t.Fatalf("got %v, want a real error", err)
				}
				if took < time.Second+frameReadTimeout || took > time.Second+frameReadTimeout+defaultSerialReadTimeout {
					t.Fatalf("gave up after %s", took)
				}
			})
		})
	}
}

func TestSerialCancellationEndsAStartedFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := &SerialTransport{port: &timedSerialPort{chunks: []timedChunk{{data: []byte{0x94, 0xC3}}}}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		time.AfterFunc(time.Second, cancel)

		started := time.Now()
		_, err := tr.ReadFrame(ctx)
		if !errors.Is(err, context.Canceled) || time.Since(started) > time.Second+defaultSerialReadTimeout {
			t.Fatalf("got %v after %s", err, time.Since(started))
		}
	})
}
