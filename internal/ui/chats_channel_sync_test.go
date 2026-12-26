package ui

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/projections"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

// startChannelApp wires a runtime and a radio service on node as
// app.Initialize does, without the parts which chats do not need. beforeStart
// runs before the service connects.
func startChannelApp(
	t *testing.T,
	node *radiotest.Node,
	beforeStart ...func(*meshapp.Runtime),
) (*meshapp.Runtime, *radio.Service) {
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
	for _, prepare := range beforeStart {
		prepare(rt)
	}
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
		h.tab = newChatsTab(chatsTabOptions{
			Window:           h.window,
			Store:            chats,
			Sender:           service,
			SelectedKey:      key,
			SelectedRevision: revision,
			OnChatSelected:   rt.RememberSelectedChat,
		})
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

// mainViewApp is the main view with its listeners, on the service of
// startChannelApp.
type mainViewApp struct {
	rt      *meshapp.Runtime
	service *radio.Service
	dep     RuntimeDependencies
	window  fyne.Window
	view    mainView
}

// startMainViewApp opens the main view with the history of an earlier run, which
// is there before the node is: the channel chat "Alpha", which is open, and the
// direct chat "Bob".
func startMainViewApp(t *testing.T, ui *uiQueue, node *radiotest.Node) mainViewApp {
	t.Helper()
	var conn atomic.Pointer[busmsg.ConnectionStatus]
	rt, service := startChannelApp(t, node, func(rt *meshapp.Runtime) {
		now := time.Now()
		rt.Domain.ChatStore.Load(
			[]domain.Chat{
				{Key: "channel:0", Title: "Alpha", Type: domain.ChatTypeChannel, UpdatedAt: now},
				{Key: "dm:!00000002", Title: "Bob", Type: domain.ChatTypeDM, UpdatedAt: now.Add(-time.Minute)},
			},
			map[string][]domain.ChatMessage{"channel:0": {{
				ChatKey: "channel:0", DeviceMessageID: "101", Direction: domain.MessageDirectionIn,
				Body: "in alpha", At: now,
			}}},
		)
		statuses := rt.Domain.Bus.Subscribe(bus.TopicConnStatus)
		go func() {
			for raw := range statuses {
				if status, ok := raw.(busmsg.ConnectionStatus); ok {
					conn.Store(&status)
				}
			}
		}()
	})
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:    rt.Core.Config,
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: rt.Domain.ChatStore,
			NodeStore: domain.NewNodeStore(),
			Bus:       rt.Domain.Bus,
			LastSelectedChat: func() (string, uint64) {
				return "channel:0", 0
			},
			CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
				if status := conn.Load(); status != nil {
					return *status, true
				}

				return busmsg.ConnectionStatus{}, false
			},
			CurrentDownloadStatus: service.DownloadStatus,
		},
		Actions: ActionDependencies{Sender: service, OnChatSelected: rt.RememberSelectedChat},
	}

	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	view := buildMainView(dep, window, theme.VariantDark, resolveInitialConnStatus(dep), fyneupdate.SelfUpdate{Disabled: true})
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	stopUI, stopUpdates := bindPresentationListeners(dep, view.connStatusPresenter,
		view.connectionPause, view.sendGate, view.updateIndicator, nil)
	t.Cleanup(func() {
		stopUI()
		stopUpdates()
	})
	ui.run()

	return mainViewApp{rt: rt, service: service, dep: dep, window: window, view: view}
}

func TestMainViewSendsToChannelsOnlyOnceTheyAreLoaded(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	node := radiotest.NewNode("Alpha")
	node.Hold()
	app := startMainViewApp(t, ui, node)
	rt, window, view := app.rt, app.window, app.view

	tab := view.rightStack.Objects[0]
	h := &closeTestTab{store: rt.Domain.ChatStore, window: window, tab: tab}
	h.entry = mustFindEntryByPlaceholder(t, tab, closeTestPlaceholder)
	send := mustFindButtonByText(t, tab, "Send")
	status := mustFindSendStatus(t, tab)
	window.Canvas().Focus(mustFindEscEntry(t, tab))

	ui.waitFor(t, func() bool { return status.Text == gateLoadingReason })
	if !tab.Visible() || !send.Disabled() {
		t.Fatalf("expected Send to be disabled in the channel chat on screen")
	}
	h.entry.SetText("hello Alpha")
	h.press(fyne.KeyReturn)
	if h.entry.Text != "hello Alpha" || h.entry.Disabled() {
		t.Fatalf("expected the draft to be kept")
	}
	if !messageMenu(t, window, tab, "in alpha")["Add reaction"].Disabled {
		t.Fatalf("expected no reaction while the channels load")
	}
	h.tapChat(t, "Bob")
	h.entry.SetText("hello Bob")
	fynetest.Tap(send)
	ui.waitFor(t, func() bool { return h.entry.Text == "" })
	h.tapChat(t, "Alpha")
	h.entry.SetText("hello Alpha")
	if !send.Disabled() || len(node.Texts()) != 1 {
		t.Fatalf("expected only the direct message to have left, got %v", node.Texts())
	}

	node.Release()
	ui.waitFor(t, func() bool { return !send.Disabled() })

	if status.Text != "" {
		t.Fatalf("expected the reason to be gone, got %q", status.Text)
	}
	fynetest.Tap(send)
	ui.waitFor(t, func() bool { return h.entry.Text == "" })
	messageMenu(t, window, tab, "in alpha")["Add reaction"].Action()
	pickReaction(t, window, "👍")
	ui.waitFor(t, func() bool { return len(node.Texts()) == 3 })

	texts := node.Texts()
	message, reaction := texts[1], texts[2].GetDecoded()
	if message.GetChannel() != 0 || string(message.GetDecoded().GetPayload()) != "hello Alpha" {
		t.Fatalf("expected the channel message, got %v", message)
	}
	if string(reaction.GetPayload()) != "👍" || reaction.GetReplyId() != 101 || reaction.GetEmoji() == 0 {
		t.Fatalf("expected the reaction to the message, got %v", reaction)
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
