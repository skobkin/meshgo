package ui

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// subscriptionSpy counts the subscriptions that are still open.
type subscriptionSpy struct {
	bus.MessageBus

	open atomic.Int32
}

func (s *subscriptionSpy) Subscribe(topic string) bus.Subscription {
	s.open.Add(1)

	return s.MessageBus.Subscribe(topic)
}

func (s *subscriptionSpy) Unsubscribe(sub bus.Subscription, topics ...string) {
	s.MessageBus.Unsubscribe(sub, topics...)
	s.open.Add(-1)
}

// tracerouteSequence accepts requests with growing IDs, or fails them with err.
type tracerouteSequence struct {
	requests uint32
	err      error
	// outboundOnly leaves the return route for a later update.
	outboundOnly bool
}

func (s *tracerouteSequence) StartTraceroute(_ context.Context, _ app.TracerouteTarget) (busmsg.TracerouteUpdate, error) {
	if s.err != nil {
		return busmsg.TracerouteUpdate{}, s.err
	}
	s.requests++
	update := tracerouteFixtureUpdate("01-asymmetric")
	update.RequestID = s.requests
	update.Status = busmsg.TracerouteStatusProgress
	if s.outboundOnly {
		update.ReturnRoute, update.ReturnSNR = nil, nil
	}

	return update, nil
}

// The overlays and subscriptions of each dialog.
const (
	traceSubscriptions    = 2
	overviewSubscriptions = 1
)

type tracerouteNavigation struct {
	t       *testing.T
	ui      *uiQueue
	window  fyne.Window
	bus     *subscriptionSpy
	action  *tracerouteSequence
	dep     RuntimeDependencies
	nav     nodeNavigation
	dmChats []string
	// chatSwitches counts switches to the Chats tab.
	chatSwitches int
}

func newTracerouteNavigation(t *testing.T) *tracerouteNavigation {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	n := &tracerouteNavigation{t: t, ui: useQueuedUI(t), action: &tracerouteSequence{}}
	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})
	n.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	n.window.Resize(fyne.NewSize(900, 700))

	messageBus := newListenerTestBus()
	// Registered first, so that it runs after the dialogs are closed.
	t.Cleanup(messageBus.Close)
	n.bus = &subscriptionSpy{MessageBus: messageBus}
	n.dep = RuntimeDependencies{
		Data: DataDependencies{
			Bus:         n.bus,
			NodeStore:   tracerouteFixtureStore(),
			ChatStore:   domain.NewChatStore(),
			LocalNodeID: func() string { return tracerouteFixtureLocalID },
		},
		Actions: ActionDependencies{Traceroute: n.action},
	}
	n.nav = nodeNavigation{
		switchToChats: func() { n.chatSwitches++ },
		openDMChat:    func(chatKey string) { n.dmChats = append(n.dmChats, chatKey) },
	}
	t.Cleanup(func() {
		overlays := n.window.Canvas().Overlays()
		for i := len(overlays.List()) - 1; i >= 0; i-- {
			if trace, ok := n.content(i).(*tracerouteDialogFrame); ok {
				trace.dialog.close()
			}
		}
	})

	return n
}

func (n *tracerouteNavigation) node(id string) domain.Node {
	n.t.Helper()
	node, ok := n.dep.Data.NodeStore.Get(id)
	if !ok {
		n.t.Fatalf("no node %s", id)
	}

	return node
}

// content returns what the pop-up in an overlay shows.
func (n *tracerouteNavigation) content(index int) fyne.CanvasObject {
	n.t.Helper()
	overlay, ok := n.window.Canvas().Overlays().List()[index].(fyne.Widget)
	if ok {
		for _, object := range fynetest.TempWidgetRenderer(n.t, overlay).Objects() {
			if popup, ok := object.(*widget.PopUp); ok {
				return popup.Content
			}
		}
	}
	n.t.Fatalf("overlay %d is no pop-up", index)

	return nil
}

func (n *tracerouteNavigation) top() fyne.CanvasObject {
	n.t.Helper()
	overlays := n.window.Canvas().Overlays().List()
	if len(overlays) == 0 {
		n.t.Fatal("no dialog is open")
	}

	return n.content(len(overlays) - 1)
}

func (n *tracerouteNavigation) topTrace() *tracerouteDialog {
	n.t.Helper()
	frame, ok := n.top().(*tracerouteDialogFrame)
	if !ok {
		n.t.Fatalf("the top dialog is %T, not a trace", n.top())
	}

	return frame.dialog
}

// button finds a button of the Node Overview on top.
func (n *tracerouteNavigation) button(label string) *widget.Button {
	n.t.Helper()
	var found *widget.Button
	walkRenderedObjects(n.top(), func(object fyne.CanvasObject) {
		if button, ok := object.(*widget.Button); ok && button.Text == label {
			found = button
		}
	})
	if found == nil {
		n.t.Fatalf("no %q button on top", label)
	}

	return found
}

// topTraceBelow is the trace right under the dialog on top.
func (n *tracerouteNavigation) topTraceBelow() *tracerouteDialog {
	n.t.Helper()
	frame, ok := n.content(len(n.window.Canvas().Overlays().List()) - 2).(*tracerouteDialogFrame)
	if !ok {
		n.t.Fatal("there is no trace under the top dialog")
	}

	return frame.dialog
}

func (n *tracerouteNavigation) card(id string) *tracerouteNodeCard {
	n.t.Helper()
	diagram := n.topTrace().diagram
	for i, node := range diagram.graph.nodes {
		if node.id == id {
			return diagram.cards[i]
		}
	}
	n.t.Fatalf("no card for %q", id)

	return nil
}

func (n *tracerouteNavigation) hasButton(label string) bool {
	n.t.Helper()
	found := false
	walkRenderedObjects(n.top(), func(object fyne.CanvasObject) {
		if button, ok := object.(*widget.Button); ok && button.Text == label {
			found = true
		}
	})

	return found
}

// overviewCloseButton is the button which closes the Node Overview on top.
func (n *tracerouteNavigation) overviewCloseButton() *widget.Button {
	n.t.Helper()

	return n.button("X")
}

// overviewShows reports whether the overview on top is the one of a node.
func (n *tracerouteNavigation) overviewShows(id string) bool {
	n.t.Helper()
	n.overviewCloseButton()

	return slices.Contains(renderedTexts(n.top()), id)
}

func (n *tracerouteNavigation) assertOpen(traces, overviews int) {
	n.t.Helper()
	if got := len(n.window.Canvas().Overlays().List()); got != traces+overviews {
		n.t.Fatalf("%d dialogs open, want %d", got, traces+overviews)
	}
	want := int32(traces*traceSubscriptions + overviews*overviewSubscriptions) //nolint:gosec
	waitForTraceroute(n.t, func() bool { return n.bus.open.Load() == want })
}

func (n *tracerouteNavigation) assertReleased(trace *tracerouteDialog) {
	n.t.Helper()
	if !trace.closed {
		n.t.Error("the old trace isn't closed")

		return
	}
	receiveWithin(n.t, trace.tickerDone, "the ticker of the old trace to stop")
}

func (n *tracerouteNavigation) startFromNodeMenu() {
	n.t.Helper()
	handleNodeTracerouteAction(n.window, n.dep, n.node(tracerouteFixtureTargetID), n.nav, nil)
}

func (n *tracerouteNavigation) openFromNodesTab(id string) {
	n.t.Helper()
	showNodeOverviewModal(n.window, n.dep, id, n.nav, nil)
}

func TestTracerouteNavigationOpensOverviewOverTheTrace(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.window.Resize(fyne.NewSize(500, 360))
	n.action.outboundOnly = true
	n.startFromNodeMenu()
	n.assertOpen(1, 0)
	trace := n.topTrace()
	trace.scroll.ScrollToOffset(fyne.NewPos(0, 40))
	offset := trace.scroll.Offset
	if offset.Y == 0 {
		t.Fatalf("the diagram doesn't scroll: %v", offset)
	}

	fynetest.Tap(n.card(tracerouteFixtureKnkrID))
	n.assertOpen(1, 1)
	if !n.overviewShows(tracerouteFixtureKnkrID) {
		t.Error("the overview of another node is shown")
	}

	// The trace goes on underneath.
	update := tracerouteFixtureUpdate("01-asymmetric")
	n.bus.Publish(bus.TopicTracerouteUpdate, update)
	n.ui.waitFor(t, func() bool { return trace.status.Text == "Complete" })

	fynetest.Tap(n.overviewCloseButton())
	n.assertOpen(1, 0)
	if n.topTrace() != trace || trace.closed {
		t.Fatal("closing the overview didn't return to the same trace")
	}
	// Only the horizontal position may move, to recenter a diagram that has
	// outgrown the view.
	if trace.scroll.Offset.Y != offset.Y {
		t.Errorf("vertical scroll offset %v, want %v", trace.scroll.Offset.Y, offset.Y)
	}

	// The return route rebuilt the cards. The wider diagram keeps its horizontal
	// position too.
	wide := trace.scroll.Offset
	if wide.X == 0 {
		t.Fatalf("the diagram didn't outgrow the view: %v", wide)
	}
	fynetest.Tap(n.card(tracerouteFixtureAsolID))
	n.assertOpen(1, 1)
	if !n.overviewShows(tracerouteFixtureAsolID) {
		t.Error("a rebuilt card opens the wrong overview")
	}
	fynetest.Tap(n.overviewCloseButton())
	n.assertOpen(1, 0)
	if trace.scroll.Offset != wide {
		t.Errorf("scroll offset %v, want %v", trace.scroll.Offset, wide)
	}
}

func TestTracerouteNavigationKeepsOneOverviewPerTrace(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.startFromNodeMenu()
	card := n.card(tracerouteFixtureKnkrID)

	fynetest.Tap(card)
	fynetest.Tap(card)
	card.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	n.assertOpen(1, 1)

	// Closing it lets the next activation through, from the keyboard too.
	fynetest.Tap(n.overviewCloseButton())
	card.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
	n.assertOpen(1, 1)
}

func TestTracerouteNavigationUnresolvedCardIsInert(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.startFromNodeMenu()
	card := n.card(tracerouteFixtureUnstoredID)

	fynetest.Tap(card)
	card.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	n.assertOpen(1, 0)
}

func TestTracerouteNavigationLocalNodeMode(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.startFromNodeMenu()

	fynetest.Tap(n.card(tracerouteFixtureLocalID))
	if !n.button("Traceroute").Disabled() || !n.button("Chat").Disabled() {
		t.Error("the local node's overview offers actions on itself")
	}
	fynetest.Tap(n.overviewCloseButton())

	fynetest.Tap(n.card(tracerouteFixtureKnkrID))
	if n.button("Traceroute").Disabled() || n.button("Chat").Disabled() {
		t.Error("another node's overview offers no actions")
	}
	trace := n.topTraceBelow()
	fynetest.Tap(n.button("Chat"))
	if len(n.dmChats) != 1 || n.chatSwitches != 1 {
		t.Errorf("opened chats %v and switched %d times", n.dmChats, n.chatSwitches)
	}
	n.assertOpen(0, 0)
	n.assertReleased(trace)
}

func TestTracerouteNavigationNodesTabLocalNodeHasNoSelfActions(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.openFromNodesTab(tracerouteFixtureLocalID)
	if !n.button("Traceroute").Disabled() || !n.button("Chat").Disabled() {
		t.Error("the local node's overview offers actions on itself")
	}
}

func TestTracerouteNavigationLocalityFollowsTheLocalID(t *testing.T) {
	n := newTracerouteNavigation(t)
	localID := tracerouteFixtureLocalID
	n.dep.Data.LocalNodeID = func() string { return localID }
	n.openFromNodesTab(tracerouteFixtureKnkrID)
	chat := n.button("Chat")
	if chat.Disabled() {
		t.Fatal("a remote node offers no chat")
	}

	// Connected to that very node, before the view has heard of it.
	localID = tracerouteFixtureKnkrID
	fynetest.Tap(chat)
	if len(n.dmChats) != 0 {
		t.Errorf("opened chats with ourselves: %v", n.dmChats)
	}
	n.assertOpen(0, 1)

	n.dep.Data.NodeStore.Upsert(n.node(tracerouteFixtureKnkrID))
	n.bus.Publish(bus.TopicNodeStoreChanged, domain.NodeStoreChanged{})
	n.ui.waitFor(t, func() bool { return chat.Disabled() })
}

func TestTracerouteNavigationReplacesTheTrace(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.startFromNodeMenu()

	// A chain of traces never piles up.
	for i := range 4 {
		old := n.topTrace()
		fynetest.Tap(n.card(tracerouteFixtureKnkrID))
		n.assertOpen(1, 1)

		fynetest.Tap(n.button("Traceroute"))
		n.assertOpen(1, 0)
		n.assertReleased(old)
		if got := n.topTrace().update.RequestID; got != uint32(i+2) { //nolint:gosec
			t.Fatalf("shows request %d, want %d", got, i+2)
		}
		if got := n.topTrace().target.NodeID; got != tracerouteFixtureKnkrID {
			t.Fatalf("traces %s", got)
		}
	}
}

func TestTracerouteNavigationFromNodesTab(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.openFromNodesTab(tracerouteFixtureTargetID)
	overview := n.top()

	fynetest.Tap(n.button("Traceroute"))
	n.assertOpen(1, 1)
	if n.content(0) != overview {
		t.Fatal("the overview from the Nodes tab didn't stay")
	}

	for range 3 {
		old := n.topTrace()
		fynetest.Tap(n.card(tracerouteFixtureKnkrID))
		n.assertOpen(1, 2)

		fynetest.Tap(n.button("Traceroute"))
		n.assertOpen(1, 1)
		n.assertReleased(old)
		if n.content(0) != overview {
			t.Fatal("the overview from the Nodes tab didn't stay")
		}
	}

	fynetest.Tap(n.topTrace().closeButton)
	n.assertOpen(0, 1)
}

// openNested stacks an overview, a trace and an overview over it.
func (n *tracerouteNavigation) openNested() (trace *tracerouteDialog) {
	n.t.Helper()
	n.openFromNodesTab(tracerouteFixtureTargetID)
	fynetest.Tap(n.button("Traceroute"))
	trace = n.topTrace()
	fynetest.Tap(n.card(tracerouteFixtureKnkrID))
	n.assertOpen(1, 2)

	return trace
}

func TestTracerouteNavigationChatLeavesAllDialogs(t *testing.T) {
	n := newTracerouteNavigation(t)
	trace := n.openNested()

	fynetest.Tap(n.button("Chat"))

	if len(n.dmChats) != 1 || n.chatSwitches != 1 {
		t.Errorf("opened chats %v and switched %d times", n.dmChats, n.chatSwitches)
	}
	n.assertOpen(0, 0)
	n.assertReleased(trace)
}

func TestTracerouteNavigationChatAfterReplacedTraceLeavesAllDialogs(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.openNested()
	fynetest.Tap(n.button("Traceroute"))
	trace := n.topTrace()
	fynetest.Tap(n.card(tracerouteFixtureAsolID))
	n.assertOpen(1, 2)

	fynetest.Tap(n.button("Chat"))

	n.assertOpen(0, 0)
	n.assertReleased(trace)
}

func TestTracerouteNavigationFailedChatClosesNothing(t *testing.T) {
	n := newTracerouteNavigation(t)
	n.dep.Data.ChatStore = nil
	trace := n.openNested()

	fynetest.Tap(n.button("Chat"))

	if len(n.dmChats) != 0 || n.chatSwitches != 0 {
		t.Errorf("opened chats %v and switched %d times", n.dmChats, n.chatSwitches)
	}
	n.assertOpen(1, 2)
	if trace.closed {
		t.Error("the trace was closed")
	}
}

func TestTracerouteNavigationNodeSettingsFromTheLocalCardLeavesAllDialogs(t *testing.T) {
	n := newTracerouteNavigation(t)
	settingsOpened := 0
	n.nav.openNodeSettings = func() { settingsOpened++ }
	n.openFromNodesTab(tracerouteFixtureTargetID)
	fynetest.Tap(n.button("Traceroute"))
	trace := n.topTrace()

	fynetest.Tap(n.card(tracerouteFixtureKnkrID))
	if n.hasButton("Node settings") {
		t.Error("another node's overview offers our settings")
	}
	fynetest.Tap(n.overviewCloseButton())

	fynetest.Tap(n.card(tracerouteFixtureLocalID))
	fynetest.Tap(n.button("Node settings"))

	if settingsOpened != 1 {
		t.Errorf("opened the settings %d times", settingsOpened)
	}
	n.assertOpen(0, 0)
	n.assertReleased(trace)
}

func TestTracerouteNavigationStartErrorClosesNothing(t *testing.T) {
	for name, startErr := range map[string]error{
		"cooldown":      &app.TracerouteCooldownError{Remaining: 5 * time.Second},
		"not connected": errors.New("not connected"),
	} {
		t.Run(name, func(t *testing.T) {
			n := newTracerouteNavigation(t)
			n.startFromNodeMenu()
			trace := n.topTrace()
			fynetest.Tap(n.card(tracerouteFixtureKnkrID))
			n.action.err = startErr

			fynetest.Tap(n.button("Traceroute"))

			// The error dialog is the third overlay.
			if got := len(n.window.Canvas().Overlays().List()); got != 3 {
				t.Fatalf("%d overlays, want the trace, the overview and the error", got)
			}
			if trace.closed {
				t.Error("the trace was closed")
			}
			waitForTraceroute(t, func() bool { return n.bus.open.Load() == traceSubscriptions+overviewSubscriptions })
		})
	}
}

func TestHandleNodeTracerouteAction_OnStarted(t *testing.T) {
	fyApp := fynetest.NewTempApp(t)
	window := fyApp.NewWindow("test")

	var calls []string
	origShowError, origShowModal := tracerouteShowErrorDialog, tracerouteShowModal
	tracerouteShowErrorDialog = func(error, fyne.Window) { calls = append(calls, "error") }
	tracerouteShowModal = func(
		fyne.Window, bus.MessageBus, *domain.NodeStore, string, domain.Node,
		busmsg.TracerouteUpdate, func(domain.Node, func()),
	) {
		calls = append(calls, "modal")
	}
	t.Cleanup(func() { tracerouteShowErrorDialog, tracerouteShowModal = origShowError, origShowModal })

	for name, test := range map[string]struct {
		action TracerouteAction
		want   []string
	}{
		"accepted":        {action: &tracerouteSequence{}, want: []string{"started", "modal"}},
		"rejected":        {action: &tracerouteSequence{err: errors.New("not connected")}, want: []string{"error"}},
		"cooldown":        {action: &tracerouteSequence{err: &app.TracerouteCooldownError{}}, want: []string{"error"}},
		"service missing": {want: []string{"error"}},
	} {
		calls = nil
		handleNodeTracerouteAction(window, RuntimeDependencies{Actions: ActionDependencies{Traceroute: test.action}},
			domain.Node{NodeID: tracerouteFixtureTargetID}, nodeNavigation{},
			func() { calls = append(calls, "started") })
		if !slices.Equal(calls, test.want) {
			t.Errorf("%s: %v, want %v", name, calls, test.want)
		}
	}
}
