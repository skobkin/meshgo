package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
)

const (
	// A link may be heard of with each packet, so changes are written together.
	nodeLinkFlushInterval = 30 * time.Second
	nodeLinkExpiryCheck   = time.Minute
	nodeLinkWriteTimeout  = 5 * time.Second
)

type nodeLinkQueue interface {
	EnqueueAndWait(ctx context.Context, name string, fn func(context.Context) error) error
}

type nodeLinkKey struct{ from, to string }

// NodeLinkService keeps the links of the mesh and saves them.
type NodeLinkService struct {
	logger *slog.Logger
	bus    bus.MessageBus
	store  *domain.NodeLinkStore
	repo   domain.NodeLinkRepository
	queue  nodeLinkQueue

	flushInterval time.Duration
	stop          context.CancelFunc

	// flushMu lets a flush wait for the one in progress.
	flushMu sync.Mutex

	// mu keeps a change of the store and of the fields below together.
	mu sync.Mutex
	// pending are the links which are not saved yet.
	pending map[nodeLinkKey]domain.NodeLink
	// Reports which were received before resetAt belong to what was cleared.
	resetAt time.Time
}

func NewNodeLinkService(
	logger *slog.Logger,
	messageBus bus.MessageBus,
	store *domain.NodeLinkStore,
	repo domain.NodeLinkRepository,
	queue nodeLinkQueue,
) *NodeLinkService {
	return &NodeLinkService{
		logger:        logger,
		bus:           messageBus,
		store:         store,
		repo:          repo,
		queue:         queue,
		flushInterval: nodeLinkFlushInterval,
		pending:       make(map[nodeLinkKey]domain.NodeLink),
	}
}

// LoadNodeLinks drops the saved links which are too old, or dated ahead by a
// wrong clock, and fills the store with the others.
func LoadNodeLinks(ctx context.Context, store *domain.NodeLinkStore, repo domain.NodeLinkRepository) error {
	// Ages are told by the wall clock, as the monotonic one stops during sleep.
	now := time.Now().Round(0)
	if err := repo.DeleteOutside(ctx, now.Add(-domain.NodeLinkMaxAge), now); err != nil {
		return fmt.Errorf("prune node links: %w", err)
	}
	items, err := repo.List(ctx)
	if err != nil {
		return fmt.Errorf("load node links from db: %w", err)
	}
	store.Load(items, now)

	return nil
}

// Start takes reports from the bus, saves them and removes links which expire.
// It has subscribed when it returns.
func (s *NodeLinkService) Start(ctx context.Context) {
	ctx, s.stop = context.WithCancel(ctx)
	sub := s.bus.Subscribe(bus.TopicNodeLinks)

	go func() {
		defer s.bus.Unsubscribe(sub, bus.TopicNodeLinks)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				if report, ok := raw.(domain.NodeLinkReport); ok {
					s.handleReport(report)
				}
			}
		}
	}()

	// A write which has started is finished also when the app stops.
	writeCtx := context.WithoutCancel(ctx)
	// Apart from the reader, which must not wait for the database.
	go func() {
		flush := time.NewTicker(s.flushInterval)
		defer flush.Stop()
		expiry := time.NewTicker(nodeLinkExpiryCheck)
		defer expiry.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-flush.C:
				s.Flush(writeCtx)
			case now := <-expiry.C:
				s.store.Expire(now.Round(0))
			}
		}
	}()
}

// Close saves what is left. Call it before the database is closed.
func (s *NodeLinkService) Close() {
	if s.stop != nil {
		s.stop()
	}
	s.Flush(context.Background())
}

// Flush saves the links which have changed since the last time.
func (s *NodeLinkService) Flush(ctx context.Context) {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	s.mu.Lock()
	empty := len(s.pending) == 0
	s.mu.Unlock()
	if empty {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, nodeLinkWriteTimeout)
	defer cancel()
	err := s.queue.EnqueueAndWait(ctx, "save_node_links", s.writePending)
	// The queue stops with the app's context, which can be before Close. Nothing
	// else writes then.
	if errors.Is(err, persistence.ErrWriterStopped) {
		err = s.writePending(ctx)
	}
	if err != nil {
		s.logger.Warn("save node links", "error", err)
	}
}

// writePending takes the links only when it runs, so that a clear of the
// database which is queued before it drops them.
func (s *NodeLinkService) writePending(ctx context.Context) error {
	s.mu.Lock()
	batch := s.pending
	s.pending = make(map[nodeLinkKey]domain.NodeLink)
	s.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}

	links := make([]domain.NodeLink, 0, len(batch))
	for _, link := range batch {
		links = append(links, link)
	}
	err := s.repo.UpsertAll(ctx, links)
	if err == nil {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, link := range batch {
		if _, newer := s.pending[key]; !newer {
			s.pending[key] = link
		}
	}

	return err
}

// Reset forgets all links after their table was emptied, also the ones which
// were received before and are still on their way. It has to be called on the
// writer queue, so that no batch can be written in between.
func (s *NodeLinkService) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetAt = time.Now()
	s.pending = make(map[nodeLinkKey]domain.NodeLink)
	s.store.Reset()
}

func (s *NodeLinkService) handleReport(report domain.NodeLinkReport) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !report.ReceivedAt.After(s.resetAt) {
		return
	}
	now := time.Now().Round(0)
	for _, link := range report.Links {
		if stored, save := s.store.Observe(link, now); save {
			s.pending[nodeLinkKey{from: stored.From, to: stored.To}] = stored
		}
	}
}
