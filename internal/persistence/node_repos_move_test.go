package persistence

import (
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

// A position time belongs to the place it came with.
func TestNodePositionRepoPositionTimeFollowsThePlace(t *testing.T) {
	f := newUndatedFixture(t)
	first := time.UnixMilli(1_750_000_000_000)
	later := first.Add(time.Hour)
	upsert := func(name string, latitude, longitude *float64, positionAt, observedAt, want time.Time, rows int) {
		t.Helper()
		err := f.position.Upsert(f.ctx, domain.NodePositionUpdate{
			Position: domain.NodePosition{
				NodeID: undatedNodeID, Latitude: latitude, Longitude: longitude,
				PositionUpdatedAt: positionAt, ObservedAt: observedAt, UpdatedAt: time.Now(),
			},
			Type: domain.NodeUpdateTypePositionPacket,
		}, 10)
		if err != nil {
			t.Fatalf("%s: upsert: %v", name, err)
		}
		latest, _, err := f.position.GetLatestByNodeID(f.ctx, undatedNodeID)
		if err != nil {
			t.Fatalf("%s: get: %v", name, err)
		}
		if !latest.PositionUpdatedAt.Equal(want) {
			t.Errorf("%s: position time = %v, want %v", name, latest.PositionUpdatedAt, want)
		}
		history, err := f.position.ListHistoryByNodeID(f.ctx, domain.NodeHistoryQuery{NodeID: undatedNodeID})
		if err != nil {
			t.Fatalf("%s: history: %v", name, err)
		}
		if len(history) != rows {
			t.Errorf("%s: history rows = %d, want %d", name, len(history), rows)
		}
	}
	a, b, c := 10.0, 11.0, 20.0

	upsert("live", &a, &c, first, first, first, 1)
	upsert("same place without a time", &a, &c, time.Time{}, later, first, 1)
	upsert("without coordinates", nil, nil, time.Time{}, later, first, 1)
	upsert("older update", &a, &c, first.Add(-time.Hour), later, first, 1)
	upsert("moved without a time", &b, &c, time.Time{}, later, time.Time{}, 2)
	upsert("the same replay", &b, &c, time.Time{}, later.Add(time.Hour), time.Time{}, 2)
	upsert("live at the same place", &b, &c, later, later, later, 3)
	upsert("moved without any time", &b, &b, time.Time{}, time.Time{}, time.Time{}, 3)
}
