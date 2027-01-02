package app

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/transport"
)

// SwitchableTransport wraps the active transport and lets runtime swap it on config updates.
type SwitchableTransport struct {
	mu sync.RWMutex

	cfg       config.ConnectionConfig
	transport transport.Transport
	prompts   *BluetoothPrompts

	// applyMu is held until the previous transport is closed. Connecting before that
	// could reuse a Bluetooth connection which is just being closed, and quitting
	// before that would leave the node connected.
	applyMu sync.Mutex
}

func NewConnectionTransport(cfg config.ConnectionConfig) (*SwitchableTransport, error) {
	prompts := &BluetoothPrompts{}
	tr, err := newTransportForConnection(cfg, prompts)
	if err != nil {
		return nil, err
	}

	return &SwitchableTransport{
		cfg:       cfg,
		transport: tr,
		prompts:   prompts,
	}, nil
}

// BluetoothPrompts is where the UI registers to ask about Bluetooth pairing.
func (t *SwitchableTransport) BluetoothPrompts() *BluetoothPrompts {
	return t.prompts
}

// AllowPairing lets the next connection ask the user questions. Call it only in
// response to a user's action.
func (t *SwitchableTransport) AllowPairing() {
	allowPairing(t.current())
}

func allowPairing(tr transport.Transport) {
	if pairing, ok := tr.(interface{ AllowPairing() }); ok {
		pairing.AllowPairing()
	}
}

// Apply switches to a transport with the settings the user has just saved.
func (t *SwitchableTransport) Apply(cfg config.ConnectionConfig) error {
	next, err := newTransportForConnection(cfg, t.prompts)
	if err != nil {
		return err
	}
	allowPairing(next)

	t.applyMu.Lock()
	defer t.applyMu.Unlock()
	t.mu.Lock()
	current := t.transport
	t.transport = next
	t.cfg = cfg
	t.mu.Unlock()

	if current != nil {
		_ = current.Close()
	}

	return nil
}

func (t *SwitchableTransport) Name() string {
	tr := t.current()
	if tr == nil {
		return "unknown"
	}

	return tr.Name()
}

func (t *SwitchableTransport) StatusTarget() string {
	t.mu.RLock()
	tr := t.transport
	cfg := t.cfg
	t.mu.RUnlock()

	if provider, ok := tr.(transport.StatusTargetResolver); ok {
		target := strings.TrimSpace(provider.StatusTarget())
		if target != "" {
			return target
		}
	}

	return ConnectionTarget(cfg)
}

func (t *SwitchableTransport) Connect(ctx context.Context) error {
	t.applyMu.Lock()
	tr := t.current()
	t.applyMu.Unlock()
	if tr == nil {
		return fmt.Errorf("transport is not configured")
	}

	err := tr.Connect(ctx)
	if t.current() != tr {
		// Apply replaced the transport after it was picked here, and may have closed
		// it before it started to connect.
		_ = tr.Close()

		return transport.ErrReplaced
	}

	return err
}

func (t *SwitchableTransport) Close() error {
	t.applyMu.Lock()
	defer t.applyMu.Unlock()
	tr := t.current()
	if tr == nil {
		return nil
	}

	return tr.Close()
}

func (t *SwitchableTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	tr := t.current()
	if tr == nil {
		return nil, fmt.Errorf("transport is not configured")
	}

	return tr.ReadFrame(ctx)
}

func (t *SwitchableTransport) WriteFrame(ctx context.Context, payload []byte) error {
	tr := t.current()
	if tr == nil {
		return fmt.Errorf("transport is not configured")
	}

	return tr.WriteFrame(ctx, payload)
}

func (t *SwitchableTransport) current() transport.Transport {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.transport
}

func (t *SwitchableTransport) Config() config.ConnectionConfig {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.cfg
}

// NewTransportForConnection creates a transport that can't ask the user anything.
func NewTransportForConnection(cfg config.ConnectionConfig) (transport.Transport, error) {
	return newTransportForConnection(cfg, &BluetoothPrompts{})
}

func newTransportForConnection(cfg config.ConnectionConfig, prompts *BluetoothPrompts) (transport.Transport, error) {
	if lacksTarget(cfg) {
		return unconfiguredTransport{name: string(cfg.Transport)}, nil
	}

	switch cfg.Transport {
	case config.TransportIP:
		return transport.NewIPTransport(cfg.Host, DefaultIPPort), nil
	case config.TransportSerial:
		return transport.NewSerialTransport(cfg.SerialPort, cfg.SerialBaud), nil
	case config.TransportBluetooth:
		return transport.NewBluetoothTransport(cfg.BluetoothAddress, cfg.BluetoothAdapter, prompts), nil
	default:
		return nil, fmt.Errorf("unknown transport: %q", cfg.Transport)
	}
}

func lacksTarget(cfg config.ConnectionConfig) bool {
	return cfg.MissingTarget() != nil
}

// unconfiguredTransport stands for a connection without an address, so that
// connecting pauses until the user enters one.
type unconfiguredTransport struct {
	name string
}

func (t unconfiguredTransport) Name() string { return t.name }

func (t unconfiguredTransport) Connect(context.Context) error {
	return &transport.UserActionError{Err: transport.ErrNotConfigured}
}

func (t unconfiguredTransport) Close() error { return nil }

func (t unconfiguredTransport) ReadFrame(context.Context) ([]byte, error) {
	return nil, transport.ErrNotConfigured
}

func (t unconfiguredTransport) WriteFrame(context.Context, []byte) error {
	return transport.ErrNotConfigured
}
