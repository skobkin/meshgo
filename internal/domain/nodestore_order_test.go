package domain

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// Nodes without a time of hearing are common and must not reshuffle.
func TestNodeStoreSnapshotSortedBreaksTiesByID(t *testing.T) {
	t.Parallel()

	store := NewNodeStore()
	var want []string
	for i := range 40 {
		id := fmt.Sprintf("!%08x", i)
		want = append(want, id)
		store.Upsert(Node{NodeID: id})
	}
	store.Upsert(Node{NodeID: "!ffffffff", LastHeardAt: time.Unix(1_750_000_000, 0)})
	want = append([]string{"!ffffffff"}, want...)

	for range 20 {
		var got []string
		for _, node := range store.SnapshotSorted() {
			got = append(got, node.NodeID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("order = %v", got)
		}
	}
}
