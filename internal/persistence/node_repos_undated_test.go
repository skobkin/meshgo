package persistence

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

type undatedFixture struct {
	t         *testing.T
	ctx       context.Context
	db        *sql.DB
	core      *NodeCoreRepo
	position  *NodePositionRepo
	telemetry *NodeTelemetryRepo
}

func newUndatedFixture(t *testing.T) undatedFixture {
	t.Helper()

	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	return undatedFixture{
		t: t, ctx: ctx, db: db,
		core:      NewNodeCoreRepo(db),
		position:  NewNodePositionRepo(db),
		telemetry: NewNodeTelemetryRepo(db),
	}
}

const undatedNodeID = "!00000008"

// write stores what the codec makes of a position and a telemetry packet.
func (f undatedFixture) write(at time.Time, latitude float64, battery uint32) {
	f.t.Helper()

	longitude := 20.0
	err := f.core.Upsert(f.ctx, domain.NodeCoreUpdate{
		Core: domain.NodeCore{NodeID: undatedNodeID, LastHeardAt: at, UpdatedAt: time.Now()},
		Type: domain.NodeUpdateTypePositionPacket,
	}, 10)
	if err != nil {
		f.t.Fatalf("upsert core: %v", err)
	}
	err = f.position.Upsert(f.ctx, domain.NodePositionUpdate{
		Position: domain.NodePosition{
			NodeID: undatedNodeID, Latitude: &latitude, Longitude: &longitude,
			ObservedAt: at, UpdatedAt: time.Now(),
		},
		Type: domain.NodeUpdateTypePositionPacket,
	}, 10)
	if err != nil {
		f.t.Fatalf("upsert position: %v", err)
	}
	err = f.telemetry.Upsert(f.ctx, domain.NodeTelemetryUpdate{
		Telemetry: domain.NodeTelemetry{NodeID: undatedNodeID, BatteryLevel: &battery, ObservedAt: at, UpdatedAt: time.Now()},
		Type:      domain.NodeUpdateTypeTelemetryPacket,
	}, 10)
	if err != nil {
		f.t.Fatalf("upsert telemetry: %v", err)
	}
}

func (f undatedFixture) check(name string, heard time.Time, latitude float64, battery uint32, history int) {
	f.t.Helper()

	core, _, err := f.core.GetByNodeID(f.ctx, undatedNodeID)
	if err != nil {
		f.t.Fatalf("get core: %v", err)
	}
	position, _, err := f.position.GetLatestByNodeID(f.ctx, undatedNodeID)
	if err != nil {
		f.t.Fatalf("get position: %v", err)
	}
	telemetry, _, err := f.telemetry.GetLatestByNodeID(f.ctx, undatedNodeID)
	if err != nil {
		f.t.Fatalf("get telemetry: %v", err)
	}
	for kind, got := range map[string]time.Time{
		"last heard": core.LastHeardAt, "position": position.ObservedAt, "telemetry": telemetry.ObservedAt,
	} {
		if !got.Equal(heard) {
			f.t.Errorf("%s: %s time = %v, want %v", name, kind, got, heard)
		}
	}
	if !position.PositionUpdatedAt.IsZero() {
		f.t.Errorf("%s: position time = %v", name, position.PositionUpdatedAt)
	}
	if position.Latitude == nil || *position.Latitude != latitude || telemetry.BatteryLevel == nil || *telemetry.BatteryLevel != battery {
		f.t.Errorf("%s: latest values %v %v", name, position.Latitude, telemetry.BatteryLevel)
	}
	query := domain.NodeHistoryQuery{NodeID: undatedNodeID}
	positions, err := f.position.ListHistoryByNodeID(f.ctx, query)
	if err != nil {
		f.t.Fatalf("position history: %v", err)
	}
	samples, err := f.telemetry.ListHistoryByNodeID(f.ctx, query)
	if err != nil {
		f.t.Fatalf("telemetry history: %v", err)
	}
	if len(positions) != history || len(samples) != history {
		f.t.Errorf("%s: history = %d positions, %d telemetry, want %d", name, len(positions), len(samples), history)
	}
}

func TestNodeReposUndatedValuesOfAnUnknownNode(t *testing.T) {
	f := newUndatedFixture(t)

	f.write(time.Time{}, 1, 50)
	f.write(time.Time{}, 1, 50)
	f.check("replayed twice", time.Time{}, 1, 50, 0)

	heard := time.UnixMilli(1_750_000_000_000)
	f.write(heard, 1, 50)
	f.check("then heard with the same values", heard, 1, 50, 1)
}

func TestNodeReposUndatedValuesKeepStoredTimes(t *testing.T) {
	f := newUndatedFixture(t)
	heard := time.UnixMilli(1_750_000_000_000)

	f.write(heard, 1, 50)
	f.write(time.Time{}, 1, 50)
	f.check("same values", heard, 1, 50, 1)

	f.write(time.Time{}, 2, 40)
	f.write(time.Time{}, 2, 40)
	f.check("newer values", heard, 2, 40, 1)

	later := heard.Add(time.Hour)
	f.write(later, 2, 40)
	f.check("which are heard later", later, 2, 40, 2)
	f.write(later.Add(time.Hour), 2, 40)
	f.check("and again", later.Add(time.Hour), 2, 40, 2)
}

// A replay with a clock carries the time when the node was last heard, which may
// be older than what is stored.
func TestNodeReposOlderReplayDoesNotMoveLastHeardBack(t *testing.T) {
	f := newUndatedFixture(t)
	heard := time.UnixMilli(1_750_000_000_000)

	f.write(heard, 1, 50)
	f.write(heard.Add(-time.Hour), 1, 50)
	core, _, err := f.core.GetByNodeID(f.ctx, undatedNodeID)
	if err != nil || !core.LastHeardAt.Equal(heard) {
		t.Fatalf("last heard = %v, %v", core.LastHeardAt, err)
	}
	f.write(heard.Add(time.Hour), 1, 50)
	f.check("newer", heard.Add(time.Hour), 1, 50, 1)
}
