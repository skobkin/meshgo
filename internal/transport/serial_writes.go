package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"go.bug.st/serial"
)

const (
	// serialStopLimit bounds how long Close waits for a running write to end.
	serialStopLimit = time.Second
	// serialStopRetry is how often the write is aborted until then: an abort
	// may come just before the write is issued, and miss it.
	serialStopRetry = 10 * time.Millisecond
)

var errSerialClosed = errors.New("serial port was closed")

// serialOutput is where the frames of one connection are written.
type serialOutput interface {
	io.WriteCloser
	// check reports why a running write couldn't be aborted.
	check() error
	// abort makes a running write return.
	abort() error
}

// portOutput writes through the port of the library.
type portOutput struct{ serial.Port }

func (portOutput) check() error { return nil }

// abort discards the pending output, which on Windows also ends the write.
func (o portOutput) abort() error { return o.ResetOutputBuffer() }

// Close leaves the port to its owner.
func (portOutput) Close() error { return nil }

// serialWrites orders the writes to one opened port. A write to a port which
// takes no data blocks, so callers give up on it. It keeps the turn, so that
// nothing gets mixed with its frame, until it finishes or the port is closed.
type serialWrites struct {
	out    serialOutput
	turn   chan struct{}
	closed chan struct{}

	mu sync.Mutex
	// ended is closed when the latest writer has returned.
	ended chan struct{}
	// Frames are numbered from one. sent is the latest one reported as sent,
	// failed the latest one reported as failed of which the port took
	// something, or whose write was stuck when the port was closed.
	frames, sent, failed uint64
}

// serialFrame is one frame's write. Its outcome is settled once, under
// serialWrites.mu, by the writer or by the caller giving up on it.
type serialFrame struct {
	number uint64
	// ended is closed when the writer has returned.
	ended   chan struct{}
	settled bool
	err     error
}

func newSerialWrites(out serialOutput) *serialWrites {
	return &serialWrites{out: out, turn: make(chan struct{}, 1), closed: make(chan struct{})}
}

// write returns when the frame is written, ctx ends or the port is closed,
// even if the port still holds on to the frame.
func (w *serialWrites) write(ctx context.Context, frame []byte) error {
	select {
	case w.turn <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("wait for an earlier write: %w", ctx.Err())
	case <-w.closed:
		return errSerialClosed
	}
	f := w.begin()
	if f == nil {
		<-w.turn

		return errSerialClosed
	}
	go w.run(ctx, frame, f)
	var cause error
	select {
	case <-f.ended:
	case <-ctx.Done():
		cause = ctx.Err()
	case <-w.closed:
		cause = errSerialClosed
	}

	return w.settle(f, cause)
}

// begin registers a writer, unless the port is closed.
func (w *serialWrites) begin() *serialFrame {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.isClosed() {
		return nil
	}
	w.ended = make(chan struct{})
	w.frames++

	return &serialFrame{number: w.frames, ended: w.ended}
}

func (w *serialWrites) run(ctx context.Context, frame []byte, f *serialFrame) {
	out := &writerUntil{Writer: w.out, closed: w.closed}
	written, err := writeFull(ctx, out, frame)
	w.finish(f, written, out.called, err)
	<-w.turn
	close(f.ended)
}

// finish settles a frame by what the port took of it, unless its caller has
// given up on it, and records what Close needs to know. called tells whether the
// port's Write was called for the frame.
func (w *serialWrites) finish(f *serialFrame, written int, called bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	closed := w.isClosed()
	if !f.settled {
		f.settled, f.err = true, err
		if closed {
			f.err = errSerialClosed
		}
	}
	if f.err == nil {
		w.sent = f.number

		return
	}
	// Or Close may have found the frame before it got to the port.
	stuck := closed && written == 0 && called
	if written > 0 || stuck {
		w.failed = f.number
	}
}

// settle returns what the caller is to be told. If the writer hasn't settled the
// frame yet, the caller gives up on it for cause.
func (w *serialWrites) settle(f *serialFrame, cause error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !f.settled {
		f.settled, f.err = true, cause
	}

	return f.err
}

func (w *serialWrites) isClosed() bool {
	select {
	case <-w.closed:
		return true
	default:
		return false
	}
}

// close stops the writing and waits for the writer to return. It reports whether
// the pending output is to be discarded: it may hold a frame which was reported
// as failed, with none reported as sent after it. If a later frame was sent, the
// output is kept for it, even with the end of a failed one in it. It fails if the
// writer didn't return in time.
func (w *serialWrites) close() (bool, error) {
	w.mu.Lock()
	close(w.closed)
	ended := w.ended
	w.mu.Unlock()

	if ended == nil {
		return false, nil
	}
	// A write which isn't stuck ends by itself in this time, and an abort on
	// Windows discards the output. This spares the frames before it only if the
	// running one takes nothing from the port: one which the port takes, in
	// part or whole, is reported as failed and makes Close discard the output.
	select {
	case <-ended:
	case <-time.After(serialStopRetry):
		if err := abortUntil(ended, w.out.abort, serialStopRetry, serialStopLimit); err != nil {
			return true, err
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.failed > w.sent, nil
}

// abortUntil calls abort every interval until ended is closed, for at most
// limit. It does nothing if ended is closed already.
func abortUntil(ended <-chan struct{}, abort func() error, interval, limit time.Duration) error {
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	retry := time.NewTicker(interval)
	defer retry.Stop()

	var abortErr error
	for {
		select {
		case <-ended:
			return nil
		default:
		}
		abortErr = abort()
		select {
		case <-ended:
			return nil
		case <-retry.C:
		case <-timeout.C:
			return errors.Join(fmt.Errorf("write did not end within %v", limit), abortErr)
		}
	}
}

// writerUntil stops writing once closed is closed.
type writerUntil struct {
	io.Writer
	closed <-chan struct{}
	// called is set once Writer.Write has been called.
	called bool
}

func (w *writerUntil) Write(p []byte) (int, error) {
	select {
	case <-w.closed:
		return 0, errSerialClosed
	default:
		w.called = true

		return w.Writer.Write(p)
	}
}

func writeFull(ctx context.Context, w io.Writer, buf []byte) (int, error) {
	written := 0
	for written < len(buf) {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		n, err := w.Write(buf[written:])
		written += n
		if err != nil {
			return written, err
		}
	}

	return written, nil
}
