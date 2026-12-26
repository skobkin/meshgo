package domain

import (
	"testing"
	"time"
)

func TestNodeStoreReplaysDoNotMoveTimesBack(t *testing.T) {
	t.Parallel()

	heard := time.Unix(1_750_000_000, 0)
	latitude, longitude := 1.0, 2.0
	store := NewNodeStore()
	store.Upsert(Node{
		NodeID: "!1", Latitude: &latitude, Longitude: &longitude, LastHeardAt: heard, PositionUpdatedAt: heard,
	})

	for _, at := range []time.Time{{}, heard.Add(-time.Hour)} {
		store.Upsert(nodeFromCore(NodeCore{NodeID: "!1", LastHeardAt: at}))
		store.Upsert(nodeFromPosition(NodePosition{NodeID: "!1", Latitude: &latitude, Longitude: &longitude, PositionUpdatedAt: at}))
		node, _ := store.Get("!1")
		if !node.LastHeardAt.Equal(heard) || !node.PositionUpdatedAt.Equal(heard) {
			t.Fatalf("after %v: heard %v, position %v", at, node.LastHeardAt, node.PositionUpdatedAt)
		}
	}
}
