package projections

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
)

const resendChat = "dm:!00000002"

// inlineQueue runs each write at once, with a retry as the writer has, and tells
// that it is done.
type inlineQueue struct {
	t    *testing.T
	done chan string
}

func (q inlineQueue) Enqueue(name string, fn func(context.Context) error) {
	err := fn(context.Background())
	if err != nil {
		err = fn(context.Background())
	}
	if err != nil {
		q.t.Errorf("%s: %v", name, err)
	}
	q.done <- name
}

// failingChats fails the next upsert.
type failingChats struct {
	domain.ChatRepository
	fail bool
}

func (r *failingChats) Upsert(ctx context.Context, c domain.Chat) error {
	if r.fail {
		r.fail = false

		return errors.New("disk is busy")
	}

	return r.ChatRepository.Upsert(ctx, c)
}

type resendProjection struct {
	t     *testing.T
	bus   *bus.PubSubBus
	queue inlineQueue
	chats *failingChats
	msgs  *persistence.MessageRepo
}

func newResendProjection(t *testing.T) *resendProjection {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	db, err := persistence.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	b := bus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	p := &resendProjection{
		t:     t,
		bus:   b,
		queue: inlineQueue{t: t, done: make(chan string, 16)},
		chats: &failingChats{ChatRepository: persistence.NewChatRepo(db)},
		msgs:  persistence.NewMessageRepo(db),
	}
	StartPersistenceProjection(ctx, b, p.queue, nil, nil, nil, nil, p.chats, p.msgs, nil, nil)
	t.Cleanup(func() {
		cancel()
		b.Close()
		_ = db.Close()
	})

	return p
}

// publish waits until the write which msg leads to is done.
func (p *resendProjection) publish(topic string, msg any) {
	p.t.Helper()
	p.bus.Publish(topic, msg)
	select {
	case <-p.queue.done:
	case <-time.After(5 * time.Second):
		p.t.Fatal("nothing was written")
	}
}

func (p *resendProjection) stored() []domain.ChatMessage {
	p.t.Helper()
	msgs, err := p.msgs.ListRecentByChat(p.t.Context(), resendChat, 10)
	if err != nil {
		p.t.Fatalf("list: %v", err)
	}

	return msgs
}

func (p *resendProjection) chat() domain.Chat {
	p.t.Helper()
	chats, err := p.chats.ListSortedByLastSentByMe(p.t.Context())
	if err != nil || len(chats) != 1 {
		p.t.Fatalf("expected one chat: %+v, %v", chats, err)
	}

	return chats[0]
}

func attempt(id, replaces string, at time.Time) domain.ChatMessage {
	return domain.ChatMessage{
		ChatKey: resendChat, DeviceMessageID: id, ReplacesDeviceMessageID: replaces,
		Direction: domain.MessageDirectionOut, Body: "hi", Status: domain.MessageStatusPending, At: at,
	}
}

func failure(id string) domain.MessageStatusUpdate {
	return domain.MessageStatusUpdate{DeviceMessageID: id, Status: domain.MessageStatusFailed, Reason: "NO_ROUTE"}
}

func TestPersistenceProjectionResendKeepsTheRowAndTheChatTimes(t *testing.T) {
	p := newResendProjection(t)
	at := time.UnixMilli(1_700_000_000_000)
	p.publish(bus.TopicTextMessage, attempt("10", "", at))
	p.publish(bus.TopicMessageStatus, failure("10"))
	before := p.chat()

	p.publish(bus.TopicTextMessage, attempt("20", "10", at.Add(time.Hour)))

	msgs := p.stored()
	if len(msgs) != 1 || msgs[0].DeviceMessageID != "20" || msgs[0].Status != domain.MessageStatusPending || !msgs[0].At.Equal(at) {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
	if after := p.chat(); after != before {
		t.Fatalf("the chat moved: %+v, was %+v", after, before)
	}
}

func TestPersistenceProjectionResendWithoutAFailedRowAddsOne(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		p := newResendProjection(t)
		at := time.UnixMilli(1_700_000_000_000)
		p.publish(bus.TopicTextMessage, attempt("10", "", at))
		p.publish(bus.TopicMessageStatus, domain.MessageStatusUpdate{DeviceMessageID: "10", Status: domain.MessageStatusAcked})
		p.chats.fail = failWrite

		p.publish(bus.TopicTextMessage, attempt("20", "10", at.Add(time.Hour)))

		msgs := p.stored()
		if len(msgs) != 2 || msgs[0].DeviceMessageID != "10" || msgs[0].Status != domain.MessageStatusAcked ||
			msgs[1].DeviceMessageID != "20" || !msgs[1].At.Equal(at.Add(time.Hour)) {
			t.Fatalf("unexpected messages: %+v", msgs)
		}
		if chat := p.chat(); !chat.LastSentByMeAt.Equal(at.Add(time.Hour)) {
			t.Fatalf("failed write %t: expected a normal send, got %+v", failWrite, chat)
		}
	}
}

func TestPersistenceProjectionAppliesAStatusWhichOvertookItsMessage(t *testing.T) {
	at := time.UnixMilli(1_700_000_000_000)
	t.Run("send", func(t *testing.T) {
		p := newResendProjection(t)
		p.publish(bus.TopicMessageStatus, failure("10"))
		// A failed write keeps the status for the retry.
		p.chats.fail = true

		p.publish(bus.TopicTextMessage, attempt("10", "", at))

		if msgs := p.stored(); len(msgs) != 1 || msgs[0].Status != domain.MessageStatusFailed {
			t.Fatalf("unexpected messages: %+v", msgs)
		}
	})
	t.Run("resend", func(t *testing.T) {
		p := newResendProjection(t)
		p.publish(bus.TopicTextMessage, attempt("10", "", at))
		p.publish(bus.TopicMessageStatus, failure("10"))
		p.publish(bus.TopicMessageStatus, failure("20"))

		p.publish(bus.TopicTextMessage, attempt("20", "10", at.Add(time.Hour)))

		msgs := p.stored()
		if len(msgs) != 1 || msgs[0].DeviceMessageID != "20" || msgs[0].Status != domain.MessageStatusFailed {
			t.Fatalf("unexpected messages: %+v", msgs)
		}
	})
}

func TestPersistenceProjectionAnswerToAnEarlierAttemptFollowsTheMessage(t *testing.T) {
	p := newResendProjection(t)
	at := time.UnixMilli(1_700_000_000_000)
	p.publish(bus.TopicTextMessage, attempt("10", "", at))
	p.publish(bus.TopicMessageStatus, failure("10"))
	p.publish(bus.TopicTextMessage, attempt("20", "10", at.Add(time.Hour)))

	p.publish(bus.TopicTextMessage, domain.ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "11", ReplyToDeviceMessageID: "10", Emoji: 1,
		Direction: domain.MessageDirectionIn, Body: "👍", Status: domain.MessageStatusSent, At: at.Add(2 * time.Hour),
	})

	msgs := p.stored()
	if len(msgs) != 2 || msgs[1].DeviceMessageID != "11" || msgs[1].ReplyToDeviceMessageID != "20" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
}
