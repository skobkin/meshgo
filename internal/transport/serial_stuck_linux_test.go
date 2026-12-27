package transport

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A real port: a pseudo terminal whose other end reads nothing.
func TestSerialWriteOnAPortWhichTakesNothing(t *testing.T) {
	master, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo terminals: %v", err)
	}
	// Closing it is what ends the writes which are still stuck.
	defer func() { _ = unix.Close(master) }()
	if err := unix.IoctlSetPointerInt(master, unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("unlock pseudo terminal: %v", err)
	}
	number, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
	if err != nil {
		t.Skipf("pseudo terminal number: %v", err)
	}
	tr := NewSerialTransport(fmt.Sprintf("/dev/pts/%d", number), 115200)
	write := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()

		return tr.WriteFrame(ctx, make([]byte, 400))
	}

	// The second time shows that the stuck write of the first doesn't hold up a
	// new connection to the same port.
	for attempt := 1; attempt <= 2; attempt++ {
		if err := tr.Connect(t.Context()); err != nil {
			t.Fatalf("connect %d: %v", attempt, err)
		}
		for range 1000 {
			if err = write(); err != nil {
				break
			}
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("connection %d: write: %v", attempt, err)
		}
		if err := tr.Close(); err != nil {
			t.Fatalf("close %d: %v", attempt, err)
		}
	}
}
