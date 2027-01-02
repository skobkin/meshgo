package persistence

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func testWaypoint(id uint32, chatKey string) domain.Waypoint {
	return domain.Waypoint{
		ID: id, From: "!00000002", LockedTo: "!00000002", Latitude: 55.5, Longitude: -37.5,
		Name: "Camp", Description: "Tents", Icon: 0x26fa, Expire: time.UnixMilli(1_800_000_000_000),
		ChatKey: chatKey, UpdatedAt: time.UnixMilli(1_700_000_000_000), Payload: []byte{1, 2},
	}
}

func listWaypoints(t *testing.T, repo *WaypointRepo) []domain.Waypoint {
	t.Helper()
	out, err := repo.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	slices.SortFunc(out, func(a, b domain.Waypoint) int { return int(a.ID) - int(b.ID) })

	return out
}

func TestWaypointRepoKeepsTheLatestVersion(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	repo := NewWaypointRepo(db)

	first := testWaypoint(1<<32-1, "channel:0")
	if err := repo.Upsert(ctx, first); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	next := first
	next.Name, next.LockedTo, next.Expire, next.Payload = "New", "", time.Time{}, nil
	if err := repo.Upsert(ctx, next); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if got := listWaypoints(t, repo); len(got) != 1 || !reflect.DeepEqual(got[0], next) {
		t.Fatalf("got %+v, want %+v", got, next)
	}
	if err := repo.Delete(ctx, first.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := listWaypoints(t, repo); len(got) != 0 {
		t.Fatalf("expected none, got %+v", got)
	}
}

func TestClearDatabaseRemovesWaypoints(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := NewWaypointRepo(db).Upsert(ctx, testWaypoint(1, "channel:0")); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := ClearDatabase(ctx, db); err != nil {
		t.Fatalf("clear: %v", err)
	}
	_ = db.Close()

	db, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if got := listWaypoints(t, NewWaypointRepo(db)); len(got) != 0 {
		t.Fatalf("expected none, got %+v", got)
	}
}

func TestOpenMigratesV16ToV17(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	old := channelFixture{t: t, db: db, repo: NewChannelRepo(db)}
	old.incoming("channel:0", "a")
	for _, stmt := range []string{`DROP TABLE waypoints`, `PRAGMA user_version = 16`} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("downgrade: %v", err)
		}
	}
	_ = db.Close()

	migrated, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() { _ = migrated.Close() })
	var version int
	if err := migrated.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 18 {
		t.Fatalf("version %d %v", version, err)
	}
	if err := NewWaypointRepo(migrated).Upsert(ctx, testWaypoint(1, "channel:0")); err != nil {
		t.Fatalf("upsert: %v", err)
	}
}

func TestChannelReconcileMovesWaypoints(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := channelFixture{t: t, db: db, repo: NewChannelRepo(db)}
	repo := NewWaypointRepo(db)
	keys := func() []string {
		var out []string
		for _, w := range listWaypoints(t, repo) {
			out = append(out, w.ChatKey)
		}

		return out
	}
	expect := func(want ...string) {
		t.Helper()
		if got := keys(); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	f.reconcile("A", "B")
	for i, key := range []string{"channel:0", "channel:1", "dm:!00000002"} {
		if err := repo.Upsert(ctx, testWaypoint(uint32(i+1), key)); err != nil {
			t.Fatalf("upsert: %v", err)
		}
	}
	f.reconcile("B", "A")
	expect("channel:1", "channel:0", "dm:!00000002")

	// A removed channel has no chat left, and only its waypoint tells that it had
	// something.
	f.reconcile("B")
	expect(retiredKey("A"), "channel:0", "dm:!00000002")
	f.reconcile("B", "A")
	expect("channel:1", "channel:0", "dm:!00000002")
}
