package domain

import (
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	statusBufferSize = 128
	statusBufferAge  = time.Minute
)

// StatusBuffer keeps delivery statuses whose message has not arrived. They come
// separately, and the firmware can refuse a packet before its message is filed.
// Packets which are no messages have statuses too, which nothing asks for.
type StatusBuffer struct {
	mu  sync.Mutex
	now func() time.Time
	// items are one for each packet, the oldest first.
	items []bufferedStatus
}

type bufferedStatus struct {
	id     string
	status MessageStatus
	reason string
	at     time.Time
}

func NewStatusBuffer(now func() time.Time) *StatusBuffer {
	return &StatusBuffer{now: now}
}

// Put adds a status of a packet for which there is no message.
func (b *StatusBuffer) Put(update MessageStatusUpdate) {
	id := strings.TrimSpace(update.DeviceMessageID)
	if id == "" || update.Status == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.expireLocked()
	next := bufferedStatus{id: id, status: update.Status, reason: strings.TrimSpace(update.Reason), at: now}
	if i := b.indexLocked(id); i >= 0 {
		// As if the message had taken both.
		if !ShouldTransitionMessageStatus(b.items[i].status, next.status) {
			return
		}
		b.items = slices.Delete(b.items, i, i+1)
	}
	b.items = append(b.items, next)
	if over := len(b.items) - statusBufferSize; over > 0 {
		b.items = slices.Delete(b.items, 0, over)
	}
}

// Apply gives an own message the status which was here before it. The status is
// kept until Forget, so that a failed write can be repeated.
func (b *StatusBuffer) Apply(msg *ChatMessage) {
	if msg.Direction != MessageDirectionOut || msg.DeviceMessageID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expireLocked()
	i := b.indexLocked(msg.DeviceMessageID)
	if i < 0 || !ShouldTransitionMessageStatus(msg.Status, b.items[i].status) {
		return
	}
	msg.Status, msg.StatusReason = b.items[i].status, ""
	if msg.Status == MessageStatusFailed {
		msg.StatusReason = b.items[i].reason
	}
}

// Forget drops the status of a message which has been filed.
func (b *StatusBuffer) Forget(deviceMessageID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := b.indexLocked(deviceMessageID); i >= 0 {
		b.items = slices.Delete(b.items, i, i+1)
	}
}

func (b *StatusBuffer) indexLocked(id string) int {
	return slices.IndexFunc(b.items, func(item bufferedStatus) bool { return item.id == id })
}

func (b *StatusBuffer) expireLocked() time.Time {
	now := b.now()
	b.items = slices.DeleteFunc(b.items, func(item bufferedStatus) bool { return now.Sub(item.at) > statusBufferAge })

	return now
}
