package transport

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.bug.st/serial"
)

// stuckPort takes no data: Write blocks until release is closed, also after
// Close, as a serial port does on Linux.
type stuckPort struct {
	serial.Port
	release chan struct{}
	writes  atomic.Int32
}

func (p *stuckPort) Write(buf []byte) (int, error) {
	p.writes.Add(1)
	<-p.release

	return len(buf), nil
}

func (p *stuckPort) Close() error { return nil }

func TestSerialWriteDoesNotHangOnAStuckPort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := &stuckPort{release: make(chan struct{})}
		tr := &SerialTransport{port: port}
		write := func(timeout time.Duration) <-chan error {
			done := make(chan error, 1)
			go func() {
				ctx, cancel := context.WithTimeout(t.Context(), timeout)
				defer cancel()
				done <- tr.WriteFrame(ctx, []byte("demo"))
			}()

			return done
		}

		if err := <-write(time.Second); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stuck write: %v", err)
		}
		// Nothing may get mixed with the frame which is still going out.
		if err := <-write(time.Second); !errors.Is(err, context.DeadlineExceeded) || port.writes.Load() != 1 {
			t.Fatalf("write behind a stuck one: %v, %d writes to the port", err, port.writes.Load())
		}
		waiting := write(time.Hour)
		synctest.Wait()
		started := time.Now()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := <-waiting; !errors.Is(err, errSerialClosed) || !time.Now().Equal(started) {
			t.Fatalf("write which waited: %v", err)
		}

		// Another port of the same transport is not held up.
		next := &stuckPort{release: make(chan struct{})}
		close(next.release)
		tr.mu.Lock()
		tr.port = next
		tr.mu.Unlock()
		if err := <-write(time.Second); err != nil || next.writes.Load() != 1 {
			t.Fatalf("write to the next port: %v", err)
		}
		close(port.release)
	})
}

func TestSerialCloseEndsARunningWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := &stuckPort{release: make(chan struct{})}
		tr := &SerialTransport{port: port}
		done := make(chan error, 1)
		go func() { done <- tr.WriteFrame(context.Background(), []byte("demo")) }()
		synctest.Wait()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := <-done; !errors.Is(err, errSerialClosed) {
			t.Fatalf("running write: %v", err)
		}
		close(port.release)
	})
}

// slowPort takes two bytes at a time, each time once step allows it.
type slowPort struct {
	serial.Port
	step  chan struct{}
	calls atomic.Int32
}

func (p *slowPort) Write([]byte) (int, error) {
	p.calls.Add(1)
	<-p.step

	return 2, nil
}

func (p *slowPort) Close() error { return nil }

// The descriptor may be reused after Close, so the rest of a frame must not be
// written to it.
func TestSerialCloseStopsAPartlyWrittenFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := &slowPort{step: make(chan struct{})}
		tr := &SerialTransport{port: port}
		done := make(chan error, 1)
		go func() { done <- tr.WriteFrame(context.Background(), []byte("demo")) }()
		synctest.Wait()
		if err := tr.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := <-done; !errors.Is(err, errSerialClosed) {
			t.Fatalf("running write: %v", err)
		}
		close(port.step)
		synctest.Wait()
		if got := port.calls.Load(); got != 1 {
			t.Fatalf("%d writes to a closed port", got)
		}
	})
}
