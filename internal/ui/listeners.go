package ui

import (
	"fmt"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func startUIEventListeners(
	messageBus bus.MessageBus,
	onConnStatus func(busmsg.ConnectionStatus),
	onNodeStoreChange func(),
	onDownloadStatusChange func(),
) func() {
	if messageBus == nil {
		appLogger.Debug("skipping UI event listeners: message bus is nil")

		return func() {}
	}

	connSub := messageBus.Subscribe(bus.TopicConnStatus)
	stopNodeStoreListener := listenNodeStoreChanges(messageBus, onNodeStoreChange)
	stopDownloadListener := listenChangesOn(messageBus, bus.TopicDownloadStatus, scheduleOnUI, onDownloadStatusChange)
	appLogger.Debug("subscribed to UI bus topics", "topics", []string{bus.TopicConnStatus, bus.TopicDownloadStatus})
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
			stopDownloadListener()
		})
	}
}

// scheduleOnUI runs the callbacks of the node store and download status
// listeners. Tests replace it, because the Fyne test driver runs fyne.Do on the
// calling goroutine.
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
	return listenChangesOn(messageBus, bus.TopicNodeStoreChanged, schedule, onChange)
}

// listenChangesOn does the same for any topic whose messages only say that
// something has changed.
func listenChangesOn(
	messageBus bus.MessageBus,
	topic string,
	schedule func(func()),
	onChange func(),
) (stop func()) {
	if messageBus == nil || onChange == nil {
		return func() {}
	}

	var pending, stopped atomic.Bool

	return drainTopic(messageBus, topic, &stopped, func(any) {
		if !pending.CompareAndSwap(false, true) {
			return
		}
		schedule(func() {
			// Cleared before the call so that a later change schedules another one.
			pending.Store(false)
			if !stopped.Load() {
				onChange()
			}
		})
	})
}

// listenActivity calls onActivity on the UI thread for packet activity. At most
// one call per kind is pending, and it gets the latest event, so that a flood of
// events or a slow UI thread makes no backlog. The bus is never held up.
//
// stop behaves like the one of listenNodeStoreChanges.
func listenActivity(
	messageBus bus.MessageBus,
	schedule func(func()),
	onActivity func(busmsg.PacketActivity),
) (stop func()) {
	if messageBus == nil || onActivity == nil {
		return func() {}
	}

	const kinds = busmsg.ActivityBrokerData + 1
	var (
		mu      sync.Mutex
		latest  [kinds]busmsg.PacketActivity
		pending [kinds]bool
		stopped atomic.Bool
	)

	return drainTopic(messageBus, bus.TopicPacketActivity, &stopped, func(raw any) {
		activity, ok := raw.(busmsg.PacketActivity)
		if !ok || activity.Kind >= kinds {
			return
		}
		kind := activity.Kind
		mu.Lock()
		latest[kind] = activity
		waiting := pending[kind]
		pending[kind] = true
		mu.Unlock()
		if waiting {
			return
		}
		schedule(func() {
			mu.Lock()
			activity := latest[kind]
			pending[kind] = false
			mu.Unlock()
			if !stopped.Load() {
				onActivity(activity)
			}
		})
	})
}

// listenTracerouteUpdates calls onUpdate on the UI thread for every update of one
// request, in the order they arrive: unlike node store notifications they can't
// be merged, because the last one must not be lost. The subscription exists when
// this returns.
//
// stop behaves like the one of listenNodeStoreChanges.
func listenTracerouteUpdates(
	messageBus bus.MessageBus,
	requestID uint32,
	onUpdate func(busmsg.TracerouteUpdate),
) (stop func()) {
	return listenTracerouteUpdatesOn(messageBus, scheduleOnUI, requestID, onUpdate)
}

// listenTracerouteUpdatesOn is listenTracerouteUpdates with a replaceable UI scheduler.
func listenTracerouteUpdatesOn(
	messageBus bus.MessageBus,
	schedule func(func()),
	requestID uint32,
	onUpdate func(busmsg.TracerouteUpdate),
) (stop func()) {
	if messageBus == nil || onUpdate == nil {
		return func() {}
	}

	var stopped atomic.Bool

	return drainTopic(messageBus, bus.TopicTracerouteUpdate, &stopped, func(raw any) {
		update, ok := raw.(busmsg.TracerouteUpdate)
		if !ok || update.RequestID != requestID {
			return
		}
		schedule(func() {
			if !stopped.Load() {
				onUpdate(update)
			}
		})
	})
}

// drainTopic subscribes to a topic and passes its messages to handle on a
// goroutine of its own until the subscription is stopped. stop sets stopped,
// doesn't block and may be called more than once, also after the bus closed.
//
// handle must never wait for the UI thread: a full subscriber blocks the bus
// broker, and with it any UI-thread Subscribe call.
func drainTopic(messageBus bus.MessageBus, topic string, stopped *atomic.Bool, handle func(any)) (stop func()) {
	sub := messageBus.Subscribe(topic)
	var closed atomic.Bool

	go func() {
		defer closed.Store(true)
		for raw := range sub {
			if !stopped.Load() {
				handle(raw)
			}
		}
	}()

	var stopOnce sync.Once

	return func() {
		stopOnce.Do(func() {
			stopped.Store(true)
			// Unsubscribe blocks forever on a closed bus, and the drain loop above
			// has to run until the broker closes the channel.
			if !closed.Load() {
				go messageBus.Unsubscribe(sub, topic)
			}
		})
	}
}

func startUpdateSnapshotListener(
	messageBus bus.MessageBus,
	onSnapshot func(updates.Result),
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
				snapshot, ok := raw.(updates.Result)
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
