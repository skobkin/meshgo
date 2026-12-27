package winble

import (
	"context"
	"errors"
	"sync"
)

// lifetime tracks whether a connection is up and when its objects may be released.
//
// A loss only ends the context. The objects are released after close, and not
// before the last running operation has returned, so nothing touches a released
// object and close never waits.
type lifetime struct {
	lost context.Context
	lose context.CancelCauseFunc
	// connected is closed when the link comes up for the first time.
	connected chan struct{}

	mu      sync.Mutex
	up      bool
	session bool // the GATT session is active
	closed  bool
	users   int
	release func()
}

func newLifetime(release func()) *lifetime {
	lost, lose := context.WithCancelCause(context.Background())

	return &lifetime{lost: lost, lose: lose, connected: make(chan struct{}), release: release}
}

// report takes the state of the link. A link which was never up can't be lost.
func (l *lifetime) report(connected bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	switch {
	case connected && !l.up:
		l.up = true
		close(l.connected)
	case !connected && l.up:
		l.lose(ErrDisconnected)
	}
}

// reportSession takes the state of the GATT session. Only the end of a session
// which was active is a loss.
func (l *lifetime) reportSession(active bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !active && l.session && l.up {
		l.lose(ErrDisconnected)
	}
	l.session = active
}

func (l *lifetime) wasUp() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.up
}

// close ends the connection and releases its objects once they are unused.
func (l *lifetime) close() {
	l.lose(ErrDisconnected)

	l.mu.Lock()
	unused := !l.closed && l.users == 0
	l.closed = true
	l.mu.Unlock()
	// Outside of the lock, because removing an event handler may wait for one
	// which reports the state.
	if unused {
		l.release()
	}
}

func (l *lifetime) enter() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.lost.Err() != nil {
		return false
	}
	l.users++

	return true
}

func (l *lifetime) leave() {
	l.mu.Lock()
	l.users--
	unused := l.closed && l.users == 0
	l.mu.Unlock()
	if unused {
		l.release()
	}
}

// run executes an operation on the objects of the connection. Its context ends
// with the connection, and the loss replaces the error of the operation. Only
// refused access stays, because the node may drop the link right after it.
func (l *lifetime) run(ctx context.Context, operation func(context.Context) error) error {
	if !l.enter() {
		return context.Cause(l.lost)
	}
	defer l.leave()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.lost, cancel)
	defer stop()

	err := operation(ctx)
	if err != nil && l.lost.Err() != nil && !errors.Is(err, ErrAccessDenied) {
		return context.Cause(l.lost)
	}

	return err
}
