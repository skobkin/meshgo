package persistence

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

const resendChat = "dm:!00000002"

func TestMessageRepoReplaceFailed(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "app.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	repo := NewMessageRepo(db)
	at := time.UnixMilli(1_700_000_000_000)
	insert := func(m domain.ChatMessage) {
		t.Helper()
		if _, err := repo.Insert(ctx, m); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}
	insert(domain.ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "10", ReplyToDeviceMessageID: "5", Direction: domain.MessageDirectionOut,
		Body: "hi", Status: domain.MessageStatusFailed, At: at, MetaJSON: `{"from":"!0000000a"}`,
	})
	insert(domain.ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "11", ReplyToDeviceMessageID: "10",
		Direction: domain.MessageDirectionIn, Body: "what?", At: at.Add(time.Second),
	})
	insert(domain.ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "12", ReplyToDeviceMessageID: "10", Emoji: 1,
		Direction: domain.MessageDirectionIn, Body: "👍", At: at.Add(2 * time.Second),
	})
	// Another chat which happens to refer to the same packet ID.
	insert(domain.ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: "13", ReplyToDeviceMessageID: "10",
		Direction: domain.MessageDirectionIn, Body: "other", At: at,
	})

	resent := domain.ChatMessage{
		ChatKey: resendChat, DeviceMessageID: "20", ReplacesDeviceMessageID: "10", Direction: domain.MessageDirectionOut,
		Body: "hi again", Status: domain.MessageStatusPending, At: at.Add(time.Hour), MetaJSON: `{"from":"!0000000b"}`,
	}
	replace := func(m domain.ChatMessage) bool {
		t.Helper()
		replaced, err := repo.ReplaceFailed(ctx, m)
		if err != nil {
			t.Fatalf("replace: %v", err)
		}

		return replaced
	}
	taken := resent
	taken.DeviceMessageID = "11"
	if replace(taken) {
		t.Fatal("expected no replacement with an ID which the chat has")
	}
	if !replace(resent) {
		t.Fatal("expected a replacement")
	}
	if replace(resent) {
		t.Fatal("expected nothing left to replace")
	}

	// A restart reads the same.
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	db, err = Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	repo = NewMessageRepo(db)
	msgs, err := repo.ListRecentByChat(ctx, resendChat, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}
	got := msgs[0]
	if got.LocalID != 1 || got.DeviceMessageID != "20" || got.Status != domain.MessageStatusPending ||
		!got.At.Equal(at) || got.ReplyToDeviceMessageID != "5" || got.Body != "hi again" || got.MetaJSON != `{"from":"!0000000b"}` {
		t.Fatalf("unexpected row: %+v", got)
	}
	if msgs[1].ReplyToDeviceMessageID != "20" || msgs[2].ReplyToDeviceMessageID != "20" {
		t.Fatalf("expected reply and reaction to follow: %+v", msgs[1:])
	}
	other, err := repo.ListRecentByChat(ctx, "channel:0", 10)
	if err != nil || len(other) != 1 || other[0].ReplyToDeviceMessageID != "10" {
		t.Fatalf("expected the other chat to stay: %+v, %v", other, err)
	}

	// Only a failed message is replaced.
	again := resent
	again.DeviceMessageID, again.ReplacesDeviceMessageID = "30", "20"
	if replace(again) {
		t.Fatal("expected a pending message to stay")
	}

	found, err := repo.UpdateStatusByDeviceMessageID(ctx, "20", domain.MessageStatusFailed)
	if err != nil || !found {
		t.Fatalf("expected the message to be found: %t, %v", found, err)
	}
	// Found, although nothing changes.
	found, err = repo.UpdateStatusByDeviceMessageID(ctx, "20", domain.MessageStatusSent)
	if err != nil || !found {
		t.Fatalf("expected the message to be found: %t, %v", found, err)
	}
	found, err = repo.UpdateStatusByDeviceMessageID(ctx, "10", domain.MessageStatusAcked)
	if err != nil || found {
		t.Fatalf("expected the old ID to be gone: %t, %v", found, err)
	}
}
