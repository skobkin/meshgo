package app

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

// fakeWaypointRadio writes at once and publishes what it has written, as the
// radio service does.
type fakeWaypointRadio struct {
	bus  bus.MessageBus
	node string

	// hold, if set, keeps every result back until it is closed.
	hold chan struct{}

	mu   sync.Mutex
	err  error
	sent []domain.WaypointPacket
}

func (r *fakeWaypointRadio) LocalNodeID() string { return r.node }

func (r *fakeWaypointRadio) SendWaypoint(packet domain.WaypointPacket, opts radio.WaypointSendOptions) <-chan radio.SendResult {
	out := make(chan radio.SendResult, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		out <- radio.SendResult{Err: r.err}

		return out
	}
	packet.DeviceMessageID = strconv.Itoa(100 + len(r.sent))
	packet.At, packet.Own, packet.Edit, packet.WantAck = time.Now(), true, opts.Edit, true
	packet.MetaJSON = `{"from":"` + packet.From + `"}`
	r.sent = append(r.sent, packet)
	if r.bus != nil {
		r.bus.Publish(bus.TopicWaypoint, packet)
	}
	if hold := r.hold; hold != nil {
		go func() {
			<-hold
			out <- radio.SendResult{Waypoint: packet}
		}()

		return out
	}
	out <- radio.SendResult{Waypoint: packet}

	return out
}

func (r *fakeWaypointRadio) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

// sendFixture is a service without a database, for synctest.
type sendFixture struct {
	t       *testing.T
	bus     bus.MessageBus
	radio   *fakeWaypointRadio
	memory  *memoryWaypoints
	service *WaypointService

	mu      sync.Mutex
	lines   []domain.ChatMessage
	added   []domain.WaypointAdded
	notices []WaypointNotice
}

// runSendTest runs test in a bubble with a started service.
func runSendTest(t *testing.T, test func(f *sendFixture)) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		sub := messageBus.Subscribe(bus.TopicTextMessage, bus.TopicWaypointAdded, bus.TopicWaypointNotice)
		f := &sendFixture{
			t: t, bus: messageBus,
			radio:  &fakeWaypointRadio{bus: messageBus, node: "!00000001"},
			memory: &memoryWaypoints{items: map[uint32]domain.Waypoint{}},
		}
		go func() {
			for raw := range sub {
				f.mu.Lock()
				switch event := raw.(type) {
				case domain.ChatMessage:
					f.lines = append(f.lines, event)
				case domain.WaypointAdded:
					f.added = append(f.added, event)
				case WaypointNotice:
					f.notices = append(f.notices, event)
				}
				f.mu.Unlock()
			}
		}()
		f.service = NewWaypointService(
			slog.New(slog.DiscardHandler), messageBus, domain.NewWaypointStore(), f.memory, f.memory,
			domain.NewChatStore(), f.radio,
		)
		f.service.Start(ctx)
		defer func() {
			cancel()
			// The service leaves the bus first, which a closed one doesn't answer.
			synctest.Wait()
			messageBus.Close()
		}()
		test(f)
	})
}

func (f *sendFixture) receive(change ...func(*domain.WaypointPacket)) {
	lat, lon := 55.5, 37.5
	packet := domain.WaypointPacket{
		ID: 7, From: "!00000002", Latitude: &lat, Longitude: &lon, Name: "Camp", ChatKey: "channel:0",
		DeviceMessageID: "9", MetaJSON: `{"from":"!00000002","hops":1}`,
	}
	for _, apply := range change {
		apply(&packet)
	}
	f.bus.Publish(bus.TopicWaypoint, packet)
	synctest.Wait()
}

// save sends a draft after the cooldown of the send before.
func (f *sendFixture) save(draft domain.WaypointDraft) domain.Waypoint {
	f.t.Helper()
	time.Sleep(waypointSendInterval)
	out, err := f.service.Save(f.t.Context(), draft)
	if err != nil {
		f.t.Fatalf("save: %v", err)
	}
	synctest.Wait()

	return out
}

func (f *sendFixture) expectEvents(lines, added, notices int) {
	f.t.Helper()
	synctest.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.lines) != lines || len(f.added) != added || len(f.notices) != notices {
		f.t.Fatalf("got %d lines, %d new, %d notices: %+v %+v", len(f.lines), len(f.added), len(f.notices), f.lines, f.notices)
	}
}

func TestWaypointServiceAnnouncesOnlyNewWaypoints(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		f.receive()
		f.receive(func(p *domain.WaypointPacket) { p.DeviceMessageID, p.Name = "10", "Moved camp" })
		f.expectEvents(1, 1, 0)

		line := f.lines[0]
		if line.Direction != domain.MessageDirectionIn || line.Body != "📍 Camp" || line.DeviceMessageID != "9" ||
			line.ChatKey != "channel:0" {
			t.Fatalf("unexpected line: %+v", line)
		}
		if id, ok := domain.WaypointIDFromMeta(line.MetaJSON); !ok || id != 7 {
			t.Fatalf("unexpected metadata: %s", line.MetaJSON)
		}

		// A replay from the node's cache is no news, also for one which was
		// removed here. The owner sending it again is.
		if err := f.service.Delete(f.t.Context(), 7, false); err != nil {
			t.Fatalf("delete: %v", err)
		}
		f.receive(func(p *domain.WaypointPacket) { p.Replayed = true })
		f.expectEvents(1, 1, 0)
		if err := f.service.Delete(f.t.Context(), 7, false); err != nil {
			t.Fatalf("delete: %v", err)
		}
		f.receive(func(p *domain.WaypointPacket) { p.DeviceMessageID = "11" })
		f.expectEvents(2, 2, 0)
	})
}

func TestWaypointServiceSavesOwnWaypoints(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		got := f.save(domain.WaypointDraft{Latitude: 1, Longitude: 2, Name: "Home", Locked: true})
		if got.ID == 0 || got.From != "!00000001" || got.LockedTo != "!00000001" || got.ChatKey != "channel:0" {
			t.Fatalf("unexpected waypoint: %+v", got)
		}
		if _, ok := f.service.Get(got.ID); !ok || f.memory.count() != 1 {
			t.Fatal("expected the waypoint to be kept")
		}
		// An outgoing line and no notification.
		f.expectEvents(1, 0, 0)
		if line := f.lines[0]; line.Direction != domain.MessageDirectionOut || line.Status != domain.MessageStatusPending {
			t.Fatalf("unexpected line: %+v", line)
		}

		edited := f.save(domain.WaypointDraft{ID: got.ID, Latitude: 1, Longitude: 2, Name: "New home"})
		if edited.ID != got.ID || edited.LockedTo != "" {
			t.Fatalf("unexpected waypoint: %+v", edited)
		}
		if stored, _ := f.service.Get(got.ID); stored.Name != "New home" {
			t.Fatalf("unexpected stored: %+v", stored)
		}
		f.expectEvents(1, 0, 0)

		time.Sleep(waypointSendInterval)
		if err := f.service.Delete(f.t.Context(), got.ID, true); err != nil {
			t.Fatalf("delete: %v", err)
		}
		synctest.Wait()
		if _, ok := f.service.Get(got.ID); ok || f.memory.count() != 0 {
			t.Fatal("expected the waypoint to be gone")
		}
		if last := f.radio.sent[len(f.radio.sent)-1]; last.Expire != 1 || last.Latitude == nil || last.Name != "New home" {
			t.Fatalf("unexpected deletion: %+v", last)
		}
		f.expectEvents(1, 0, 0)
	})
}

func TestWaypointServiceRefusesChanges(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		f.receive(func(p *domain.WaypointPacket) { p.LockedTo = "!00000002" })
		ctx := f.t.Context()
		if _, err := f.service.Save(ctx, domain.WaypointDraft{ID: 7}); !errors.Is(err, domain.ErrWaypointLocked) {
			t.Fatalf("edit of a locked one: %v", err)
		}
		if err := f.service.Delete(ctx, 7, true); !errors.Is(err, domain.ErrWaypointLocked) {
			t.Fatalf("deletion of a locked one: %v", err)
		}
		if _, err := f.service.Save(ctx, domain.WaypointDraft{ID: 8}); !errors.Is(err, domain.ErrWaypointNotFound) {
			t.Fatalf("edit of an unknown one: %v", err)
		}
		if _, err := f.service.Save(ctx, domain.WaypointDraft{Latitude: 100}); !errors.Is(err, domain.ErrWaypointCoordinates) {
			t.Fatalf("invalid draft: %v", err)
		}
		f.radio.node = ""
		if _, err := f.service.Save(ctx, domain.WaypointDraft{}); !errors.Is(err, radio.ErrNodeUnknown) {
			t.Fatalf("without a node: %v", err)
		}
		if len(f.radio.sent) != 0 {
			t.Fatalf("sent %+v", f.radio.sent)
		}
	})
}

func TestWaypointServiceSendsOneWaypointInTenSeconds(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		ctx := f.t.Context()
		f.radio.fail(radio.ErrNotConnected)
		if _, err := f.service.Save(ctx, domain.WaypointDraft{}); !errors.Is(err, radio.ErrNotConnected) {
			t.Fatalf("save: %v", err)
		}
		// A failed write doesn't count.
		f.radio.fail(nil)
		if _, err := f.service.Save(ctx, domain.WaypointDraft{}); err != nil {
			t.Fatalf("save: %v", err)
		}
		time.Sleep(3 * time.Second)
		var cooldown *WaypointCooldownError
		if _, err := f.service.Save(ctx, domain.WaypointDraft{}); !errors.As(err, &cooldown) || cooldown.Remaining != 7*time.Second {
			t.Fatalf("expected a cooldown of 7s, got %v", err)
		}
		time.Sleep(7 * time.Second)
		if _, err := f.service.Save(ctx, domain.WaypointDraft{}); err != nil {
			t.Fatalf("save: %v", err)
		}
	})
}

func TestWaypointServiceTellsAboutAChangeWhichDidNotArrive(t *testing.T) {
	status := func(id, reason string) domain.MessageStatusUpdate {
		return domain.MessageStatusUpdate{DeviceMessageID: id, Status: domain.MessageStatusFailed, Reason: reason}
	}
	runSendTest(t, func(f *sendFixture) {
		created := f.save(domain.WaypointDraft{Name: "Home"})
		// The line of a new one shows its status, so there is no notice.
		f.bus.Publish(bus.TopicMessageStatus, status("100", "NO_CHANNEL"))
		f.expectEvents(1, 0, 0)

		f.save(domain.WaypointDraft{ID: created.ID, Name: "Edited"})
		f.bus.Publish(bus.TopicMessageStatus, status("101", "MAX_RETRANSMIT"))
		f.expectEvents(1, 0, 1)
		if got := f.notices[0]; got.Deletion || !got.Unconfirmed || got.Waypoint.Name != "Edited" {
			t.Fatalf("unexpected notice: %+v", got)
		}

		// The refusal can come before the packet is published.
		f.bus.Publish(bus.TopicMessageStatus, status("102", "RATE_LIMIT_EXCEEDED"))
		synctest.Wait()
		time.Sleep(waypointSendInterval)
		if err := f.service.Delete(f.t.Context(), created.ID, true); err != nil {
			t.Fatalf("delete: %v", err)
		}
		f.expectEvents(1, 0, 2)
		if got := f.notices[1]; !got.Deletion || got.Unconfirmed || got.Waypoint.Name != "Edited" ||
			got.Reason != "RATE_LIMIT_EXCEEDED" {
			t.Fatalf("unexpected notice: %+v", got)
		}
	})
}

func TestWaypointServiceSendsOneWaypointAtATime(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		f.radio.hold = make(chan struct{})
		first := make(chan error, 1)
		go func() {
			_, err := f.service.Save(f.t.Context(), domain.WaypointDraft{})
			first <- err
		}()
		synctest.Wait()
		// Longer than the interval: the write is still going on.
		time.Sleep(2 * waypointSendInterval)

		var cooldown *WaypointCooldownError
		if _, err := f.service.Save(f.t.Context(), domain.WaypointDraft{}); !errors.As(err, &cooldown) {
			f.t.Fatalf("expected a cooldown, got %v", err)
		}
		close(f.radio.hold)
		if err := <-first; err != nil {
			f.t.Fatalf("save: %v", err)
		}
		if len(f.radio.sent) != 1 {
			f.t.Fatalf("sent %+v", f.radio.sent)
		}
	})
}

func TestWaypointServiceWaitsForTheAnswerOfADirectChange(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		status := func(id string, status domain.MessageStatus, reason string) {
			synctest.Wait()
			f.bus.Publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{DeviceMessageID: id, Status: status, Reason: reason})
		}
		created := f.save(domain.WaypointDraft{ChatKey: "dm:!00000002"})

		// A relay alone has been heard, so the change can still fail.
		f.save(domain.WaypointDraft{ID: created.ID, Name: "Edited"})
		status("101", domain.MessageStatusSent, "")
		status("101", domain.MessageStatusFailed, "MAX_RETRANSMIT")
		f.expectEvents(1, 0, 1)

		f.save(domain.WaypointDraft{ID: created.ID, Name: "Again"})
		status("102", domain.MessageStatusAcked, "")
		status("102", domain.MessageStatusFailed, "MAX_RETRANSMIT")
		f.expectEvents(1, 0, 1)

		// On a channel there is nothing more to wait for.
		channel := f.save(domain.WaypointDraft{})
		f.save(domain.WaypointDraft{ID: channel.ID, Name: "Edited"})
		status("104", domain.MessageStatusSent, "")
		status("104", domain.MessageStatusFailed, "MAX_RETRANSMIT")
		f.expectEvents(2, 0, 1)
	})
}

func TestWaypointServiceGivesAReceivedOwnWaypointTheStatusOfAText(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		for i, wantAck := range []bool{true, false} {
			f.bus.Publish(bus.TopicWaypoint, domain.WaypointPacket{
				ID: uint32(i + 1), From: "!00000001", Own: true, WantAck: wantAck,
				Latitude: new(float64), Longitude: new(float64), ChatKey: "channel:0",
			})
			synctest.Wait()
		}
		f.expectEvents(2, 0, 0)
		if f.lines[0].Status != domain.MessageStatusPending || f.lines[1].Status != domain.MessageStatusSent {
			f.t.Fatalf("unexpected lines: %+v", f.lines)
		}
	})
}

func TestWaypointServiceEditKeepsALaterExpiryThanANewOneMayHave(t *testing.T) {
	runSendTest(t, func(f *sendFixture) {
		f.receive(func(p *domain.WaypointPacket) { p.Expire = math.MaxInt32 + 100 })
		stored, _ := f.service.Get(7)

		f.save(domain.WaypointDraft{ID: 7, Name: "Renamed", Expire: stored.Expire})

		time.Sleep(waypointSendInterval)
		for _, draft := range []domain.WaypointDraft{
			{ID: 7, Expire: stored.Expire.Add(time.Second)}, {Expire: stored.Expire},
		} {
			if _, err := f.service.Save(f.t.Context(), draft); !errors.Is(err, domain.ErrWaypointExpiry) {
				f.t.Fatalf("expected a refused expiry, got %v", err)
			}
		}
	})
}
