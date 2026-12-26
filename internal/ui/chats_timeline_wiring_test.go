package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

// timers holds back what the tab does later, until run.
type timers struct{ waiting []func() }

func holdTimers(h *movesTestTab) *timers {
	held := &timers{}
	h.parts().after = func(_ time.Duration, done func()) func() {
		held.waiting = append(held.waiting, done)

		return func() {}
	}

	return held
}

func (x *timers) run() {
	due := x.waiting
	x.waiting = nil
	for _, done := range due {
		done()
	}
}

// fillHistory gives the open chat more than fits the view.
func (h *movesTestTab) fillHistory(t *testing.T) {
	t.Helper()
	now := time.Now()
	for i := range 30 {
		id := fmt.Sprintf("old-%d", i)
		h.store.AppendMessage(incomingMessage("channel:0", id, id, now.Add(time.Duration(i)*time.Millisecond)))
	}
	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, "old-29") })
	fynetest.LaidOutObjects(h.tab)
}

func (h *movesTestTab) add(t *testing.T, message domain.ChatMessage) {
	t.Helper()
	message.ChatRevision = h.store.Snapshot(0).Revision
	h.store.AppendMessage(message)
	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, message.Body) })
}

// scrollUp turns the wheel away from the end.
func (h *movesTestTab) scrollUp(t *testing.T) {
	t.Helper()
	timelineOf(h.tab).wheel.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, 200)})
	if timelineOf(h.tab).AtEnd() {
		t.Fatal("expected to be scrolled up")
	}
}

// place is the message which is read and how far down it the view starts.
func (h *movesTestTab) place() (chatRowKey, float32) {
	timeline := timelineOf(h.tab)
	i := timeline.rowAt(timeline.scroll.Offset.Y)

	return timeline.messages[i].Key, timeline.scroll.Offset.Y - timeline.tops[i]
}

func TestChatsTabMarksReadOnlyWhatCanBeSeen(t *testing.T) {
	tests := []struct {
		name string
		// hide takes the chat out of sight, show brings it back.
		hide, show func(t *testing.T, h *movesTestTab, spy *lifecycleSpy, held *timers)
	}{
		{
			name: "hidden tab",
			hide: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { h.tab.Hide() },
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) {
				h.tab.Show()
				h.tab.(*chatsTabWidget).OnShow()
			},
		},
		{
			name: "inactive window",
			hide: func(_ *testing.T, _ *movesTestTab, spy *lifecycleSpy, _ *timers) { spy.onExitedForeground() },
			show: func(_ *testing.T, h *movesTestTab, spy *lifecycleSpy, _ *timers) {
				spy.onEnteredForeground()
				h.ui.run()
			},
		},
		{
			name: "scrolled up",
			hide: func(t *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { h.scrollUp(t) },
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) {
				timelineOf(h.tab).wheel.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, -1e6)})
			},
		},
		{
			name: "scrolled up, taller window",
			hide: func(t *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { h.scrollUp(t) },
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) {
				h.window.Resize(fyne.NewSize(900, 4000))
			},
		},
		{
			name: "dialog of another part",
			hide: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) {
				widget.ShowModalPopUp(widget.NewLabel("dialog"), h.window.Canvas())
			},
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, held *timers) {
				held.run()
				if !h.unread(h.t, "Alpha") {
					h.t.Fatal("expected to stay unread behind the dialog")
				}
				h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())
				held.run()
			},
		},
		{
			name: "message menu",
			hide: func(t *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { rightClickMessage(t, h.tab, "old-29") },
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { h.press(fyne.KeyEscape) },
		},
		{
			name: "reaction picker",
			hide: func(t *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) {
				rightClickMessage(t, h.tab, "old-29")
				h.tapMenuItem(t, "Add reaction")
			},
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { h.press(fyne.KeyEscape) },
		},
		{
			name: "packet details",
			hide: func(t *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) {
				rightClickMessage(t, h.tab, "old-29")
				h.tapMenuItem(t, "Packet details")
			},
			show: func(_ *testing.T, h *movesTestTab, _ *lifecycleSpy, _ *timers) { h.press(fyne.KeyEscape) },
		},
	}
	check := func(name string, sameSecond bool, hide, show func(*testing.T, *movesTestTab, *lifecycleSpy, *timers)) {
		t.Run(fmt.Sprintf("%s, same second %v", name, sameSecond), func(t *testing.T) {
			spy := &lifecycleSpy{}
			activity := newWindowActivity(&lifecycleAppSpy{lifecycle: spy}, false)
			h := newMovesTestTab(t, movesTabOptions{activity: activity})
			h.t = t
			h.fillHistory(t)
			held := holdTimers(h)
			hide(t, h, spy, held)

			at := time.Now().Add(time.Hour)
			if sameSecond {
				at = h.parts().messages[len(h.parts().messages)-1].Message.At
			}
			h.add(t, incomingMessage("channel:0", "news", "news", at))
			if !h.parts().unreadByKey["channel:0"] {
				t.Fatal("expected the new message to be unread")
			}
			// Only what covers the chat needs to be looked after.
			if waits := len(held.waiting) > 0; waits != (name == "dialog of another part" ||
				name == "message menu" || name == "reaction picker" || name == "packet details") {
				t.Fatalf("unexpected timer: %v", waits)
			}

			show(t, h, spy, held)

			if h.unread(t, "Alpha") {
				t.Fatal("expected the message to be read once it can be seen")
			}
		})
	}
	for _, tc := range tests {
		check(tc.name, false, tc.hide, tc.show)
		check(tc.name, true, tc.hide, tc.show)
	}
}

// A picker or details which close tell the tab, which does not wait then.
func TestChatsTabReadsAtOnceWhenAPopUpCloses(t *testing.T) {
	for _, entry := range []string{"Add reaction", "Packet details", "Reply"} {
		t.Run(entry, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			holdTimers(h)
			rightClickMessage(t, h.tab, "in alpha")
			if entry != "Reply" {
				h.tapMenuItem(t, entry)
			}
			h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))
			if !h.unread(t, "Alpha") {
				t.Fatal("expected the new message to be unread")
			}

			if entry == "Reply" {
				h.tapMenuItem(t, entry)
			} else {
				h.press(fyne.KeyEscape)
			}

			if h.unread(t, "Alpha") {
				t.Fatal("expected the message to be read")
			}
		})
	}
}

// Pointer and keys in the timeline tell that a dialog of others is gone.
func TestChatsTabReadsOnAPointerMove(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	holdTimers(h)
	dialog := widget.NewModalPopUp(widget.NewLabel("dialog"), h.window.Canvas())
	dialog.Show()
	h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))
	dialog.Hide()

	timelineOf(h.tab).MouseMoved(&desktop.MouseEvent{})

	if h.unread(t, "Alpha") {
		t.Fatal("expected the message to be read")
	}
}

func TestChatsTabReadsTheEndOfATallMessage(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})

	h.add(t, incomingMessage("channel:0", "tall", strings.Repeat("a long line of words\n", 80), time.Now().Add(time.Hour)))

	if h.unread(t, "Alpha") || !timelineOf(h.tab).AtEnd() {
		t.Fatal("expected a message taller than the view to count once its end is in view")
	}
}

func TestChatsTabKeepsThePlaceExceptForOwnMessages(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.fillHistory(t)
	if !timelineOf(h.tab).AtEnd() {
		t.Fatal("expected a chat to be opened at its end")
	}
	h.scrollUp(t)
	key, delta := h.place()
	stays := func(after string) {
		t.Helper()
		if gotKey, gotDelta := h.place(); gotKey != key || gotDelta != delta {
			t.Fatalf("after %s: expected %q %v, got %q %v", after, key, delta, gotKey, gotDelta)
		}
	}

	h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))
	stays("a new message")
	h.entry.SetText("one\ntwo\nthree\nfour")
	stays("the composer grew")
	h.parts().openChatNotice("something")
	stays("a notice")
	h.window.Resize(fyne.NewSize(900, 500))
	stays("a lower window")
	h.swap()
	h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "channel:1" })
	stays("the channel moved")

	h.send(t, "hello")
	h.add(t, domain.ChatMessage{
		ChatKey: "channel:1", DeviceMessageID: "sent", Direction: domain.MessageDirectionOut,
		Body: "hello", At: time.Now().Add(2 * time.Hour),
	})
	if !timelineOf(h.tab).AtEnd() {
		t.Fatal("expected an own message to bring the end")
	}

	// The same packet IDs as in Alpha, which must not make it keep a place there.
	for i := range 60 {
		id := fmt.Sprintf("old-%d", i)
		message := incomingMessage("channel:0", id, id, time.Now().Add(time.Duration(i)*time.Millisecond))
		message.ChatRevision = h.store.Snapshot(0).Revision
		h.store.AppendMessage(message)
	}
	h.ui.waitFor(t, func() bool { return len(h.parts().shown.Messages("channel:0")) == 61 })
	h.scrollUp(t)
	h.tapChat(t, "Beta")
	if !timelineOf(h.tab).AtEnd() {
		t.Fatal("expected another chat to be opened at its end")
	}
}

func TestChatsTabQuoteJump(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	reply := incomingMessage("channel:0", "r1", "answer", time.Now().Add(time.Hour))
	reply.ReplyToDeviceMessageID = "1"
	lost := incomingMessage("channel:0", "r2", "orphan", time.Now().Add(2*time.Hour))
	lost.ReplyToDeviceMessageID = "gone"
	h.fillHistory(t)
	h.add(t, reply)
	h.add(t, lost)
	timeline := timelineOf(h.tab)
	offset := timeline.scroll.Offset.Y
	click := func(body string) {
		position := messagePoint(t, h.tab, body, chatRowQuote)
		timeline.Tapped(&fyne.PointEvent{Position: position, AbsolutePosition: position})
		timeline.MouseOut()
	}

	click("orphan")
	if timeline.scroll.Offset.Y != offset {
		t.Fatal("expected a deleted original not to be jumped to")
	}
	keyboardMenu(t, h.tab, "orphan")
	for _, object := range fynetest.LaidOutObjects(h.window.Canvas().Overlays().Top()) {
		if item := menuItemOf(object); item != nil && item.Label == "Show original" && !item.Disabled {
			t.Fatal("expected Show original to be disabled")
		}
	}
	h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())

	click("answer")
	if shownMessage(t, h.tab, "in alpha").state.Highlighted != true {
		t.Fatal("expected the original to be shown and marked")
	}

	timeline.ScrollToEnd()
	keyboardMenu(t, h.tab, "answer")
	h.tapMenuItem(t, "Show original")
	shownMessage(t, h.tab, "in alpha")
}

func TestChatsTabReplyShortcutTarget(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.fillHistory(t)
	timeline := timelineOf(h.tab)
	point := func(body string) {
		timeline.MouseMoved(&desktop.MouseEvent{
			PointEvent: fyne.PointEvent{Position: messagePoint(t, h.tab, body, chatRowBubble)},
		})
	}
	target := func(want string) {
		t.Helper()
		h.replyShortcut(t)
		if got, ok := h.parts().messageByPacket(h.parts().replyToDeviceMessageID); !ok || got.Message.Body != want {
			t.Fatalf("expected a reply to %q, got %q", want, got.Message.Body)
		}
		h.parts().clearReplyTarget()
	}

	target("old-29")
	point("old-27")
	target("old-27")

	// The wheel brings another message under the pointer.
	before, _ := timeline.ReplyTarget()
	timeline.wheel.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, 150)})
	after, ok := timeline.ReplyTarget()
	if !ok || after.Key == before.Key {
		t.Fatalf("expected another message under the pointer, got %v", ok)
	}
	target(after.Message.Body)

	h.swap()
	h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "channel:1" })
	moved, ok := timeline.ReplyTarget()
	if !ok || moved.Message.ChatKey != "channel:1" {
		t.Fatalf("expected the target in the new slot, got %q", moved.Message.ChatKey)
	}
	target(moved.Message.Body)

	// With the composer focused.
	h.window.Canvas().Focus(h.entry)
	timeline.MouseOut()
	h.entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})
	if h.parts().replyToDeviceMessageID != "old-29" {
		t.Fatalf("expected the latest message, got %q", h.parts().replyToDeviceMessageID)
	}

	h.parts().clearReplyTarget()
	h.tab.Hide()
	h.replyShortcut(t)
	if h.parts().replyToDeviceMessageID != "" {
		t.Fatal("expected no reply from another tab")
	}
}

func TestChatsTabEscapeFromTheTimeline(t *testing.T) {
	for _, from := range []string{"timeline", "jump button"} {
		t.Run(from, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.fillHistory(t)
			h.replyTo(t, "old-29")
			h.scrollUp(t)
			timeline := timelineOf(h.tab)
			target := fyne.Focusable(timeline)
			if from == "jump button" {
				target = timeline.jumpLatest
			}
			h.window.Canvas().Focus(target)

			h.down(fyne.KeyEscape)
			h.repeat(fyne.KeyEscape)

			if h.replyShown() {
				t.Fatal("expected the reply to be cancelled first")
			}
			h.assertOpen(t)

			h.press(fyne.KeyEscape)
			h.assertClosed(t)
		})
	}
}

func TestChatsTabMessageActionsKeepTheFocus(t *testing.T) {
	var opened []string
	var window fyne.Window
	h := newMovesTestTab(t, movesTabOptions{
		nodeInfo: func(nodeID string) {
			opened = append(opened, nodeID)
			widget.ShowModalPopUp(widget.NewLabel("overview"), window.Canvas())
		},
	})
	window = h.window
	message := incomingMessage("channel:0", "from", " exact\ttext ", time.Now().Add(time.Hour))
	message.MetaJSON = `{"from":"!00000009"}`
	h.add(t, message)
	timeline := timelineOf(h.tab)
	closeTop := func() {
		h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())
	}
	key := func() {
		h.window.Canvas().Focus(timeline)
		h.press(fyne.KeyEnd)
		h.press(fyne.KeyReturn)
		if h.window.Canvas().Overlays().Top() == nil {
			t.Fatal("expected the menu")
		}
	}

	key()
	h.press(fyne.KeyEscape)
	if h.focusedOn() != fyne.Focusable(timeline) || h.window.Canvas().Overlays().Top() != nil {
		t.Fatalf("after the menu: got %T", h.focusedOn())
	}

	key()
	h.tapMenuItem(t, "Copy text")
	if got := fyne.CurrentApp().Clipboard().Content(); got != " exact\ttext " {
		t.Fatalf("expected the exact body, got %q", got)
	}

	for _, entry := range []string{"Add reaction", "Packet details"} {
		key()
		h.tapMenuItem(t, entry)
		if h.focusedOn() == fyne.Focusable(timeline) || h.focusedOn() == nil {
			t.Fatalf("%s: expected the pop-up to take the focus, got %T", entry, h.focusedOn())
		}
		h.press(fyne.KeyEscape)
		if h.window.Canvas().Overlays().Top() != nil || h.focusedOn() != fyne.Focusable(timeline) {
			t.Fatalf("%s: expected the focus back, got %T", entry, h.focusedOn())
		}
		h.assertOpen(t)
	}

	key()
	h.tapMenuItem(t, "Sender's node info")
	if !slices.Equal(opened, []string{"!00000009"}) {
		t.Fatalf("expected the overview of the sender, got %v", opened)
	}
	closeTop()
	if h.focusedOn() != fyne.Focusable(timeline) {
		t.Fatalf("after the overview: got %T", h.focusedOn())
	}

	// The name of the sender opens it too.
	position := messagePoint(t, h.tab, "exact", chatRowSender)
	timeline.Tapped(&fyne.PointEvent{Position: position, AbsolutePosition: position})
	if len(opened) != 2 {
		t.Fatalf("expected the name to open the overview, got %v", opened)
	}
}

func TestChatsTabClosesPopUpsWithTheirChat(t *testing.T) {
	tests := []struct {
		name  string
		leave func(*testing.T, *movesTestTab)
		stays bool
	}{
		{name: "another chat", leave: func(t *testing.T, h *movesTestTab) { h.parts().openRequestedChat("channel:1") }},
		{name: "closed", leave: func(_ *testing.T, h *movesTestTab) { h.parts().closeChat() }},
		{name: "removed", leave: func(t *testing.T, h *movesTestTab) { h.removeAlpha(t) }},
		{name: "tab hidden", leave: func(_ *testing.T, h *movesTestTab) { h.tab.Hide() }},
		{name: "moved", stays: true, leave: func(t *testing.T, h *movesTestTab) {
			h.swap()
			h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "channel:1" })
		}},
		{name: "new message", stays: true, leave: func(t *testing.T, h *movesTestTab) {
			h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))
		}},
	}
	for _, entry := range []string{"Add reaction", "Packet details"} {
		for _, tc := range tests {
			t.Run(entry+" "+tc.name, func(t *testing.T) {
				h := newMovesTestTab(t, movesTabOptions{})
				rightClickMessage(t, h.tab, "in alpha")
				h.tapMenuItem(t, entry)
				if h.window.Canvas().Overlays().Top() == nil {
					t.Fatal("expected a pop-up")
				}

				tc.leave(t, h)

				if open := h.window.Canvas().Overlays().Top() != nil; open != tc.stays {
					t.Fatalf("expected the pop-up open %v, got %v", tc.stays, open)
				}
			})
		}
	}
}

func TestChatsTabRemovedChannelKeepsItsHistoryActions(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.removeAlpha(t)

	rightClickMessage(t, h.tab, "in alpha")
	enabled := map[string]bool{}
	for _, object := range fynetest.LaidOutObjects(h.window.Canvas().Overlays().Top()) {
		if item := menuItemOf(object); item != nil {
			enabled[item.Label] = !item.Disabled
		}
	}
	if enabled["Reply"] || enabled["Add reaction"] || !enabled["Copy text"] || !enabled["Packet details"] {
		t.Fatalf("unexpected menu: %v", enabled)
	}
	h.tapMenuItem(t, "Packet details")
	if h.window.Canvas().Overlays().Top() == nil {
		t.Fatal("expected the details of a removed channel to stay open")
	}
}

func TestChatsTabRowsFollowTheSenders(t *testing.T) {
	known := false
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	name := "Ann"
	h := newMovesTestTab(t, movesTabOptions{
		messageBus: messageBus,
		nodeName:   func(string) string { return name },
		nodeKnown:  func(string) bool { return known },
		nodeInfo:   func(string) {},
	})
	message := incomingMessage("channel:0", "from", "signed", time.Now().Add(time.Hour))
	message.MetaJSON = `{"from":"!00000009"}`
	h.add(t, message)
	nodesChanged := func() {
		publishNodeStoreChanged(messageBus, 200)
		h.ui.run()
	}
	if shownMessage(t, h.tab, "signed").data.Actions.NodeInfo {
		t.Fatal("expected no node info for an unknown sender")
	}

	known = true
	h.ui.waitFor(t, func() bool {
		nodesChanged()

		return shownMessage(t, h.tab, "signed").data.Actions.NodeInfo
	})
	name = "Bob"
	h.ui.waitFor(t, func() bool {
		nodesChanged()

		return shownMessage(t, h.tab, "signed").data.SenderName == "Bob"
	})
}

func TestChatsTabTimelineWhenTheTabIsLeftAndShown(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.fillHistory(t)
	timeline := timelineOf(h.tab)
	message := incomingMessage("channel:0", "hops", "hops", time.Now().Add(time.Hour))
	message.MetaJSON = `{"from":"!00000009","hops":2}`
	h.add(t, message)
	tooltips := h.tab.(*chatsTabWidget).content.Objects[1]
	timeline.MouseMoved(&desktop.MouseEvent{
		PointEvent: fyne.PointEvent{Position: messagePoint(t, h.tab, "hops", chatRowIndicator)},
	})
	if !strings.Contains(tooltipText(tooltips), "Hops: 2") {
		t.Fatal("expected a tooltip")
	}

	h.tab.Hide()

	if got := tooltipText(tooltips); got != "" {
		t.Fatalf("expected the tooltip to go with the tab, got %q", got)
	}

	h.tab.Show()
	h.tab.(*chatsTabWidget).OnShow()
	h.window.Canvas().Focus(timeline)
	h.press(fyne.KeyEnd)
	h.press(fyne.KeyReturn)
	if h.window.Canvas().Overlays().Top() == nil {
		t.Fatal("expected the keys to work again")
	}
}

func TestChatsTabNoRowTooltipUnderAPopup(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	timeline := timelineOf(h.tab)
	tooltips := h.tab.(*chatsTabWidget).content.Objects[1]
	at := func(area chatRowArea) fyne.Position { return messagePoint(t, h.tab, "in alpha", area) }
	move := func(to fyne.Position) {
		timeline.MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: to}})
	}
	expect := func(step string, shown bool) {
		t.Helper()
		if got := tooltipText(tooltips); (got != "") != shown {
			t.Fatalf("%s: tooltip %q", step, got)
		}
	}

	move(at(chatRowBubble))
	react := at(chatRowReact)
	move(react)
	expect("hover", true)
	timeline.MouseDown(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: react}, Button: desktop.MouseButtonPrimary})
	timeline.Tapped(&fyne.PointEvent{Position: react})
	if h.parts().popup == nil {
		t.Fatal("expected the picker")
	}
	expect("opened by pointer", false)
	move(react.AddXY(1, 0))
	expect("pointer moved under the picker", false)

	h.parts().closePopup()
	move(react)
	expect("closed", true)

	// Whatever opens a pop-up, the tooltip goes with no help from a key or click.
	h.parts().openPopup(shownMessage(t, h.tab, "in alpha").data, func(_ fyne.Canvas, closed func()) func() {
		return closed
	})
	expect("opened by code", false)
	h.parts().closePopup()

	// The pointer rests where it is while the keys open the menu.
	h.window.Canvas().Focus(timeline)
	h.press(fyne.KeyEnd)
	move(react)
	expect("hover again", true)
	h.press(fyne.KeyReturn)
	if h.parts().popup == nil {
		t.Fatal("expected the menu")
	}
	expect("opened by key", false)
	move(react.AddXY(1, 0))
	expect("pointer moved under the menu", false)

	// An item of the menu closes it too.
	h.press(fyne.KeyDown)
	h.press(fyne.KeyReturn)
	if h.window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected the menu to be gone")
	}
	move(react)
	expect("after an item was chosen by key", true)

	h.parts().replyToDeviceMessageID = ""
	rightClickMessage(t, h.tab, "in alpha")
	tapMenuItem(t, h.window.Canvas().Overlays().Top())
	if h.parts().replyToDeviceMessageID == "" || h.window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected Reply to be chosen and the menu gone")
	}
	move(at(chatRowReact))
	expect("after an item was clicked", true)
}

// tapMenuItem clicks the first item, which goes by the menu's own way of
// choosing and closing.
func tapMenuItem(t *testing.T, menu fyne.CanvasObject) {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(menu) {
		if item, ok := object.(fyne.Tappable); ok && fmt.Sprintf("%T", object) == "*ui.popupMenuRow" {
			item.Tapped(&fyne.PointEvent{})

			return
		}
	}
	t.Fatal("no menu item")
}

func TestChatsTabStatusOpensThePacketDetails(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	message := incomingMessage("channel:0", "own", "mine", time.Now().Add(time.Hour))
	message.Direction, message.Status = domain.MessageDirectionOut, domain.MessageStatusAcked
	h.add(t, message)
	timeline := timelineOf(h.tab)
	at := messagePoint(t, h.tab, "mine", chatRowStatus)
	tooltips := h.tab.(*chatsTabWidget).content.Objects[1]

	timeline.MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: at}})
	if timeline.Cursor() != desktop.PointerCursor || tooltipText(tooltips) == "" {
		t.Fatalf("expected a clickable status with its tooltip, got %q", tooltipText(tooltips))
	}
	timeline.MouseDown(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: at}, Button: desktop.MouseButtonPrimary})
	timeline.Tapped(&fyne.PointEvent{Position: at})

	overlay := h.window.Canvas().Overlays().Top()
	if h.parts().popup == nil || overlay == nil {
		t.Fatal("expected the packet details")
	}
	found := false
	for _, object := range fynetest.LaidOutObjects(overlay) {
		if text, ok := object.(*themedText); ok && text.Text == chatMessageDetailsTitle {
			found = true
		}
	}
	if !found {
		t.Fatal("expected the packet details")
	}
}
