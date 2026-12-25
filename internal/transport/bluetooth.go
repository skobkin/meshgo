package transport

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"

	"tinygo.org/x/bluetooth"
)

const defaultBluetoothFrameQueueSize = 128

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
	conn    *bluetoothConn
	writeMu sync.Mutex
}

func NewBluetoothTransport(address, adapterID string) *BluetoothTransport {
	address = strings.TrimSpace(address)
	adapterID = strings.TrimSpace(adapterID)

	return &BluetoothTransport{
		address:   address,
		adapterID: adapterID,
		dialer:    newBluetoothDialer(address, adapterID),
	}
}

func (t *BluetoothTransport) Name() string {
	return "bluetooth"
}

func (t *BluetoothTransport) Address() string {
	return t.address
}

func (t *BluetoothTransport) StatusTarget() string {
	return t.address
}

func (t *BluetoothTransport) AdapterID() string {
	return t.adapterID
}

func (t *BluetoothTransport) Connect(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	logger := transportLogger("bluetooth", "address", t.address, "adapter", t.adapterID)
	if t.conn != nil && t.conn.ctx.Err() == nil {
		logger.Debug("connect skipped: already connected")

		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := parseBluetoothAddress(t.address); err != nil {
		logger.Warn("connect failed: invalid address", "error", err)

		return err
	}

	logger.Info("connecting")
	link, err := t.dialer.Dial(ctx)
	if err != nil {
		logger.Warn("connect failed", "error", err)

		return err
	}

	t.conn = t.startConn(link)
	logger.Info("connected")

	return nil
}

func (t *BluetoothTransport) startConn(link bluetoothLink) *bluetoothConn {
	conn := newBluetoothConn(link, defaultBluetoothFrameQueueSize)
	// The node may already have frames waiting from before the subscription.
	conn.requestDrain()
	go t.runDrainLoop(conn)

	return conn
}

func (t *BluetoothTransport) Close() error {
	t.mu.Lock()
	conn := t.conn
	t.conn = nil
	t.mu.Unlock()

	logger := transportLogger("bluetooth", "address", t.address, "adapter", t.adapterID)
	if conn == nil {
		logger.Debug("close skipped: not connected")

		return nil
	}

	logger.Info("closing connection")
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
		c.closeErr = c.link.Close(context.Background())
	})

	return c.closeErr
}

func parseBluetoothAddress(raw string) (bluetooth.Address, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return bluetooth.Address{}, errors.New("bluetooth address is empty")
	}

	mac, err := bluetooth.ParseMAC(strings.ToUpper(trimmed))
	if err != nil {
		return bluetooth.Address{}, fmt.Errorf("invalid bluetooth address %q: %w", trimmed, err)
	}

	return bluetooth.Address{MACAddress: bluetooth.MACAddress{MAC: mac}}, nil
}
