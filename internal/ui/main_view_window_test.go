package ui

import (
	"image/color"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const windowTestLocalID = "!0000002a"

// withLocalNode makes the view's radio report a stored local node.
func withLocalNode(localID *string) func(*RuntimeDependencies) {
	return func(dep *RuntimeDependencies) {
		dep.Data.NodeStore.Upsert(domain.Node{NodeID: windowTestLocalID, LongName: "own"})
		dep.Data.LocalNodeID = func() string { return *localID }
	}
}

func TestMainViewPutsTheHeaderAboveTheSidebarAndTabs(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(theme.DefaultTheme())
	localID := windowTestLocalID
	view, _, window := newLongChatView(t, withLocalNode(&localID))

	if window.Padded() {
		t.Fatal("expected the window without its own padding")
	}
	driver := app.Driver()
	expect := func(what string, object fyne.CanvasObject, pos fyne.Position, size fyne.Size) {
		t.Helper()
		if got := driver.AbsolutePositionForObject(object); got != pos || object.Size() != size {
			t.Errorf("%s: expected %v at %v, got %v at %v", what, size, pos, object.Size(), got)
		}
	}
	expect("header", view.header, fyne.NewPos(0, 0), fyne.NewSize(1000, 32))
	expect("sidebar", view.left, fyne.NewPos(0, 32), fyne.NewSize(61, 668))
	expect("tabs", view.rightStack, fyne.NewPos(61, 32), fyne.NewSize(1000-61, 700-32))
	chats := view.sidebar.tabs["Chats"]
	// The dividers of the chats tab meet the header and the sidebar.
	expect("chats", chats, fyne.NewPos(61, 32), fyne.NewSize(1000-61, 700-32))
}

// As in a stack, a tab which isn't shown doesn't widen the window.
func TestTabsLayoutMinSizeLeavesHiddenTabsOut(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	edge, padded := canvas.NewRectangle(color.Black), canvas.NewRectangle(color.Black)
	edge.SetMinSize(fyne.NewSize(50, 60))
	padded.SetMinSize(fyne.NewSize(400, 500))
	layout := tabsLayout{edgeToEdge: []fyne.CanvasObject{edge}}
	tabs := []fyne.CanvasObject{edge, padded}

	pad := 2 * theme.Padding()
	if got, want := layout.MinSize(tabs), fyne.NewSize(400+pad, 500+pad); got != want {
		t.Errorf("both shown: %v, want %v", got, want)
	}
	padded.Hide()
	if got, want := layout.MinSize(tabs), fyne.NewSize(50, 60); got != want {
		t.Errorf("one hidden: %v, want %v", got, want)
	}
}

func TestMainViewTabOrderGoesHeaderSidebarContent(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	localID := windowTestLocalID
	view, _, window := newLongChatView(t, withLocalNode(&localID))
	canvas := window.Canvas()
	canvas.Unfocus()

	want := []fyne.Focusable{view.header.statusArea, view.header.nodeArea}
	for _, name := range sidebarTabs {
		want = append(want, view.sidebar.nav[name])
	}
	for i, next := range want {
		canvas.FocusNext()
		if canvas.Focused() != next {
			t.Fatalf("step %d: unexpected focus %T", i, canvas.Focused())
		}
	}
}

func TestMainViewShowsTooltipsOfHeaderAndSidebarInOneLayer(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	localID := windowTestLocalID
	view, _, window := newLongChatView(t, withLocalNode(&localID))
	layer := window.Content().(*fyne.Container).Objects[1].(*fyne.Container)
	t.Cleanup(func() { view.header.tooltips.Hide(nil) })

	view.header.statusArea.MouseIn(&desktop.MouseEvent{})
	if len(layer.Objects) != 1 {
		t.Fatal("expected the header's tooltip in the layer above the window")
	}
	header := layer.Objects[0]
	view.sidebar.nav["Map"].MouseIn(&desktop.MouseEvent{})
	if len(layer.Objects) != 1 || layer.Objects[0] == header {
		t.Fatal("expected the sidebar's tooltip to take its place")
	}
}

func TestMainViewCountTicksLeaveTheRestAlone(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	record := recordCanvas()
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)

	var received atomic.Int64
	received.Store(1)
	localID := windowTestLocalID
	var dep RuntimeDependencies
	view, list, window := newLongChatView(t, withLocalNode(&localID), func(d *RuntimeDependencies) {
		d.Data.Bus = messageBus
		d.Data.CurrentDownloadStatus = func() busmsg.DownloadStatus {
			return busmsg.DownloadStatus{
				Stage: busmsg.DownloadStageNodes, NodesReceived: int(received.Load()), NodesTotal: 100,
			}
		}
		dep = *d
	})
	stopUI, stopUpdates := bindPresentationListeners(
		dep, view.connStatusPresenter, view.connectionPause, view.sendGate, view.updateIndicator, nil)
	t.Cleanup(func() {
		stopUI()
		stopUpdates()
	})
	ui.run()

	entry := composerOf(view.rightStack.Objects[0]).entry
	window.Canvas().Focus(entry)
	entry.SetText("draft")
	record.shortcuts.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})

	type seen struct {
		title, settings, draft, reply string
		offset                        float32
		size                          fyne.Size
		focused                       fyne.Focusable
		focusRequests                 int
	}
	reply := composerOf(view.rightStack.Objects[0]).strip
	if !reply.Visible() {
		t.Fatal("no reply is set")
	}
	scrollListTo(list, 100)
	look := func() seen {
		return seen{
			title: window.Title(), settings: view.connStatusPresenter.statusLabel.Text,
			draft: entry.Text, reply: reply.reply.Text, offset: list.scroll.Offset.Y, size: list.Size(),
			focused: window.Canvas().Focused(), focusRequests: record.focusRequests,
		}
	}
	before := look()
	for next := int64(2); next <= 100; next += 7 {
		received.Store(next)
		messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
		ui.waitFor(t, func() bool { return view.header.State().value == float64(next)/100 })
		if got := look(); got != before {
			t.Fatalf("count %d: expected %+v, got %+v", next, before, got)
		}
	}
}

func TestMainViewRetriesOncePerActivation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	var retries int
	var window fyne.Window
	view, _, window := newLongChatView(t, func(dep *RuntimeDependencies) {
		dep.Actions.OnRetryConnection = func() { retries++ }
		dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
	})
	paused := busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateDisconnected, Target: "node", Err: "gone",
		Paused: busmsg.ConnectionPauseFailed, Timestamp: time.Unix(1, 0),
	}
	for range 5 {
		view.connStatusPresenter.SetConnection(paused)
		view.connectionPause.Update(paused)
	}
	overlays := window.Canvas().Overlays()
	if got := len(overlays.List()); got != 1 {
		t.Fatalf("expected one failure dialog, got %d", got)
	}

	tapInDialog(t, window, connectText)
	if retries != 1 || overlays.Top() != nil {
		t.Fatalf("dialog: expected one retry, got %d", retries)
	}
	fynetest.Tap(view.header.retryArea)
	if retries != 2 {
		t.Fatalf("header: expected one retry, got %d", retries-1)
	}
	view.sidebar.SwitchTab("App")
	fynetest.Tap(mustFindButtonByText(t, view.rightStack.Objects[4], connectText))
	if retries != 3 {
		t.Fatalf("Settings: expected one retry, got %d", retries-2)
	}
}

func TestMainViewOffersNoRetryWithoutOne(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	view, _, _ := newLongChatView(t)
	view.connStatusPresenter.SetConnection(busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateDisconnected, Paused: busmsg.ConnectionPauseCanceled,
	})
	if view.header.State().retry || view.header.retryArea.Visible() {
		t.Fatal("expected no retry button")
	}
}

func TestMainViewOverviewFromTheHeaderReturnsFocus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	localID := windowTestLocalID
	view, list, window := newLongChatView(t, withLocalNode(&localID))
	canvas := window.Canvas()
	entry := composerOf(view.rightStack.Objects[0]).entry
	scrollListTo(list, 100)
	at := list.scroll.Offset.Y
	if list.AtEnd() {
		t.Fatal("the chat was not scrolled up")
	}

	closeOverview := func() {
		t.Helper()
		views := overviewFind[*nodeOverview](canvas.Overlays().Top())
		if len(views) != 1 || len(canvas.Overlays().List()) != 1 {
			t.Fatalf("expected one overview, got %d", len(views))
		}
		fynetest.Tap(&views[0].closeButton.Button)
		if canvas.Overlays().Top() != nil {
			t.Fatal("the overview stayed open")
		}
		if !view.rightStack.Objects[0].Visible() || list.scroll.Offset.Y != at {
			t.Fatalf("expected the chat where it was, at %v", list.scroll.Offset.Y)
		}
	}

	// A click as the desktop driver does it: MouseDown, drop the focus, tap.
	canvas.Focus(entry)
	view.header.nodeArea.MouseDown(&desktop.MouseEvent{})
	canvas.Unfocus()
	fynetest.Tap(view.header.nodeArea)
	closeOverview()
	if canvas.Focused() != entry {
		t.Fatalf("expected the composer to have the focus again, got %T", canvas.Focused())
	}

	canvas.Focus(view.header.nodeArea)
	pressHeaderKey(canvas, fyne.KeyReturn)
	canvas.Unfocus()
	closeOverview()
	if canvas.Focused() != view.header.nodeArea {
		t.Fatalf("expected the header to have the focus again, got %T", canvas.Focused())
	}
}

func TestMainViewOpensNoOverviewOfANodeWhichIsNotLocalAnymore(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	localID := windowTestLocalID
	view, _, window := newLongChatView(t, withLocalNode(&localID))
	canvas := window.Canvas()
	entry := composerOf(view.rightStack.Objects[0]).entry

	// The header hasn't heard of the other radio yet.
	localID = "!000000ff"
	canvas.Focus(entry)
	view.header.nodeArea.MouseDown(&desktop.MouseEvent{})
	canvas.Unfocus()
	fynetest.Tap(view.header.nodeArea)
	if canvas.Overlays().Top() != nil {
		t.Fatal("expected no overview")
	}
	if canvas.Focused() != entry {
		t.Fatalf("expected the focus back, got %T", canvas.Focused())
	}
}

func TestMainViewListenersStopTheHeaderAnimation(t *testing.T) {
	spy := useAnimationSpy(t)
	app := fyne.CurrentApp()
	window := app.NewWindow("main")
	dep := bootstrapDeps(t)
	dep.Data.CurrentDownloadStatus = func() busmsg.DownloadStatus {
		return busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	}
	view := buildMainView(dep, window, theme.VariantDark,
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected, Target: "node"}, fyneupdate.SelfUpdate{})
	before := len(spy.running)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	if view.header.animation == nil || len(spy.running) <= before {
		t.Fatal("expected the loading to be animated")
	}
	stopUI, stopUpdates := bindPresentationListeners(dep, view.connStatusPresenter, nil, view.sendGate, nil, nil)

	// The app loop has ended by the time of the last stop.
	running := len(spy.running)
	app.Quit()
	stopUI()
	stopUpdates()
	if view.header.animation != nil || len(spy.running) != running-1 {
		t.Fatalf("expected the header's animation to stop, %d running", len(spy.running))
	}
	view.connStatusPresenter.Refresh()
	view.header.ApplyTheme()
	if view.header.animation != nil {
		t.Fatal("expected no animation after the stop")
	}
}

func TestMainViewHeaderFollowsTheNodeName(t *testing.T) {
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)

	window := fyne.CurrentApp().NewWindow("main")
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{NodeID: windowTestLocalID, LongName: "Alpha"})
	dep := bootstrapDeps(t)
	dep.Data.Bus = messageBus
	dep.Data.NodeStore = nodeStore
	dep.Data.LocalNodeID = func() string { return windowTestLocalID }
	view := buildMainView(dep, window, theme.VariantDark,
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, fyneupdate.SelfUpdate{})
	stopUI, stopUpdates := bindPresentationListeners(dep, view.connStatusPresenter, nil, view.sendGate, nil, nil)
	t.Cleanup(func() {
		stopUI()
		stopUpdates()
	})

	nodeStore.Upsert(domain.Node{NodeID: windowTestLocalID, LongName: "Bravo"})
	publishNodeStoreChanged(messageBus, 1)

	ui.waitFor(t, func() bool { return view.header.State().nodeName == "Bravo" })
}

func TestMainViewShowsAPauseFromTheBus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)

	var window fyne.Window
	var dep RuntimeDependencies
	view, _, window := newLongChatView(t, func(d *RuntimeDependencies) {
		d.Data.Bus = messageBus
		d.Actions.OnRetryConnection = func() {}
		d.UIHooks.CurrentWindow = func() fyne.Window { return window }
		dep = *d
	})
	stopUI, stopUpdates := bindPresentationListeners(
		dep, view.connStatusPresenter, view.connectionPause, view.sendGate, view.updateIndicator, nil)
	t.Cleanup(func() {
		stopUI()
		stopUpdates()
	})

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateDisconnected, Target: "node", Err: "gone",
		Paused: busmsg.ConnectionPauseFailed, Timestamp: time.Unix(1, 0),
	})
	ui.waitFor(t, func() bool { return view.header.State().retry })

	if window.Canvas().Overlays().Top() == nil {
		t.Fatal("expected the failure dialog")
	}
	tapInDialog(t, window, "Close")
	view.sidebar.SwitchTab("App")
	if button := mustFindButtonByText(t, view.rightStack.Objects[4], connectText); !button.Visible() {
		t.Fatal("expected the button in Settings")
	}
}

// A window in the background reads nothing.
func TestMainViewChatsHearTheWindowActivity(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "channel:0", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(store)
	activity := &windowActivity{}
	activity.inBackground.Store(true)
	window := app.NewWindow("main")
	t.Cleanup(window.Close)
	view := buildMainView(
		RuntimeDependencies{activity: activity, Data: DataDependencies{
			Config:           config.Default(),
			Paths:            meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:        store,
			NodeStore:        domain.NewNodeStore(),
			LocalNodeID:      func() string { return "" },
			LastSelectedChat: func() (string, uint64) { return "channel:0", 0 },
		}},
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected},
		fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	ui.run()
	tab := view.rightStack.Objects[0].(*chatsTabWidget).tab

	store.AppendMessage(incomingMessage("channel:0", "1", "news", time.Now()))
	ui.waitFor(t, func() bool { return hasMessage(view.rightStack.Objects[0], "news") })

	if !tab.unreadByKey["channel:0"] {
		t.Fatal("expected the message to stay unread")
	}
}
