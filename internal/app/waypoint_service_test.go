package app

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
)

// waypointFixture is a channelFixture with a waypoint service on it.
type waypointFixture struct {
	*channelFixture
	repo    *persistence.WaypointRepo
	store   *domain.WaypointStore
	service *WaypointService
	radio   *fakeWaypointRadio
}

func newWaypointFixture(t *testing.T) *waypointFixture {
	t.Helper()
	f := &waypointFixture{channelFixture: newChannelFixture(t, 64), radio: &fakeWaypointRadio{node: "!00000001"}}
	f.repo = persistence.NewWaypointRepo(f.db)
	f.store = domain.NewWaypointStore()
	f.rt.Persistence.WaypointRepo = f.repo
	f.rt.Domain.WaypointStore = f.store
	f.service = NewWaypointService(slog.New(slog.DiscardHandler), f.bus, f.store, f.repo, f.queue, f.rt.Domain.ChatStore, f.radio)
	f.rt.Connectivity.Waypoints = f.service
	f.service.Start(f.ctx)

	return f
}

func (f *waypointFixture) publish(id uint32, chatKey string, change ...func(*domain.WaypointPacket)) {
	lat, lon := 55.5, 37.5
	packet := domain.WaypointPacket{
		ID: id, From: "!00000002", Latitude: &lat, Longitude: &lon, Name: "Camp",
		ChatKey: chatKey, ChatRevision: f.rt.Domain.ChatStore.Revision(),
	}
	for _, apply := range change {
		apply(&packet)
	}
	f.bus.Publish(bus.TopicWaypoint, packet)
}

// expectStored waits for the database to hold the waypoints as name@chat.
func (f *waypointFixture) expectStored(want ...string) {
	f.t.Helper()
	f.eventually(fmt.Sprintf("want %v", want), func() (bool, string) {
		items, err := f.repo.List(f.ctx)
		if err != nil {
			f.t.Fatalf("list waypoints: %v", err)
		}
		got := make([]string, 0, len(items))
		for _, item := range items {
			got = append(got, item.Name+"@"+item.ChatKey)
		}
		slices.Sort(got)

		return slices.Equal(got, want), fmt.Sprint(got)
	})
}

func named(name string) func(*domain.WaypointPacket) {
	return func(p *domain.WaypointPacket) { p.Name = name }
}

func TestWaypointServiceKeepsOneOfTwoQuickPackets(t *testing.T) {
	f := newWaypointFixture(t)
	f.publish(7, "channel:0", named("first"))
	f.publish(7, "channel:0", named("second"))

	f.expectStored("second@channel:0")
	if got := f.service.List(); len(got) != 1 || got[0].Name != "second" {
		t.Fatalf("unexpected list: %+v", got)
	}
	f.publish(7, "channel:0", func(p *domain.WaypointPacket) { p.Expire = 1 })
	f.expectStored()
	if _, ok := f.service.Get(7); ok {
		t.Fatal("expected the waypoint to be gone")
	}
}

func TestWaypointServiceFollowsAChannelMovedBeforeItsWrite(t *testing.T) {
	f := newWaypointFixture(t)
	f.syncChannels("A", "B")
	revision := f.rt.Domain.ChatStore.Revision()
	f.syncChannels("B", "A")

	// Received before the move, written after it.
	f.publish(7, "channel:1", func(p *domain.WaypointPacket) { p.ChatRevision = revision })

	f.expectStored("Camp@channel:0")
	got, ok := f.service.Get(7)
	if !ok || got.ChatKey != "channel:0" || got.ChatRevision != f.rt.Domain.ChatStore.Revision() {
		t.Fatalf("unexpected waypoint: %+v", got)
	}
}

func TestWaypointServiceIsEmptyAfterClearingTheDatabase(t *testing.T) {
	f := newWaypointFixture(t)
	f.publish(8, "channel:0")
	f.expectStored("Camp@channel:0")

	if err := f.rt.ClearDatabase(); err != nil {
		t.Fatalf("clear database: %v", err)
	}
	if got := f.service.List(); len(got) != 0 {
		t.Fatalf("store still has %+v", got)
	}
	loaded := domain.NewWaypointStore()
	if err := LoadWaypoints(f.ctx, loaded, f.repo); err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := loaded.Snapshot(); len(got) != 0 {
		t.Fatalf("loaded %+v", got)
	}
}

// memoryWaypoints is a repository and a queue which runs at once.
type memoryWaypoints struct {
	mu    sync.Mutex
	items map[uint32]domain.Waypoint
}

func (m *memoryWaypoints) Upsert(_ context.Context, w domain.Waypoint) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[w.ID] = w

	return nil
}

func (m *memoryWaypoints) Delete(_ context.Context, id uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.items, id)

	return nil
}

func (m *memoryWaypoints) List(context.Context) ([]domain.Waypoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Collect(maps.Values(m.items)), nil
}

func (m *memoryWaypoints) Enqueue(_ string, fn func(context.Context) error) {
	_ = fn(context.Background())
}

func (m *memoryWaypoints) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	return len(m.items)
}

func TestWaypointServiceRemovesExpiredWaypoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		defer func() {
			cancel()
			// The service leaves the bus first, which a closed one doesn't answer.
			synctest.Wait()
			messageBus.Close()
		}()
		memory := &memoryWaypoints{items: map[uint32]domain.Waypoint{
			1: {ID: 1, Expire: time.Now().Add(-time.Second)},
			2: {ID: 2, Expire: time.Now().Add(time.Hour)},
			3: {ID: 3},
		}}
		store := domain.NewWaypointStore()
		if err := LoadWaypoints(ctx, store, memory); err != nil {
			t.Fatalf("load: %v", err)
		}
		if len(store.Snapshot()) != 2 || memory.count() != 2 {
			t.Fatalf("expected the expired one to be gone: %+v", store.Snapshot())
		}
		service := NewWaypointService(
			slog.New(slog.DiscardHandler), messageBus, store, memory, memory, domain.NewChatStore(), &fakeWaypointRadio{},
		)
		service.Start(ctx)

		time.Sleep(time.Hour - time.Second)
		synctest.Wait()
		if memory.count() != 2 {
			t.Fatal("removed too early")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if _, ok := service.Get(2); ok || memory.count() != 1 {
			t.Fatalf("expected the waypoint to expire: %+v", store.Snapshot())
		}
	})
}

// A packet which comes in while the database is being cleared must not stay in
// the table alone.
func TestWaypointServiceAndTableAgreeAfterClearingTheDatabase(t *testing.T) {
	f := newWaypointFixture(t)
	release := make(chan struct{})
	f.queue.Enqueue("hold", func(context.Context) error {
		<-release

		return nil
	})
	cleared := make(chan error, 1)
	go func() { cleared <- f.rt.ClearDatabase() }()
	// Long enough for the clear to be queued behind the held write.
	time.Sleep(50 * time.Millisecond)
	f.publish(7, "channel:0")
	f.eventually("the waypoint in the store", func() (bool, string) {
		return len(f.store.Snapshot()) == 1, fmt.Sprint(f.store.Snapshot())
	})
	close(release)
	if err := <-cleared; err != nil {
		t.Fatalf("clear database: %v", err)
	}

	if err := f.queue.EnqueueAndWait(f.ctx, "settle", func(context.Context) error { return nil }); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if got := f.service.List(); len(got) != 0 {
		t.Fatalf("store still has %+v", got)
	}
	f.expectStored()
}

// A failed line doesn't stay failed once its waypoint was sent again, also after
// a restart.
func TestWaypointServiceGivesAFailedLineToTheNextVersion(t *testing.T) {
	f := newWaypointFixture(t)
	f.radio.bus = f.bus
	chats := f.rt.Domain.ChatStore
	ctx := f.ctx

	created, err := f.service.Save(ctx, domain.WaypointDraft{Name: "Home"})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	// The lines in memory and as loaded after a restart.
	expectLines := func(want ...string) {
		t.Helper()
		f.eventually(fmt.Sprintf("want lines %v", want), func() (bool, string) {
			saved, err := f.rt.Persistence.MessageRepo.LoadRecentPerChat(ctx, 10)
			if err != nil {
				t.Fatalf("load messages: %v", err)
			}
			restarted := domain.NewChatStore()
			restarted.Load(nil, saved)
			var got []string
			for _, store := range []*domain.ChatStore{chats, restarted} {
				for _, m := range store.Messages("channel:0") {
					got = append(got, fmt.Sprintf("%s %s %d", m.DeviceMessageID, m.Body, m.Status))
				}
			}

			return slices.Equal(got, append(slices.Clone(want), want...)), fmt.Sprint(got)
		})
	}
	line := func(id, name string, status domain.MessageStatus) string {
		return fmt.Sprintf("%s 📍 %s %d", id, name, status)
	}
	// As the radio service would, once the fake one has sent.
	edit := func(name string) {
		t.Helper()
		f.service.lastSent = time.Time{}
		if _, err := f.service.Save(ctx, domain.WaypointDraft{ID: created.ID, Name: name}); err != nil {
			t.Fatalf("save: %v", err)
		}
		f.expectStored(name + "@channel:0")
	}
	expectLines(line("100", "Home", domain.MessageStatusPending))

	// A line which has not failed stays as it is.
	edit("Renamed")
	expectLines(line("100", "Home", domain.MessageStatusPending))

	f.bus.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{
		DeviceMessageID: "100", Status: domain.MessageStatusFailed, Reason: "NO_CHANNEL",
	})
	expectLines(line("100", "Home", domain.MessageStatusFailed))
	edit("Moved")
	expectLines(line("102", "Moved", domain.MessageStatusPending))
}

func TestWaypointServiceDropsWhatWasReceivedBeforeAClear(t *testing.T) {
	f := newWaypointFixture(t)
	received := time.Now()
	// Announced, but the event has not left the service yet.
	f.service.outMu.Lock()
	f.service.out = append(f.service.out, busEvent{topic: bus.TopicTextMessage, event: domain.ChatMessage{}})
	f.service.outMu.Unlock()
	if err := f.rt.ClearDatabase(); err != nil {
		t.Fatalf("clear database: %v", err)
	}
	f.service.outMu.Lock()
	waiting := len(f.service.out)
	f.service.outMu.Unlock()
	if waiting != 0 {
		t.Fatalf("%d events of before the clear are still to be published", waiting)
	}

	f.publish(7, "channel:0", func(p *domain.WaypointPacket) { p.ReceivedAt = received })
	f.publish(8, "channel:0", named("new"), func(p *domain.WaypointPacket) { p.ReceivedAt = time.Now() })

	f.expectStored("new@channel:0")
	if _, ok := f.service.Get(7); ok {
		t.Fatal("expected the packet of before the clear to be dropped")
	}
}
