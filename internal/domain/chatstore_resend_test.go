package domain

import (
	"testing"
	"time"
)

const resendChat = "dm:!00000002"

// resendStore has one failed own message, a reply and a reaction to it, and a
// later message.
func resendStore(t *testing.T) (*ChatStore, time.Time) {
	t.Helper()
	at := time.Unix(1_700_000_000, 0)
	s := NewChatStore()
	s.AppendMessage(ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "10", ReplyToDeviceMessageID: "5", Direction: MessageDirectionOut,
		Body: "hi", Status: MessageStatusPending, At: at, MetaJSON: `{"from":"!0000000a"}`,
	})
	s.UpdateMessageStatusByDeviceID("10", MessageStatusFailed, "NO_ROUTE")
	s.AppendMessage(ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "11", ReplyToDeviceMessageID: "10",
		Direction: MessageDirectionIn, Body: "what?", At: at.Add(time.Second),
	})
	s.AppendMessage(ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "12", ReplyToDeviceMessageID: "10", Emoji: 1,
		Direction: MessageDirectionIn, Body: "👍", At: at.Add(2 * time.Second),
	})

	return s, at
}

func resentMessage(at time.Time) ChatMessage {
	return ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "20", ReplacesDeviceMessageID: "10", ReplyToDeviceMessageID: "5",
		Direction: MessageDirectionOut, Body: "hi", Status: MessageStatusPending, At: at.Add(time.Hour),
		MetaJSON: `{"from":"!0000000b"}`,
	}
}

func TestChatStore_ResendTakesThePlaceOfTheFailedMessage(t *testing.T) {
	s, at := resendStore(t)
	before, _ := s.ChatByKey(resendChat)

	s.AppendMessage(resentMessage(at))

	msgs := s.Messages(resendChat)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}
	got := msgs[0]
	if got.DeviceMessageID != "20" || got.Status != MessageStatusPending || got.StatusReason != "" ||
		!got.At.Equal(at) || got.ReplyToDeviceMessageID != "5" || got.MetaJSON != `{"from":"!0000000b"}` {
		t.Fatalf("unexpected row: %+v", got)
	}
	if got.ReplacesDeviceMessageID != "" || got.FirstDeviceMessageID != "10" || got.FirstMetaJSON != `{"from":"!0000000a"}` {
		t.Fatalf("unexpected history: %+v", got)
	}
	if msgs[1].ReplyToDeviceMessageID != "20" || msgs[2].ReplyToDeviceMessageID != "20" {
		t.Fatalf("expected reply and reaction to follow, got %q and %q",
			msgs[1].ReplyToDeviceMessageID, msgs[2].ReplyToDeviceMessageID)
	}
	if after, _ := s.ChatByKey(resendChat); after != before {
		t.Fatalf("the chat moved: %+v, was %+v", after, before)
	}

	// A second resend keeps what the row was first shown with.
	s.UpdateMessageStatusByDeviceID("20", MessageStatusFailed, "TIMEOUT")
	again := resentMessage(at)
	again.DeviceMessageID, again.ReplacesDeviceMessageID = "30", "20"
	s.AppendMessage(again)
	got = s.Messages(resendChat)[0]
	if got.DeviceMessageID != "30" || got.FirstDeviceMessageID != "10" || got.FirstMetaJSON != `{"from":"!0000000a"}` {
		t.Fatalf("unexpected row after the second resend: %+v", got)
	}
}

func TestChatStore_ResendWithoutAFailedRowIsAMessageOfItsOwn(t *testing.T) {
	t.Run("confirmed late", func(t *testing.T) {
		s, at := resendStore(t)
		s.UpdateMessageStatusByDeviceID("10", MessageStatusAcked, "")

		s.AppendMessage(resentMessage(at))

		msgs := s.Messages(resendChat)
		if len(msgs) != 4 || msgs[0].DeviceMessageID != "10" || msgs[0].Status != MessageStatusAcked {
			t.Fatalf("expected the old row to stay, got %+v", msgs)
		}
		added := msgs[3]
		if added.DeviceMessageID != "20" || !added.At.Equal(at.Add(time.Hour)) || added.ReplacesDeviceMessageID != "" {
			t.Fatalf("unexpected added message: %+v", added)
		}
		if msgs[1].ReplyToDeviceMessageID != "10" {
			t.Fatalf("expected the reply to stay, got %q", msgs[1].ReplyToDeviceMessageID)
		}
		if chat, _ := s.ChatByKey(resendChat); !chat.LastSentByMeAt.Equal(at.Add(time.Hour)) {
			t.Fatalf("expected a normal send, got %+v", chat)
		}
	})
	t.Run("chat deleted", func(t *testing.T) {
		s, at := resendStore(t)
		s.DeleteChat(resendChat)

		s.AppendMessage(resentMessage(at))

		msgs := s.Messages(resendChat)
		if len(msgs) != 1 || msgs[0].DeviceMessageID != "20" || msgs[0].FirstDeviceMessageID != "" {
			t.Fatalf("unexpected messages: %+v", msgs)
		}
		if _, ok := s.ChatByKey(resendChat); !ok {
			t.Fatal("expected the chat to be back")
		}
	})
}

func TestChatStore_StatusWhichOvertakesItsMessageIsApplied(t *testing.T) {
	for _, resend := range []bool{false, true} {
		s, at := resendStore(t)
		msg := resentMessage(at)
		if !resend {
			msg.ReplacesDeviceMessageID = ""
		}
		s.UpdateMessageStatusByDeviceID("20", MessageStatusFailed, "NO_CHANNEL")

		s.AppendMessage(msg)

		var got ChatMessage
		for _, m := range s.Messages(resendChat) {
			if m.DeviceMessageID == "20" {
				got = m
			}
		}
		if got.Status != MessageStatusFailed || got.StatusReason != "NO_CHANNEL" {
			t.Fatalf("resend %t: unexpected status: %+v", resend, got)
		}
	}
}

func TestChatStore_ResendFollowsAMovedChannel(t *testing.T) {
	s := NewChatStore()
	at := time.Unix(1_700_000_000, 0)
	s.AppendMessage(ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: "10", Direction: MessageDirectionOut, Body: "hi",
		Status: MessageStatusFailed, At: at,
	})
	msg := resentMessage(at)
	msg.ChatKey = "channel:0"
	// The channel moves while the message is on its way.
	s.ApplyChannelPlan(ChannelPlan{Moves: []ChatKeyMove{{From: "channel:0", To: "channel:1", Title: "Alpha"}}})
	s.AppendMessage(msg)

	msgs := s.Messages("channel:1")
	if len(msgs) != 1 || msgs[0].DeviceMessageID != "20" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}

// Others may have received the attempt which failed, and answer that one.
func TestChatStore_AnswersToAnEarlierAttemptFollowTheMessage(t *testing.T) {
	s, at := resendStore(t)
	s.AppendMessage(resentMessage(at))
	s.UpdateMessageStatusByDeviceID("20", MessageStatusFailed, "TIMEOUT")
	again := resentMessage(at)
	again.DeviceMessageID, again.ReplacesDeviceMessageID = "30", "20"
	s.AppendMessage(again)

	for id, target := range map[string]string{"41": "10", "42": "20", "43": "30", "44": "5"} {
		s.AppendMessage(ChatMessage{
			ChatKey: resendChat, DeviceMessageID: id, ReplyToDeviceMessageID: target,
			Direction: MessageDirectionIn, Body: "late", At: at.Add(2 * time.Hour),
		})
	}

	want := map[string]string{"41": "30", "42": "30", "43": "30", "44": "5"}
	for _, m := range s.Messages(resendChat) {
		if target, ok := want[m.DeviceMessageID]; ok && m.ReplyToDeviceMessageID != target {
			t.Errorf("message %s answers %q, want %q", m.DeviceMessageID, m.ReplyToDeviceMessageID, target)
		}
	}
}

func TestChatStore_ResendBringsItsBody(t *testing.T) {
	s, at := resendStore(t)
	next := resentMessage(at)
	next.Body = "edited"

	s.AppendMessage(next)

	if got := s.Messages(resendChat)[0]; got.DeviceMessageID != "20" || got.Body != "edited" {
		t.Fatalf("unexpected row: %+v", got)
	}
}
