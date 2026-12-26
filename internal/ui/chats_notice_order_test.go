package ui

import (
	"errors"
	"slices"
	"testing"
	"time"

	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

// reactToBoth sends a reaction to "in alpha" and then one to "second".
func reactToBoth(t *testing.T, h *gateTestTab) (older, newer gateSend, newerAction string) {
	t.Helper()
	h.ready()
	h.store.AppendMessage(incomingMessage("channel:0", "21", "second", time.Now().Add(time.Minute)))
	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, "second") })
	older = h.react(t)
	h.menu(t, "second")["Add reaction"].Action()
	pickReaction(t, h.window, defaultReactionEmojis[2])
	newer = h.awaitSend(t)
	if older.opts.ReplyToDeviceMessageID != "11" || newer.opts.ReplyToDeviceMessageID != "21" {
		t.Fatalf("unexpected reactions: %+v and %+v", older, newer)
	}

	return older, newer, chatActionOn("Reaction", shownMessage(t, h.tab, "second").data)
}

// failLate lets a request fail whose failure may not be shown at all.
func (h *gateTestTab) failLate(send gateSend) {
	send.result <- radio.SendResult{Err: errors.New("late")}
	for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		h.ui.run()
	}
}

func TestChatsTabLateReactionFailureKeepsTheNewerOne(t *testing.T) {
	h := newGateTestTab(t)
	older, newer, action := reactToBoth(t, h)
	h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)
	h.finish(t, newer, radio.ErrChannelsUnknown)
	want := []string{action + " was not sent.", "Message was not sent."}
	expectNotices(t, h.tab, want...)

	h.failLate(older)

	expectNotices(t, h.tab, want...)
	fynetest.Tap(h.retryRow(chatNoticeReaction).retry)
	again := h.awaitSend(t)
	if again.text != newer.text || again.opts != newer.opts {
		t.Fatalf("expected the newer reaction again, got %+v", again)
	}
	expectNotices(t, h.tab, "Message was not sent.")
	// The new attempt can fail too.
	h.finish(t, again, radio.ErrChannelsUnknown)
	expectNotices(t, h.tab, want...)
}

func TestChatsTabLateReactionFailureStaysDismissed(t *testing.T) {
	h := newGateTestTab(t)
	older, newer, action := reactToBoth(t, h)
	h.finish(t, newer, radio.ErrChannelsUnknown)
	fynetest.Tap(h.retryRow(chatNoticeReaction).dismiss)

	h.failLate(older)

	expectNotices(t, h.tab)
	// What is sent after it is told about.
	h.menu(t, "second")["Add reaction"].Action()
	pickReaction(t, h.window, defaultReactionEmojis[2])
	h.finish(t, h.awaitSend(t), radio.ErrChannelsUnknown)
	expectNotices(t, h.tab, action+" was not sent.")
}

func TestChatsTabReactionFailuresInOrder(t *testing.T) {
	h := newGateTestTab(t)
	older, newer, action := reactToBoth(t, h)
	h.finish(t, older, errors.New("first"))
	fynetest.Tap(h.retryRow(chatNoticeReaction).dismiss)

	h.finish(t, newer, radio.ErrChannelsUnknown)

	expectNotices(t, h.tab, action+" was not sent.")
}

func TestChatNoticeBookKeepsADismissal(t *testing.T) {
	store := domain.NewChatStore()
	store.Load([]domain.Chat{{Key: "channel:0"}, {Key: "channel:1"}}, nil)
	book := chatNoticeBook{store: store}
	put := func(key string, kind chatNoticeKind, attempt uint64) {
		book.put(chatNoticeEntry{chatKey: key, kind: kind, attempt: attempt})
	}
	shown := func(key string) (attempts []uint64) {
		for _, e := range book.of(key, store.Revision()) {
			attempts = append(attempts, e.attempt)
		}

		return attempts
	}
	put("channel:0", chatNoticeReaction, 5)
	book.dismiss("channel:0", 0, chatNoticeReaction)
	// The next request takes the notices of its kind away.
	book.remove("channel:0", 0, chatNoticeReaction)

	put("channel:0", chatNoticeReaction, 4)
	put("channel:0", chatNoticeMessage, 3)
	put("channel:1", chatNoticeReaction, 2)
	if a, b := shown("channel:0"), shown("channel:1"); !slices.Equal(a, []uint64{3}) || !slices.Equal(b, []uint64{2}) {
		t.Fatalf("expected only the other kind and chat, got %v and %v", a, b)
	}

	// The dismissal goes with its channel.
	store.ApplyChannelPlan(domain.ChannelPlan{Moves: []domain.ChatKeyMove{
		{From: "channel:0", To: "channel:1"}, {From: "channel:1", To: "channel:0"},
	}})
	put("channel:0", chatNoticeReaction, 4)
	if got := shown("channel:1"); !slices.Equal(got, []uint64{3}) {
		t.Fatalf("expected the older failure to stay away, got %v", got)
	}
	// A notice about no request is not older than any.
	put("channel:0", chatNoticeMessage, 0)
	put("channel:0", chatNoticeReaction, 6)
	if got := shown("channel:1"); !slices.Equal(got, []uint64{6, 0}) {
		t.Fatalf("expected both, got %v", got)
	}
}
