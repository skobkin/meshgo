package ui

import (
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

// uiQueue holds UI callbacks until the test goroutine runs them. The Fyne test
// driver would otherwise run them on the caller, next to the test's own widget
// access.
type uiQueue struct {
	mu      sync.Mutex
	pending []func()
}

func (q *uiQueue) post(callback func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, callback)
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
	for time.Now().Before(deadline) {
		q.run()
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition was not met before timeout")
}

// runNext waits for a callback to be queued and runs what is queued then. It is
// for callbacks which leave nothing to wait for.
func (q *uiQueue) runNext(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(nodeStoreListenerTimeout)
	for time.Now().Before(deadline) {
		q.mu.Lock()
		queued := len(q.pending)
		q.mu.Unlock()
		if queued > 0 {
			q.run()

			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no callback was queued before timeout")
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

// useQueuedUI routes fyne.Do and node store callbacks into the returned queue.
// Node store listeners keep posting there after the test has ended.
func useQueuedUI(t *testing.T) *uiQueue {
	t.Helper()
	previousApp := fyne.CurrentApp()
	previousSchedule := scheduleOnUI
	base := fynetest.NewApp()
	queue := &uiQueue{}
	fyne.SetCurrentApp(queuedUIApp{App: base, driver: queuedUIDriver{Driver: base.Driver(), queue: queue}})
	scheduleOnUI = queue.post
	t.Cleanup(func() {
		scheduleOnUI = previousSchedule
		fyne.SetCurrentApp(previousApp)
	})

	return queue
}
