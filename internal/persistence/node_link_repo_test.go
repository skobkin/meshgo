package persistence

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func openLinkDB(t *testing.T) *NodeLinkRepo {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	return NewNodeLinkRepo(db)
}

func linkTargets(t *testing.T, repo *NodeLinkRepo) []string {
	t.Helper()
	items, err := repo.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.To)
	}
	slices.Sort(out)

	return out
}

func TestNodeLinkRepo(t *testing.T) {
	ctx := context.Background()
	repo := openLinkDB(t)
	at := time.UnixMilli(1_800_000_000_000)
	snr := 0.0
	first := domain.NodeLink{From: "!00000001", To: "!00000002", Source: domain.NodeLinkTraceroute, HeardAt: at}
	second := domain.NodeLink{
		From: "!00000001", To: "!00000003", SNR: &snr, SNRAt: at.Add(-time.Minute),
		Source: domain.NodeLinkDirect, HeardAt: at.Add(time.Hour),
	}
	if err := repo.UpsertAll(ctx, []domain.NodeLink{first, second}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	second.HeardAt = at.Add(2 * time.Hour)
	if err := repo.UpsertAll(ctx, []domain.NodeLink{second}); err != nil {
		t.Fatalf("upsert again: %v", err)
	}

	items, err := repo.List(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("list: %v %+v", err, items)
	}
	slices.SortFunc(items, func(a, b domain.NodeLink) int { return a.HeardAt.Compare(b.HeardAt) })
	if got := items[0]; got.SNR != nil || !got.SNRAt.IsZero() || got.Source != domain.NodeLinkTraceroute || !got.HeardAt.Equal(at) {
		t.Fatalf("unexpected first: %+v", got)
	}
	if got := items[1]; got.SNR == nil || *got.SNR != 0 || !got.SNRAt.Equal(second.SNRAt) || !got.HeardAt.Equal(second.HeardAt) {
		t.Fatalf("unexpected second: %+v", got)
	}

	future := domain.NodeLink{From: "!00000001", To: "!00000004", Source: domain.NodeLinkDirect, HeardAt: at.Add(100 * time.Hour)}
	if err := repo.UpsertAll(ctx, []domain.NodeLink{future}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := repo.DeleteOutside(ctx, at.Add(time.Hour), at.Add(2*time.Hour)); err != nil {
		t.Fatalf("delete outside: %v", err)
	}
	if got := linkTargets(t, repo); !slices.Equal(got, []string{"!00000003"}) {
		t.Fatalf("after pruning: %v", got)
	}
}

func TestClearDatabaseRemovesNodeLinks(t *testing.T) {
	ctx := context.Background()
	repo := openLinkDB(t)
	link := domain.NodeLink{From: "!00000001", To: "!00000002", Source: domain.NodeLinkDirect, HeardAt: time.Now()}
	if err := repo.UpsertAll(ctx, []domain.NodeLink{link}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := ClearDatabase(ctx, repo.db); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := linkTargets(t, repo); len(got) != 0 {
		t.Fatalf("expected none, got %v", got)
	}
}

func TestOpenMigratesV17ToV18(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, stmt := range []string{`DROP TABLE node_links`, `PRAGMA user_version = 17`} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("downgrade: %v", err)
		}
	}
	if err := NewWaypointRepo(db).Upsert(ctx, testWaypoint(1, "channel:0")); err != nil {
		t.Fatalf("upsert waypoint: %v", err)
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
	if got := listWaypoints(t, NewWaypointRepo(migrated)); len(got) != 1 {
		t.Fatalf("waypoints lost: %+v", got)
	}
	link := domain.NodeLink{From: "!00000001", To: "!00000002", Source: domain.NodeLinkDirect, HeardAt: time.Now()}
	if err := NewNodeLinkRepo(migrated).UpsertAll(ctx, []domain.NodeLink{link}); err != nil {
		t.Fatalf("upsert link: %v", err)
	}
}
