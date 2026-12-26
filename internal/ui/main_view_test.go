package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

func TestBuildMainViewBuildsSidebarAndPresentationComponents(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	window := app.NewWindow("main")
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:    config.Default(),
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),
			LocalNodeID: func() string {
				return ""
			},
		},
	}

	view := buildMainView(
		dep,
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{
			State:         busmsg.ConnectionStateConnecting,
			TransportName: "ip",
		},
		fyneupdate.SelfUpdate{},
	)

	if view.root == nil || view.header == nil || view.left == nil || view.rightStack == nil {
		t.Fatalf("expected main view containers to be initialized")
	}
	if view.updateIndicator == nil {
		t.Fatalf("expected update indicator to be initialized")
	}
	if view.connStatusPresenter == nil {
		t.Fatalf("expected connection status presenter to be initialized")
	}
	if view.applyMapTheme == nil {
		t.Fatalf("expected map theme callback to be initialized")
	}

	view.applyMapTheme(app.Settings().ThemeVariant())
}

func TestMainViewKeepsTabBoundsWhileLoading(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	connected := busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}
	download := busmsg.DownloadStatus{ChannelsReady: true}
	window := app.NewWindow("main")
	view := buildMainView(
		RuntimeDependencies{Data: DataDependencies{
			Config:                config.Default(),
			Paths:                 meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:             domain.NewChatStore(),
			NodeStore:             domain.NewNodeStore(),
			LocalNodeID:           func() string { return "" },
			CurrentDownloadStatus: func() busmsg.DownloadStatus { return download },
		}},
		window,
		app.Settings().ThemeVariant(),
		connected,
		fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))

	bounds := func() []fyne.Position {
		var all []fyne.Position
		for _, object := range append([]fyne.CanvasObject{view.rightStack}, view.rightStack.Objects...) {
			size := object.Size()
			all = append(all, object.Position(), fyne.NewPos(size.Width, size.Height))
		}

		return all
	}
	ready := bounds()
	for _, next := range []busmsg.DownloadStatus{
		{Stage: busmsg.DownloadStageConfig},
		{Stage: busmsg.DownloadStageNodes, NodesReceived: 1, NodesTotal: 4},
		{Stage: busmsg.DownloadStageRetry},
		{ChannelsReady: true},
	} {
		download = next
		view.connStatusPresenter.Refresh()
		if got := view.header.State().stage == ""; got != next.ChannelsReady {
			t.Fatalf("%+v: expected the header to follow the download", next)
		}
		if got := bounds(); !slices.Equal(got, ready) {
			t.Fatalf("%+v: expected the tabs to stay at %v, got %v", next, ready, got)
		}
	}
}

// newLongChatView builds the main view with a chat of many messages open. It
// returns the view, the chat's message list and the window of the view, which
// belongs to the current app.
func newLongChatView(t *testing.T, configure ...func(*RuntimeDependencies)) (mainView, *escList, fyne.Window) {
	t.Helper()

	app := fyne.CurrentApp()
	const messages = 40
	chatStore := domain.NewChatStore()
	history := make([]domain.ChatMessage, 0, messages)
	for i := range messages {
		history = append(history, domain.ChatMessage{
			DeviceMessageID: strconv.Itoa(i + 1),
			ChatKey:         "channel:0",
			Direction:       domain.MessageDirectionIn,
			// Long enough to wrap differently when the width changes.
			Body: "number " + strconv.Itoa(i+1) + strings.Repeat(" some longer message text", 1+i%6),
			At:   time.Unix(int64(i), 0),
		})
	}
	chatStore.Load(
		[]domain.Chat{{Key: "channel:0", Type: domain.ChatTypeChannel, Title: "General"}},
		map[string][]domain.ChatMessage{"channel:0": history},
	)
	drainChatChanges(chatStore)

	window := app.NewWindow("main")
	dep := RuntimeDependencies{Data: DataDependencies{
		Config:      config.Default(),
		Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
		ChatStore:   chatStore,
		NodeStore:   domain.NewNodeStore(),
		LocalNodeID: func() string { return "" },
	}}
	for _, change := range configure {
		change(&dep)
	}
	view := buildMainView(
		dep,
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected},
		fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))

	var list *escList
	walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
		if candidate, ok := object.(*escList); ok && candidate.Length() == messages {
			list = candidate
		}
	})
	if list == nil {
		t.Fatal("the chat has no message list")
	}

	return view, list, window
}

// atEndOfList tells whether the list is scrolled to its end, and leaves it there.
func atEndOfList(list *escList) bool {
	offset := list.GetScrollOffset()
	list.ScrollToBottom()

	return list.GetScrollOffset() == offset
}

// shorterWindow takes room from the tabs, as a taller window frame would.
const shorterWindow = defaultWindowHeight - 40

func TestMainViewKeepsMessageListAtEndWhenShrinking(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	_, list, window := newLongChatView(t)
	scrollMessageListToEnd(&list.List, list.Length())
	height := list.Size().Height

	window.Resize(fyne.NewSize(defaultWindowWidth, shorterWindow))
	if list.Size().Height >= height {
		t.Fatalf("expected the messages to lose room")
	}
	if !atEndOfList(list) {
		t.Fatalf("expected to stay at the end of a shorter window")
	}

	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	if list.Size().Height != height || !atEndOfList(list) {
		t.Fatalf("expected to be at the end of a list as high as before")
	}

	// Rows wrap anew when the width changes too.
	window.Resize(fyne.NewSize(800, 600))
	if !atEndOfList(list) {
		t.Fatalf("expected to stay at the end of a smaller window")
	}
}

// Rows keep their old height when the window gets narrower, until the list
// measures them again.
func TestMainViewKeepsMessageListAtEndAfterNarrowingTheWindow(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	_, list, window := newLongChatView(t)

	for _, width := range []float32{900, 800, 700, 600} {
		window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
		list.Refresh()
		scrollMessageListToEnd(&list.List, list.Length())
		window.Resize(fyne.NewSize(width, defaultWindowHeight))

		window.Resize(fyne.NewSize(width, shorterWindow))
		offset := list.GetScrollOffset()
		list.Refresh()
		if !atEndOfList(list) {
			t.Fatalf("width %v: expected the end, at %v of %v", width, offset, list.GetScrollOffset())
		}
		window.Resize(fyne.NewSize(width, defaultWindowHeight))
	}
}

func TestMainViewKeepsScrolledUpMessagePositionWhenShrinking(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	_, list, window := newLongChatView(t)
	scrollMessageListToEnd(&list.List, list.Length())
	offsets := []float32{0, list.GetScrollOffset() / 2, list.GetScrollOffset() - 10}

	for _, offset := range offsets {
		list.ScrollToOffset(offset)
		window.Resize(fyne.NewSize(defaultWindowWidth, shorterWindow))
		if got := list.GetScrollOffset(); got != offset {
			t.Fatalf("expected %v to stay in a shorter window, got %v", offset, got)
		}
		window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
		// Near the end there is no room below to keep the position.
		if got := list.GetScrollOffset(); got != offset && (got > offset || !atEndOfList(list)) {
			t.Fatalf("expected %v to stay in a taller window, got %v", offset, got)
		}
	}
}

// A row under the pointer has to stay the same one, because its MouseOut forgets
// the message which the reply shortcut would take.
func TestMainViewReplyShortcutAfterShrinkingOverScrolledUpList(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	record := recordCanvas()
	view, list, window := newLongChatView(t)
	// Registers the shortcut, now that the entry is in the window.
	ui.run()
	scrollMessageListToEnd(&list.List, list.Length())
	list.ScrollToOffset(list.GetScrollOffset() / 2)

	var shown []*chatMessageRowItem
	walkRenderedObjects(list, func(object fyne.CanvasObject) {
		if row, ok := object.(*chatMessageRowItem); ok {
			shown = append(shown, row)
		}
	})
	if len(shown) < 2 {
		t.Fatal("the message list shows too few rows")
	}
	// Not the first one, which Fyne's pool tends to hand out for the same row.
	hovered := shown[1]

	hovered.MouseIn(&desktop.MouseEvent{})
	window.Resize(fyne.NewSize(defaultWindowWidth, shorterWindow))
	hovered.MouseOut()
	record.shortcuts.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})

	reply := composerOf(view.rightStack.Objects[0]).strip
	if !reply.Visible() || !strings.Contains(reply.reply.Text, "number 40 ") {
		t.Fatalf("expected a reply to the latest message, got %+v", reply.reply)
	}
}

// escList computes the height of the content as widget.List does, which keeps it
// to itself. This notices when a Fyne upgrade changes the layout.
func TestEscListKnowsWhereItsEndIs(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	const rows = 30
	tests := []struct {
		name     string
		measured func(id int) bool
	}{
		{name: "no row measured", measured: func(int) bool { return false }},
		{name: "some rows measured", measured: func(id int) bool { return id%3 == 0 }},
		{name: "all rows measured", measured: func(int) bool { return true }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			list := newEscList(
				func() int { return rows },
				func() fyne.CanvasObject { return widget.NewLabel("row") },
				func(widget.ListItemID, fyne.CanvasObject) {},
			)
			list.keepEnd = true
			_ = fynetest.NewTempWindow(t, container.NewWithoutLayout(list))
			list.Resize(fyne.NewSize(200, 300))
			for id := range rows {
				if tt.measured(id) {
					list.SetItemHeight(id, float32(20+id*3))
				}
			}
			// widget.List keeps the heights of rows which are gone.
			list.SetItemHeight(rows+5, 500)

			list.ScrollToBottom()
			end := list.GetScrollOffset()
			if !list.atEnd() {
				t.Fatalf("expected the list to be at its end at %v", end)
			}
			list.ScrollToOffset(end - 3)
			if list.atEnd() {
				t.Fatalf("expected the list not to be at its end above %v", end)
			}
			if got := list.GetScrollOffset(); got != end-3 {
				t.Fatalf("expected the check not to scroll, got %v", got)
			}
		})
	}
}

func TestEscListKeepingEndSurvivesOddSizes(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	for _, rows := range []int{0, 50} {
		list := newEscList(
			func() int { return rows },
			func() fyne.CanvasObject { return widget.NewLabel("row") },
			func(widget.ListItemID, fyne.CanvasObject) {},
		)
		list.keepEnd = true
		// Never rendered so far.
		list.Resize(fyne.NewSize(200, -10))
		list.Resize(fyne.NewSize(200, 300))
		list.Resize(fyne.NewSize(200, -10))
		list.Resize(fyne.NewSize(200, 250))
	}
}

func TestEscListKeepsOffsetWhenShrinkingByDefault(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	list := newEscList(
		func() int { return 50 },
		func() fyne.CanvasObject { return widget.NewLabel("row") },
		func(widget.ListItemID, fyne.CanvasObject) {},
	)
	_ = fynetest.NewTempWindow(t, container.NewWithoutLayout(list))
	list.Resize(fyne.NewSize(200, 300))
	list.ScrollToBottom()
	offset := list.GetScrollOffset()

	list.Resize(fyne.NewSize(200, 250))
	if got := list.GetScrollOffset(); got != offset {
		t.Fatalf("expected other lists to keep their offset %v, got %v", offset, got)
	}
}

func TestMainViewTabsFitDefaultWindow(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	// The test theme has other metrics than the one users see.
	app.Settings().SetTheme(theme.DefaultTheme())

	window := app.NewWindow("main")
	long := strings.Repeat("Very long name ", 20)
	download := busmsg.DownloadStatus{ChannelsReady: true}
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:                config.Default(),
			Paths:                 meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:             domain.NewChatStore(),
			NodeStore:             domain.NewNodeStore(),
			LocalNodeID:           func() string { return "!0000002a" },
			CurrentDownloadStatus: func() busmsg.DownloadStatus { return download },
		},
		Actions: ActionDependencies{OnRetryConnection: func() {}},
	}
	dep.Data.NodeStore.Upsert(domain.Node{NodeID: "!0000002a", LongName: long})
	view := buildMainView(
		dep,
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{
			State:         busmsg.ConnectionStateConnecting,
			TransportName: "ip",
		},
		fyneupdate.SelfUpdate{},
	)
	for _, tab := range view.rightStack.Objects {
		if mapTab, ok := tab.(*mapTabWidget); ok {
			// Opening the tab must not download map tiles in the background.
			mapTab.loadingEnabled = false
		}
	}
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))

	show := func(status busmsg.ConnectionStatus) {
		view.connStatusPresenter.SetConnection(status)
		view.connectionPause.Update(status)
	}
	connected := busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateConnected, TransportName: "serial", Target: "/dev/serial/by-id/" + long,
	}
	paused := connected
	paused.State, paused.Paused, paused.Err = busmsg.ConnectionStateDisconnected, busmsg.ConnectionPauseCanceled, long
	steps := []struct {
		name  string
		apply func()
	}{
		{name: "connecting", apply: func() {}},
		{name: "loading", apply: func() {
			download = busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 45, NodesTotal: 120}
			show(connected)
		}},
		{name: "paused", apply: func() { show(paused) }},
		{name: "update available", apply: func() {
			view.updateIndicator.ApplySnapshot(availableUpdate("v10.20.30-rc.1+build.20261226"))
			view.left.Refresh()
		}},
		{name: "theme switch", apply: func() {
			app.Settings().SetTheme(tracerouteTestTheme{
				Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1,
			})
			view.sidebar.applyTheme(theme.VariantLight)
			view.header.ApplyTheme()
		}},
	}
	limit := fyne.NewSize(defaultWindowWidth, defaultWindowHeight)
	for _, step := range steps {
		step.apply()
		for _, name := range []string{"Chats", "Nodes", "Map", "Node", "App"} {
			view.sidebar.SwitchTab(name)

			minSize := window.Content().MinSize()
			if minSize.Width > limit.Width || minSize.Height > limit.Height {
				t.Errorf("%s: expected %s to fit into %v, but its minimum size is %v", step.name, name, limit, minSize)
			}
			if size := window.Canvas().Size(); size != limit {
				t.Errorf("%s: expected %s to keep the window at %v, got %v", step.name, name, limit, size)
			}
		}
	}
}

func TestMainViewNodeSettingsFromNodesShowsFirstSettingsTab(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	for name, open := range map[string]func(t *testing.T, window fyne.Window, row *nodeRowItem){
		"row menu": func(t *testing.T, window fyne.Window, row *nodeRowItem) {
			row.TappedSecondary(&fyne.PointEvent{})
			nodeMenuTestTap(t, window, "Node settings")
		},
		// The Node tab stays open, with the focus on its second inner tab.
		"header over the Node tab": func(t *testing.T, window fyne.Window, _ *nodeRowItem) {
			var header *windowHeader
			walkRenderedObjects(window.Content(), func(object fyne.CanvasObject) {
				if found, ok := object.(*windowHeader); ok {
					header = found
				}
			})
			header.nodeArea.MouseDown(&desktop.MouseEvent{})
			window.Canvas().Unfocus()
			fynetest.Tap(header.nodeArea)
			button := overviewButtonNamed(window.Canvas().Overlays().Top(), "Node settings")
			if button == nil {
				t.Fatal("the overview has no Node settings button")
			}
			fynetest.Tap(button)
		},
		"overview dialog": func(t *testing.T, window fyne.Window, row *nodeRowItem) {
			fynetest.Tap(row)
			button := overviewButtonNamed(window.Canvas().Overlays().Top(), "Node settings")
			if button == nil {
				t.Fatal("the overview has no Node settings button")
			}
			fynetest.Tap(button)
		},
	} {
		t.Run(name, func(t *testing.T) {
			app := fynetest.NewApp()
			t.Cleanup(app.Quit)

			const localID = "!0000002a"
			window := app.NewWindow("main")
			nodeStore := domain.NewNodeStore()
			nodeStore.Upsert(domain.Node{NodeID: localID, LongName: "own"})
			view := buildMainView(
				RuntimeDependencies{
					Data: DataDependencies{
						Config:      config.Default(),
						Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
						ChatStore:   domain.NewChatStore(),
						NodeStore:   nodeStore,
						LocalNodeID: func() string { return localID },
					},
				},
				window,
				app.Settings().ThemeVariant(),
				busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected},
				fyneupdate.SelfUpdate{},
			)
			view.mount(window)
			window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
			nodeSettings, ok := view.rightStack.Objects[3].(*container.AppTabs)
			if !ok {
				t.Fatalf("the Node tab is %T", view.rightStack.Objects[3])
			}
			view.sidebar.SwitchTab("Node")
			nodeSettings.SelectIndex(1)
			stays := name == "header over the Node tab"
			if !stays {
				view.sidebar.SwitchTab("Nodes")
			}

			var row *nodeRowItem
			walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
				if item, ok := object.(*nodeRowItem); ok {
					row = item
				}
			})
			var list *nodesList
			walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
				if found, ok := object.(*nodesList); ok {
					list = found
				}
			})
			if !stays {
				if row == nil || list == nil {
					t.Fatal("the Nodes tab shows no node")
				}
				window.Canvas().Focus(list)
			} else {
				walkRenderedObjects(nodeSettings.Items[1].Content, func(object fyne.CanvasObject) {
					if focusable, ok := object.(fyne.Focusable); ok && window.Canvas().Focused() == nil {
						window.Canvas().Focus(focusable)
					}
				})
				if window.Canvas().Focused() == nil {
					t.Fatal("nothing on the second inner tab takes the focus")
				}
			}
			open(t, window, row)

			if !nodeSettings.Visible() || nodeSettings.SelectedIndex() != 0 {
				t.Errorf("Node tab visible %t, selected tab %d", nodeSettings.Visible(), nodeSettings.SelectedIndex())
			}
			if got := len(window.Canvas().Overlays().List()); got != 0 {
				t.Errorf("%d overlays left over the settings", got)
			}
			if focused := window.Canvas().Focused(); focused != nil {
				t.Errorf("the focus stayed on %T", focused)
			}
			// Keys go to whatever has the focus, as in a real window.
			for _, key := range []fyne.KeyName{fyne.KeyDown, fyne.KeyReturn} {
				if focused := window.Canvas().Focused(); focused != nil {
					focused.TypedKey(&fyne.KeyEvent{Name: key})
				}
			}
			if got := len(window.Canvas().Overlays().List()); got != 0 {
				t.Errorf("keys opened %d overlays over the settings", got)
			}
		})
	}
}

func TestMainViewChatFromNodeOverviewShowsChatsTab(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()

	window := app.NewWindow("main")
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{NodeID: "!0000002a", LongName: "peer"})
	view := buildMainView(
		RuntimeDependencies{
			Data: DataDependencies{
				Config:    config.Default(),
				Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
				ChatStore: domain.NewChatStore(),
				NodeStore: nodeStore,
				LocalNodeID: func() string {
					return ""
				},
			},
		},
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{},
		fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("Nodes")
	chatsTab := view.rightStack.Objects[0]
	// Counts the switches, which the sidebar makes to the tabs it has.
	shown := &onShowCanvasObject{CanvasObject: chatsTab}
	view.sidebar.tabs["Chats"] = shown

	var row *nodeRowItem
	walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
		if item, ok := object.(*nodeRowItem); ok {
			row = item
		}
	})
	if row == nil {
		t.Fatal("the Nodes tab shows no node")
	}
	walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
		if list, ok := object.(*nodesList); ok {
			window.Canvas().Focus(list)
		}
	})
	row.TappedSecondary(&fyne.PointEvent{})

	nodeMenuTestTap(t, window, "Node info")

	chat := overviewButtonNamed(window.Canvas().Overlays().Top(), "Chat")
	if chat == nil {
		t.Fatal("the overview has no Chat button")
	}
	if chatsTab.Visible() {
		t.Fatal("the Chats tab is shown before Chat")
	}
	fynetest.Tap(chat)

	if !chatsTab.Visible() {
		t.Error("Chat didn't show the Chats tab")
	}
	if got := len(window.Canvas().Overlays().List()); got != 0 {
		t.Errorf("%d overlays left over the chat", got)
	}
	composer := composerOf(chatsTab).entry
	// The tab has queued the focus of its first chat, and Chat adds the new
	// chat in the store and the request to open it.
	ui.runWhenQueued(t, 3)
	ui.waitFor(t, func() bool { return window.Canvas().Focused() == composer })
	if shown.showCalls != 1 {
		t.Errorf("expected one OnShow, got %d", shown.showCalls)
	}
	for name, icon := range sidebarIcons {
		if name == "Chats" {
			icon += "_selected"
		}
		if got, want := view.sidebar.nav[name].Icon(), resources.UIIconResource(icon, app.Settings().ThemeVariant()); got != want {
			t.Errorf("%s: expected the icon %s, got %s", name, want.Name(), got.Name())
		}
	}
}

func TestMainViewNodeRowOpensOverviewAndReturnsFocus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	window := app.NewWindow("main")
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{NodeID: "!00000001", LongName: "first", LastHeardAt: time.Now()})
	nodeStore.Upsert(domain.Node{NodeID: "!00000002", LongName: "second", LastHeardAt: time.Now().Add(-time.Minute)})
	view := buildMainView(
		RuntimeDependencies{
			Data: DataDependencies{
				Config:      config.Default(),
				Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
				ChatStore:   domain.NewChatStore(),
				NodeStore:   nodeStore,
				LocalNodeID: func() string { return "" },
			},
		},
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{},
		fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("Nodes")

	var row *nodeRowItem
	var list *nodesList
	walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
		switch o := object.(type) {
		case *nodeRowItem:
			if o.nodeID == "!00000001" {
				row = o
			}
		case *nodesList:
			list = o
		}
	})
	if row == nil || list == nil {
		t.Fatal("the Nodes tab shows no node")
	}
	overlays := func() int { return len(window.Canvas().Overlays().List()) }
	key := func(name fyne.KeyName) {
		focused := window.Canvas().Focused()
		if focused != list {
			t.Fatalf("the focus is on %T, not on the list", focused)
		}
		focused.TypedKey(&fyne.KeyEvent{Name: name})
	}
	closeOverview := func() {
		views := overviewFind[*nodeOverview](window.Canvas().Overlays().Top())
		if len(views) != 1 {
			t.Fatalf("%d overviews are on top", len(views))
		}
		fynetest.Tap(&views[0].closeButton.Button)
		if got := overlays(); got != 0 {
			t.Fatalf("%d overlays left after closing", got)
		}
	}

	fynetest.Tap(row)
	if got := overlays(); got != 1 {
		t.Fatalf("a tap opened %d overlays", got)
	}
	closeOverview()

	key(desktop.KeyMenu)
	if overlays() != 1 {
		t.Fatal("the Menu key opened no menu")
	}
	nodeMenuTestTap(t, window, "Node info")
	closeOverview()

	key(fyne.KeyDown)
	key(fyne.KeyReturn)
	if overlays() != 1 || !slices.Contains(renderedTexts(window.Canvas().Overlays().Top()), "second") {
		t.Errorf("Down and Enter didn't open the second node: %v", renderedTexts(window.Canvas().Overlays().Top()))
	}
}

func TestMainViewDoubleClickOnANodeOnlyOpensItsOverview(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()

	window := app.NewWindow("main")
	nodeStore := domain.NewNodeStore()
	for i := range 20 {
		nodeStore.Upsert(domain.Node{
			NodeID: fmt.Sprintf("!%08x", i+1), LastHeardAt: time.Now().Add(-time.Duration(i) * time.Minute),
		})
	}
	chatStore := domain.NewChatStore()
	view := buildMainView(
		RuntimeDependencies{
			Data: DataDependencies{
				Config:      config.Default(),
				Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
				ChatStore:   chatStore,
				NodeStore:   nodeStore,
				LocalNodeID: func() string { return "" },
			},
		},
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{},
		fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("Nodes")
	chatsTab := view.rightStack.Objects[0]

	// A row is here, and the Chat button of the dialog over it.
	at := fyne.NewPos(820, 600)
	fynetest.TapCanvas(window.Canvas(), at)
	overviews := overviewFind[*nodeOverview](window.Canvas().Overlays().Top())
	if len(overviews) != 1 {
		t.Fatalf("the click opened %d overviews", len(overviews))
	}
	// However slow the machine is, the second click comes in time.
	overviews[0].clickGuard.until = time.Now().Add(time.Minute)
	fynetest.TapCanvas(window.Canvas(), at)
	if got := len(window.Canvas().Overlays().List()); got != 1 || chatsTab.Visible() || len(chatStore.ChatListSorted()) != 0 {
		t.Fatalf("after a double click: %d overlays, chats shown %t", got, chatsTab.Visible())
	}

	overviews[0].clickGuard.until = time.Now()
	fynetest.TapCanvas(window.Canvas(), at)
	if !chatsTab.Visible() {
		t.Error("a later click didn't reach the Chat button")
	}
	// The tab has queued the focus of its first chat, and Chat adds the new
	// chat in the store and the request to open it.
	ui.runWhenQueued(t, 3)
}

func TestOverviewDialogStartsItsClickGuard(t *testing.T) {
	view := newOverviewDialog(t).open()
	if view.clickGuard.until.IsZero() {
		t.Error("a new dialog takes the second click of a double click")
	}
}
