package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

var changedReason = radio.ErrChannelsChanged.Error() + "."

func (h *closeTestTab) retryRow(kind chatNoticeKind) *chatNoticeRow {
	return chatsTabParts(h.tab).notices.rows[kind]
}

func (h *closeTestTab) retryShown(kind chatNoticeKind) bool {
	row := h.retryRow(kind)

	return len(noticeTexts(h.tab)) > 0 && row.Visible() && row.retry.Visible()
}

func (h *gateTestTab) expectNoSend(t *testing.T) {
	t.Helper()
	select {
	case got := <-h.sends:
		t.Fatalf("expected nothing to be sent, got %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func (h *gateTestTab) finish(t *testing.T, send gateSend, err error) {
	t.Helper()
	// Another action may have failed the same way.
	failures := func() (n int) {
		for _, e := range h.parts().book.entries {
			if errors.Is(e.cause, err) {
				n++
			}
		}

		return n
	}
	before := failures()
	send.result <- radio.SendResult{Err: err}
	// Not the next callback: a timer of a tooltip may queue one before it.
	h.ui.waitFor(t, func() bool {
		if err == nil {
			return !h.parts().isSending
		}

		return failures() > before
	})
}

func (h *gateTestTab) sendDraft(t *testing.T, text string) gateSend {
	t.Helper()
	h.entry.SetText(text)
	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)

	return h.awaitSend(t)
}

func (h *gateTestTab) react(t *testing.T) gateSend {
	t.Helper()
	h.menu(t, "in alpha")["Add reaction"].Action()
	fynetest.Tap(pickerButton(t, h.window, defaultReactionEmojis[1]))

	return h.awaitSend(t)
}

// actionOn names an action on the message "in alpha", as notices do.
func actionOn(t *testing.T, tab fyne.CanvasObject, action string) string {
	t.Helper()

	return action + " to unknown sender (" + shownMessage(t, tab, "in alpha").data.Message.At.Local().Format("15:04") + ")"
}

func expectNotices(t *testing.T, tab fyne.CanvasObject, want ...string) {
	t.Helper()
	if got := noticeTexts(tab); !slices.Equal(got, want) {
		t.Fatalf("expected the notices %q, got %q", want, got)
	}
}

func TestChatsTabGateClosesAnOpenPicker(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Add reaction"].Action()
	button := pickerButton(t, h.window, defaultReactionEmojis[0])

	h.loading()

	if h.window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected the picker to close with the gate")
	}
	fynetest.Tap(button)
	h.expectNoSend(t)
	expectNotices(t, h.tab)
}

// The gate is asked again when the emoji is chosen, also if nothing told the tab
// that it has closed.
func TestChatsTabPickerChecksTheGateItself(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Add reaction"].Action()
	h.gate.onChange = nil
	h.loading()

	fynetest.Tap(pickerButton(t, h.window, defaultReactionEmojis[0]))

	h.expectNoSend(t)
	expectNotices(t, h.tab)
}

func TestChatsTabSendsAfterAReconnect(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.gate.SetConnection(busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	h.entry.SetText("hello")
	h.press(fyne.KeyReturn)
	h.expectNoSend(t)
	expectNotices(t, h.tab)

	h.gate.SetConnection(busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
	h.press(fyne.KeyReturn)

	if send := h.awaitSend(t); send.text != "hello" {
		t.Fatalf("unexpected send %+v", send)
	}
}

func TestChatsTabRetriesARefusedMessage(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Reply"].Action()
	send := h.sendDraft(t, "hello")
	refused := actionOn(t, h.tab, "Reply") + " was not sent."

	h.finish(t, send, fmt.Errorf("x: %w", radio.ErrChannelsUnknown))

	// The list has come by the time the refusal arrives, so its reason is out of
	// date.
	expectNotices(t, h.tab, refused)
	if !h.retryShown(chatNoticeMessage) {
		t.Fatal("expected Retry")
	}

	// Paused: the header gives the reason, and nothing can be retried.
	h.loading()
	expectNotices(t, h.tab, refused)
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry while blocked")
	}
	h.ready()
	expectNotices(t, h.tab, refused)

	h.entry.SetText("hello!")
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry for another text")
	}
	h.entry.SetText("hello")
	if !h.retryShown(chatNoticeMessage) {
		t.Fatal("expected Retry for the same text")
	}
	h.parts().clearReplyTarget()
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry without the reply")
	}
	h.menu(t, "in alpha")["Reply"].Action()

	fynetest.Tap(h.retryRow(chatNoticeMessage).retry)

	again := h.awaitSend(t)
	if again.chatKey != send.chatKey || again.text != "hello" || again.opts != send.opts {
		t.Fatalf("expected the same message, got %+v", again)
	}
	expectNotices(t, h.tab)
	h.finish(t, again, nil)
	if h.entry.Text != "" || h.replyShown() {
		t.Fatal("expected the composer to be cleared")
	}
}

// The radio service tells a message which never left from one which was cut off.
func TestChatsTabNoticeOfAnEndedConnection(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.finish(t, h.sendDraft(t, "hello"), fmt.Errorf("x: %w: %w", radio.ErrNotConnected, context.Canceled))
	expectNotices(t, h.tab, "Message was not sent. "+radio.ErrNotConnected.Error()+".")
	if !h.retryShown(chatNoticeMessage) {
		t.Fatal("expected Retry")
	}

	h.finish(t, h.sendDraft(t, "hello"), fmt.Errorf("x: %w: %w", radio.ErrWriteInterrupted, context.Canceled))
	expectNotices(t, h.tab, "Message may not have been sent: "+radio.ErrWriteInterrupted.Error()+".")
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry for a message which may have been sent")
	}
}

// A button which is out of date sends nothing.
func TestChatsTabStaleRetryButtonSendsNothing(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)
	row := h.retryRow(chatNoticeMessage)
	h.entry.SetText("other")

	row.retry.Tapped(&fyne.PointEvent{})

	h.expectNoSend(t)
}

func TestChatsTabNoRetryWhileSending(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.finish(t, h.react(t), radio.ErrChannelsUnknown)
	h.finish(t, h.sendDraft(t, "one"), radio.ErrChannelsUnknown)
	h.sendDraft(t, "one more")
	h.entry.SetText("one")

	if h.retryShown(chatNoticeMessage) || h.retryShown(chatNoticeReaction) {
		t.Fatal("expected no Retry while a message is on its way")
	}
}

func TestChatsTabRetriesARefusedReaction(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	send := h.react(t)
	refused := actionOn(t, h.tab, "Reaction") + " was not sent."
	h.finish(t, send, radio.ErrChannelsUnknown)
	expectNotices(t, h.tab, refused)

	h.loading()
	h.ready()
	expectNotices(t, h.tab, refused)
	// The draft has nothing to do with a reaction.
	h.entry.SetText("something")

	fynetest.Tap(h.retryRow(chatNoticeReaction).retry)

	again := h.awaitSend(t)
	if again.chatKey != send.chatKey || again.text != send.text || again.opts != send.opts {
		t.Fatalf("expected the same reaction, got %+v", again)
	}
	expectNotices(t, h.tab)
	again.result <- radio.SendResult{}
	h.ui.runNext(t)
	expectNotices(t, h.tab)
}

func TestChatsTabNothingElseIsRetried(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "channels changed", err: radio.ErrChannelsChanged, want: " was not sent. " + changedReason},
		{name: "write error", err: fmt.Errorf("send outgoing frame: %w", errors.New("broken pipe")), want: " may not have been sent: broken pipe."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newGateTestTab(t)
			h.ready()
			h.finish(t, h.sendDraft(t, "hello"), tc.err)
			expectNotices(t, h.tab, "Message"+tc.want)
			h.finish(t, h.react(t), tc.err)
			expectNotices(t, h.tab, actionOn(t, h.tab, "Reaction")+tc.want, "Message"+tc.want)

			if h.retryShown(chatNoticeMessage) || h.retryShown(chatNoticeReaction) {
				t.Fatal("expected no Retry")
			}

			h.parts().dismissNotice(chatNoticeMessage)
			expectNotices(t, h.tab, actionOn(t, h.tab, "Reaction")+tc.want)
		})
	}
}

// A dismissed notice stays gone when another send finishes.
func TestChatsTabDismissedNoticeStaysGone(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	reaction := h.react(t)
	message := h.sendDraft(t, "hello")
	h.finish(t, reaction, errors.New("boom"))
	h.parts().dismissNotice(chatNoticeReaction)

	h.finish(t, message, nil)

	expectNotices(t, h.tab)
}

func TestChatsTabLateFailureAfterTheChatWasClosed(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	send := h.sendDraft(t, "hello")
	h.press(fyne.KeyEscape)

	h.finish(t, send, errors.New("boom"))

	expectNotices(t, h.tab)
	h.tapChat(t, "Bob")
	expectNotices(t, h.tab)
	h.tapChat(t, "Alpha")
	expectNotices(t, h.tab, "Message may not have been sent: boom.")
}

// The check refuses what no longer matches, whichever way it comes.
func TestChatsTabRefusesStaleRequests(t *testing.T) {
	tests := []struct {
		name string
		req  chatSendRequest
		key  string
		why  string
	}{
		{name: "another chat", key: "dm:!00000002", req: chatSendRequest{chatKey: "dm:!00000002", targetID: "12", kind: chatNoticeReaction}, why: "The chat is not open."},
		{name: "another revision", key: "channel:0", req: chatSendRequest{chatKey: "channel:0", revision: 7}, why: changedReason},
		{name: "removed channel", key: "retired:1", req: chatSendRequest{chatKey: "retired:1"}, why: "The channel was removed."},
		{name: "gone original of a reply", key: "channel:0", req: chatSendRequest{chatKey: "channel:0", targetID: "99"}, why: "The original message is gone."},
		{name: "gone target of a reaction", key: "channel:0", req: chatSendRequest{chatKey: "channel:0", targetID: "99", kind: chatNoticeReaction}, why: "The original message is gone."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newGateTestTab(t)
			h.ready()
			if tc.name == "removed channel" {
				h.tapChat(t, "Gone")
			}
			tc.req.body, tc.req.action = "x", "It"
			// The request knows no more than the revision it was made at.
			h.parts().send(tc.req)

			h.expectNoSend(t)
			var got []string
			for _, e := range h.parts().book.of(tc.key, tc.req.revision) {
				got = append(got, e.text+" "+e.reason)
				if e.retry != nil {
					t.Fatal("expected no Retry")
				}
			}
			if !slices.Equal(got, []string{"It was not sent. " + tc.why}) {
				t.Fatalf("unexpected notices %q", got)
			}
		})
	}
}

// Only a channel depends on the channel list.
func TestChatsTabDirectMessageIgnoresTheRevision(t *testing.T) {
	h := newGateTestTab(t)
	h.tapChat(t, "Bob")

	h.parts().send(chatSendRequest{chatKey: "dm:!00000002", revision: 7, body: "x", targetID: "12", kind: chatNoticeReaction})

	h.awaitSend(t)
}

func TestChatsTabStalePickerAfterASlotSwap(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	rightClickMessage(t, h.tab, "in alpha")
	h.tapMenuItem(t, "Add reaction")
	button := pickerButton(t, h.window, defaultReactionEmojis[0])
	refused := actionOn(t, h.tab, "Reaction") + " was not sent. "
	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")

	fynetest.Tap(button)

	h.expectNoSend(t)
	expectNotices(t, h.tab, refused+changedReason)
}

// The store may have moved before the tab has drawn it.
func TestChatsTabSendsNothingAheadOfARedraw(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.entry.SetText("hello")
	h.swap()

	fynetest.Tap(h.sendButton())

	h.expectNoSend(t)
	h.awaitMessage(t, "channel:1", "alpha again")
	expectNotices(t, h.tab, "Message was not sent. "+changedReason)
}

func TestChatsTabSyncWithoutANewRevisionKeepsAPickerGood(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	rightClickMessage(t, h.tab, "in alpha")
	h.tapMenuItem(t, "Add reaction")
	button := pickerButton(t, h.window, defaultReactionEmojis[0])
	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.store.AppendMessage(incomingMessage("channel:0", "7", "after the sync", time.Now().Add(time.Hour)))
	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, "after the sync") })

	fynetest.Tap(button)

	if got := h.awaitSent(t); got.chatKey != "channel:0" || got.opts.ReplyToDeviceMessageID != "1" {
		t.Fatalf("unexpected send %+v", got)
	}
}

func (h *movesTestTab) expectNoSend(t *testing.T) {
	t.Helper()
	select {
	case got := <-h.sent:
		t.Fatalf("expected nothing to be sent, got %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestChatsTabTellsThatAReplyWasDropped(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.parts().replyToDeviceMessageID = "gone"

	h.parts().drawOpenChat()

	expectNotices(t, h.tab, "Reply was cancelled: the original message is gone.")
	h.parts().closeChat()
	h.tapChat(t, "Alpha")
	if h.replyShown() {
		t.Fatal("expected no reply")
	}
}

// Our pending and failed reactions follow their status and reason.
func TestChatsTabShowsOwnReactionAttempts(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	reaction := func(id string, direction domain.MessageDirection, status domain.MessageStatus) {
		h.store.AppendMessage(domain.ChatMessage{
			ChatKey: "channel:0", DeviceMessageID: id, ReplyToDeviceMessageID: "1", Emoji: 1, Body: "+",
			Direction: direction, Status: status, At: time.Now(),
		})
	}
	shown := func() (voters int, attempt chatReactionAttempt) {
		reactions := shownMessage(t, h.tab, "in alpha").data.Reactions
		if len(reactions) == 0 {
			return 0, chatReactionAttempt{}
		}

		return len(reactions[0].Voters), reactions[0].Attempt
	}
	expect := func(voters int, status domain.MessageStatus, reason string) {
		t.Helper()
		h.ui.waitFor(t, func() bool {
			gotVoters, attempt := shown()

			_, drawn := shownMessage(t, h.tab, "in alpha").view.AreaBounds(chatRowAttempt)

			return gotVoters == voters && attempt.Status == status && attempt.Reason == reason && drawn == (status != 0)
		})
	}

	reaction("r1", domain.MessageDirectionIn, 0)
	reaction("r2", domain.MessageDirectionOut, domain.MessageStatusPending)
	expect(1, domain.MessageStatusPending, "")

	h.store.UpdateMessageStatusByDeviceID("r2", domain.MessageStatusFailed, "TIMEOUT")
	expect(1, domain.MessageStatusFailed, "TIMEOUT")
	h.store.UpdateMessageStatusByDeviceID("r2", domain.MessageStatusFailed, "NO_ROUTE")
	expect(1, domain.MessageStatusFailed, "NO_ROUTE")

	// Another try which gets through.
	reaction("r3", domain.MessageDirectionOut, domain.MessageStatusPending)
	expect(1, domain.MessageStatusPending, "")
	h.store.UpdateMessageStatusByDeviceID("r3", domain.MessageStatusSent, "")
	expect(2, 0, "")
	for _, e := range h.parts().book.entries {
		if strings.Contains(e.text, "Reaction") {
			t.Fatalf("expected no notice for a late failure, got %q", e.text)
		}
	}
}

// A menu from before the pause must not open a picker.
func TestChatsTabNoPickerWhilePaused(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	react := h.menu(t, "in alpha")["Add reaction"]
	h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())
	h.loading()

	react.Action()

	if h.window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected no picker while sending is paused")
	}
}

func TestChatActionOn(t *testing.T) {
	at := time.Date(2026, 3, 1, 9, 5, 0, 0, time.Local)
	incoming := domain.ChatMessage{Direction: domain.MessageDirectionIn, At: at}
	tests := []struct {
		data chatMessageData
		want string
	}{
		{chatMessageData{Message: incoming, SenderName: "Ann", SenderID: "!0000000a"}, "Reply to Ann (09:05)"},
		{chatMessageData{Message: incoming, SenderID: "!0000000a"}, "Reply to !0000000a (09:05)"},
		{chatMessageData{Message: domain.ChatMessage{Direction: domain.MessageDirectionOut, At: at}, SenderName: "Me"}, "Reply to your message (09:05)"},
	}
	for _, tc := range tests {
		if got := chatActionOn("Reply", tc.data); got != tc.want {
			t.Fatalf("expected %q, got %q", tc.want, got)
		}
	}
}

// The words hold whether or not anything left, which nothing tells.
func TestChatsTabFailureOfADirectMessageWhileDisconnected(t *testing.T) {
	h := newGateTestTab(t)
	h.tapChat(t, "Bob")

	h.finish(t, h.sendDraft(t, "hello"), fmt.Errorf("send outgoing frame: %w", errors.New("transport is not connected")))

	expectNotices(t, h.tab, "Message may not have been sent: transport is not connected.")
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry")
	}
}
