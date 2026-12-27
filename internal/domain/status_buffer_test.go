package domain

import (
	"strconv"
	"testing"
	"time"
)

func outgoingPending(id string) ChatMessage {
	return ChatMessage{DeviceMessageID: id, Direction: MessageDirectionOut, Status: MessageStatusPending}
}

func TestStatusBuffer_KeepsWhatTheStatusesAddUpTo(t *testing.T) {
	cases := []struct {
		name     string
		statuses []MessageStatus
		want     MessageStatus
	}{
		{name: "none", want: MessageStatusPending},
		{name: "failed", statuses: []MessageStatus{MessageStatusFailed}, want: MessageStatusFailed},
		{name: "late ack", statuses: []MessageStatus{MessageStatusFailed, MessageStatusAcked}, want: MessageStatusAcked},
		{name: "older after ack", statuses: []MessageStatus{MessageStatusAcked, MessageStatusFailed, MessageStatusSent}, want: MessageStatusAcked},
		{name: "relayed, then failed", statuses: []MessageStatus{MessageStatusSent, MessageStatusFailed}, want: MessageStatusFailed},
	}
	for _, tc := range cases {
		buffer := NewStatusBuffer(time.Now)
		for _, status := range tc.statuses {
			buffer.Put(MessageStatusUpdate{DeviceMessageID: "1", Status: status, Reason: "NO_ROUTE"})
		}
		msg := outgoingPending("1")
		buffer.Apply(&msg)
		if msg.Status != tc.want {
			t.Errorf("%s: status %v, want %v", tc.name, msg.Status, tc.want)
		}
		wantReason := ""
		if tc.want == MessageStatusFailed {
			wantReason = "NO_ROUTE"
		}
		if msg.StatusReason != wantReason {
			t.Errorf("%s: reason %q, want %q", tc.name, msg.StatusReason, wantReason)
		}
	}
}

func TestStatusBuffer_IsOnlyForOwnMessagesUntilForgotten(t *testing.T) {
	buffer := NewStatusBuffer(time.Now)
	buffer.Put(MessageStatusUpdate{DeviceMessageID: "1", Status: MessageStatusFailed})

	incoming := ChatMessage{DeviceMessageID: "1", Direction: MessageDirectionIn}
	buffer.Apply(&incoming)
	if incoming.Status != 0 {
		t.Fatalf("a received message took a status: %v", incoming.Status)
	}
	for range 2 {
		msg := outgoingPending("1")
		buffer.Apply(&msg)
		if msg.Status != MessageStatusFailed {
			t.Fatalf("expected the status to stay until forgotten, got %v", msg.Status)
		}
	}
	buffer.Forget("1")
	msg := outgoingPending("1")
	buffer.Apply(&msg)
	if msg.Status != MessageStatusPending {
		t.Fatalf("expected nothing after Forget, got %v", msg.Status)
	}
}

func TestStatusBuffer_IsBoundedInNumberAndAge(t *testing.T) {
	now := time.Unix(1000, 0)
	buffer := NewStatusBuffer(func() time.Time { return now })
	failed := func(id string) bool {
		msg := outgoingPending(id)
		buffer.Apply(&msg)

		return msg.Status == MessageStatusFailed
	}
	// Statuses of packets which are no messages pass through, too.
	for i := range 3 * statusBufferSize {
		buffer.Put(MessageStatusUpdate{DeviceMessageID: strconv.Itoa(i + 1), Status: MessageStatusFailed})
	}
	if len(buffer.items) != statusBufferSize {
		t.Fatalf("kept %d statuses", len(buffer.items))
	}
	if failed("1") || !failed(strconv.Itoa(3*statusBufferSize)) {
		t.Fatal("expected the oldest to go first")
	}
	now = now.Add(statusBufferAge + time.Second)
	if failed(strconv.Itoa(3 * statusBufferSize)) {
		t.Fatal("expected an old status to be dropped")
	}
	if len(buffer.items) != 0 {
		t.Fatalf("kept %d old statuses", len(buffer.items))
	}
}
