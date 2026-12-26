package ui

import (
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

func TestChatsTabCheckSend(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	parts := h.parts()
	add := func(msg domain.ChatMessage) {
		msg.ChatKey, msg.Body, msg.At = "channel:0", "extra "+msg.DeviceMessageID, time.Now()
		h.store.AppendMessage(msg)
	}
	add(domain.ChatMessage{DeviceMessageID: "31", Direction: domain.MessageDirectionIn, ReplyToDeviceMessageID: "11", Emoji: 1})
	add(domain.ChatMessage{DeviceMessageID: "32", Direction: domain.MessageDirectionOut, Status: domain.MessageStatusPending})
	request := func(kind chatNoticeKind, target string) chatSendRequest {
		return chatSendRequest{
			kind: kind, chatKey: "channel:0", revision: parts.chatRevision, targetID: target, body: "x", node: h.node,
		}
	}
	const gone, unanswerable = "The original message is gone.", "The original message can't be answered."

	cases := []struct {
		name string
		req  chatSendRequest
		why  string
	}{
		{name: "no target", req: request(chatNoticeMessage, "")},
		{name: "reply", req: request(chatNoticeMessage, "11")},
		{name: "reaction", req: request(chatNoticeReaction, "11")},
		{name: "unknown target", req: request(chatNoticeMessage, "99"), why: gone},
		{name: "reply to a reaction", req: request(chatNoticeMessage, "31"), why: gone},
		{name: "reply to a pending message", req: request(chatNoticeMessage, "32")},
		{name: "reaction to a pending message", req: request(chatNoticeReaction, "32"), why: unanswerable},
	}
	for _, tc := range cases {
		verdict, why := parts.checkSend(tc.req)
		if why != tc.why || (verdict == chatSendOK) != (tc.why == "") {
			t.Fatalf("%s: got %v %q", tc.name, verdict, why)
		}
	}

	sender := parts.opts.Sender
	parts.opts.Sender = nil
	if _, why := parts.checkSend(request(chatNoticeMessage, "")); why != "Sending is not available." {
		t.Fatalf("expected no sending without a sender, got %q", why)
	}
	parts.opts.Sender = sender
	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, "extra 32") })
}

// The tab may not have caught up with a deletion yet.
func TestChatsTabCheckSendOfADeletedChat(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.tapChat(t, "Bob")
	parts := h.parts()
	h.store.DeleteChat("dm:!00000002")

	_, why := parts.checkSend(chatSendRequest{chatKey: "dm:!00000002", revision: parts.chatRevision, body: "x", node: h.node})

	if why != "The chat is gone." {
		t.Fatalf("got %q", why)
	}
	h.ui.waitFor(t, h.noChatShown)
}

// The setting can change what the same text sends.
func TestChatsTabNoRetryOfAnotherPayload(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	compact := false
	h.parts().opts.CompactCyrillic = func() bool { return compact }
	h.finish(t, h.sendDraft(t, "А"), radio.ErrChannelsUnknown)
	if !h.retryShown(chatNoticeMessage) {
		t.Fatal("expected Retry")
	}
	compact = true

	h.parts().retry(chatNoticeMessage)

	h.expectNoSend(t)
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry")
	}
}
