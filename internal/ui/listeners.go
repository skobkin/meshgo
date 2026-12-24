package ui

import (
	"fmt"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func startUIEventListeners(
	messageBus bus.MessageBus,
	onConnStatus func(busmsg.ConnectionStatus),
	onNodeStoreChange func(),
) func() {
	if messageBus == nil {
		appLogger.Debug("skipping UI event listeners: message bus is nil")

		return func() {}
	}

	connSub := messageBus.Subscribe(bus.TopicConnStatus)
	stopNodeStoreListener := listenNodeStoreChanges(messageBus, onNodeStoreChange)
	appLogger.Debug("subscribed to UI bus topics", "topics", []string{bus.TopicConnStatus})
	done := make(chan struct{})
	var stopOnce sync.Once

	go func() {
		for {
			select {
			case <-done:
				return
			case raw, ok := <-connSub:
				if !ok {
					appLogger.Debug("connection status subscription closed")

					return
				}
				status, ok := raw.(busmsg.ConnectionStatus)
				if !ok {
					appLogger.Debug("ignoring unexpected connection status payload", "payload_type", fmt.Sprintf("%T", raw))

					continue
				}
				select {
				case <-done:
					return
				default:
				}
				if onConnStatus != nil {
					onConnStatus(status)
				}
			}
		}
	}()

	return func() {
		stopOnce.Do(func() {
			appLogger.Debug("stopping UI event listeners")
			close(done)
			messageBus.Unsubscribe(connSub, bus.TopicConnStatus)
			stopNodeStoreListener()
		})
	}
}

// scheduleOnUI runs node store listener callbacks. Tests replace it, because the
// Fyne test driver runs fyne.Do on the calling goroutine.
var scheduleOnUI = fyne.Do

// listenNodeStoreChanges calls onChange on the UI thread after the node store has
// applied changes. Notifications that arrive while a call is still waiting to run
// are merged into it, so onChange must re-read the store. The subscription exists
// when this returns: subscribe first, then take the initial snapshot.
//
// stop does not block and may be called more than once, also after the bus closed.
func listenNodeStoreChanges(messageBus bus.MessageBus, onChange func()) (stop func()) {
	return listenNodeStoreChangesOn(messageBus, scheduleOnUI, onChange)
}

// listenNodeStoreChangesOn is listenNodeStoreChanges with a replaceable UI scheduler.
func listenNodeStoreChangesOn(messageBus bus.MessageBus, schedule func(func()), onChange func()) (stop func()) {
	if messageBus == nil || onChange == nil {
		return func() {}
	}

	sub := messageBus.Subscribe(bus.TopicNodeStoreChanged)
	var pending, stopped, closed atomic.Bool

	// The loop must keep draining and never wait for the UI thread: a full
	// subscriber blocks the bus broker, and with it any UI-thread Subscribe call.
	go func() {
		defer closed.Store(true)
		for range sub {
			if stopped.Load() || !pending.CompareAndSwap(false, true) {
				continue
			}
			schedule(func() {
				// Cleared before the call so that a later change schedules another one.
				pending.Store(false)
				if !stopped.Load() {
					onChange()
				}
			})
		}
	}()

	var stopOnce sync.Once

	return func() {
		stopOnce.Do(func() {
			stopped.Store(true)
			// Unsubscribe blocks forever on a closed bus, and the drain loop above
			// has to run until the broker closes the channel.
			if !closed.Load() {
				go messageBus.Unsubscribe(sub, bus.TopicNodeStoreChanged)
			}
		})
	}
}

func startUpdateSnapshotListener(
	messageBus bus.MessageBus,
	onSnapshot func(meshapp.UpdateSnapshot),
) func() {
	if messageBus == nil {
		appLogger.Debug("skipping update snapshot listener: message bus is nil")

		return func() {}
	}

	snapshotSub := messageBus.Subscribe(bus.TopicUpdateSnapshot)
	done := make(chan struct{})
	var stopOnce sync.Once

	go func() {
		for {
			select {
			case <-done:
				return
			case raw, ok := <-snapshotSub:
				if !ok {
					appLogger.Debug("update snapshot subscription closed")

					return
				}
				snapshot, ok := raw.(meshapp.UpdateSnapshot)
				if !ok {
					appLogger.Debug("ignoring unexpected update snapshot payload", "payload_type", fmt.Sprintf("%T", raw))

					continue
				}
				select {
				case <-done:
					return
				default:
				}
				if onSnapshot != nil {
					onSnapshot(snapshot)
				}
			}
		}
	}()

	return func() {
		stopOnce.Do(func() {
			appLogger.Debug("stopping update snapshot listener")
			close(done)
			messageBus.Unsubscribe(snapshotSub, bus.TopicUpdateSnapshot)
		})
	}
}
