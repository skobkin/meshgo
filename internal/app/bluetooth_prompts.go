package app

import (
	"context"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/transport"
)

// BluetoothPrompts passes questions about Bluetooth pairing to the UI, which
// starts later than the connection does. Without a UI pairing isn't possible.
type BluetoothPrompts struct {
	mu       sync.RWMutex
	prompter transport.BluetoothPrompter
}

var _ transport.BluetoothPrompter = (*BluetoothPrompts)(nil)

// SetPrompter sets who asks the user. Nil means that nobody does anymore.
func (p *BluetoothPrompts) SetPrompter(prompter transport.BluetoothPrompter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prompter = prompter
}

func (p *BluetoothPrompts) RequestPasskey(
	ctx context.Context, node transport.BluetoothNode, deadline time.Time,
) (uint32, error) {
	prompter := p.current()
	if prompter == nil {
		return 0, transport.ErrPairingNeeded
	}

	return prompter.RequestPasskey(ctx, node, deadline)
}

func (p *BluetoothPrompts) ConfirmForget(ctx context.Context, node transport.BluetoothNode) error {
	prompter := p.current()
	if prompter == nil {
		return &transport.UserActionError{Err: transport.ErrPairingBroken}
	}

	return prompter.ConfirmForget(ctx, node)
}

func (p *BluetoothPrompts) current() transport.BluetoothPrompter {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.prompter
}
