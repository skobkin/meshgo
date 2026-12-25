package app

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync"
	"testing"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
)

func channelsNamed(first, second string) domain.ChannelSet {
	return domain.NewChannelSet([]domain.ChannelConfig{
		{Index: 0, Primary: true, Name: first},
		{Index: 1, Name: second},
	}, "LongFast")
}

// waitingContext tells when its Done channel is first asked for, which is when
// the sync starts to wait for the writer.
type waitingContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *waitingContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })

	return c.Context.Done()
}

func TestChannelSync_MovesAChatSelectedWhileTheSyncIsQueued(t *testing.T) {
	f := newChannelFixture(t, 8)
	if _, err := f.sync.SyncChannels(f.ctx, channelsNamed("A", "B")); err != nil {
		t.Fatalf("sync channels: %v", err)
	}
	f.rt.RememberSelectedChat("channel:0", 0)
	release := make(chan struct{})
	f.queue.Enqueue("block", func(context.Context) error {
		<-release

		return nil
	})

	ctx := &waitingContext{Context: f.ctx, waiting: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := f.sync.SyncChannels(ctx, channelsNamed("B", "A"))
		done <- err
	}()
	<-ctx.waiting
	// The user opens B, which is still in the second slot.
	f.rt.RememberSelectedChat("channel:1", 0)
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("sync channels: %v", err)
	}

	f.expectSelected("channel:0")
}

// A key which the user picks once the chats have moved already means the chat
// which is there now.
func TestChannelSync_KeepsAChatSelectedAfterTheMove(t *testing.T) {
	for run := range 30 {
		f := newChannelFixture(t, 8)
		if _, err := f.sync.SyncChannels(f.ctx, channelsNamed("A", "B")); err != nil {
			t.Fatalf("sync channels: %v", err)
		}
		f.rt.RememberSelectedChat("channel:0", 0)
		selected := make(chan struct{})
		go func() {
			defer close(selected)
			// Spinning, to act as soon as the move can be seen.
			for f.rt.Domain.ChatStore.Snapshot(0).Revision == 0 {
				runtime.Gosched()
			}
			f.rt.RememberSelectedChat("channel:0", f.rt.Domain.ChatStore.Snapshot(0).Revision)
		}()

		if _, err := f.sync.SyncChannels(f.ctx, channelsNamed("B", "A")); err != nil {
			t.Fatalf("sync channels: %v", err)
		}
		<-selected

		if got := f.rt.CurrentConfig().UI.LastSelectedChat; got != "channel:0" {
			t.Fatalf("run %d: selected %q, want channel:0", run, got)
		}
	}
}

// syncedFixture has the channels "A" and "B" synced and "A" saved as selected.
func syncedFixture(t *testing.T) *channelFixture {
	t.Helper()
	f := newChannelFixture(t, 8)
	f.syncChannels("A", "B")
	f.rt.RememberSelectedChat("channel:0", 0)

	return f
}

func (f *channelFixture) syncChannels(first, second string) {
	f.t.Helper()
	if _, err := f.sync.SyncChannels(f.ctx, channelsNamed(first, second)); err != nil {
		f.t.Fatalf("sync channels: %v", err)
	}
}

// expectSaved checks the pair in memory and, as after a restart, the chat which
// the key in the config file means in the database.
func (f *channelFixture) expectSaved(key string, revision uint64, title string) {
	f.t.Helper()
	if gotKey, gotRevision := f.rt.SelectedChat(); gotKey != key || gotRevision != revision {
		f.t.Fatalf("saved %q at revision %d, want %q at %d", gotKey, gotRevision, key, revision)
	}
	loaded, err := config.Load(f.rt.Core.Paths.ConfigFile)
	if err != nil {
		f.t.Fatalf("load config: %v", err)
	}
	if loaded.UI.LastSelectedChat != key {
		f.t.Fatalf("config file has %q, want %q", loaded.UI.LastSelectedChat, key)
	}
	chats, err := f.rt.Persistence.ChatRepo.ListSortedByLastSentByMe(f.ctx)
	if err != nil {
		f.t.Fatalf("list chats: %v", err)
	}
	for _, chat := range chats {
		if chat.Key == key && chat.Title == title {
			return
		}
	}
	f.t.Fatalf("no chat %q titled %q in the database: %v", key, title, chats)
}

func TestRuntime_RemembersAChatTappedBetweenTheHookAndTheRedraw(t *testing.T) {
	f := syncedFixture(t)
	f.syncChannels("B", "A")

	// The screen still shows revision 0, where "B" is in the second slot.
	f.rt.RememberSelectedChat("channel:1", 0)

	f.expectSaved("channel:0", 1, "B")
}

func TestChannelSync_NeverMovesTheSelectedChatTwice(t *testing.T) {
	f := syncedFixture(t)

	f.syncChannels("B", "A")
	f.expectSaved("channel:1", 1, "A")
	// A download without changes must not repeat the swap.
	f.syncChannels("B", "A")
	f.expectSaved("channel:1", 1, "A")
	f.syncChannels("A", "B")
	f.expectSaved("channel:0", 2, "A")
}

func TestChannelSync_SelectionSurvivesADatabaseClear(t *testing.T) {
	f := syncedFixture(t)
	f.syncChannels("B", "A")
	if err := f.rt.ClearDatabase(); err != nil {
		t.Fatalf("clear database: %v", err)
	}

	f.syncChannels("B", "A")
	f.expectSaved("channel:1", 1, "A")
	f.syncChannels("A", "B")
	f.expectSaved("channel:0", 2, "A")
}

func TestChannelSync_DoesNotWriteAnUnchangedConfig(t *testing.T) {
	f := syncedFixture(t)
	f.syncChannels("B", "A")
	if err := os.Remove(f.rt.Core.Paths.ConfigFile); err != nil {
		t.Fatalf("remove config: %v", err)
	}

	f.syncChannels("B", "A")
	f.rt.RememberSelectedChat("channel:1", 1)
	// The same chat, picked on a screen which has not been redrawn.
	f.rt.RememberSelectedChat("channel:0", 0)

	if _, err := os.Stat(f.rt.Core.Paths.ConfigFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected the config not to be written, stat error: %v", err)
	}
}

func TestChannelSync_FailingConfigWriteDoesNotFailTheSync(t *testing.T) {
	f := syncedFixture(t)
	// A directory cannot be written as a file.
	f.rt.Core.Paths.ConfigFile = t.TempDir()

	f.syncChannels("B", "A")

	// The pair stays right in memory, so that a later save has it.
	if key, revision := f.rt.SelectedChat(); key != "channel:1" || revision != 1 {
		t.Fatalf("saved %q at revision %d, want channel:1 at 1", key, revision)
	}
}
