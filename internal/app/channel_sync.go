package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
)

// ChannelSync is the radio service's hook which keeps chat history with its
// channel. It is used by one radio service.
type ChannelSync struct {
	logger *slog.Logger
	queue  *persistence.WriterQueue
	repo   *persistence.ChannelRepo
	store  *domain.ChatStore
	// selected, if set, has the selected chat follow its channel.
	selected *Runtime
	// revision is the chat revision of the last synced list.
	revision uint64
}

// NewChannelSync makes a hook which writes through queue, so that no message
// can be stored between the move in the database and the one in store.
func NewChannelSync(
	logger *slog.Logger,
	queue *persistence.WriterQueue,
	repo *persistence.ChannelRepo,
	store *domain.ChatStore,
) *ChannelSync {
	return &ChannelSync{
		logger:   logger,
		queue:    queue,
		repo:     repo,
		store:    store,
		revision: store.Snapshot(0).Revision,
	}
}

// FollowSelection has the chat saved by r follow its channel too.
func (c *ChannelSync) FollowSelection(r *Runtime) {
	c.selected = r
}

// SyncChannels moves chat history to match set and returns the chat revision.
func (c *ChannelSync) SyncChannels(ctx context.Context, set domain.ChannelSet) (uint64, error) {
	var revision uint64
	err := c.queue.EnqueueAndWait(ctx, "sync_channels", func(writeCtx context.Context) error {
		plan, err := c.repo.Reconcile(writeCtx, set)
		if err != nil {
			return err
		}
		// Nothing may fail from here on: a retry would not see the moves again.
		apply := func() uint64 {
			revision = c.store.ApplyChannelPlan(plan)

			return revision
		}
		if c.selected == nil {
			apply()

			return nil
		}
		if err := c.selected.followSelectedChat(apply); err != nil {
			c.logger.Warn("move selected chat", "error", err)
		}

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("sync channels: %w", err)
	}
	c.revision = revision

	return revision, nil
}

// Revision is the chat revision of the last synced list.
func (c *ChannelSync) Revision() uint64 {
	return c.revision
}

// ChatTitle is the title of an existing chat, or an empty string.
func (c *ChannelSync) ChatTitle(chatKey string) string {
	chat, _ := c.store.ChatByKey(chatKey)

	return chat.Title
}
