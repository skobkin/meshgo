package ui

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/projections"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

// startChannelApp wires a runtime and a radio service on node as
// app.Initialize does, without the parts which chats do not need.
func startChannelApp(t *testing.T, node *radiotest.Node) (*meshapp.Runtime, *radio.Service) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	db, err := persistence.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	b := bus.New(logger)
	t.Cleanup(func() {
		cancel()
		b.Close()
		_ = db.Close()
	})

	rt := &meshapp.Runtime{Ctx: ctx}
	rt.Core.Config = config.Default()
	rt.Core.Config.Connection.Host = "node.invalid"
	rt.Core.Paths.ConfigFile = filepath.Join(dir, "config.json")
	rt.Persistence.DB = db
	rt.Persistence.ChatRepo = persistence.NewChatRepo(db)
	rt.Persistence.MessageRepo = persistence.NewMessageRepo(db)
	rt.Domain.Bus = b
	rt.Domain.ChatStore = domain.NewChatStore()
	queue := persistence.NewWriterQueue(logger, 64)
	queue.Start(ctx)
	rt.Domain.ChatStore.Start(ctx, b)
	projections.StartPersistenceProjection(ctx, b, queue,
		persistence.NewNodeCoreRepo(db), persistence.NewNodePositionRepo(db), persistence.NewNodeTelemetryRepo(db),
		nil, rt.Persistence.ChatRepo, rt.Persistence.MessageRepo, rt.Domain.ChatStore, nil)

	channelSync := meshapp.NewChannelSync(logger, queue, persistence.NewChannelRepo(db), rt.Domain.ChatStore)
	channelSync.FollowSelection(rt)
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	service := radio.NewService(logger, b, node, codec, radio.WithChannelSync(channelSync))
	service.Start(ctx)

	return rt, service
}

// reloadedChats is the chat store as the next start of the app loads it.
func reloadedChats(t *testing.T, rt *meshapp.Runtime) *domain.ChatStore {
	t.Helper()
	db := rt.Persistence.DB
	store := domain.NewChatStore()
	err := domain.LoadStoresFromRepositories(t.Context(), domain.NewNodeStore(), store,
		persistence.NewNodeCoreRepo(db), persistence.NewNodePositionRepo(db), persistence.NewNodeTelemetryRepo(db),
		rt.Persistence.ChatRepo, rt.Persistence.MessageRepo)
	if err != nil {
		t.Fatalf("load stores: %v", err)
	}
	<-store.Changes()

	return store
}

func TestChatsTabFollowsChannelsSwappedOnTheNode(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	node := radiotest.NewNode("Alpha", "Beta")
	node.AfterDownload(radiotest.Text(0, 101, "in alpha"), radiotest.Text(1, 102, "in beta"))
	rt, service := startChannelApp(t, node)
	store := rt.Domain.ChatStore

	openTab := func(chats *domain.ChatStore, key string, revision uint64) *closeTestTab {
		h := &closeTestTab{store: chats}
		h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
		h.tab = newChatsTab(h.window, chats, service, nil, nil, nil, nil,
			key, revision, nil, rt.RememberSelectedChat, nil, nil, nil)
		h.window.SetContent(h.tab)
		h.window.Resize(fyne.NewSize(1000, 700))
		ui.run()
		h.entry = mustFindEntryByPlaceholder(t, h.tab, closeTestPlaceholder)

		return h
	}
	shows := func(h *closeTestTab, body string) bool {
		_, messages := h.lists(t)

		return strings.Contains(drawnText(messages), body)
	}

	key, revision := rt.SelectedChat()
	h := openTab(store, key, revision)
	ui.waitFor(t, func() bool {
		return findLabelByPrefix(h.tab, "!00000002: in alpha") != nil && findLabelByPrefix(h.tab, "!00000002: in beta") != nil
	})
	// Beta is the newer chat, so tapping Alpha is a choice of the user.
	h.tapChat(t, "Beta")
	h.tapChat(t, "Alpha")
	h.entry.SetText("draft for Alpha")

	node.SetChannels("Beta", "Alpha")
	node.AfterDownload(radiotest.Text(1, 103, "after the swap"))
	node.Reboot()
	ui.waitFor(t, func() bool { return shows(h, "after the swap") })

	h.assertOpenChat(t, "Alpha")
	if !shows(h, "in alpha") || shows(h, "in beta") {
		t.Fatalf("expected the history of Alpha only")
	}
	if h.entry.Text != "draft for Alpha" {
		t.Fatalf("expected the draft to be kept, got %q", h.entry.Text)
	}
	fynetest.Tap(mustFindButtonByText(t, h.tab, "Send"))
	ui.waitFor(t, func() bool { return h.entry.Text == "" })
	texts := node.Texts()
	if len(texts) != 1 || texts[0].GetChannel() != 1 || string(texts[0].GetDecoded().GetPayload()) != "draft for Alpha" {
		t.Fatalf("expected the draft to go to slot 1, got %v", texts)
	}

	// The next start opens the chat of the same channel.
	saved, err := config.Load(rt.Core.Paths.ConfigFile)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	// The sent message reaches the database on its own time.
	deadline := time.Now().Add(5 * time.Second)
	for len(reloadedChats(t, rt).Messages("channel:1")) != 3 {
		if time.Now().After(deadline) {
			t.Fatalf("expected three messages of Alpha in the database")
		}
		time.Sleep(5 * time.Millisecond)
	}
	restarted := openTab(reloadedChats(t, rt), saved.UI.LastSelectedChat, 0)
	restarted.assertOpenChat(t, "Alpha")
	if !shows(restarted, "in alpha") {
		t.Fatalf("expected the history of Alpha after the restart")
	}
}

// assertOpenChat checks the title above the history, which unlike the titles of
// the chat list is not bold.
func (h *closeTestTab) assertOpenChat(t *testing.T, title string) {
	t.Helper()
	h.assertOpen(t)
	for _, object := range fynetest.LaidOutObjects(h.tab) {
		if label, ok := object.(*widget.Label); ok && label.Text == title && !label.TextStyle.Bold {
			return
		}
	}
	t.Fatalf("expected %q to be the open chat", title)
}
