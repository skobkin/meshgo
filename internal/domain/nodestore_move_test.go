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
