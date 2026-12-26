package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func (h *closeTestTab) parts() *chatsTab { return chatsTabParts(h.tab) }

func (h *closeTestTab) openMoreMenu() { fynetest.Tap(h.parts().header.moreButton) }

func (h *closeTestTab) focusedOn() fyne.Focusable { return h.window.Canvas().Focused() }

func TestChatsTabOpeningTheOpenChatAgain(t *testing.T) {
	h := newCloseTestTab(t, nil)
	list, _ := h.lists(t)
	selections := len(h.selected)

	h.tapChat(t, "Alpha")

	if len(h.selected) != selections || h.focusedOn() != fyne.Focusable(list) {
		t.Fatalf("expected a click to only give the list the focus, saved %v", h.selected[selections:])
	}

	h.requests <- "dm:!00000001"
	h.ui.waitFor(t, func() bool { return h.focusedOn() == fyne.Focusable(h.entry) })
	if len(h.selected) != selections {
		t.Fatalf("expected a request for the open chat to save nothing, got %v", h.selected[selections:])
	}
}

func TestChatsTabOpensFromTheListByKeyboard(t *testing.T) {
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeySpace} {
		t.Run(string(key), func(t *testing.T) {
			h := newCloseTestTab(t, nil)
			list, _ := h.lists(t)
			h.window.Canvas().Focus(list)

			h.press(fyne.KeyDown)
			list.KeyDown(&fyne.KeyEvent{Name: key})
			list.TypedKey(&fyne.KeyEvent{Name: key})
			if key == fyne.KeySpace {
				h.window.Canvas().Focused().TypedRune(' ')
			}

			if h.selected[len(h.selected)-1] != "ch:beta" || h.focusedOn() != fyne.Focusable(h.entry) {
				t.Fatalf("expected Beta to be open with the composer focused, saved %v", h.selected)
			}
			if h.entry.Text != "" {
				t.Fatalf("expected no space in the composer, got %q", h.entry.Text)
			}
		})
	}
}

// The driver sends the character of Space after its key, to what has the focus
// then. An entry of a menu can give the focus to the composer.
func TestChatsTabSpaceInAMenuTypesNothing(t *testing.T) {
	for _, faceClicked := range []bool{false, true} {
		t.Run(fmt.Sprintf("face clicked %t", faceClicked), func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			rightClickMessage(t, h.tab, "in alpha")
			c := h.window.Canvas()
			if faceClicked {
				c.Unfocus()
			}
			typed := func(key fyne.KeyName) {
				if focused := c.Focused(); focused != nil {
					focused.TypedKey(&fyne.KeyEvent{Name: key})
				} else {
					c.OnTypedKey()(&fyne.KeyEvent{Name: key})
				}
			}

			typed(fyne.KeyDown)
			if faceClicked {
				c.Unfocus()
			}
			typed(fyne.KeySpace)
			if focused := c.Focused(); focused != nil {
				focused.TypedRune(' ')
			}

			if !h.replyShown() || !h.composerFocused() || h.entry.Text != "" {
				t.Fatalf("expected a reply with an empty composer, got %t and %q", h.replyShown(), h.entry.Text)
			}
		})
	}
}

func TestChatsTabEscFromTheHeader(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.parts().replyToDeviceMessageID = "1"
	h.parts().refreshReplyIndicator()
	button := h.parts().header.moreButton
	h.window.Canvas().Focus(button)

	h.press(fyne.KeyEscape)

	if h.parts().replyToDeviceMessageID != "" {
		t.Fatalf("expected the reply to be cancelled first")
	}
	h.assertOpen(t)
	h.press(fyne.KeyEscape)
	h.assertClosed(t)
}

func TestChatsTabClosesFromTheMenus(t *testing.T) {
	t.Run("header", func(t *testing.T) {
		h := newCloseTestTab(t, nil)
		h.openMoreMenu()
		h.tapMenuItem(t, "Close chat")
		h.assertClosed(t)
	})
	t.Run("list", func(t *testing.T) {
		h := newCloseTestTab(t, nil)
		h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})
		h.tapMenuItem(t, "Close chat")
		list, _ := h.lists(t)
		h.assertClosedWithFocus(t, list)
	})
	t.Run("menu of a chat which is not open anymore", func(t *testing.T) {
		h := newCloseTestTab(t, nil)
		h.parts().closeChatFromMenu("ch:beta", 0)
		h.assertOpen(t)
	})
}

func TestChatsTabMenuClosesTheChatWhichHasMoved(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.openMoreMenu()

	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")
	h.tapMenuItem(t, "Close chat")

	h.assertClosed(t)
}

func TestChatsTabHeaderTellsThatSendingIsPaused(t *testing.T) {
	h := newGateTestTab(t)
	header := h.parts().header
	paused := func() bool { return header.pausedButton.Visible() }
	if !paused() || header.state.PausedReason != gateLoadingReason || !header.state.Menu.ShareDisabled {
		t.Fatalf("expected a paused channel, got %+v", header.state)
	}
	h.ready()
	if paused() || header.state.Menu.ShareDisabled || h.chatRow(t, "Alpha").item.Menu.ShareDisabled {
		t.Fatalf("expected sending and sharing to be open, got %+v", header.state)
	}
	h.loading()
	if !paused() || !header.state.Menu.ShareDisabled {
		t.Fatalf("expected the pause to be back")
	}
	h.tapChat(t, "Bob")
	if paused() {
		t.Fatalf("expected no pause in a direct chat")
	}
}

func TestChatsTabHints(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{emptyAlpha: true})
	hint := h.parts().hint
	expect := func(step string, shown bool, kind chatEmptyKind, composer bool) {
		t.Helper()
		if hint.Visible() != shown || shown && hint.kind != kind || h.composerShown() != composer {
			t.Fatalf("%s: hint %t of kind %d, composer %t", step, hint.Visible(), hint.kind, h.composerShown())
		}
	}
	expect("empty chat", true, chatEmptyNoMessages, true)
	h.tapChat(t, "Beta")
	expect("with messages", false, 0, true)
	h.press(fyne.KeyEscape)
	expect("closed", true, chatEmptyNoSelection, false)
	h.store.Reset()
	h.ui.waitFor(t, func() bool { return hint.kind == chatEmptyNoChats })
	expect("no chats", true, chatEmptyNoChats, false)
}

func TestChatsTabRemovedChannelHasNoFocusedComposer(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.window.Canvas().Focus(h.entry)

	h.removeAlpha(t)

	if focused := h.focusedOn(); focused != nil {
		t.Fatalf("expected the hidden composer to give up the focus, got %T", focused)
	}
	if composerOf(h.tab).Visible() || !h.noticeShown() {
		t.Fatalf("expected the notice in the place of the composer")
	}
}

func TestChatsTabLeavesNothingFocusedWhenHidden(t *testing.T) {
	for _, name := range []string{"list", "header"} {
		t.Run(name, func(t *testing.T) {
			h := newCloseTestTab(t, nil)
			list, _ := h.lists(t)
			target := fyne.Focusable(list)
			if name == "header" {
				target = h.parts().header.moreButton
			}
			h.window.Canvas().Focus(target)

			h.tab.Hide()

			if focused := h.focusedOn(); focused != nil {
				t.Fatalf("expected no focus, got %T", focused)
			}
		})
	}
}

func TestChatsTabDeletesFromTheHeader(t *testing.T) {
	var deleted []string
	h := newMovesTestTab(t, movesTabOptions{deleteChat: func(store *domain.ChatStore, key string) error {
		deleted = append(deleted, key)
		store.DeleteChat(key)

		return nil
	}})
	h.removeAlpha(t)

	h.openMoreMenu()
	h.tapMenuItem(t, "Delete history")
	fynetest.Tap(mustFindYesButton(t, h.window.Canvas().Overlays().Top()))

	if len(deleted) != 1 || !domain.IsRetiredKey(deleted[0]) {
		t.Fatalf("expected the removed channel to be deleted, got %v", deleted)
	}
	h.ui.waitFor(t, h.noChatShown)
}

func TestChatsTabNodeInfo(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "dm:!0000002a", Title: "Peer", Type: domain.ChatTypeDM, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(store)
	known := false
	var asked []string
	h := &closeTestTab{store: store, ui: ui, window: fynetest.NewTempWindow(t, widget.NewLabel(""))}
	h.tab = newChatsTab(chatsTabOptions{
		Window: h.window,
		Store:  store,
		Sender: sendTextFunc(func(string, string, radio.TextSendOptions) <-chan radio.SendResult {
			return make(chan radio.SendResult)
		}),
		SelectedKey: "dm:!0000002a",
		NodeName:    func(string) string { return "" },
		NodeKnown:   func(string) bool { return known },
		OnNodeInfo:  func(id string) { asked = append(asked, id) },
	})
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	ui.run()
	header := h.parts().header
	if header.infoButton.Visible() {
		t.Fatalf("expected no Node info for an unknown peer")
	}

	// A node which becomes known without a name changes no label.
	known = true
	h.parts().nodeNames = newChatNodeNames(nil, nil, nil)
	h.parts().refreshNodeLabels()

	if !header.infoButton.Visible() || !h.chatRow(t, "Peer").item.Menu.NodeInfo {
		t.Fatalf("expected Node info once the peer is known")
	}
	fynetest.Tap(header.infoButton)
	if !slices.Equal(asked, []string{"!0000002a"}) {
		t.Fatalf("expected the peer to be asked for, got %v", asked)
	}
}

func TestChatsTabMovesOfChannelsWhichTheStoreDoesNotList(t *testing.T) {
	alpha, beta := testChannel{0, "Alpha"}, testChannel{1, "Beta"}
	store := domain.NewChatStore()
	known := setChannels(store, nil, alpha, beta)
	previous := store.ChatListSorted()
	// Alpha has no message, is removed and comes back in another slot.
	known = setChannels(store, known, beta)
	setChannels(store, known, beta, testChannel{2, "Alpha"})

	moves := chatsTabMoves(store, readShownChats(store, 0), previous, 0)

	if moves["channel:0"] != "channel:2" {
		t.Fatalf("expected Alpha to be followed, got %v", moves)
	}
	if _, moved := moves["channel:1"]; moved {
		t.Fatalf("expected Beta to stay, got %v", moves)
	}
}

func TestOnNewDays(t *testing.T) {
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	ticks := make(chan time.Time, 8)
	for _, tick := range []time.Time{at(24, 23, 58), at(24, 23, 59), at(25, 0, 0), at(25, 0, 1), at(27, 9, 0)} {
		ticks <- tick
	}
	close(ticks)
	calls := 0

	onNewDays(ticks, at(24, 23, 57), func() { calls++ })

	if calls != 2 {
		t.Fatalf("expected a call for each new day, got %d", calls)
	}
}

func TestChatSplit(t *testing.T) {
	leading, trailing := widget.NewLabel("list"), widget.NewLabel("chat")
	split := newChatSplit(leading, trailing, 250)
	window := fynetest.NewTempWindow(t, split)
	window.SetPadded(false)

	expect := func(step string, total, width float32) {
		t.Helper()
		window.Resize(fyne.NewSize(total, 200))
		if leading.Size().Width != width || trailing.Position().X != width+chatSplitDivider ||
			trailing.Size().Width != total-width-chatSplitDivider {
			t.Fatalf("%s: %v and %v at %v", step, leading.Size(), trailing.Size(), trailing.Position())
		}
	}
	expect("reference size", 998, 250)
	expect("narrow", 726, 250)
	expect("too narrow", 200, 199-trailing.MinSize().Width)
	expect("wide again", 998, 250)
	split.drag(320)
	expect("dragged", 998, 320)
	expect("shrunk", 300, 299-trailing.MinSize().Width)
	expect("back", 998, 320)

	// What the minimum sizes do not allow is not kept.
	split.drag(0)
	if split.width != leading.MinSize().Width {
		t.Fatalf("expected the width to be clamped, got %v", split.width)
	}
	split.drag(5000)
	if split.width != 997-trailing.MinSize().Width {
		t.Fatalf("expected the width to be clamped, got %v", split.width)
	}
}

func TestChatSplitGrip(t *testing.T) {
	split := newChatSplit(widget.NewLabel("list"), widget.NewLabel("chat"), 250)
	window := fynetest.NewTempWindow(t, split)
	window.SetPadded(false)
	window.Resize(fyne.NewSize(800, 200))
	objects := fynetest.WidgetRenderer(split).Objects()
	line, grip := objects[2].(*canvas.Rectangle), objects[3].(*chatSplitGrip)
	// The list keeps its scrollbar, which ends at the line.
	if grip.Position().X != 249 || grip.Size().Width != 8 {
		t.Fatalf("unexpected grip at %v of %v", grip.Position(), grip.Size())
	}
	idle := line.FillColor

	at := func(x float32) {
		grip.Dragged(&fyne.DragEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(x-grip.Position().X, 10)}})
	}
	at(400)
	if line.Position().X != 400-chatSplitDivider/2 || line.FillColor == idle {
		t.Fatalf("expected an active line under the pointer, got it at %v", line.Position())
	}
	at(350)
	if line.Position().X != 350-chatSplitDivider/2 {
		t.Fatalf("expected the line to follow, got it at %v", line.Position())
	}
	grip.DragEnd()
	if line.FillColor != idle {
		t.Fatalf("expected the line to be idle again")
	}
}

func TestMainViewOpensNodeInfoFromTheChatHeader(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	chats := domain.NewChatStore()
	chats.Load(
		[]domain.Chat{{Key: "dm:!0000002a", Title: "Peer", Type: domain.ChatTypeDM}},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(chats)
	nodes := domain.NewNodeStore()
	nodes.Upsert(domain.Node{NodeID: "!0000002a", LongName: "Peer"})
	window := app.NewWindow("main")
	view := buildMainView(
		RuntimeDependencies{Data: DataDependencies{
			Config:      config.Default(),
			Paths:       meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore:   chats,
			NodeStore:   nodes,
			LocalNodeID: func() string { return "" },
		}},
		window, app.Settings().ThemeVariant(), busmsg.ConnectionStatus{}, fyneupdate.SelfUpdate{},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))

	fynetest.Tap(chatsTabParts(view.rightStack.Objects[0]).header.infoButton)

	if got := len(overviewFind[*nodeOverview](window.Canvas().Overlays().Top())); got != 1 {
		t.Fatalf("expected the node overview, got %d", got)
	}
}

func TestChatsTabHighlightFollowsMoves(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	list, _ := h.lists(t)
	h.window.Canvas().Focus(list)
	highlighted := list.highlightedKey
	if highlighted != "channel:0" {
		t.Fatalf("expected Alpha to be highlighted, got %q", highlighted)
	}

	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")

	if list.highlightedKey != "channel:1" {
		t.Fatalf("expected the highlight to follow Alpha, got %q", list.highlightedKey)
	}
}

func TestChatsTabRedrawsTimesWhenShownAndOnNewDays(t *testing.T) {
	ticks := make(chan time.Time)
	h := newDayTestTab(t, ticks)
	row := h.chatRow(t, "Peer")
	fresh := func() bool { return row.at.Text != "stale" }

	row.at.SetText("stale")
	h.tab.Hide()
	h.tab.Show()
	h.tab.(*chatsTabWidget).OnShow()
	if !fresh() {
		t.Fatalf("expected the times to be redrawn when the tab is shown")
	}

	row.at.SetText("stale")
	ticks <- time.Now().AddDate(0, 0, 1)
	h.ui.waitFor(t, fresh)
}

func newDayTestTab(t *testing.T, ticks <-chan time.Time) *closeTestTab {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	h := &closeTestTab{ui: useQueuedUI(t), store: domain.NewChatStore()}
	h.store.Load(
		[]domain.Chat{{Key: "dm:!0000002a", Title: "Peer", Type: domain.ChatTypeDM}},
		map[string][]domain.ChatMessage{"dm:!0000002a": {{
			ChatKey: "dm:!0000002a", DeviceMessageID: "1", Direction: domain.MessageDirectionIn, Body: "hi", At: time.Now(),
		}}},
	)
	drainChatChanges(h.store)
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.tab = newChatsTab(chatsTabOptions{Window: h.window, Store: h.store, DayTicks: ticks})
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	h.ui.run()

	return h
}

func TestChatsTabStartsWithoutChats(t *testing.T) {
	ui := useQueuedUI(t)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	tab := newChatsTab(chatsTabOptions{Window: window, Store: domain.NewChatStore()})
	window.SetContent(tab)
	ui.run()
	h := &closeTestTab{tab: tab}

	if hint := h.parts().hint; !hint.Visible() || hint.kind != chatEmptyNoChats || h.composerShown() {
		t.Fatalf("expected the hint without a composer")
	}
}

func TestChatsTabCloseChatFromTheMenuDropsTheReply(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.parts().replyToDeviceMessageID = "1"
	h.parts().refreshReplyIndicator()

	h.openMoreMenu()
	h.tapMenuItem(t, "Close chat")
	if h.parts().replyToDeviceMessageID != "" || h.replyShown() {
		t.Fatalf("expected closing to drop the reply")
	}
	h.tapChat(t, "Alpha")

	if h.parts().replyToDeviceMessageID != "" || h.replyShown() {
		t.Fatalf("expected no reply in the reopened chat")
	}
}

func TestChatsTabListKeepsTheFocusWhenTheChatCloses(t *testing.T) {
	for _, how := range []string{"Escape", "menu"} {
		t.Run(how, func(t *testing.T) {
			h := newCloseTestTab(t, nil)
			list, _ := h.lists(t)
			h.window.Canvas().Focus(list)

			if how == "Escape" {
				h.press(fyne.KeyEscape)
			} else {
				h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})
				h.tapMenuItem(t, "Close chat")
			}

			if h.focusedOn() != fyne.Focusable(list) {
				t.Fatalf("expected the list to keep the focus, got %T", h.focusedOn())
			}
		})
	}
}

// Tab goes through the list, the header, the messages and the composer. The
// composer stays the last child, so that its growth lays out the messages.
func TestChatsTabOrder(t *testing.T) {
	h := newCloseTestTab(t, nil)
	p := h.parts()
	list, messages := h.lists(t)
	h.entry.SetText("x")
	h.window.Canvas().Focus(list)

	var order []string
	for range 6 {
		h.window.Canvas().FocusNext()
		switch focused := h.focusedOn(); focused {
		case fyne.Focusable(messages):
			order = append(order, "messages")
		case fyne.Focusable(h.entry):
			order = append(order, "composer")
		case fyne.Focusable(p.header.moreButton):
			order = append(order, "header")
		}
	}

	if !slices.Equal(order[:3], []string{"header", "messages", "composer"}) {
		t.Fatalf("unexpected order: %v", order)
	}
	if last := p.right.Objects[len(p.right.Objects)-1]; last != fyne.CanvasObject(p.composerBox) {
		t.Fatalf("expected the composer to be the last child, got %T", last)
	}
}

func TestChatsTabTooltipsAreAboveTheContent(t *testing.T) {
	h := newCloseTestTab(t, nil)
	content := h.tab.(*chatsTabWidget).content
	if _, ok := content.Objects[0].(*chatSplit); !ok {
		t.Fatalf("expected the content first, got %T", content.Objects[0])
	}

	h.window.Canvas().Focus(h.parts().header.moreButton)

	shown := slices.ContainsFunc(content.Objects[1:], func(layer fyne.CanvasObject) bool {
		return len(layer.(*fyne.Container).Objects) > 0
	})
	if !shown {
		t.Fatalf("expected the tooltip in a layer above the content")
	}
}

func TestChatsTabRemovedChannelNoticeReachesTheEdges(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})

	h.removeAlpha(t)

	if h.parts().composerArea.Visible() {
		t.Fatalf("expected no room for the composer")
	}
}
