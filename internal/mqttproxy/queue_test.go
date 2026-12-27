package mqttproxy

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestQueueLogsDropsOnceAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		queue := newQueue[int](slog.New(slog.NewTextHandler(&out, nil)), "test")
		for i := range queueSize + 10 {
			queue.put(i)
		}
		time.Sleep(time.Minute)
		queue.put(0)
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[0], "count=1 ") || !strings.Contains(lines[1], "count=10 ") {
			t.Fatalf("log: %s", out.String())
		}
	})
}

func TestQueueTakeWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue := newQueue[int](slog.New(slog.DiscardHandler), "test")
		time.AfterFunc(time.Second, func() { queue.put(5) })
		if got, ok := queue.take(t.Context()); !ok || got != 5 {
			t.Fatalf("got %d, %v", got, ok)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if got, ok := queue.take(ctx); ok {
			t.Fatalf("got %d from an empty queue", got)
		}
	})
}

func TestQueuePutBack(t *testing.T) {
	q := newQueue[int](slog.New(slog.DiscardHandler), "test")
	for i := range queueSize {
		q.put(i)
	}
	first, _ := q.next()
	q.putBack(first)
	if len(q.items) != queueSize || q.items[0] != 0 || q.items[1] != 1 {
		t.Fatalf("expected the item to be the first again, got %v", q.items)
	}

	first, _ = q.next()
	q.put(queueSize)
	q.putBack(first)
	if len(q.items) != queueSize || q.items[0] != 1 {
		t.Fatalf("expected newer items to be kept instead, got %v", q.items)
	}
}

func TestQueueKeepsItemsFromACanceledReader(t *testing.T) {
	q := newQueue[int](slog.New(slog.DiscardHandler), "test")
	q.put(1)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	if item, ok := q.take(canceled); ok {
		t.Fatalf("a canceled reader got %d", item)
	}
	if item, ok := q.next(); !ok || item != 1 {
		t.Fatalf("expected the item to stay for the next reader, got %d, %v", item, ok)
	}
}
