package radio

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/skobkin/meshgo/internal/domain"
)

// The user reads these as they are.
//
//nolint:staticcheck // ST1005: they are whole sentences for the send status.
var (
	// ErrChannelsChanged refuses a channel message whose chat may not be the
	// channel which is in its slot now.
	ErrChannelsChanged = errors.New("Channels have changed, check the chat and send again")
	// ErrChannelsUnknown refuses a channel message while the node's channel list
	// is being loaded.
	ErrChannelsUnknown = errors.New("The channel list is not loaded from the node yet, send again in a moment")
)

// ChannelSync makes chat history follow the node's channels.
type ChannelSync interface {
	// SyncChannels applies the channel list of a complete download and returns
	// the chat revision after it. It must return soon after ctx has ended.
	SyncChannels(ctx context.Context, set domain.ChannelSet) (uint64, error)
	// Revision is the chat revision before the first SyncChannels.
	Revision() uint64
	// ChatTitle is the title of an existing chat, or an empty string.
	ChatTitle(chatKey string) string
}

// ServiceOption configures a Service before it starts.
type ServiceOption func(*Service)

// WithChannelSync makes the service keep chats in step with the channels, and
// refuse channel messages when it can't tell which channel they would go to.
// Without it no message is refused and every message has revision 0.
func WithChannelSync(sync ChannelSync) ServiceOption {
	return func(s *Service) {
		s.channels.sync = sync
		s.channels.revision.Store(sync.Revision())
	}
}

// chanLock is a lock whose waiting can be given up. Unlike a sync.Mutex it also
// lets synctest tell that a goroutine which waits for it is blocked.
type chanLock chan struct{}

// lock reports false if ctx has ended before the lock was free.
func (l chanLock) lock(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case l <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (l chanLock) unlock() { <-l }

// channelState tracks whether the service knows what the node's channel slots
// hold. They are known when the list of the current epoch has been synced.
type channelState struct {
	sync ChannelSync
	// lock is held while a list is synced and while a channel message goes out,
	// so that neither can happen during the other.
	lock chanLock
	// epoch grows whenever the slots may have changed.
	epoch atomic.Uint64
	// revision stamps published messages.
	revision atomic.Uint64

	// Guarded by lock: the last synced list and the epoch it was asked for in.
	synced      *ChannelDownload
	syncedEpoch uint64
}

// newEpoch makes the slots unknown until a list asked for from now on is synced.
func (s *Service) newEpoch() {
	s.channels.epoch.Add(1)
}

// syncDownload hands the channel list to the hook and reports whether that list
// is the current one now.
func (s *Service) syncDownload(ctx context.Context, download *ChannelDownload, epoch uint64) bool {
	state := &s.channels
	if !state.lock.lock(ctx) {
		return false
	}
	defer state.lock.unlock()

	if epoch != state.epoch.Load() {
		s.logger.Info("ignoring a channel list which was requested before the channels changed")

		return false
	}
	// A list which differs must be applied before the slots can be trusted again.
	if !download.equal(state.synced) {
		state.syncedEpoch = 0
	}
	revision, err := state.sync.SyncChannels(ctx, download.Set)
	if err != nil {
		s.logger.Warn("sync channels failed", "error", err)

		return false
	}
	state.revision.Store(revision)
	state.synced = download
	state.syncedEpoch = epoch

	return true
}

func (d *ChannelDownload) equal(other *ChannelDownload) bool {
	return other != nil && d.Set.Comparable == other.Set.Comparable &&
		slices.Equal(d.Set.Slots, other.Set.Slots) && maps.Equal(d.Names, other.Names)
}

// checkChannel tells why a channel message can't be sent. The caller holds the
// channel lock.
func (s *Service) checkChannel(chatKey string, revision uint64) error {
	state := &s.channels
	if revision != state.revision.Load() {
		return ErrChannelsChanged
	}
	if state.syncedEpoch != state.epoch.Load() {
		return ErrChannelsUnknown
	}
	if state.synced.Set.Comparable {
		return nil
	}

	// Without identities history does not move, so the titles are all there is to
	// tell that a slot has another channel.
	// The codec refuses a key which does not parse.
	_, index, parseErr := parseChatTarget(chatKey)
	if parseErr != nil {
		return nil //nolint:nilerr
	}
	name, used := state.synced.Names[int(index)]
	title := state.sync.ChatTitle(chatKey)
	if !used || title == "" {
		return nil
	}
	if name != "" && title != name || name == "" && !isUnnamedTitle(title, chatKey) {
		return ErrChannelsChanged
	}

	return nil
}

// isUnnamedTitle reports whether a chat title is one which a channel without its
// own name gets.
func isUnnamedTitle(title, chatKey string) bool {
	if number, ok := strings.CutPrefix(title, "Channel "); ok {
		if _, err := strconv.Atoi(number); err == nil {
			return true
		}
	}

	return title == chatKey || title == ModemPresetTitle(false, 0) ||
		slices.Contains(slices.Collect(maps.Values(modemPresetTitles)), title)
}
