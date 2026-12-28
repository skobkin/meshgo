package ui

import (
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// uiQueue holds UI callbacks until the test goroutine runs them. The Fyne test
// driver would otherwise run them on the caller, next to the test's own widget
// access.
type uiQueue struct {
	mu      sync.Mutex
	pending []func()
	posted  int
}

func (q *uiQueue) post(callback func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, callback)
	q.posted++
}

// uiQueueQuiet is how long nothing has to be posted for a queue to be left.
const uiQueueQuiet = 20 * time.Millisecond

// settle waits for the callbacks which are still on their way, such as that of a
// store change near the end of a test, and leaves them unrun. One which came
// after the queue is gone would run beside the next test.
func (q *uiQueue) settle(t *testing.T) {
	t.Helper()
	count := func() int {
		q.mu.Lock()
		defer q.mu.Unlock()

		return q.posted
	}
	deadline := time.Now().Add(nodeStoreListenerTimeout)
	for seen := -1; seen != count(); {
		if time.Now().After(deadline) {
			t.Logf("callbacks were still posted after %v", nodeStoreListenerTimeout)

			return
		}
		seen = count()
		time.Sleep(uiQueueQuiet)
	}
}

func (q *uiQueue) run() {
	q.mu.Lock()
	pending := q.pending
	q.pending = nil
	q.mu.Unlock()

	for _, callback := range pending {
		callback()
	}
}

// waitFor runs queued callbacks on the test goroutine until check succeeds.
func (q *uiQueue) waitFor(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(nodeStoreListenerTimeout)
	for {
		// A slow machine can pass the deadline in one sleep, so what was queued
		// by then still runs.
		expired := time.Now().After(deadline)
		q.run()
		if check() {
			return
		}
		if expired {
			t.Fatalf("condition was not met before timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// runNext waits for a callback to be queued and runs what is queued then. It is
// for callbacks which leave nothing to wait for.
func (q *uiQueue) runNext(t *testing.T) {
	t.Helper()
	q.runWhenQueued(t, 1)
}

// runWhenQueued waits until count callbacks are queued and runs them. A test
// which ends before all it caused have been queued leaves the others to run
// beside the next test.
func (q *uiQueue) runWhenQueued(t *testing.T, count int) {
	t.Helper()
	deadline := time.Now().Add(nodeStoreListenerTimeout)
	for {
		expired := time.Now().After(deadline)
		q.mu.Lock()
		queued := len(q.pending)
		q.mu.Unlock()
		if queued >= count {
			q.run()

			return
		}
		if expired {
			t.Fatalf("%d of %d callbacks were queued before timeout", queued, count)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type queuedUIDriver struct {
	fyne.Driver
	queue *uiQueue
}

func (d queuedUIDriver) DoFromGoroutine(callback func(), wait bool) {
	if wait {
		callback()

		return
	}
	d.queue.post(callback)
}

type queuedUIApp struct {
	fyne.App
	driver queuedUIDriver
}

func (a queuedUIApp) Driver() fyne.Driver {
	return a.driver
}

// appReplaced reports that fyne.Do runs inline again, which it does with another
// app. A wrapper around the queued app still posts.
func (q *uiQueue) appReplaced() bool {
	ran := false
	fyne.Do(func() { ran = true })

	return ran
}

// stopIdleTimersAtEnd keeps the tooltip timers which a test starts from firing
// in a later one.
func stopIdleTimersAtEnd(t *testing.T) {
	t.Helper()
	previous := widgets.StartIdleTimer
	var stops []func()
	widgets.StartIdleTimer = func(wait time.Duration, done func()) func() {
		stop := previous(wait, done)
		stops = append(stops, stop)

		return stop
	}
	t.Cleanup(func() {
		for _, stop := range stops {
			stop()
		}
		widgets.StartIdleTimer = previous
	})
}

// Tabs are never stopped, so around midnight those of earlier tests would redraw
// their days in the middle of a later test.
func init() {
	newChatDayTicks = func() <-chan time.Time { return nil }
}

// useQueuedUI routes fyne.Do and node store callbacks into the returned queue.
// Node store listeners keep posting there after the test has ended. The test
// must keep the app: with another one fyne.Do runs inline again.
func useQueuedUI(t *testing.T) *uiQueue {
	t.Helper()
	previousApp := fyne.CurrentApp()
	previousSchedule := scheduleOnUI
	base := fynetest.NewApp()
	queue := &uiQueue{}
	fyne.SetCurrentApp(queuedUIApp{App: base, driver: queuedUIDriver{Driver: base.Driver(), queue: queue}})
	scheduleOnUI = queue.post
	stopIdleTimersAtEnd(t)
	t.Cleanup(func() {
		if queue.appReplaced() {
			t.Error("the app was replaced after useQueuedUI, so fyne.Do ran inline")
		}
		queue.settle(t)
		scheduleOnUI = previousSchedule
		fyne.SetCurrentApp(previousApp)
	})

	return queue
}

// drainChatChanges drops the change which loading a store has signalled. A tab
// built afterwards has nothing to apply, so its listener stays idle unless the
// test changes the store.
func drainChatChanges(store *domain.ChatStore) {
	select {
	case <-store.Changes():
	default:
	}
}

func TestUIQueueNoticesAReplacedApp(t *testing.T) {
	queue := useQueuedUI(t)
	if queue.appReplaced() {
		t.Fatal("expected the queued app")
	}
	queued := fyne.CurrentApp()
	defer fyne.SetCurrentApp(queued)

	fyne.SetCurrentApp(fynetest.NewApp())

	if !queue.appReplaced() {
		t.Fatal("expected the other app to be noticed")
	}
}

func TestStopIdleTimersAtEnd(t *testing.T) {
	previous := widgets.StartIdleTimer
	defer func() { widgets.StartIdleTimer = previous }()
	started, stopped := 0, 0
	widgets.StartIdleTimer = func(time.Duration, func()) func() {
		started++

		return func() { stopped++ }
	}

	t.Run("starts two", func(t *testing.T) {
		stopIdleTimersAtEnd(t)
		for range 2 {
			widgets.StartIdleTimer(time.Hour, func() {})
		}
	})

	if started != 2 || stopped != 2 {
		t.Fatalf("expected both stopped, got %d of %d", stopped, started)
	}
}
