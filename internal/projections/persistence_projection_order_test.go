package projections

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
)

// A late confirmation of the first attempt can meet the replacement. Whichever
// was published first, memory and database have to agree on it.
func TestPersistenceProjectionAndStoreAgreeOnALateAck(t *testing.T) {
	const rounds = 200
	ctx, cancel := context.WithCancel(t.Context())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := persistence.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	b := bus.New(logger)
	// A full queue would lose the order.
	queue := persistence.NewWriterQueue(logger, 8*rounds)
	queue.Start(ctx)
	store := domain.NewChatStore()
	msgs := persistence.NewMessageRepo(db)
	store.Start(ctx, b)
	StartPersistenceProjection(ctx, b, queue, nil, nil, nil, nil, persistence.NewChatRepo(db), msgs, nil, nil)
	t.Cleanup(func() {
		cancel()
		b.Close()
		_ = db.Close()
	})

	at := time.UnixMilli(1_700_000_000_000)
	chat := func(i int) string { return "dm:!" + strconv.Itoa(10_000_000+i) }
	for i := range rounds {
		old, next := strconv.Itoa(2*i+1), strconv.Itoa(2*i+2)
		failed := attempt(old, "", at)
		failed.ChatKey, failed.Status = chat(i), domain.MessageStatusFailed
		resent := attempt(next, old, at.Add(time.Hour))
		resent.ChatKey = chat(i)
		b.Publish(bus.TopicTextMessage, failed)
		ack := domain.MessageStatusUpdate{DeviceMessageID: old, Status: domain.MessageStatusAcked}
		if i%2 == 0 {
			b.Publish(bus.TopicMessageStatus, ack)
			b.Publish(bus.TopicTextMessage, resent)
		} else {
			b.Publish(bus.TopicTextMessage, resent)
			b.Publish(bus.TopicMessageStatus, ack)
		}
	}
	last := attempt("999999", "", at)
	last.ChatKey = chat(rounds)
	b.Publish(bus.TopicTextMessage, last)

	statuses := func(messages []domain.ChatMessage) map[string]domain.MessageStatus {
		out := make(map[string]domain.MessageStatus, len(messages))
		for _, m := range messages {
			out[m.DeviceMessageID] = m.Status
		}

		return out
	}
	stored := func(key string) map[string]domain.MessageStatus {
		list, err := msgs.ListRecentByChat(ctx, key, 10)
		if err != nil {
			t.Fatalf("list: %v", err)
		}

		return statuses(list)
	}
	deadline := time.Now().Add(20 * time.Second)
	for len(store.Messages(chat(rounds))) == 0 || len(stored(chat(rounds))) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("not everything was processed")
		}
		time.Sleep(time.Millisecond)
	}
	disagreed := 0
	for i := range rounds {
		memory, database := statuses(store.Messages(chat(i))), stored(chat(i))
		if !maps.Equal(memory, database) {
			disagreed++
			if disagreed == 1 {
				t.Errorf("round %d: memory %v, database %v", i, memory, database)
			}
		}
	}
	if disagreed > 0 {
		t.Errorf("disagreed in %d of %d rounds", disagreed, rounds)
	}
}
