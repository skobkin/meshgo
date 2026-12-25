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

	if view.left == nil || view.rightStack == nil {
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

func TestMainViewShowsProgressStripUnderTabs(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	connected := busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}
	download := busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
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
	window.SetContent(view.content())
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))

	strip := view.connectionProgress
	if !strip.object.Visible() || strip.label.Text != "Loading settings…" {
		t.Fatalf("expected the initial download status in the strip, got %q", strip.label.Text)
	}
	loadingIcon := resources.UIIconResource(resources.UIIconConnecting, app.Settings().ThemeVariant())
	if view.connStatusPresenter.SidebarIcon().Resource != loadingIcon {
		t.Fatalf("expected the loading icon")
	}
	withStrip := view.rightStack.Size().Height

	strip.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
	withoutStrip := view.rightStack.Size().Height
	if withoutStrip <= withStrip {
		t.Fatalf("expected the tabs to take the strip's place: %v, then %v", withStrip, withoutStrip)
	}

	strip.SetDownload(download)
	if got := view.rightStack.Size().Height; got != withStrip {
		t.Fatalf("expected the tabs to make room again: %v, got %v", withStrip, got)
	}
}

// newLongChatView builds the main view, without the progress strip, with a chat
// of many messages open. It returns the view, the chat's message list and the
// window of the view, which belongs to the current app.
func newLongChatView(t *testing.T) (mainView, *escList, fyne.Window) {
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

	window := app.NewWindow("main")
	view := buildMainView(
		RuntimeDependencies{Data: DataDependencies{
			Config:      config.Default(),
			Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:   chatStore,
			NodeStore:   domain.NewNodeStore(),
			LocalNodeID: func() string { return "" },
		}},
		window,
		app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected},
		fyneupdate.SelfUpdate{},
	)
	window.SetContent(view.content())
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

func TestMainViewKeepsMessageListAtEndWhenShrinking(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	view, list, window := newLongChatView(t)
	loading := busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	ready := busmsg.DownloadStatus{ChannelsReady: true}
	scrollMessageListToEnd(&list.List, list.Length())
	height := list.Size().Height

	view.connectionProgress.SetDownload(loading)
	if list.Size().Height >= height {
		t.Fatalf("expected the strip to take room from the messages")
	}
	if !atEndOfList(list) {
		t.Fatalf("expected to stay at the end when the strip appears")
	}

	view.connectionProgress.SetDownload(ready)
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
	view, list, window := newLongChatView(t)

	for _, width := range []float32{900, 800, 700, 600} {
		window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
		list.Refresh()
		scrollMessageListToEnd(&list.List, list.Length())
		window.Resize(fyne.NewSize(width, defaultWindowHeight))

		view.connectionProgress.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
		offset := list.GetScrollOffset()
		list.Refresh()
		if !atEndOfList(list) {
			t.Fatalf("width %v: expected the end, at %v of %v", width, offset, list.GetScrollOffset())
		}
		view.connectionProgress.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
	}
}

func TestMainViewKeepsScrolledUpMessagePositionWhenStripAppears(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	view, list, _ := newLongChatView(t)
	scrollMessageListToEnd(&list.List, list.Length())
	offsets := []float32{0, list.GetScrollOffset() / 2, list.GetScrollOffset() - 10}

	for _, offset := range offsets {
		list.ScrollToOffset(offset)
		view.connectionProgress.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
		if got := list.GetScrollOffset(); got != offset {
			t.Fatalf("expected %v to stay when the strip appears, got %v", offset, got)
		}
		view.connectionProgress.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
		// Near the end there is no room below to keep the position.
		if got := list.GetScrollOffset(); got != offset && (got > offset || !atEndOfList(list)) {
			t.Fatalf("expected %v to stay when the strip hides, got %v", offset, got)
		}
	}
}

// A row under the pointer has to stay the same one, because its MouseOut forgets
// the message which the reply shortcut would take.
func TestMainViewReplyShortcutAfterStripAppearsOverScrolledUpList(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	record := recordCanvas()
	view, list, _ := newLongChatView(t)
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
	view.connectionProgress.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
	hovered.MouseOut()
	record.shortcuts.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})

	reply := findLabelByPrefix(view.rightStack, "Replying to")
	if reply == nil || !strings.Contains(reply.Text, "number 40 ") {
		t.Fatalf("expected a reply to the latest message, got %v", reply)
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
	for _, tab := range view.rightStack.Objects {
		if mapTab, ok := tab.(*mapTabWidget); ok {
			// Opening the tab must not download map tiles in the background.
			mapTab.loadingEnabled = false
		}
	}
	content := view.content()
	window.SetContent(content)

	windowPadding := 2 * theme.Padding()
	limit := fyne.NewSize(defaultWindowWidth-windowPadding, defaultWindowHeight-windowPadding)
	for _, name := range []string{"Chats", "Nodes", "Map", "Node", "App"} {
		t.Run(name, func(t *testing.T) {
			view.sidebar.SwitchTab(name)

			minSize := content.MinSize()
			if minSize.Width > limit.Width || minSize.Height > limit.Height {
				t.Fatalf("expected tab to fit into %v, but its minimum size is %v", limit, minSize)
			}
		})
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
				busmsg.ConnectionStatus{},
				fyneupdate.SelfUpdate{},
			)
			window.SetContent(view.content())
			window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
			nodeSettings, ok := view.rightStack.Objects[3].(*container.AppTabs)
			if !ok {
				t.Fatalf("the Node tab is %T", view.rightStack.Objects[3])
			}
			view.sidebar.SwitchTab("Node")
			nodeSettings.SelectIndex(1)
			view.sidebar.SwitchTab("Nodes")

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
			if row == nil || list == nil {
				t.Fatal("the Nodes tab shows no node")
			}
			window.Canvas().Focus(list)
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
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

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
	window.SetContent(view.content())
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("Nodes")
	chatsTab := view.rightStack.Objects[0]

	var row *nodeRowItem
	walkRenderedObjects(view.rightStack, func(object fyne.CanvasObject) {
		if item, ok := object.(*nodeRowItem); ok {
			row = item
		}
	})
	if row == nil {
		t.Fatal("the Nodes tab shows no node")
	}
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
	window.SetContent(view.content())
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
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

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
	window.SetContent(view.content())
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
}

func TestOverviewDialogStartsItsClickGuard(t *testing.T) {
	view := newOverviewDialog(t).open()
	if view.clickGuard.until.IsZero() {
		t.Error("a new dialog takes the second click of a double click")
	}
}
