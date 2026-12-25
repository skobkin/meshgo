package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/logging"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

func TestSessionKeepsHistoryWithItsChannelAfterAReorder(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	db, err := persistence.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = db.Close() }()

	// What the app has left behind: channels A and B, with a message in B.
	channels := persistence.NewChannelRepo(db)
	if _, err := channels.Reconcile(ctx, domain.NewChannelSet([]domain.ChannelConfig{
		{Index: 0, Primary: true, Name: "A", Key: []byte{1}},
		{Index: 1, Name: "B", Key: []byte{1}},
	}, "LongFast")); err != nil {
		t.Fatalf("seed channels: %v", err)
	}
	messages := persistence.NewMessageRepo(db)
	if _, err := messages.Insert(ctx, domain.ChatMessage{
		DeviceMessageID: "1", ChatKey: "channel:1", Body: "old", Direction: domain.MessageDirectionIn, At: time.Now(),
	}); err != nil {
		t.Fatalf("seed message: %v", err)
	}

	node := radiotest.NewNode("B", "A")
	node.AfterDownload(radiotest.Text(0, 2, "new"))
	logMgr := logging.NewManager()
	b := bus.New(logMgr.Logger("bus"))
	defer b.Close()
	s, err := newSession(ctx, logMgr, db, b, node)
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	s.radio.Start(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for {
		loaded, err := messages.LoadRecentPerChat(ctx, 10)
		if err != nil {
			t.Fatalf("load messages: %v", err)
		}
		if len(loaded["channel:0"]) == 2 && len(loaded["channel:1"]) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("want both messages under channel:0, got %+v", loaded)
		}
		time.Sleep(time.Millisecond)
	}
}
