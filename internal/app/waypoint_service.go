package app

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/projections"
)

// waypointExpiryCheck bounds the wait for the next expiry, as a timer doesn't
// count the time which the computer sleeps.
const waypointExpiryCheck = time.Minute

// WaypointService keeps the waypoints of the mesh.
type WaypointService struct {
	logger *slog.Logger
	bus    bus.MessageBus
	store  *domain.WaypointStore
	repo   domain.WaypointRepository
	queue  projections.WriteQueue
	chats  *domain.ChatStore

	// mu keeps a change of the store and its write together, so that the writes
	// are queued in the order of the changes.
	mu sync.Mutex
	// clears counts the calls of Reset.
	clears atomic.Uint64
}

func NewWaypointService(
	logger *slog.Logger,
	messageBus bus.MessageBus,
	store *domain.WaypointStore,
	repo domain.WaypointRepository,
	queue projections.WriteQueue,
	chats *domain.ChatStore,
) *WaypointService {
	return &WaypointService{
		logger: logger,
		bus:    messageBus,
		store:  store,
		repo:   repo,
		queue:  queue,
		chats:  chats,
	}
}

// LoadWaypoints fills the store with what was saved and drops what has expired
// since.
func LoadWaypoints(ctx context.Context, store *domain.WaypointStore, repo domain.WaypointRepository) error {
	items, err := repo.List(ctx)
	if err != nil {
		return fmt.Errorf("load waypoints from db: %w", err)
	}
	store.Load(items)
	for _, id := range store.Expire(time.Now()) {
		if err := repo.Delete(ctx, id); err != nil {
			return fmt.Errorf("remove expired waypoint: %w", err)
		}
	}

	return nil
}

// Start takes waypoints from the bus and removes those which expire. It has
// subscribed when it returns.
func (s *WaypointService) Start(ctx context.Context) {
	sub := s.bus.Subscribe(bus.TopicWaypoint)

	go func() {
		defer s.bus.Unsubscribe(sub, bus.TopicWaypoint)
		for {
			var expiry <-chan time.Time
			if next, ok := s.store.NextExpiry(); ok {
				expiry = time.After(min(max(time.Until(next), 0), waypointExpiryCheck))
			}
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				if packet, ok := raw.(domain.WaypointPacket); ok {
					s.handlePacket(packet)
				}
			case <-expiry:
				s.expire()
			}
		}
	}()
}

// Reset forgets all waypoints after their table was emptied. It has to be
// called on the writer queue, so that no write can come in between: what was
// taken before is not written afterwards.
func (s *WaypointService) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears.Add(1)
	s.store.Reset()
}

// List returns the waypoints, the one changed longest ago first, each with the
// chat key which its channel has now.
func (s *WaypointService) List() []domain.Waypoint {
	out := s.store.Snapshot()
	for i := range out {
		out[i] = s.resolve(out[i])
	}

	return out
}

func (s *WaypointService) Get(id uint32) (domain.Waypoint, bool) {
	waypoint, ok := s.store.Get(id)
	if !ok {
		return domain.Waypoint{}, false
	}

	return s.resolve(waypoint), true
}

// Changes has a value after the waypoints have changed, for one reader.
func (s *WaypointService) Changes() <-chan struct{} {
	return s.store.Changes()
}

func (s *WaypointService) resolve(waypoint domain.Waypoint) domain.Waypoint {
	waypoint.ChatKey, waypoint.ChatRevision = s.chats.CurrentChatKey(waypoint.ChatKey, waypoint.ChatRevision)

	return waypoint
}

func (s *WaypointService) handlePacket(packet domain.WaypointPacket) {
	s.mu.Lock()
	defer s.mu.Unlock()

	waypoint, outcome := s.store.Apply(packet, time.Now())
	switch outcome {
	case domain.WaypointCreated, domain.WaypointUpdated:
		s.save(waypoint)
	case domain.WaypointDeleted:
		s.remove(waypoint.ID)
	case domain.WaypointRejected:
		s.logger.Debug("waypoint ignored", "waypoint_id", packet.ID, "from", packet.From, "expire", packet.Expire)
	}
}

func (s *WaypointService) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, id := range s.store.Expire(time.Now()) {
		s.logger.Debug("waypoint expired", "waypoint_id", id)
		s.remove(id)
	}
}

// save must be called with mu held.
func (s *WaypointService) save(waypoint domain.Waypoint) {
	clears := s.clears.Load()
	s.queue.Enqueue("upsert_waypoint", func(ctx context.Context) error {
		// The store has dropped it since, so the table must not get it back.
		if s.clears.Load() != clears {
			return nil
		}
		// Resolved on the writer, where the channels are moved too: the waypoint
		// may have been waiting since before a move.
		stored := waypoint
		stored.ChatKey, _ = s.chats.ResolveChatKey(waypoint.ChatKey, waypoint.ChatRevision)

		return s.repo.Upsert(ctx, stored)
	})
}

// remove must be called with mu held.
func (s *WaypointService) remove(id uint32) {
	s.queue.Enqueue("delete_waypoint", func(ctx context.Context) error {
		return s.repo.Delete(ctx, id)
	})
}
