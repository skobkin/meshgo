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

const defaultSerialReadTimeout = 300 * time.Millisecond

// SerialTransport sends and receives framed traffic over a serial port.
type SerialTransport struct {
	portName string
	baudRate int

	mu   sync.Mutex
	port serial.Port
	// writes belongs to port, and is replaced with it.
	writes *serialWrites
}

// serialWrites orders the writes to one opened port. A write to a port which
// takes no data blocks, and closing the port doesn't wake it, so callers give up
// on it instead. It keeps the turn, so that nothing gets mixed with its frame.
type serialWrites struct {
	turn   chan struct{}
	closed chan struct{}
}

func newSerialWrites() *serialWrites {
	return &serialWrites{turn: make(chan struct{}, 1), closed: make(chan struct{})}
}

var errSerialClosed = errors.New("serial port was closed")

func NewSerialTransport(portName string, baudRate int) *SerialTransport {
	return &SerialTransport{
		portName: portName,
		baudRate: baudRate,
	}
}

func (t *SerialTransport) Name() string {
	return "serial"
}

func (t *SerialTransport) SetConfig(portName string, baudRate int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.portName = portName
	t.baudRate = baudRate
}

func (t *SerialTransport) PortName() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.portName
}

func (t *SerialTransport) StatusTarget() string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.portName
}

func (t *SerialTransport) BaudRate() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.baudRate
}

func (t *SerialTransport) Connected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.port != nil
}

func (t *SerialTransport) Connect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	logger := transportLogger("serial", "port", t.portName, "baud", t.baudRate)

	if t.port != nil {
		logger.Debug("connect skipped: already connected")

		return nil
	}
	if err := ctx.Err(); err != nil {
		logger.Debug("connect canceled", "error", err)

		return err
	}
	if t.portName == "" {
		logger.Warn("connect failed: port is empty")

		return errors.New("serial port is empty")
	}
	if t.baudRate <= 0 {
		logger.Warn("connect failed: invalid baud rate", "baud", t.baudRate)

		return fmt.Errorf("invalid serial baud rate: %d", t.baudRate)
	}

	logger.Info("connecting")
	port, err := serial.Open(t.portName, &serial.Mode{BaudRate: t.baudRate})
	if err != nil {
		logger.Warn("open port failed", "error", err)

		return fmt.Errorf("open serial port %q: %w", t.portName, err)
	}
	if err := port.SetReadTimeout(defaultSerialReadTimeout); err != nil {
		_ = port.Close()
		logger.Warn("set read timeout failed", "timeout", defaultSerialReadTimeout, "error", err)

		return fmt.Errorf("set serial read timeout: %w", err)
	}
	t.port, t.writes = port, newSerialWrites()
	logger.Info("connected")

	return nil
}

func (t *SerialTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	logger := transportLogger("serial", "port", t.portName, "baud", t.baudRate)
	if t.port == nil {
		logger.Debug("close skipped: not connected")

		return nil
	}
	// First, so that no writer goes on with a descriptor which may be reused.
	if t.writes != nil {
		close(t.writes.closed)
	}
	err := t.port.Close()
	t.port, t.writes = nil, nil
	if err != nil {
		logger.Warn("close failed", "error", err)

		return err
	}
	logger.Info("closed")

	return err
}

func (t *SerialTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	logger := transportLogger("serial")
	port, err := t.currentPort()
	if err != nil {
		logger.Debug("read frame failed: not connected", "error", err)

		return nil, err
	}

	payload, err := readFrame(func(buf []byte) error {
		return t.readFull(ctx.Err, port, buf)
	}, func() readFullFunc {
		check := frameCheck(ctx)

		return func(buf []byte) error {
			return t.readFull(check, port, buf)
		}
	})
	if err != nil {
		if !errors.Is(err, ErrIdle) {
			logger.Debug("read frame failed", "error", err)
		}

		return nil, err
	}
	logger.Debug("read frame", "len", len(payload))

	return payload, nil
}

func (t *SerialTransport) WriteFrame(ctx context.Context, payload []byte) error {
	logger := transportLogger("serial")
	port, writes, err := t.currentWrites()
	if err != nil {
		logger.Debug("write frame failed: not connected", "error", err)

		return err
	}

	frame, err := encodeFrame(payload)
	if err != nil {
		logger.Warn("encode frame failed", "payload_len", len(payload), "error", err)

		return err
	}

	if err := writes.write(ctx, port, frame); err != nil {
		logger.Warn("write frame failed", "payload_len", len(payload), "frame_len", len(frame), "error", err)

		return fmt.Errorf("write frame: %w", err)
	}
	logger.Debug("write frame", "payload_len", len(payload), "frame_len", len(frame))

	return nil
}

func (t *SerialTransport) currentPort() (serial.Port, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.port == nil {
		return nil, errors.New("transport is not connected")
	}

	return t.port, nil
}

func (t *SerialTransport) currentWrites() (serial.Port, *serialWrites, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.port == nil {
		return nil, nil, errors.New("transport is not connected")
	}
	if t.writes == nil {
		t.writes = newSerialWrites()
	}

	return t.port, t.writes, nil
}

// write returns when the frame is written, ctx ends or the port is closed,
// even if the port still holds on to the frame.
func (w *serialWrites) write(ctx context.Context, port io.Writer, frame []byte) error {
	select {
	case w.turn <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("wait for an earlier write: %w", ctx.Err())
	case <-w.closed:
		return errSerialClosed
	}
	done := make(chan error, 1)
	go func() {
		err := writeFull(ctx, writerUntil{Writer: port, closed: w.closed}, frame)
		<-w.turn
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-w.closed:
		return errSerialClosed
	}
}

// writerUntil stops writing once closed is closed.
type writerUntil struct {
	io.Writer
	closed <-chan struct{}
}

func (w writerUntil) Write(p []byte) (int, error) {
	select {
	case <-w.closed:
		return 0, errSerialClosed
	default:
		return w.Writer.Write(p)
	}
}

// frameCheck tells when to give up a frame which has begun: on cancellation or
// after its own time limit, but not on the deadline of ctx.
func frameCheck(ctx context.Context) func() error {
	deadline := time.Now().Add(frameReadTimeout)

	return func() error {
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		if !time.Now().Before(deadline) {
			return context.DeadlineExceeded
		}

		return nil
	}
}

// readFull fills buf, asking check between reads whether to go on.
func (t *SerialTransport) readFull(check func() error, r io.Reader, buf []byte) error {
	if len(buf) == 0 {
		return nil
	}

	read := 0
	for read < len(buf) {
		if err := check(); err != nil {
			return err
		}
		n, err := r.Read(buf[read:])
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		read += n
	}

	return nil
}

func writeFull(ctx context.Context, w io.Writer, buf []byte) error {
	written := 0
	for written < len(buf) {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := w.Write(buf[written:])
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		written += n
	}

	return nil
}
