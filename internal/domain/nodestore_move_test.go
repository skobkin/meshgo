package domain

import (
	"testing"
	"time"
)

// A position time belongs to the place it came with.
func TestNodeStorePositionTimeFollowsThePlace(t *testing.T) {
	t.Parallel()

	first := time.Unix(1_750_000_000, 0)
	later := first.Add(time.Hour)
	store := NewNodeStore()
	upsert := func(name string, latitude, longitude float64, at, want time.Time) {
		t.Helper()
		store.Upsert(nodeFromPosition(NodePosition{NodeID: "!1", Latitude: &latitude, Longitude: &longitude, PositionUpdatedAt: at}))
		if node, _ := store.Get("!1"); !node.PositionUpdatedAt.Equal(want) {
			t.Fatalf("%s: position time = %v, want %v", name, node.PositionUpdatedAt, want)
		}
	}

	upsert("live", 10, 20, first, first)
	upsert("same place without a time", 10, 20, time.Time{}, first)
	store.Upsert(Node{NodeID: "!1"})
	if node, _ := store.Get("!1"); !node.PositionUpdatedAt.Equal(first) {
		t.Fatalf("update without coordinates: %v", node.PositionUpdatedAt)
	}
	upsert("older update", 10, 20, first.Add(-time.Hour), first)
	upsert("moved north without a time", 11, 20, time.Time{}, time.Time{})
	upsert("and again", 11, 20, time.Time{}, time.Time{})
	upsert("heard there", 11, 20, later, later)
	upsert("moved east without a time", 11, 21, time.Time{}, time.Time{})
}

// The receive time belongs to the place too, and only a live packet tells it.
func TestNodeStorePositionReceiveTime(t *testing.T) {
	t.Parallel()

	first := time.Unix(1_750_000_000, 0)
	later := first.Add(time.Hour)
	store := NewNodeStore()
	upsert := func(name string, live bool, latitude float64, observedAt, want time.Time) {
		t.Helper()
		longitude := 20.0
		store.Upsert(nodeFromPositionUpdate(NodePositionUpdate{
			Position:     NodePosition{NodeID: "!1", Latitude: &latitude, Longitude: &longitude, ObservedAt: observedAt},
			ReceivedLive: live,
		}))
		if node, _ := store.Get("!1"); !node.PositionObservedAt.Equal(want) {
			t.Fatalf("%s: receive time = %v, want %v", name, node.PositionObservedAt, want)
		}
	}

	upsert("NodeDB only", false, 10, later, time.Time{})
	upsert("live", true, 10, first, first)
	upsert("NodeDB or replay of the same place", false, 10, later, first)
	store.Upsert(Node{NodeID: "!1"})
	if node, _ := store.Get("!1"); !node.PositionObservedAt.Equal(first) {
		t.Fatalf("update without coordinates: %v", node.PositionObservedAt)
	}
	upsert("heard again", true, 10, later, later)
	upsert("older update", true, 10, first, later)
	upsert("moved without a live packet", false, 11, later, time.Time{})
	upsert("heard there", true, 11, later, later)
}

func TestNodePositionCurrentAt(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_750_000_000, 0)
	past, older, future := now.Add(-time.Hour), now.Add(-2*time.Hour), now.Add(time.Hour)
	tests := []struct {
		name string
		node Node
		want time.Time
		ok   bool
	}{
		{"received later", Node{PositionObservedAt: past, PositionUpdatedAt: older, LastHeardAt: now}, past, true},
		{"position time later", Node{PositionObservedAt: older, PositionUpdatedAt: past, LastHeardAt: now}, past, true},
		{"sender ahead", Node{PositionObservedAt: older, PositionUpdatedAt: future}, now, true},
		{"receive time ahead", Node{PositionObservedAt: future}, now, true},
		{"last heard", Node{LastHeardAt: past}, past, true},
		{"last heard ahead", Node{LastHeardAt: future}, now, true},
		{"no times at all", Node{}, time.Time{}, false},
	}
	for _, tt := range tests {
		got, ok := tt.node.PositionCurrentAt(now)
		if !got.Equal(tt.want) || ok != tt.ok {
			t.Errorf("%s: got %v, %v, want %v, %v", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}
