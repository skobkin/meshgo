package mqttproxy

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
)

const (
	queueSize       = 32
	dropLogInterval = time.Minute
)

// queue keeps the latest items for one reader. It never makes the writer wait.
type queue[T any] struct {
	logger *slog.Logger
	name   string
	ready  chan struct{}

	mu       sync.Mutex
	items    []T
	dropped  int // since the last log entry
	loggedAt time.Time
}

func newQueue[T any](logger *slog.Logger, name string) *queue[T] {
	return &queue[T]{logger: logger, name: name, ready: make(chan struct{}, 1)}
}

// put adds an item, in place of the oldest one if the queue is full.
func (q *queue[T]) put(item T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == queueSize {
		q.items = q.items[1:]
		q.noteDrop()
	}
	q.items = append(q.items, item)
	signal(q.ready)
}

// putBack returns an item which was taken last, unless newer ones have filled the
// queue.
func (q *queue[T]) putBack(item T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == queueSize {
		q.noteDrop()

		return
	}
	q.items = slices.Insert(q.items, 0, item)
	signal(q.ready)
}

func (q *queue[T]) noteDrop() {
	q.dropped++
	if time.Since(q.loggedAt) >= dropLogInterval {
		q.logger.Warn("MQTT proxy drops messages", "count", q.dropped, "queue", q.name)
		q.dropped, q.loggedAt = 0, time.Now()
	}
}

// take waits for an item. It reports false if ctx has ended.
func (q *queue[T]) take(ctx context.Context) (T, bool) {
	for {
		// A canceled reader must leave the items to the next one.
		if ctx.Err() == nil {
			if item, ok := q.next(); ok {
				return item, true
			}
		}
		select {
		case <-q.ready:
		case <-ctx.Done():
			var none T

			return none, false
		}
	}
}

func (q *queue[T]) next() (T, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		var none T

		return none, false
	}
	item := q.items[0]
	q.items = q.items[1:]

	return item, true
}
