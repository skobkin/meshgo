package radio

import (
	"sync"
	"sync/atomic"
	"time"
)

// A request for a download can get lost while the node still answers
// heartbeats, so it is repeated, less often each time.
const (
	initialRepeatWait = 30 * time.Second
	maxRepeatWait     = 5 * time.Minute
)

// downloadState tracks whether data asked for with want_config is still awaited.
// It is safe for concurrent use.
type downloadState struct {
	mu      sync.Mutex
	pending bool
	// started is set while the node sends the download which was asked for last.
	started      bool
	lastActivity time.Time // the last request or part of a download
	wait         time.Duration
	// full makes the next requests ask for everything.
	full bool
	// The last request: the id it was sent with, the channel epoch at that time
	// and its number.
	id     uint32
	epoch  uint64
	number uint64
	// requests counts the requests recorded.
	requests uint64
}

// reset forgets everything, because the connection is new.
func (d *downloadState) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = false
	d.started = false
	d.full = false
	d.wait = initialRepeatWait
	d.id = 0
}

// requested records a request which is about to be written. It reads the epoch
// under the lock, so that whoever starts a new epoch and then finds the request
// not counted yet can rely on it to belong to that epoch.
func (d *downloadState) requested(id uint32, epoch *atomic.Uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = true
	d.started = false
	d.lastActivity = time.Now()
	d.id = id
	d.epoch = epoch.Load()
	d.number++
	d.requests++
}

func (d *downloadState) requestCount() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.requests
}

// expect marks that data has to be asked for, and starts the waits over.
func (d *downloadState) expect() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.expectLocked()
}

// requireFull makes requests ask for everything until one of them succeeds. No
// request made so far counts any more.
func (d *downloadState) requireFull() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.full = true
	d.id = 0
	d.number++
	d.expectLocked()
}

func (d *downloadState) expectLocked() {
	d.pending = true
	d.started = false
	d.lastActivity = time.Now()
	d.wait = initialRepeatWait
}

func (d *downloadState) needsFull() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.full
}

// progressed postpones the repeat, because a part of a download has arrived.
// starts is set on the first part. It reports whether the part belongs to the
// download which is awaited.
func (d *downloadState) progressed(starts bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastActivity = time.Now()
	d.started = d.started || starts

	return d.pending && d.started
}

// answered returns the number and channel epoch of the last request, if id is
// the one it was sent with.
func (d *downloadState) answered(id uint32) (number, epoch uint64, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.number, d.epoch, id == d.id
}

// completed ends the wait, unless another request has been made since the one
// with this number.
func (d *downloadState) completed(number uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if number != d.number {
		return
	}
	d.pending = false
	d.full = false
	d.wait = initialRepeatWait
}

// failed keeps a download which was of no use to be repeated.
func (d *downloadState) failed() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = true
	d.started = false
}

// repeatDue reports whether a pending download has stalled. If it has, the
// caller must request it again, and the next wait is longer.
func (d *downloadState) repeatDue() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.pending || time.Since(d.lastActivity) < d.wait {
		return false
	}
	d.wait = min(2*d.wait, maxRepeatWait)

	return true
}
