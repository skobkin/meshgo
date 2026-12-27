package ui

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

func TestChatMessageActionsResend(t *testing.T) {
	failed := func(change func(*domain.ChatMessage)) domain.ChatMessage {
		msg := domain.ChatMessage{
			ChatKey: "channel:0", DeviceMessageID: "10", Direction: domain.MessageDirectionOut, Body: "hi",
			Status: domain.MessageStatusFailed, StatusReason: "MAX_RETRANSMIT",
		}
		change(&msg)

		return msg
	}
	cases := []struct {
		name   string
		change func(*domain.ChatMessage)
		want   bool
	}{
		{name: "failed", change: func(*domain.ChatMessage) {}, want: true},
		{name: "a reply", change: func(m *domain.ChatMessage) { m.ReplyToDeviceMessageID = "5" }, want: true},
		{name: "without a reason, as after a restart", change: func(m *domain.ChatMessage) { m.StatusReason = "" }, want: true},
		{name: "a reaction", change: func(m *domain.ChatMessage) { m.ReplyToDeviceMessageID, m.Emoji = "5", 1 }},
		{name: "received", change: func(m *domain.ChatMessage) { m.Direction = domain.MessageDirectionIn }},
		{name: "pending", change: func(m *domain.ChatMessage) { m.Status = domain.MessageStatusPending }},
		{name: "sent", change: func(m *domain.ChatMessage) { m.Status = domain.MessageStatusSent }},
		{name: "delivered", change: func(m *domain.ChatMessage) { m.Status = domain.MessageStatusAcked }},
		{name: "no channel", change: func(m *domain.ChatMessage) { m.StatusReason = "NO_CHANNEL" }},
		{name: "too large", change: func(m *domain.ChatMessage) { m.StatusReason = "TOO_LARGE" }},
		{name: "removed channel", change: func(m *domain.ChatMessage) { m.ChatKey = "retired:1" }},
		{name: "no packet ID", change: func(m *domain.ChatMessage) { m.DeviceMessageID = "" }},
	}
	for _, tc := range cases {
		data := chatMessageData{Message: failed(tc.change)}
		if got := chatMessageActionsFor(data).Resend; got != tc.want {
			t.Errorf("%s: Resend %t, want %t", tc.name, got, tc.want)
		}
	}
}

// resendTestTab has an own failed reply to a message which is not loaded.
type resendTestTab struct {
	*gateTestTab
	at time.Time
}

func newResendTestTab(t *testing.T) *resendTestTab {
	t.Helper()
	h := &resendTestTab{gateTestTab: newGateTestTab(t), at: time.Now().Add(time.Minute)}
	h.ready()
	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: "20", ReplyToDeviceMessageID: "99",
		Direction: domain.MessageDirectionOut, Body: "lost", Status: domain.MessageStatusFailed, At: h.at,
		MetaJSON: `{"from":"!0000000b"}`,
	})
	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, "lost") })

	return h
}

// resent is what the radio service publishes for a resend.
func (h *resendTestTab) resent(id string) {
	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: id, ReplacesDeviceMessageID: "20", ReplyToDeviceMessageID: "99",
		Direction: domain.MessageDirectionOut, Body: "lost", Status: domain.MessageStatusPending, At: time.Now(),
		MetaJSON: `{"from":"!0000000f"}`,
	})
}

func (h *resendTestTab) action() string {
	return "Resend of your message (" + h.at.Local().Format("15:04") + ")"
}

func TestChatsTabResend(t *testing.T) {
	h := newResendTestTab(t)
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("draft")

	item := h.menu(t, "lost")["Resend"]
	if item == nil || item.Disabled {
		t.Fatalf("expected Resend, got %+v", item)
	}
	item.Action()
	sent := h.awaitSend(t)

	want := radio.TextSendOptions{
		ReplyToDeviceMessageID: "99", ReplacesDeviceMessageID: "20",
		ChatRevision: h.store.Revision(), LocalNodeID: h.node,
	}
	if sent.chatKey != "channel:0" || sent.text != "lost" || sent.opts != want {
		t.Fatalf("unexpected send: %q %q %+v", sent.chatKey, sent.text, sent.opts)
	}
	if h.entry.Text != "draft" || h.entry.Disabled() || !h.replyShown() || h.parts().isSending {
		t.Fatal("expected the composer to stay as it was")
	}
	// Neither the same item nor a new menu sends it a second time.
	item.Action()
	h.expectNoSend(t)
	if again := h.menu(t, "lost")["Resend"]; again != nil && !again.Disabled {
		t.Fatal("expected no second Resend while the first is on its way")
	}

	h.finish(t, sent, radio.ErrNodeUnknown)
	expectNotices(t, h.tab, h.action()+" was not sent. "+radio.ErrNodeUnknown.Error()+".")
	if !h.retryShown(chatNoticeResend) {
		t.Fatal("expected Retry, although the composer holds something else")
	}
	h.parts().retry(chatNoticeResend)
	sent = h.awaitSend(t)
	if sent.opts != want || sent.text != "lost" {
		t.Fatalf("expected the retry to be a resend again, got %q %+v", sent.text, sent.opts)
	}
	// A failed write can be tried from the menu again.
	h.finish(t, sent, errors.New("unplugged"))
	expectNotices(t, h.tab, h.action()+" may not have been sent: unplugged.")
	h.menu(t, "lost")["Resend"].Action()
	sent = h.awaitSend(t)
	h.finish(t, sent, nil)
	expectNotices(t, h.tab)
	if h.entry.Text != "draft" || !h.replyShown() {
		t.Fatal("expected the composer to stay as it was")
	}
}

// The guard of a resend is only needed while its row has the old packet ID.
func TestChatsTabForgetsAResendWhichIsOver(t *testing.T) {
	start := func(t *testing.T) (*resendTestTab, gateSend, func()) {
		t.Helper()
		h := newResendTestTab(t)
		item := h.menu(t, "lost")["Resend"]
		item.Action()

		return h, h.awaitSend(t), item.Action
	}
	forgotten := func(t *testing.T, h *resendTestTab) {
		t.Helper()
		h.ui.waitFor(t, func() bool { return len(h.parts().resending) == 0 })
	}

	t.Run("row replaced after the send", func(t *testing.T) {
		h, sent, again := start(t)
		h.finish(t, sent, nil)

		// The row has not got the new ID yet, so a click still means nothing.
		again()
		h.expectNoSend(t)
		if item := h.menu(t, "lost")["Resend"]; item != nil && !item.Disabled {
			t.Fatal("expected no second Resend")
		}

		h.replaced(t)
		forgotten(t, h)
	})
	t.Run("row replaced before the send is over", func(t *testing.T) {
		h, sent, _ := start(t)
		h.replaced(t)
		h.finish(t, sent, nil)
		forgotten(t, h)
	})
	t.Run("row gone", func(t *testing.T) {
		h, sent, _ := start(t)
		h.finish(t, sent, nil)
		h.store.Reset()
		forgotten(t, h)
	})
}

func TestChatsTabResendWhenItIsNoLongerWanted(t *testing.T) {
	t.Run("sending paused", func(t *testing.T) {
		h := newResendTestTab(t)
		h.loading()
		if item := h.menu(t, "lost")["Resend"]; item == nil || !item.Disabled {
			t.Fatalf("expected a disabled Resend, got %+v", item)
		}
	})
	t.Run("confirmed meanwhile", func(t *testing.T) {
		h := newResendTestTab(t)
		item := h.menu(t, "lost")["Resend"]
		h.store.UpdateMessageStatusByDeviceID("20", domain.MessageStatusAcked, "")

		item.Action()

		h.expectNoSend(t)
		expectNotices(t, h.tab, h.action()+" was not sent. The message has not failed.")
	})
	t.Run("another node", func(t *testing.T) {
		h := newResendTestTab(t)
		item := h.menu(t, "lost")["Resend"]
		h.node = "!000000ff"

		item.Action()

		h.expectNoSend(t)
		expectNotices(t, h.tab, chatNodeChangedReason)
	})
}

func TestChatsTabKeepsTheRowOfAResentMessage(t *testing.T) {
	h := newResendTestTab(t)
	// A reply and the details are open on the message while it is resent.
	h.menu(t, "lost")["Reply"].Action()
	before := shownMessage(t, h.tab, "lost").data
	h.menu(t, "lost")["Packet details"].Action()

	h.resent("30")
	h.ui.waitFor(t, func() bool {
		return shownMessage(t, h.tab, "lost").data.Message.DeviceMessageID == "30"
	})

	after := shownMessage(t, h.tab, "lost").data
	if after.Key != before.Key || !after.Message.At.Equal(before.Message.At) ||
		after.Message.Status != domain.MessageStatusPending {
		t.Fatalf("expected the same row, got %q %+v, was %q", after.Key, after.Message, before.Key)
	}
	if h.parts().popup == nil || h.window.Canvas().Overlays().Top() == nil {
		t.Fatal("expected the details to stay open")
	}
	if got := h.parts().replyToDeviceMessageID; got != "30" || !h.replyShown() {
		t.Fatalf("expected the reply to follow the message, got %q", got)
	}
	if got := len(h.parts().messages); got != 2 {
		t.Fatalf("expected no message to be added, got %d", got)
	}
}

// replyInFlight sends a reply to the failed message, which is resent before the
// send is over.
func (h *resendTestTab) replyInFlight(t *testing.T) gateSend {
	t.Helper()
	h.menu(t, "lost")["Reply"].Action()
	sent := h.sendDraft(t, "answer")
	h.replaced(t)

	return sent
}

// replaced resends the failed message and waits until the tab shows it.
func (h *resendTestTab) replaced(t *testing.T) {
	t.Helper()
	h.resent("30")
	h.ui.waitFor(t, func() bool {
		return shownMessage(t, h.tab, "lost").data.Message.DeviceMessageID == "30"
	})
}

func TestChatsTabReplyWhileItsOriginalIsResent(t *testing.T) {
	t.Run("sent", func(t *testing.T) {
		h := newResendTestTab(t)
		sent := h.replyInFlight(t)

		h.finish(t, sent, nil)

		if h.replyShown() || h.parts().replyToDeviceMessageID != "" || h.entry.Text != "" {
			t.Fatalf("expected the reply to be over, target %q, draft %q",
				h.parts().replyToDeviceMessageID, h.entry.Text)
		}
	})
	t.Run("retried", func(t *testing.T) {
		h := newResendTestTab(t)
		sent := h.replyInFlight(t)

		h.finish(t, sent, radio.ErrNodeUnknown)
		if !h.retryShown(chatNoticeMessage) {
			t.Fatal("expected Retry")
		}
		h.parts().retry(chatNoticeMessage)

		if got := h.awaitSend(t).opts.ReplyToDeviceMessageID; got != "30" {
			t.Fatalf("expected a reply to the new attempt, got %q", got)
		}
	})
}

func TestChatsTabUsesAMenuOpenedBeforeTheResend(t *testing.T) {
	// Whether the tab has caught up with the store or not.
	for _, shown := range []bool{true, false} {
		t.Run(fmt.Sprintf("reply, shown %t", shown), func(t *testing.T) {
			h := newResendTestTab(t)
			item := h.menu(t, "lost")["Reply"]
			if shown {
				h.replaced(t)
			} else {
				h.resent("30")
			}

			item.Action()
			h.ui.waitFor(t, func() bool {
				return shownMessage(t, h.tab, "lost").data.Message.DeviceMessageID == "30"
			})

			if got := h.parts().replyToDeviceMessageID; got != "30" || !h.replyShown() {
				t.Fatalf("expected a reply to the new attempt, got %q", got)
			}
			expectNotices(t, h.tab)
		})
	}
	t.Run("reaction picker", func(t *testing.T) {
		h := newResendTestTab(t)
		h.menu(t, "lost")["Add reaction"].Action()
		h.replaced(t)
		h.store.UpdateMessageStatusByDeviceID("30", domain.MessageStatusSent, "")

		pickReaction(t, h.window, defaultReactionEmojis[0])

		if got := h.awaitSend(t).opts.ReplyToDeviceMessageID; got != "30" {
			t.Fatalf("expected a reaction to the new attempt, got %q", got)
		}
		expectNotices(t, h.tab)
	})
}
