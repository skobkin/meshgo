package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
)

type nodeLinkFixture struct {
	*channelFixture
	repo    *persistence.NodeLinkRepo
	store   *domain.NodeLinkStore
	service *NodeLinkService
}

func newNodeLinkFixture(t *testing.T, configure ...func(*NodeLinkService)) *nodeLinkFixture {
	t.Helper()
	f := &nodeLinkFixture{channelFixture: newChannelFixture(t, 64)}
	f.repo = persistence.NewNodeLinkRepo(f.db)
	f.store = domain.NewNodeLinkStore()
	f.service = NewNodeLinkService(slog.New(slog.DiscardHandler), f.bus, f.store, f.repo, f.queue)
	f.rt.Domain.NodeLinkStore = f.store
	f.rt.Connectivity.Links = f.service
	for _, apply := range configure {
		apply(f.service)
	}
	f.service.Start(f.ctx)

	return f
}

func linkReport(receivedAt time.Time, targets ...string) domain.NodeLinkReport {
	report := domain.NodeLinkReport{ReceivedAt: receivedAt}
	for _, to := range targets {
		report.Links = append(report.Links, domain.NodeLink{
			From: "!00000001", To: to, Source: domain.NodeLinkDirect, HeardAt: receivedAt,
		})
	}

	return report
}

func (f *nodeLinkFixture) publish(targets ...string) {
	f.bus.Publish(bus.TopicNodeLinks, linkReport(time.Now(), targets...))
}

func (f *nodeLinkFixture) expectInMemory(count int) {
	f.t.Helper()
	f.eventually(fmt.Sprintf("want %d pairs", count), func() (bool, string) {
		got := f.store.Snapshot(time.Now())

		return len(got) == count, fmt.Sprint(got)
	})
}

func (f *nodeLinkFixture) stored() []string {
	f.t.Helper()
	items, err := f.repo.List(context.Background())
	if err != nil {
		f.t.Fatalf("list links: %v", err)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.To)
	}
	slices.Sort(out)

	return out
}

func (f *nodeLinkFixture) expectStored(want ...string) {
	f.t.Helper()
	if got := f.stored(); !slices.Equal(got, want) {
		f.t.Fatalf("stored %v, want %v", got, want)
	}
}

func TestNodeLinkServiceWritesInBatches(t *testing.T) {
	f := newNodeLinkFixture(t)
	f.publish("!00000002")
	f.publish("!00000003", "!00000002")
	f.expectInMemory(2)
	f.expectStored()

	f.service.Flush(context.Background())
	f.expectStored("!00000002", "!00000003")
}

func TestNodeLinkServiceWritesPeriodically(t *testing.T) {
	f := newNodeLinkFixture(t, func(s *NodeLinkService) { s.flushInterval = 10 * time.Millisecond })
	f.publish("!00000002")

	f.eventually("want a stored link", func() (bool, string) {
		got := f.stored()

		return len(got) == 1, fmt.Sprint(got)
	})
}

func TestNodeLinkServiceWritesOnClose(t *testing.T) {
	f := newNodeLinkFixture(t)
	f.publish("!00000002")
	f.expectInMemory(1)

	f.service.Close()
	f.expectStored("!00000002")
}

// A signal stops the queue before the app closes, and the last batch must not
// be lost with it.
func TestNodeLinkServiceWritesOnCloseAfterTheQueueStopped(t *testing.T) {
	f := newNodeLinkFixture(t)
	ctx, cancel := context.WithCancel(f.ctx)
	queue := persistence.NewWriterQueue(slog.New(slog.DiscardHandler), 8)
	queue.Start(ctx)
	f.service.queue = queue
	f.publish("!00000002")
	f.expectInMemory(1)
	cancel()

	f.service.Close()
	f.expectStored("!00000002")
}

func TestNodeLinkServiceClearDatabaseDropsPending(t *testing.T) {
	f := newNodeLinkFixture(t)
	f.publish("!00000002")
	f.expectInMemory(1)
	f.service.Flush(context.Background())
	f.publish("!00000003")
	f.expectInMemory(2)
	beforeClear := time.Now()

	if err := f.rt.ClearDatabase(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	f.expectInMemory(0)
	f.service.Flush(context.Background())
	f.expectStored()

	// Received before the clear, but read after it.
	f.bus.Publish(bus.TopicNodeLinks, linkReport(beforeClear, "!00000004"))
	f.publish("!00000005")
	f.expectInMemory(1)
	f.service.Flush(context.Background())
	f.expectStored("!00000005")
}

func TestNodeLinkServiceKeepsABatchWhichFailed(t *testing.T) {
	f := newNodeLinkFixture(t)
	if _, err := f.db.Exec(`ALTER TABLE node_links RENAME TO node_links_away`); err != nil {
		t.Fatalf("rename: %v", err)
	}
	f.publish("!00000002")
	f.expectInMemory(1)
	f.service.Flush(context.Background())
	if _, err := f.db.Exec(`ALTER TABLE node_links_away RENAME TO node_links`); err != nil {
		t.Fatalf("rename back: %v", err)
	}

	f.service.Flush(context.Background())
	f.expectStored("!00000002")
}

func TestLoadNodeLinksPrunesOldOnes(t *testing.T) {
	f := newNodeLinkFixture(t)
	now := time.Now()
	old := domain.NodeLink{From: "!00000001", To: "!00000002", Source: domain.NodeLinkDirect, HeardAt: now.Add(-domain.NodeLinkMaxAge - time.Hour)}
	fresh := domain.NodeLink{From: "!00000001", To: "!00000003", Source: domain.NodeLinkDirect, HeardAt: now.Add(-time.Hour)}
	ahead := domain.NodeLink{From: "!00000001", To: "!00000004", Source: domain.NodeLinkDirect, HeardAt: now.Add(time.Hour)}
	if err := f.repo.UpsertAll(f.ctx, []domain.NodeLink{old, fresh, ahead}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	store := domain.NewNodeLinkStore()
	if err := LoadNodeLinks(f.ctx, store, f.repo); err != nil {
		t.Fatalf("load: %v", err)
	}
	f.expectStored("!00000003")
	if got := store.Snapshot(time.Now()); len(got) != 1 || got[0].B != "!00000003" {
		t.Fatalf("unexpected links: %+v", got)
	}
}
