package bus

import (
	"context"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// activityInterval is the least time between two events of one kind.
const activityInterval = 50 * time.Millisecond

type activityTimes [busmsg.ActivityBrokerData + 1]time.Time

// Activity publishes busmsg.PacketActivity to TopicPacketActivity for the
// sources of one service. A source only notes the time, so that it can be called
// from a broker callback or under a mutex, and however often. Events which come
// too soon are merged into the latest one.
//
// The zero value drops everything until Start.
type Activity struct {
	mu sync.Mutex
	// pending has the time of the event which is still to be published of each
	// kind, or zero.
	pending activityTimes
	// wake is nil until Start.
	wake chan struct{}
}

// Start publishes until ctx ends. Without a bus it does nothing.
func (a *Activity) Start(ctx context.Context, messageBus MessageBus) {
	if messageBus == nil {
		return
	}
	wake := make(chan struct{}, 1)
	a.mu.Lock()
	a.wake = wake
	a.mu.Unlock()
	go a.run(ctx, messageBus, wake)
}

// Signal tells that there was activity of this kind just now. It never blocks.
func (a *Activity) Signal(kind busmsg.ActivityKind) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.wake == nil {
		return
	}
	// run knows about a kind which is pending already.
	fresh := a.pending[kind].IsZero()
	a.pending[kind] = time.Now()
	if fresh {
		select {
		case a.wake <- struct{}{}:
		default:
		}
	}
}

func (a *Activity) run(ctx context.Context, messageBus MessageBus, wake <-chan struct{}) {
	var published activityTimes
	// Runs only while an event is held back.
	timer := time.NewTimer(activityInterval)
	timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
		due, wait := a.take(&published)
		if wait > 0 {
			timer.Reset(wait)
		} else {
			timer.Stop()
		}
		for kind, at := range due {
			if at.IsZero() {
				continue
			}
			// The bus may be closed once ctx has ended.
			if ctx.Err() != nil {
				return
			}
			messageBus.Publish(TopicPacketActivity, busmsg.PacketActivity{Kind: busmsg.ActivityKind(kind), At: at})
		}
	}
}

// take returns the events which may be published now, and how long to wait for
// those which may not, or 0 if there are none.
func (a *Activity) take(published *activityTimes) (due activityTimes, wait time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for kind, at := range a.pending {
		if at.IsZero() {
			continue
		}
		if rest := activityInterval - now.Sub(published[kind]); rest > 0 {
			if wait == 0 || rest < wait {
				wait = rest
			}

			continue
		}
		due[kind], published[kind] = at, now
		a.pending[kind] = time.Time{}
	}

	return due, wait
}
