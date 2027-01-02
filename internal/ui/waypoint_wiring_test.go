package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func waypointLineStore() *domain.ChatStore {
	store := domain.NewChatStore()
	store.UpsertChat(domain.Chat{Key: "channel:0", Title: "LongFast", Type: domain.ChatTypeChannel})
	store.AppendMessage(domain.ChatMessage{
		DeviceMessageID: "5", ChatKey: "channel:0", Direction: domain.MessageDirectionIn, Body: "📍 Camp",
		At: time.Now(), MetaJSON: `{"from":"!00000002","waypoint_id":7}`,
	})

	return store
}

func TestChatsTab_WaypointButtonAndMenuEntry(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	window := fyne.CurrentApp().NewWindow("chats")
	store := waypointLineStore()
	var shown []uint32
	drainChatChanges(store)
	tab := newChatsTab(chatsTabOptions{
		Window: window, Store: store, SelectedKey: "channel:0",
		WaypointKnown:  func(uint32) bool { return true },
		OnShowWaypoint: func(id uint32) { shown = append(shown, id) },
	})
	window.SetContent(tab)
	window.Resize(fyne.NewSize(1000, 700))
	ui.run()

	at := messagePoint(t, tab, "Camp", chatRowWaypoint)
	timelineOf(tab).Tapped(&fyne.PointEvent{Position: at})
	if len(shown) != 1 || shown[0] != 7 {
		t.Fatalf("the button showed %v", shown)
	}
	rightClickMessage(t, tab, "Camp")
	(&closeTestTab{window: window, tab: tab}).tapMenuItem(t, chatWaypointMenuText)
	if len(shown) != 2 || shown[1] != 7 {
		t.Fatalf("the menu entry showed %v", shown)
	}
}

func TestMainView_WaypointsAreWired(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	window := fyne.CurrentApp().NewWindow("main")
	source := &fakeWaypoints{items: []domain.Waypoint{testWaypoint(7, "Camp")}, changes: make(chan struct{})}
	t.Cleanup(func() { close(source.changes) })
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)
	store := waypointLineStore()
	drainChatChanges(store)
	view := buildMainView(
		RuntimeDependencies{
			Data: DataDependencies{
				Config: config.Default(), Paths: meshapp.Paths{MapTilesDir: t.TempDir()},
				ChatStore: store, NodeStore: domain.NewNodeStore(), Bus: messageBus,
				LocalNodeID:      func() string { return "!00000001" },
				LastSelectedChat: func() (string, uint64) { return "channel:0", 0 },
			},
			Actions: ActionDependencies{Waypoints: source},
		},
		window, fyne.CurrentApp().Settings().ThemeVariant(), busmsg.ConnectionStatus{}, fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	mapTab := view.sidebar.tabs["Map"].(*mapTabWidget)
	t.Cleanup(mapTab.close)
	chats := view.rightStack.Objects[0]
	ui.run()

	if mapTab.wp.items[7] == nil || mapTab.wp.ui == nil {
		t.Fatal("the map has no waypoints")
	}
	messageBus.Publish(bus.TopicWaypointNotice, meshapp.WaypointNotice{Waypoint: testWaypoint(7, "Camp")})
	ui.waitFor(t, func() bool { return mapTab.wp.note.Visible() })

	timelineOf(chats).Tapped(&fyne.PointEvent{Position: messagePoint(t, chats, "Camp", chatRowWaypoint)})
	if !mapTab.Visible() || mapTab.popup == nil || mapTab.popup.item != waypointSelection(7) {
		t.Fatal("the chat button didn't show the waypoint")
	}

	source.items = nil
	source.changes <- struct{}{}
	ui.waitFor(t, func() bool { return len(mapTab.wp.items) == 0 && timelineOf(chats).messages[0].WaypointGone })
	fynetest.Tap(view.sidebar.nav["Chats"])
}
