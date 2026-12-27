package winble

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

var errNoPasskeyQuestion = errors.New("pairing needs a PIN, but there is no way to ask for it")

// pairingAttempt answers the requests for the PIN of one pairing.
type pairingAttempt struct {
	ctx    context.Context
	cancel context.CancelFunc
	ask    PasskeyFunc
	limit  time.Duration

	mu        sync.Mutex
	requested bool
	given     bool
	askErr    error
}

func newPairingAttempt(ctx context.Context, ask PasskeyFunc, limit time.Duration) *pairingAttempt {
	ctx, cancel := context.WithCancel(ctx)

	return &pairingAttempt{ctx: ctx, cancel: cancel, ask: ask, limit: limit}
}

// end closes the question. Pending and later requests are declined.
func (a *pairingAttempt) end() {
	a.cancel()
}

func (a *pairingAttempt) ended() bool {
	return a.ctx.Err() != nil
}

func (a *pairingAttempt) outcome() (requested, given bool, askErr error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.requested, a.given, a.askErr
}

// requestPIN asks for the PIN without blocking the caller. answer is called
// exactly once, with ok false to decline. It is called right away if the attempt
// has ended.
func (a *pairingAttempt) requestPIN(answer func(pin string, ok bool)) {
	a.mu.Lock()
	a.requested = true
	if a.ask == nil {
		a.askErr = errNoPasskeyQuestion
	}
	a.mu.Unlock()

	if a.ended() || a.ask == nil {
		answer("", false)

		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, a.limit)
		defer cancel()

		type reply struct {
			passkey uint32
			err     error
		}
		// Buffered, because a question which ignores ctx may answer much later.
		replies := make(chan reply, 1)
		go func() {
			passkey, err := a.ask(ctx)
			replies <- reply{passkey, err}
		}()

		var got reply
		select {
		case got = <-replies:
		case <-ctx.Done():
			got.err = ctx.Err()
		}

		// The result must be recorded before the answer, which lets pairing finish.
		a.mu.Lock()
		a.given = got.err == nil
		a.askErr = got.err
		a.mu.Unlock()

		if got.err != nil {
			answer("", false)

			return
		}
		answer(fmt.Sprintf("%06d", got.passkey), true)
	}()
}
