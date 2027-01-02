package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const popupTestNode = "!00000001"

type popupCalls struct {
	dispatched []NodeAction
	menus      []string
}

func popupFixture(t *testing.T, nodes ...domain.Node) (*mapFixture, *popupCalls) {
	t.Helper()
	if len(nodes) == 0 {
		nodes = []domain.Node{testMapNode(popupTestNode, testMapPlace)}
	}
	f := newMapFixture(t, mapFixtureOptions{nodes: nodes})
	calls := &popupCalls{}
	f.tab.setNodeActions(mapNodeActions{
		Allowed:  func(string, NodeAction) bool { return true },
		Dispatch: func(_ string, action NodeAction) { calls.dispatched = append(calls.dispatched, action) },
		Menu:     func(id string, _ fyne.Position) { calls.menus = append(calls.menus, id) },
	})

	return f, calls
}

func (f *mapFixture) clickPin(id string) {
	f.t.Helper()
	pin := f.tab.pins[id].pin
	pin.MouseDown(primaryAt(fyne.NewPos(5, 5)))
	pin.MouseUp(primaryAt(fyne.NewPos(5, 5)))
	pin.Tapped(&fyne.PointEvent{})
	f.settle()
}

// clickAt is a click on the empty map, after any double click has run out.
func (f *mapFixture) clickAt(pos fyne.Position) {
	f.clock = f.clock.Add(time.Second)
	f.tab.input.MouseDown(primaryAt(pos))
	f.tab.input.MouseUp(primaryAt(pos))
	f.tab.input.Tapped(&fyne.PointEvent{Position: pos})
}

func nodeCardOf(tab *mapTabWidget) *mapNodeCard { return tab.popup.content.(*mapNodeCard) }

func (f *mapFixture) popupShown() bool { return f.tab.popup != nil && f.tab.popup.Visible() }

func (f *mapFixture) pressEscape() {
	event := &fyne.KeyEvent{Name: fyne.KeyEscape}
	f.tab.input.KeyDown(event)
	f.tab.input.TypedKey(event)
}

func assertInside(t *testing.T, f *mapFixture) {
	t.Helper()
	pos, size, tab := f.tab.popup.Position(), f.tab.popup.Size(), f.tab.Size()
	if pos.X < 0 || pos.Y < 0 || pos.X+size.Width > tab.Width || pos.Y+size.Height > tab.Height {
		t.Fatalf("card at %v of %v leaves the tab of %v", pos, size, tab)
	}
}

func TestMapPopup_OpensAndCloses(t *testing.T) {
	other := testMapNode("!00000002", mapwidgets.Coordinate{Latitude: 37.79, Longitude: -122.40})
	f, _ := popupFixture(t, testMapNode(popupTestNode, testMapPlace), other)

	f.clickPin(popupTestNode)
	if !f.popupShown() || f.tab.popup.item != nodeSelection(popupTestNode) || f.tab.selected != nodeSelection(popupTestNode) {
		t.Fatal("a click on a pin opened no popup")
	}
	assertInside(t, f)

	f.clickPin(other.NodeID)
	if !f.popupShown() || f.tab.popup.item != nodeSelection(other.NodeID) || len(f.tab.popupLayer.Objects) != 1 {
		t.Fatal("a click on another pin did not change the popup")
	}

	f.clickPin(other.NodeID)
	if f.tab.popup != nil || f.tab.selected != (mapSelection{}) || len(f.tab.popupLayer.Objects) != 0 {
		t.Fatal("a click on the selected pin did not close the popup")
	}

	f.clickPin(popupTestNode)
	f.clickAt(fyne.NewPos(20, 500))
	if f.tab.popup != nil || f.tab.selected != (mapSelection{}) {
		t.Fatal("a click on the map did not close the popup")
	}
}

func TestMapPopup_DragKeepsItAndItFollows(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	before := f.tab.popup.Position()

	f.drag(fyne.NewPos(20, 500), fyne.NewDelta(30, 20))

	assertPosition(t, f.tab.popup.Position(), before.AddXY(30, 20))
}

func TestMapPopup_SlightlyMovingClickCloses(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	f.clock = f.clock.Add(time.Second)

	f.drag(fyne.NewPos(20, 500), fyne.NewDelta(3, 0))

	if f.tab.popup != nil {
		t.Fatal("a click which moved by 3 px did not close the popup")
	}
}

func TestMapPopup_DoubleClickClosesAndZooms(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	zoom := f.tab.motion.View().Zoom

	at := fyne.NewPos(400, 500)
	f.clickAt(at)
	f.clock = f.clock.Add(100 * time.Millisecond)
	f.tab.input.MouseDown(primaryAt(at))
	f.tab.input.MouseUp(primaryAt(at))
	f.tab.input.Tapped(&fyne.PointEvent{Position: at})
	f.settle()

	if f.tab.motion.View().Zoom != zoom+1 || f.tab.popup != nil || f.tab.selected != (mapSelection{}) {
		t.Fatalf("zoom %v, popup %v", f.tab.motion.View().Zoom, f.tab.popup != nil)
	}
}

func TestMapPopup_Escape(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	if f.window.Canvas().Focused() != fyne.Focusable(f.tab.input) {
		t.Fatal("the map has no focus after a pin click")
	}

	// A repeat of a key pressed elsewhere does nothing.
	f.key(fyne.KeyEscape)
	if f.tab.popup == nil {
		t.Fatal("a repeat of Escape closed the popup")
	}
	f.pressEscape()
	if f.tab.popup != nil {
		t.Fatal("Escape did not close the popup")
	}

	f.clickPin(popupTestNode)
	button := nodeCardOf(f.tab).details
	f.window.Canvas().Focus(button)
	event := &fyne.KeyEvent{Name: fyne.KeyEscape}
	button.KeyDown(event)
	button.TypedKey(event)
	if f.tab.popup != nil || f.window.Canvas().Focused() != fyne.Focusable(f.tab.input) {
		t.Fatal("Escape on a button did not close the popup and give the map the focus")
	}
}

func TestMapPopup_ButtonsAndPinMenu(t *testing.T) {
	f, calls := popupFixture(t)
	f.tab.pins[popupTestNode].pin.TappedSecondary(&fyne.PointEvent{})
	f.clickPin(popupTestNode)

	fynetest.Tap(nodeCardOf(f.tab).details)
	fynetest.Tap(nodeCardOf(f.tab).message)
	fynetest.Tap(nodeCardOf(f.tab).more)

	if !slices.Equal(calls.dispatched, []NodeAction{NodeActionInfo, NodeActionDirectMessage}) {
		t.Fatalf("dispatched %v", calls.dispatched)
	}
	if !slices.Equal(calls.menus, []string{popupTestNode, popupTestNode}) {
		t.Fatalf("menus %v", calls.menus)
	}
}

func TestMapPopup_UpdatesLive(t *testing.T) {
	node := testMapNode(popupTestNode, testMapPlace)
	node.LongName = "Before"
	node.LastHeardAt = time.Unix(1_000_000, 0)
	f, _ := popupFixture(t, node)
	var timers []func()
	previous := startMapAgeTimer
	startMapAgeTimer = func(_ time.Duration, done func()) func() {
		timers = append(timers, done)

		return func() {}
	}
	t.Cleanup(func() { startMapAgeTimer = previous })
	f.clickPin(popupTestNode)
	popup := f.tab.popup
	card := nodeCardOf(f.tab)
	f.window.Canvas().Focus(card.details)
	height := popup.Size().Height

	level := uint32(15)
	node.LongName, node.BatteryLevel = "After", &level
	f.tab.showNodes([]domain.Node{node})

	if f.tab.popup != popup || card.name.Text != "After" || !card.battery.object.Visible() {
		t.Fatalf("the card shows %q", card.name.Text)
	}
	if popup.Size().Height <= height {
		t.Fatal("the card did not grow for the new row")
	}
	if f.window.Canvas().Focused() != fyne.Focusable(card.details) {
		t.Fatal("the update lost the focus")
	}

	f.clock = f.clock.Add(3 * time.Minute)
	timers[len(timers)-1]()
	if card.heard.text.Text != "3 min ago" || len(timers) < 2 {
		t.Fatalf("last heard %q after the tick, %d timers", card.heard.text.Text, len(timers))
	}
}

func TestMapPopup_ClosesWithItsNodeAndWithTheTab(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	f.tab.showNodes(nil)
	if f.tab.popup != nil || f.tab.selected != (mapSelection{}) {
		t.Fatal("the popup outlived its node")
	}

	f.tab.showNodes([]domain.Node{testMapNode(popupTestNode, testMapPlace)})
	f.clickPin(popupTestNode)
	f.window.Canvas().Focus(nodeCardOf(f.tab).details)
	f.tab.Hide()
	if f.tab.popup != nil || f.tab.selected != (mapSelection{}) || f.window.Canvas().Focused() != nil {
		t.Fatal("leaving the tab left the popup or its focus")
	}
}

func TestMapPopup_HidesWithItsPin(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	f.window.Canvas().Focus(nodeCardOf(f.tab).details)

	f.drag(fyne.NewPos(20, 500), fyne.NewDelta(2000, 0))
	if f.popupShown() || f.tab.popup == nil {
		t.Fatal("the card did not hide with its pin")
	}
	if f.window.Canvas().Focused() != fyne.Focusable(f.tab.input) {
		t.Fatal("a hidden button kept the focus")
	}

	f.drag(fyne.NewPos(20, 500), fyne.NewDelta(-2000, 0))
	if !f.popupShown() {
		t.Fatal("the card did not come back")
	}
}

func TestMapPopup_TakesItsOwnInput(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	popup := f.tab.popup
	view := f.tab.motion.View()

	popup.MouseDown(primaryAt(fyne.NewPos(5, 5)))
	popup.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(50, 50)})
	popup.MouseUp(primaryAt(fyne.NewPos(5, 5)))
	popup.DragEnd()
	popup.Tapped(&fyne.PointEvent{})
	if f.tab.popup != popup || f.tab.motion.View() != view || f.tab.press.active {
		t.Fatal("a press on the card moved the map or closed the card")
	}

	scroll := &fyne.ScrollEvent{Scrolled: fyne.Delta{DY: 25}}
	popup.scroll.Scrolled(scroll)
	f.settle()
	if f.tab.motion.View().Zoom != view.Zoom+1 {
		t.Fatalf("zoom %v after scrolling over the card", f.tab.motion.View().Zoom)
	}
}

// Fyne clips a scrollable widget to its bounds, which cuts the card's border.
func TestMapPopup_IsNotClipped(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)

	if _, clipped := any(f.tab.popup).(fyne.Scrollable); clipped {
		t.Fatal("the popup is scrollable, so Fyne clips it")
	}
}

func TestMapPopup_PressStopsAGlide(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	f.tab.panBy(50, 0)
	f.runFrame()

	f.tab.popup.MouseDown(primaryAt(fyne.NewPos(5, 5)))
	view := f.tab.motion.View()
	f.settle()

	if f.tab.motion.View() != view {
		t.Fatal("the map moved on under the card")
	}
}

func TestMapPopup_MakesRoom(t *testing.T) {
	f, _ := popupFixture(t)
	// The pin half out of the left edge.
	f.drag(fyne.NewPos(20, 500), fyne.NewDelta(-f.pinTip().X, 0))

	f.clickPin(popupTestNode)

	if pin := f.tab.pins[popupTestNode].pin; pin.Position().X < 0 {
		t.Fatalf("the map did not make room: pin at %v", pin.Position())
	}
	assertInside(t, f)
}

func TestMapPopupPlace(t *testing.T) {
	tab, card, pin := fyne.NewSize(800, 600), fyne.NewSize(280, 200), fyne.NewSize(20, 30)
	for _, tc := range []struct {
		name     string
		pin      fyne.Position
		tab      fyne.Size
		want     fyne.Position
		wantFits bool
	}{
		{"above", fyne.NewPos(400, 300), tab, fyne.NewPos(270, 94), true},
		{"below", fyne.NewPos(400, 50), tab, fyne.NewPos(270, 101), true},
		{"at the left edge", fyne.NewPos(2, 300), tab, fyne.NewPos(10, 94), true},
		{"right in a low tab", fyne.NewPos(100, 100), fyne.NewSize(800, 240), fyne.NewPos(126, 15), true},
		{"left in a low tab", fyne.NewPos(700, 100), fyne.NewSize(800, 240), fyne.NewPos(414, 15), true},
		{"no room", fyne.NewPos(100, 100), fyne.NewSize(300, 240), fyne.NewPos(10, 10), false},
		{"pin out of the tab", fyne.NewPos(-5, 300), tab, fyne.NewPos(10, 94), false},
	} {
		at, fits := mapPopupPlace(tc.pin, pin, card, tc.tab, 15)
		if at != tc.want || fits != tc.wantFits {
			t.Errorf("%s: got %v %v, want %v %v", tc.name, at, fits, tc.want, tc.wantFits)
		}
	}
}

func TestMapPopupModel(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	own := testMapNode("!00000009", testMapPlace)
	node := testMapNode(popupTestNode, mapwidgets.Coordinate{Latitude: 37.7849, Longitude: -122.4194})
	node.Role, node.BoardModel = "ROUTER_LATE", "TBEAM"
	node.LastHeardAt = now.Add(-5 * time.Minute)
	altitude := int32(120)
	node.Altitude = &altitude

	got := mapPopupModelFor(node, []domain.Node{own, node}, own.NodeID, now)

	if got.about != "ROUTER LATE · TBEAM" || got.heard != "5 min ago" || got.altitude != "120 m" || got.offset != "1.1 km" {
		t.Fatalf("model %+v", got)
	}
	bare := mapPopupModelFor(domain.Node{NodeID: popupTestNode}, nil, "", now)
	if bare.about+bare.heard+bare.signal+bare.position+bare.altitude+bare.offset != "" {
		t.Fatalf("a node without data shows %+v", bare)
	}
	if mapPopupModelFor(own, []domain.Node{own}, own.NodeID, now).offset != "" {
		t.Fatal("the own node has a distance")
	}
	for meters, want := range map[float64]string{0: "0 m", 12.4: "12 m", 999.6: "1.0 km", 9949: "9.9 km", 9950: "10 km"} {
		if got := distanceLabel(meters); got != want {
			t.Errorf("%v: got %q, want %q", meters, got, want)
		}
	}
}

func TestMapShowNode_BeforeTheTabIsLaidOut(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	node := testMapNode(popupTestNode, testMapPlace)
	bits := uint32(32)
	node.PositionPrecisionBits = &bits
	// Older than what is shown.
	node.PositionObservedAt = time.Now().Add(-30 * 24 * time.Hour)
	store := domain.NewNodeStore()
	tab := newMapTab(store, nil, nil, meshapp.Paths{}, config.MapViewportConfig{},
		config.MapDisplayConfig{}, theme.VariantDark, nil).(*mapTabWidget)
	t.Cleanup(tab.close)
	tab.Hide()
	store.Upsert(node)

	tab.showNode(popupTestNode)

	view := tab.motion.View()
	if view != mapwidgets.NewViewport(testMapPlace, nodePositionLinkPreciseZoom) {
		t.Fatalf("view %+v", view)
	}
	if tab.popup == nil || tab.selected != nodeSelection(popupTestNode) || tab.pins[popupTestNode].hidden {
		t.Fatal("no popup of the old node")
	}
	// A later position doesn't take the view.
	tab.showNodes([]domain.Node{node, testMapNode("!00000002", mapwidgets.Coordinate{Latitude: 1, Longitude: 1})})
	if tab.motion.View() != view || !tab.userMoved {
		t.Fatal("the view was replaced")
	}

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.Show()
	if tab.popup == nil || !tab.popup.Visible() {
		t.Fatal("the popup is not shown once the tab is")
	}
}

func TestMapShowNode_KeepsACloserZoomAndStopsAMove(t *testing.T) {
	other := testMapNode("!00000002", mapwidgets.Coordinate{Latitude: 37.79, Longitude: -122.40})
	f, _ := popupFixture(t, testMapNode(popupTestNode, testMapPlace), other)
	f.tab.zoomByAtCenter(4)
	f.runFrame()

	f.tab.showNode(other.NodeID)
	f.settle()

	want := mapwidgets.NewViewport(mapwidgets.Coordinate{Latitude: 37.79, Longitude: -122.40}, mapDefaultZoom+4)
	if f.tab.motion.View() != want || !f.popupShown() {
		t.Fatalf("view %+v, want %+v", f.tab.motion.View(), want)
	}
}

func TestMapPopup_FollowsTheTheme(t *testing.T) {
	f, _ := popupFixture(t)
	app := fyne.CurrentApp()
	// Later tests use the same app.
	previous := app.Settings().Theme()
	t.Cleanup(func() { app.Settings().SetTheme(previous) })
	app.Settings().SetTheme(nodesAppearanceTestTheme(theme.VariantDark))
	f.clickPin(popupTestNode)
	dark := toNRGBA(nodeCardOf(f.tab).name.look().first)

	app.Settings().SetTheme(nodesAppearanceTestTheme(theme.VariantLight))
	f.tab.applyThemeVariant(theme.VariantLight)

	if f.popupShown() && toNRGBA(nodeCardOf(f.tab).name.drawn.first) == dark {
		t.Fatal("the card kept the old colors")
	}
}

// "Show on map" from the Nodes tab and from the Node settings page of the whole
// app, and the map's own menu without it.
func TestMainViewShowOnMap(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()
	window := app.NewWindow("main")
	nodes := domain.NewNodeStore()
	nodes.Upsert(testMapNode(popupTestNode, testMapPlace))
	nodes.Upsert(domain.Node{NodeID: "!00000002"})
	view := buildMainView(
		RuntimeDependencies{Data: DataDependencies{
			Config:      config.Default(),
			Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:   domain.NewChatStore(),
			NodeStore:   nodes,
			LocalNodeID: func() string { return popupTestNode },
		}},
		window, app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, fyneupdate.SelfUpdate{},
	)
	t.Cleanup(view.closeMap)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	ui.run()
	mapTab := view.sidebar.tabs["Map"].(*mapTabWidget)
	assertShown := func(from string) {
		t.Helper()
		if !mapTab.Visible() || mapTab.popup == nil || mapTab.popup.item != nodeSelection(popupTestNode) {
			t.Fatalf("%s: the node is not shown on the map", from)
		}
		if window.Canvas().Focused() != fyne.Focusable(mapTab.input) {
			t.Fatalf("%s: the map has no focus", from)
		}
	}

	view.sidebar.SwitchTab("Nodes")
	var row *nodeRowItem
	walkRenderedObjects(view.sidebar.tabs["Nodes"], func(object fyne.CanvasObject) {
		if item, ok := object.(*nodeRowItem); ok && row == nil {
			row = item
		}
	})
	if row == nil {
		t.Fatal("no node row")
	}
	row.TappedSecondary(&fyne.PointEvent{})
	nodeMenuTestTap(t, window, "Show on map")
	assertShown("node menu")

	view.sidebar.SwitchTab("Node")
	var link *overviewLink
	walkRenderedObjects(view.sidebar.tabs["Node"], func(object fyne.CanvasObject) {
		if l, ok := object.(*overviewLink); ok && l.Text == "Show on map" {
			link = l
		}
	})
	if link == nil {
		t.Fatal("no link in the position card")
	}
	link.OnTapped()
	assertShown("overview")

	mapTab.onPinMenu(popupTestNode, fyne.NewPos(100, 100))
	texts := strings.Join(renderedTexts(window.Canvas().Overlays().Top()), "|")
	if !strings.Contains(texts, "Node info") || strings.Contains(texts, "Show on map") {
		t.Fatalf("the map's menu: %s", texts)
	}
}

func TestShowOnMapAction(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(testMapNode(popupTestNode, testMapPlace))
	store.Upsert(domain.Node{NodeID: "!00000002"})
	dep := RuntimeDependencies{Data: DataDependencies{NodeStore: store}}
	var shown []string
	closed := 0
	nav := nodeNavigation{showOnMap: func(id string) { shown = append(shown, id) }}.withDialog(func() { closed++ })

	dispatchNodeAction(nil, dep, nav, popupTestNode, NodeActionShowOnMap)
	dispatchNodeAction(nil, dep, nav, "!00000002", NodeActionShowOnMap)

	if !slices.Equal(shown, []string{popupTestNode}) || closed != 1 {
		t.Fatalf("shown %v, closed %d", shown, closed)
	}
	if nodeNavActionAvailable(dep, nodeNavigation{}, popupTestNode, NodeActionShowOnMap) {
		t.Fatal("offered without a map")
	}
}

func TestChatsTabShowSenderOnMap(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "dm:!0000002a", Title: "Peer", Type: domain.ChatTypeDM, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	ui := useQueuedUI(t)
	drainChatChanges(store)
	window := fyne.CurrentApp().NewWindow("chats")
	placed := false
	var shown []string
	tab := newChatsTab(chatsTabOptions{
		Window: window, Store: store, SelectedKey: "dm:!0000002a",
		CanShowOnMap: func(string) bool { return placed },
		OnShowOnMap:  func(id string) { shown = append(shown, id) },
	})
	window.SetContent(container.NewStack(tab))
	window.Resize(fyne.NewSize(900, 600))
	ui.run()
	state := tab.(*chatsTabWidget).tab
	data := chatMessageData{
		Message:  domain.ChatMessage{ChatKey: "dm:!0000002a", Direction: domain.MessageDirectionIn, Body: "hi"},
		SenderID: "!0000002a",
	}
	data.Message.ChatRevision = state.chatRevision
	data.Actions = chatMessageActionsFor(data)

	state.openMessageMenu(data, chatAnchor{}, false)
	if texts := renderedTexts(window.Canvas().Overlays().Top()); slices.Contains(texts, "Show sender on map") {
		t.Fatalf("offered for a sender without a place: %v", texts)
	}
	state.closePopup()
	placed = true
	state.openMessageMenu(data, chatAnchor{}, false)
	nodeMenuTestTap(t, window, "Show sender on map")

	if !slices.Equal(shown, []string{"!0000002a"}) {
		t.Fatalf("shown %v", shown)
	}
}

// mapAppView is the whole main view with one placed node, the Map tab open and
// the node's popup on it. UI work waits in the queue, so that no listener runs
// beside the test or after it.
func mapAppView(t *testing.T) (mainView, *uiQueue, fyne.Window, *mapTabWidget) {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()
	window := app.NewWindow("main")
	nodes := domain.NewNodeStore()
	nodes.Upsert(testMapNode(popupTestNode, testMapPlace))
	view := buildMainView(
		RuntimeDependencies{Data: DataDependencies{
			Config:      config.Default(),
			Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:   domain.NewChatStore(),
			NodeStore:   nodes,
			LocalNodeID: func() string { return "!00000009" },
		}},
		window, app.Settings().ThemeVariant(),
		busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, fyneupdate.SelfUpdate{},
	)
	t.Cleanup(view.closeMap)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	ui.run()
	view.sidebar.SwitchTab("Map")
	mapTab := view.sidebar.tabs["Map"].(*mapTabWidget)
	mapTab.showNode(popupTestNode)
	if mapTab.popup == nil {
		t.Fatal("no popup")
	}

	return view, ui, window, mapTab
}

// The real drivers forget the canvas of an object which wasn't painted lately.
func TestMapFocusWithoutTheDriversCanvas(t *testing.T) {
	_, _, window, mapTab := mapAppView(t)
	app := fyne.CurrentApp()
	window.Canvas().Unfocus()
	fyne.SetCurrentApp(mapNoCanvasApp{app})
	defer fyne.SetCurrentApp(app)

	mapTab.focusMap()
	if window.Canvas().Focused() != fyne.Focusable(mapTab.input) {
		t.Fatal("the map has no focus")
	}
	window.Canvas().Unfocus()
	mapTab.startPress(fyne.NewPos(10, 10), mapSelection{})
	if window.Canvas().Focused() != fyne.Focusable(mapTab.input) {
		t.Fatal("a press gave the map no focus")
	}
}

func TestMapEscapeWithNothingFocused(t *testing.T) {
	view, _, window, mapTab := mapAppView(t)
	window.Canvas().Unfocus()
	escape := func() { window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape}) }

	view.sidebar.SwitchTab("Nodes")
	view.sidebar.SwitchTab("Map")
	mapTab.showNode(popupTestNode)
	window.Canvas().Unfocus()
	escape()

	if mapTab.popup != nil {
		t.Fatal("Escape did not close the popup")
	}
}

func TestMapOverviewChatLeavesNoFocusOnTheCard(t *testing.T) {
	view, ui, window, mapTab := mapAppView(t)
	details := nodeCardOf(mapTab).details
	window.Canvas().Focus(details)
	details.KeyDown(&fyne.KeyEvent{Name: fyne.KeyReturn})
	details.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	chat := overviewButtonNamed(window.Canvas().Overlays().Top(), "Chat")
	if chat == nil {
		t.Fatal("no overview")
	}

	chat.OnTapped()

	if mapTab.Visible() || window.Canvas().Overlays().Top() != nil {
		t.Fatal("the chat was not opened")
	}
	// The new chat reaches the Chats tab through its listeners.
	composer := composerOf(view.sidebar.tabs["Chats"]).entry
	ui.waitFor(t, func() bool { return window.Canvas().Focused() == composer })
	if window.Canvas().Focused() == fyne.Focusable(details) {
		t.Fatal("the removed button kept the focus")
	}
}

func TestMapPopup_NodeGoneUnderADialog(t *testing.T) {
	f, calls := popupFixture(t)
	f.clickPin(popupTestNode)
	details := nodeCardOf(f.tab).details
	f.window.Canvas().Focus(details)
	dialog := widget.NewModalPopUp(widget.NewLabel("above"), f.window.Canvas())
	dialog.Show()

	f.tab.showNodes(nil)
	dialog.Hide()
	details.KeyDown(&fyne.KeyEvent{Name: fyne.KeyReturn})
	details.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})

	if f.window.Canvas().Focused() != nil || len(calls.dispatched) != 0 {
		t.Fatalf("focused %T, dispatched %v", f.window.Canvas().Focused(), calls.dispatched)
	}
}

func TestMapShowNode_MakesRoomInASmallTab(t *testing.T) {
	node := testMapNode(popupTestNode, testMapPlace)
	node.ShortName, node.LongName, node.Role = "AB", "Node", "CLIENT"
	node.LastHeardAt = time.Unix(1_000_000, 0)
	level, altitude := uint32(50), int32(10)
	node.BatteryLevel, node.Altitude = &level, &altitude
	f, _ := popupFixture(t, node)
	f.window.Resize(fyne.NewSize(560, 400))

	f.tab.showNode(popupTestNode)
	f.settle()

	assertInside(t, f)
	pin, size, _ := f.tab.itemRect(nodeSelection(popupTestNode))
	card, cardSize := f.tab.popup.Position(), f.tab.popup.Size()
	if card.Y+cardSize.Height > pin.Y && card.Y < pin.Y+size.Height &&
		card.X+cardSize.Width > pin.X && card.X < pin.X+size.Width {
		t.Fatalf("the card at %v of %v covers the pin at %v", card, cardSize, pin)
	}
}

// Nothing is rendered at the end of a move to the view which is shown already,
// so the card must be placed for good at once.
func TestMapShowNode_WithoutAMovePlacesTheCardForGood(t *testing.T) {
	node := testMapNode(popupTestNode, testMapPlace)
	node.ShortName, node.LongName, node.Role = "AB", "Node", "CLIENT"
	node.LastHeardAt = time.Unix(1_000_000, 0)
	level, altitude := uint32(50), int32(10)
	node.BatteryLevel, node.Altitude = &level, &altitude
	f, _ := popupFixture(t, node)
	// The card doesn't fit above the pin of the centred node here.
	f.window.Resize(fyne.NewSize(700, 500))

	f.tab.showNode(popupTestNode)
	f.settle()

	got := f.tab.popup.Position()
	f.tab.popup.settling = false
	f.tab.placePopup()
	if want := f.tab.popup.Position(); got != want {
		t.Fatalf("the card was left at %v, its place is %v", got, want)
	}
}

func TestMapPopup_ClickAfterScrollingClosesButNotDuringAPan(t *testing.T) {
	f, _ := popupFixture(t)
	f.clickPin(popupTestNode)
	f.tab.panBy(20, 0)
	f.clickAt(fyne.NewPos(20, 500))
	if f.tab.popup == nil {
		t.Fatal("the click which stopped a pan closed the popup")
	}

	f.scroll(fyne.NewPos(400, 300), 25)
	if !f.tab.motion.Active() {
		t.Fatal("no zoom is on the way")
	}
	f.clickAt(fyne.NewPos(20, 500))
	if f.tab.popup != nil {
		t.Fatal("the click during a zoom did not close the popup")
	}
}

func TestMapPopup_PressOnAButtonStopsAPan(t *testing.T) {
	f, calls := popupFixture(t)
	f.clickPin(popupTestNode)
	f.tab.panBy(50, 0)
	f.runFrame()
	details := nodeCardOf(f.tab).details

	details.MouseDown(primaryAt(fyne.NewPos(5, 5)))
	view := f.tab.motion.View()
	f.settle()
	details.MouseUp(primaryAt(fyne.NewPos(5, 5)))
	details.Tapped(&fyne.PointEvent{})

	if f.tab.motion.View() != view {
		t.Fatal("the map moved on under the button")
	}
	if !slices.Equal(calls.dispatched, []NodeAction{NodeActionInfo}) {
		t.Fatalf("dispatched %v", calls.dispatched)
	}
}

// Fyne makes a drag of the card from a press on its button which moves by 2 px.
func TestMapPopup_ShortDragOnAButtonIsAClick(t *testing.T) {
	f, calls := popupFixture(t)
	f.clickPin(popupTestNode)
	popup := f.tab.popup
	card := nodeCardOf(f.tab)
	drag := func(leave bool) {
		card.details.MouseDown(primaryAt(fyne.NewPos(5, 5)))
		popup.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(3, 0)})
		if leave {
			card.details.MouseOut()
		}
		popup.MouseUp(primaryAt(fyne.NewPos(5, 5)))
		popup.DragEnd()
	}

	drag(false)
	if !slices.Equal(calls.dispatched, []NodeAction{NodeActionInfo}) || card.details.pressed {
		t.Fatalf("dispatched %v, pressed %v", calls.dispatched, card.details.pressed)
	}
	drag(true)
	if len(calls.dispatched) != 1 {
		t.Fatalf("a release beside the button dispatched %v", calls.dispatched)
	}
}
