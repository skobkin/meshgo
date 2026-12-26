package persistence

import (
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNodeCoreRepoListBreaksTiesByID(t *testing.T) {
	f := newUndatedFixture(t)
	for _, id := range []string{"!00000003", "!00000001", "!00000002"} {
		err := f.core.Upsert(f.ctx, domain.NodeCoreUpdate{
			Core: domain.NodeCore{NodeID: id, UpdatedAt: time.Now()},
			Type: domain.NodeUpdateTypePositionPacket,
		}, 10)
		if err != nil {
			t.Fatalf("upsert core: %v", err)
		}
	}
	items, err := f.core.ListSortedByLastHeard(f.ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var got []string
	for _, item := range items {
		got = append(got, item.NodeID)
	}
	if !slices.Equal(got, []string{"!00000001", "!00000002", "!00000003"}) {
		t.Fatalf("order = %v", got)
	}
}
