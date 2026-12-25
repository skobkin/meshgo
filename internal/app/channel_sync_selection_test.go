package app

import (
	"context"
	"runtime"
	"sync"
	"testing"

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
	f.rt.RememberSelectedChat("channel:0")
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
	f.rt.RememberSelectedChat("channel:1")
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
		f.rt.RememberSelectedChat("channel:0")
		selected := make(chan struct{})
		go func() {
			defer close(selected)
			// Spinning, to act as soon as the move can be seen.
			for f.rt.Domain.ChatStore.Snapshot(0).Revision == 0 {
				runtime.Gosched()
			}
			f.rt.RememberSelectedChat("channel:0")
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
