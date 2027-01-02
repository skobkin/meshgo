package transport

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	defaultBluetoothFrameQueueSize = 128
	// bluetoothCloseTimeout limits closing, because saving settings and quitting wait
	// for it. The radio link drops a while after that was asked for (BlueZ waits 2 s),
	// and a new connection made meanwhile is dropped with the old one.
	bluetoothCloseTimeout = 5 * time.Second
)

var errBluetoothTransportClosed = errors.New("transport is closed")

// bluetoothLink is an open connection to the Meshtastic service of a node.
type bluetoothLink interface {
	// Write sends one frame to ToRadio and waits until the node accepts it.
	Write(ctx context.Context, payload []byte) error
	// Read returns the next frame from FromRadio. An empty frame means that the
	// node has nothing left to send.
	Read(ctx context.Context) ([]byte, error)
	// Notifications signals that the node has new frames (FromNum changed).
	Notifications() <-chan struct{}
	// Done is closed when the connection is lost. It may be nil if the platform
	// doesn't report that.
	Done() <-chan struct{}
	// Err explains why Done was closed.
	Err() error
	Close(ctx context.Context) error
}

// bluetoothDialer opens links to one configured node.
type bluetoothDialer interface {
	Dial(ctx context.Context) (bluetoothLink, error)
}

// bluetoothConn is the transport state of one open link.
type bluetoothConn struct {
	link     bluetoothLink
	frames   chan []byte
	drainReq chan struct{}

	// ctx ends when the connection is closed for any reason.
	ctx    context.Context
	cancel context.CancelCauseFunc

	closeOnce sync.Once
	closeErr  error
}

func newBluetoothConn(link bluetoothLink, queueSize int) *bluetoothConn {
	ctx, cancel := context.WithCancelCause(context.Background())

	return &bluetoothConn{
		link:     link,
		frames:   make(chan []byte, queueSize),
		drainReq: make(chan struct{}, 1),
		ctx:      ctx,
		cancel:   cancel,
	}
}

// BluetoothTransport sends and receives framed traffic via Meshtastic BLE GATT.
type BluetoothTransport struct {
	address   string
	adapterID string
	dialer    bluetoothDialer

	mu      sync.RWMutex
	conn    *bluetoothConn // stays here after it ends, to report the reason
	attempt *bluetoothAttempt
	writeMu sync.Mutex
}

// bluetoothAttempt is a running Connect call.
type bluetoothAttempt struct {
	cancel context.CancelCauseFunc
	done   chan struct{}
}

// NewBluetoothTransport creates a transport for one node. Without a prompter it
// can't pair with a node that needs a PIN.
func NewBluetoothTransport(address, adapterID string, prompter BluetoothPrompter) *BluetoothTransport {
	address = NormalizeBluetoothAddress(address)
	adapterID = strings.TrimSpace(adapterID)

	return &BluetoothTransport{
		address:   address,
		adapterID: adapterID,
		dialer:    newBluetoothDialer(address, adapterID, prompter),
	}
}

func (t *BluetoothTransport) Name() string {
	return "bluetooth"
}

func (t *BluetoothTransport) Address() string {
	return t.address
}

func (t *BluetoothTransport) AdapterID() string {
	return t.adapterID
}

// Connect opens a connection to the node. The lock isn't held meanwhile, so that
// Close can cancel the attempt.
func (t *BluetoothTransport) Connect(ctx context.Context) error {
	logger := transportLogger("bluetooth", "address", t.address, "adapter", t.adapterID)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateBluetoothAddress(t.address); err != nil {
		logger.Warn("connect failed: invalid address", "error", err)

		return err
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	attempt := &bluetoothAttempt{cancel: cancel, done: make(chan struct{})}
	defer close(attempt.done)

	t.mu.Lock()
	switch {
	case t.conn != nil && t.conn.ctx.Err() == nil:
		t.mu.Unlock()
		logger.Debug("connect skipped: already connected")

		return nil
	case t.attempt != nil:
		t.mu.Unlock()

		return errors.New("bluetooth connection attempt is already running")
	}
	t.attempt = attempt
	t.mu.Unlock()

	logger.Info("connecting")
	link, err := t.dialer.Dial(ctx)

	t.mu.Lock()
	defer t.mu.Unlock()
	t.attempt = nil
	if cause := context.Cause(ctx); cause != nil {
		if err == nil {
			// Rare: canceled after the link was opened. Closing it under the lock makes
			// Close wait for it, and takes a limited time.
			_ = closeBluetoothLink(link)
		}
		logger.Info("connect canceled")

		return cause
	}
	if err == nil {
		t.conn = t.startConn(link)
		logger.Info("connected")

		return nil
	}
	logger.Warn("connect failed", "error", err)

	return err
}

func (t *BluetoothTransport) startConn(link bluetoothLink) *bluetoothConn {
	conn := newBluetoothConn(link, defaultBluetoothFrameQueueSize)
	// The node may already have frames waiting from before the subscription.
	conn.requestDrain()
	go t.runDrainLoop(conn)

	return conn
}

// Close ends the connection or cancels a running attempt.
func (t *BluetoothTransport) Close() error {
	t.mu.Lock()
	conn := t.conn
	attempt := t.attempt
	if attempt != nil {
		// Under the lock, so that the attempt can't succeed unnoticed.
		attempt.cancel(errBluetoothTransportClosed)
	}
	t.mu.Unlock()

	logger := transportLogger("bluetooth", "address", t.address, "adapter", t.adapterID)
	if attempt != nil {
		logger.Info("canceling connection attempt")
		// Give the attempt time to disconnect. Otherwise the node stays connected to
		// this computer and nothing else can connect to it.
		select {
		case <-attempt.done:
		case <-time.After(bluetoothCloseTimeout):
			logger.Warn("connection attempt is still being canceled")
		}
	}
	if conn == nil {
		logger.Debug("close skipped: not connected")

		return nil
	}

	// If the connection is being closed already, this waits for it. Otherwise the
	// app could exit before the node is disconnected.
	if err := conn.shutdown(errBluetoothTransportClosed); err != nil {
		logger.Warn("close failed", "error", err)

		return err
	}
	logger.Info("closed")

	return nil
}

func (t *BluetoothTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	conn, err := t.currentConn()
	if err != nil {
		return nil, err
	}

	logger := transportLogger("bluetooth")
	select {
	case <-ctx.Done():
		// Frames arrive whole, so a passed deadline always means a quiet node.
		if isDeadline(ctx.Err()) {
			return nil, fmt.Errorf("%w: %w", ErrIdle, ctx.Err())
		}
		logger.Debug("read frame canceled", "error", ctx.Err())

		return nil, ctx.Err()
	case <-conn.ctx.Done():
		return nil, context.Cause(conn.ctx)
	case payload := <-conn.frames:
		logger.Debug("read frame", "len", len(payload))

		return payload, nil
	}
}

func (t *BluetoothTransport) WriteFrame(ctx context.Context, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	logger := transportLogger("bluetooth")
	if len(payload) > math.MaxUint16 {
		logger.Warn("write frame failed: payload too large", "payload_len", len(payload))

		return fmt.Errorf("payload too large: %d", len(payload))
	}

	conn, err := t.currentConn()
	if err != nil {
		return err
	}

	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	if conn.ctx.Err() != nil {
		return context.Cause(conn.ctx)
	}
	if err := conn.link.Write(ctx, payload); err != nil {
		logger.Warn("write frame failed", "payload_len", len(payload), "error", err)

		return err
	}
	logger.Debug("write frame", "payload_len", len(payload))
	// The node doesn't notify about its replies to want_config and heartbeats:
	// it expects FromRadio to be read after every write.
	conn.requestDrain()

	return nil
}

func (t *BluetoothTransport) currentConn() (*bluetoothConn, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.conn == nil {
		return nil, errors.New("transport is not connected")
	}

	return t.conn, nil
}

// requestDrain asks the drain loop to read FromRadio. A request made while a
// drain is running is kept, so frames that arrive at its end aren't missed.
func (c *bluetoothConn) requestDrain() {
	select {
	case c.drainReq <- struct{}{}:
	default:
	}
}

func (t *BluetoothTransport) runDrainLoop(conn *bluetoothConn) {
	for {
		select {
		case <-conn.ctx.Done():
			return
		case <-conn.link.Done():
			t.failConn(conn, linkLostError(conn.link))

			return
		case <-conn.link.Notifications():
		case <-conn.drainReq:
		}

		if err := drainFromRadio(conn); err != nil {
			t.failConn(conn, err)

			return
		}
	}
}

// drainFromRadio reads frames until the node has nothing left. There is no
// limit: the node sends its whole config and node list in one go.
func drainFromRadio(conn *bluetoothConn) error {
	for {
		payload, err := conn.link.Read(conn.ctx)
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return nil
		}

		// Wait when the queue is full. The node keeps the remaining frames, while
		// a dropped one would be lost.
		select {
		case conn.frames <- payload:
		case <-conn.ctx.Done():
			return context.Cause(conn.ctx)
		case <-conn.link.Done():
			return linkLostError(conn.link)
		}
	}
}

func linkLostError(link bluetoothLink) error {
	if err := link.Err(); err != nil {
		return err
	}

	return errors.New("bluetooth connection lost")
}

// failConn closes a connection that broke by itself. It stays in place, so that
// ReadFrame can still report the reason.
func (t *BluetoothTransport) failConn(conn *bluetoothConn, err error) {
	if conn.ctx.Err() != nil {
		// Closed on purpose, the error is only a consequence of that.
		return
	}

	transportLogger("bluetooth", "address", t.address).Warn("connection failed, closing", "error", err)
	_ = conn.shutdown(err)
}

// shutdown closes the link once. Only the first reason is kept.
func (c *bluetoothConn) shutdown(reason error) error {
	c.closeOnce.Do(func() {
		c.cancel(reason)
		c.closeErr = closeBluetoothLink(c.link)
	})

	return c.closeErr
}

func closeBluetoothLink(link bluetoothLink) error {
	ctx, cancel := context.WithTimeout(context.Background(), bluetoothCloseTimeout)
	defer cancel()

	return link.Close(ctx)
}

// NormalizeBluetoothAddress adds missing colons, because the system wants them.
// An invalid address is reported by validateBluetoothAddress.
func NormalizeBluetoothAddress(address string) string {
	address = strings.ToUpper(strings.TrimSpace(address))
	if mac, err := parseBluetoothAddress(address); err == nil {
		return mac
	}

	return address
}

func validateBluetoothAddress(address string) error {
	if address == "" {
		return errors.New("bluetooth address is empty")
	}
	if _, err := parseBluetoothAddress(address); err != nil {
		return fmt.Errorf("invalid bluetooth address %q: %w", address, err)
	}

	return nil
}

// parseBluetoothAddress accepts an address with or without colons and returns it
// as the system writes it.
func parseBluetoothAddress(address string) (string, error) {
	raw, err := hex.DecodeString(strings.ReplaceAll(address, ":", ""))
	if err != nil || len(raw) != 6 {
		return "", errors.New("expected 12 hexadecimal digits")
	}

	return strings.ToUpper(net.HardwareAddr(raw).String()), nil
}
