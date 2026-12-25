package radio

import (
	"sync"
	"time"
)

// A request for a download can get lost while the node still answers
// heartbeats, so it is repeated, less often each time.
const (
	initialRepeatWait = 30 * time.Second
	maxRepeatWait     = 5 * time.Minute
)

// downloadState tracks whether data asked for with want_config is still awaited.
type downloadState struct {
	mu           sync.Mutex
	pending      bool
	lastActivity time.Time // the last request or part of a download
	wait         time.Duration
}

// reset forgets a download: it has completed or its connection is gone.
func (d *downloadState) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = false
	d.wait = initialRepeatWait
}

// requested marks a download as pending.
func (d *downloadState) requested() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending = true
	d.lastActivity = time.Now()
}

// progressed postpones the repeat, because a part of a download has arrived.
func (d *downloadState) progressed() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastActivity = time.Now()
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
