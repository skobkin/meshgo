package domain

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
)

const nodeStoreEventTimeout = 5 * time.Second

func newNodeStoreTestBus(t *testing.T) (context.Context, *bus.PubSubBus) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	messageBus := bus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	// The bus stays open: closing it would leave store goroutines blocked on it.
	t.Cleanup(cancel)

	return ctx, messageBus
}

func waitNodeStoreChanged(t *testing.T, sub bus.Subscription) {
	t.Helper()
	select {
	case msg := <-sub:
		if _, ok := msg.(NodeStoreChanged); !ok {
			t.Fatalf("unexpected payload: %T", msg)
		}
	case <-time.After(nodeStoreEventTimeout):
		t.Fatalf("timed out waiting for node store change")
	}
}

func TestNodeStorePublishesAppliedChangeToEverySubscriber(t *testing.T) {
	ctx, messageBus := newNodeStoreTestBus(t)
	subscribers := []bus.Subscription{
		messageBus.Subscribe(bus.TopicNodeStoreChanged),
		messageBus.Subscribe(bus.TopicNodeStoreChanged),
		messageBus.Subscribe(bus.TopicNodeStoreChanged),
	}
	store := NewNodeStore()
	store.Start(ctx, messageBus)

	store.Upsert(Node{NodeID: "!00000001", LongName: "Alpha"})

	for _, sub := range subscribers {
		waitNodeStoreChanged(t, sub)
		if node, ok := store.Get("!00000001"); !ok || node.LongName != "Alpha" {
			t.Fatalf("expected change to be applied before the event, got %+v", node)
		}
	}
}

func TestNodeStorePublishesLoadBeforeStartAndReset(t *testing.T) {
	ctx, messageBus := newNodeStoreTestBus(t)
	sub := messageBus.Subscribe(bus.TopicNodeStoreChanged)
	store := NewNodeStore()

	store.Load([]Node{{NodeID: "!00000001"}})
	store.Start(ctx, messageBus)
	waitNodeStoreChanged(t, sub)

	store.Reset()
	waitNodeStoreChanged(t, sub)
	if nodes := store.SnapshotSorted(); len(nodes) != 0 {
		t.Fatalf("expected empty store after reset, got %d nodes", len(nodes))
	}
}

func TestNodeStoreBurstDoesNotDeadlockBus(t *testing.T) {
	const nodeCount = 2000

	ctx, messageBus := newNodeStoreTestBus(t)
	sub := messageBus.Subscribe(bus.TopicNodeStoreChanged)
	store := NewNodeStore()
	store.Start(ctx, messageBus)

	seenAll := make(chan struct{})
	go func() {
		for range sub {
			if len(store.SnapshotSorted()) == nodeCount {
				close(seenAll)

				return
			}
		}
	}()
	go func() {
		for i := range nodeCount {
			messageBus.Publish(bus.TopicNodeCore, NodeCoreUpdate{Core: NodeCore{NodeID: fmt.Sprintf("!%08x", i+1)}})
		}
	}()

	select {
	case <-seenAll:
	case <-time.After(nodeStoreEventTimeout):
		t.Fatalf("timed out: subscriber did not see all %d nodes", nodeCount)
	}
}
