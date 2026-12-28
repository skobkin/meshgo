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
	port, out, err := openSerial(t.portName, t.baudRate)
	if err != nil {
		logger.Warn("open port failed", "error", err)

		return err
	}
	t.port, t.writes = port, newSerialWrites(out)
	logger.Info("connected")

	return nil
}

// openSerial opens the port and what its frames are written to.
func openSerial(portName string, baudRate int) (serial.Port, serialOutput, error) {
	out, err := openSerialOutput(portName)
	if err != nil {
		return nil, nil, fmt.Errorf("open serial port %q: %w", portName, err)
	}
	closeOutput := func() {
		if out != nil {
			_ = out.Close()
		}
	}
	port, err := serial.Open(portName, &serial.Mode{BaudRate: baudRate})
	if err != nil {
		closeOutput()

		return nil, nil, fmt.Errorf("open serial port %q: %w", portName, err)
	}
	if out == nil {
		out = portOutput{port}
	}
	if err := out.check(); err != nil {
		closeOutput()
		_ = port.Close()

		return nil, nil, fmt.Errorf("open serial port %q: %w", portName, err)
	}
	if err := port.SetReadTimeout(defaultSerialReadTimeout); err != nil {
		closeOutput()
		_ = port.Close()

		return nil, nil, fmt.Errorf("set serial read timeout: %w", err)
	}

	return port, out, nil
}

// Close ends the writing before it releases the port, so that no write outlives
// its connection or goes to a descriptor which was reused.
func (t *SerialTransport) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	logger := transportLogger("serial", "port", t.portName, "baud", t.baudRate)
	if t.port == nil {
		logger.Debug("close skipped: not connected")

		return nil
	}
	if t.writes != nil {
		discard, err := t.writes.close()
		if err != nil {
			logger.Warn("stop write failed", "error", err)
		}
		// Or a frame reported as failed goes out later, and closing may wait
		// for it. Otherwise the output is kept: the last frame must get out.
		if discard {
			if err := t.port.ResetOutputBuffer(); err != nil {
				logger.Warn("discard pending output failed", "error", err)
			}
		}
		if err := t.writes.out.Close(); err != nil {
			logger.Warn("close output failed", "error", err)
		}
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
	writes, err := t.currentWrites()
	if err != nil {
		logger.Debug("write frame failed: not connected", "error", err)

		return err
	}

	frame, err := encodeFrame(payload)
	if err != nil {
		logger.Warn("encode frame failed", "payload_len", len(payload), "error", err)

		return err
	}

	if err := writes.write(ctx, frame); err != nil {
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

func (t *SerialTransport) currentWrites() (*serialWrites, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.port == nil {
		return nil, errors.New("transport is not connected")
	}
	if t.writes == nil {
		t.writes = newSerialWrites(portOutput{t.port})
	}

	return t.writes, nil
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
