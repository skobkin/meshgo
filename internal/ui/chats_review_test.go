package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

func outgoingMessage(id, body string, at time.Time) domain.ChatMessage {
	return domain.ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: id, Direction: domain.MessageDirectionOut, Body: body, At: at,
	}
}

// Only the own message brings the end, not whatever arrives first.
func TestChatsTabScrollsToTheSentMessageOnly(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "sent"},
		{name: "failed", err: errors.New("boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.fillHistory(t)
			// An own message from before must not count as the one sent.
			h.add(t, outgoingMessage("earlier", "earlier", time.Now()))
			h.sendErr = tc.err
			h.send(t, "hello")
			h.scrollUp(t)
			key, delta := h.place()
			if tc.err != nil {
				h.ui.waitFor(t, func() bool { return !h.parts().isSending })
			}

			h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))

			if gotKey, gotDelta := h.place(); gotKey != key || gotDelta != delta {
				t.Fatalf("expected to stay at %q %v, got %q %v", key, delta, gotKey, gotDelta)
			}
			// After a failure no own message is awaited any more.
			h.add(t, outgoingMessage("own", "hello", time.Now().Add(2*time.Hour)))
			if got := timelineOf(h.tab).AtEnd(); got != (tc.err == nil) {
				t.Fatalf("expected the end %v, got %v", tc.err == nil, got)
			}
		})
	}
}

// The message can be stored after the user has gone to another chat. Back in the
// first one, nothing may take the user to the end later.
func TestChatsTabForgetsTheSentMessageWithItsChat(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.fillHistory(t)
	h.send(t, "hello")
	h.ui.waitFor(t, func() bool { return !h.parts().isSending })
	h.tapChat(t, "Beta")
	h.store.AppendMessage(outgoingMessage("own", "hello", time.Now().Add(time.Hour)))
	h.ui.waitFor(t, func() bool { return h.previewShown("You · hello") })
	h.tapChat(t, "Alpha")
	h.scrollUp(t)
	key, delta := h.place()

	h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(2*time.Hour)))

	if gotKey, gotDelta := h.place(); gotKey != key || gotDelta != delta {
		t.Fatalf("expected to stay at %q %v, got %q %v", key, delta, gotKey, gotDelta)
	}
}

func TestChatsTabDaySeparatorsFollowMidnight(t *testing.T) {
	ticks := make(chan time.Time)
	h := newDayTestTab(t, ticks)
	timeline := timelineOf(h.tab)
	now := time.Now()
	timeline.now = func() time.Time { return now.AddDate(0, 0, 1) }

	ticks <- now.AddDate(0, 0, 1)

	h.ui.waitFor(t, func() bool { return timeline.usedDays == 1 && timeline.days[0].Text == "Yesterday" })
}

// The pop-up closes with the tab, which must not count as a look at the chat.
func TestChatsTabHidingDoesNotReadTheChat(t *testing.T) {
	for _, entry := range []string{"Add reaction", "Packet details"} {
		t.Run(entry, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			holdTimers(h)
			rightClickMessage(t, h.tab, "in alpha")
			h.tapMenuItem(t, entry)
			h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))

			h.tab.Hide()

			if !h.parts().unreadByKey["channel:0"] {
				t.Fatal("expected the message to stay unread")
			}
		})
	}
}

// menuActions are the items of the open message menu.
func menuActions(t *testing.T, h *movesTestTab) map[string]*fyne.MenuItem {
	t.Helper()
	top := h.window.Canvas().Overlays().Top()
	if top == nil {
		t.Fatal("expected a menu")
	}
	items := map[string]*fyne.MenuItem{}
	walkRenderedObjects(top, func(object fyne.CanvasObject) {
		if item := menuItemOf(object); item != nil {
			items[item.Label] = item
		}
	})
	if len(items) == 0 {
		t.Fatal("expected a menu")
	}

	return items
}

func TestChatsTabClosesTheMessageMenuWithItsChat(t *testing.T) {
	tests := []struct {
		name  string
		leave func(*testing.T, *movesTestTab)
		stays bool
	}{
		{name: "another chat", leave: func(_ *testing.T, h *movesTestTab) { h.parts().openRequestedChat("channel:1") }},
		{name: "closed", leave: func(_ *testing.T, h *movesTestTab) { h.parts().closeChat() }},
		{name: "removed", leave: func(t *testing.T, h *movesTestTab) { h.removeAlpha(t) }},
		{name: "tab hidden", leave: func(_ *testing.T, h *movesTestTab) { h.tab.Hide() }},
		{name: "new message", stays: true, leave: func(t *testing.T, h *movesTestTab) {
			h.add(t, incomingMessage("channel:0", "news", "news", time.Now().Add(time.Hour)))
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			rightClickMessage(t, h.tab, "in alpha")
			menuActions(t, h)

			tc.leave(t, h)

			if open := h.window.Canvas().Overlays().Top() != nil; open != tc.stays {
				t.Fatalf("expected the menu open %v, got %v", tc.stays, open)
			}
		})
	}
}

// A handler which is still around after the chat was left does nothing.
func TestChatsTabMessageMenuChecksTheChat(t *testing.T) {
	for _, label := range []string{"Reply", "Add reaction", "Copy text", "Packet details", "Show original", "Sender's node info"} {
		t.Run(label, func(t *testing.T) {
			opened := 0
			h := newMovesTestTab(t, movesTabOptions{
				nodeInfo: func(string) { opened++ }, nodeKnown: func(string) bool { return true },
			})
			reply := incomingMessage("channel:0", "r1", "answer", time.Now().Add(time.Hour))
			reply.ReplyToDeviceMessageID = "1"
			reply.MetaJSON = `{"from":"!0000000a"}`
			h.add(t, reply)
			fyne.CurrentApp().Clipboard().SetContent("untouched")
			// The mouse has the quote and the name for the last two.
			rightClickMessage(t, h.tab, "answer")
			_, byMouse := menuActions(t, h)[label]
			if want := label != "Show original" && label != "Sender's node info"; byMouse != want {
				t.Fatalf("expected %q in the menu of the mouse %v, got %v", label, want, byMouse)
			}
			h.parts().closePopup()
			keyboardMenu(t, h.tab, "answer")
			item := menuActions(t, h)[label]
			if item == nil || item.Disabled {
				t.Fatalf("expected %q to be offered", label)
			}
			h.parts().openRequestedChat("channel:1")

			item.Action()

			if h.window.Canvas().Overlays().Top() != nil || h.replyShown() || opened != 0 ||
				h.parts().replyToDeviceMessageID != "" || len(noticeTexts(h.tab)) != 0 ||
				fyne.CurrentApp().Clipboard().Content() != "untouched" ||
				timelineOf(h.tab).highlight != "" {
				t.Fatal("expected nothing to happen")
			}
		})
	}
}

func TestChatsTabAsksAgainForWhatCoversItOnlyOnce(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	held := holdTimers(h)
	dialog := widget.NewModalPopUp(widget.NewLabel("dialog"), h.window.Canvas())
	dialog.Show()

	h.parts().markOpenChatRead()
	if len(held.waiting) != 0 {
		t.Fatal("expected no re-check with nothing unread")
	}
	h.add(t, incomingMessage("channel:0", "a", "one", time.Now().Add(time.Hour)))
	h.add(t, incomingMessage("channel:0", "b", "two", time.Now().Add(2*time.Hour)))

	if len(held.waiting) != 1 {
		t.Fatalf("expected one re-check, got %d", len(held.waiting))
	}
}

func TestChatsTabRefusesAReplyToAnotherChat(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	other := h.store.Messages("channel:1")[0]

	h.parts().setReplyTarget(&other)

	if h.replyShown() {
		t.Fatal("expected no reply")
	}
	h.awaitNotice(t, "Reply unavailable for this message")
}

// Ctrl+R passes over a marked message which can't be replied to.
func TestChatsTabReplyShortcutSkipsWhatCannotBeRepliedTo(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.add(t, incomingMessage("channel:0", "", "no packet", time.Now().Add(time.Hour)))
	point := messagePoint(t, h.tab, "no packet", chatRowBubble)
	timelineOf(h.tab).MouseMoved(&desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: point}})

	h.replyShortcut(t)

	if got := h.parts().replyToDeviceMessageID; got != "1" || len(noticeTexts(h.tab)) != 0 {
		t.Fatalf("expected a reply to the latest one, got %q %v", got, noticeTexts(h.tab))
	}
}

func TestChatsTabEscapeClosesARemovedChannelWithAHiddenReply(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.replyTo(t, "in alpha")
	h.removeAlpha(t)

	h.parts().handleEscape()

	if !h.noChatShown() {
		t.Fatal("expected the chat to be closed")
	}
}

func TestChatsTabDetailsOfARemovedChannelSurviveARedraw(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.removeAlpha(t)
	rightClickMessage(t, h.tab, "in alpha")
	h.tapMenuItem(t, "Packet details")

	h.parts().drawOpenChat()

	if h.window.Canvas().Overlays().Top() == nil {
		t.Fatal("expected the details to stay")
	}
}

func TestChatsTabOpensOnePopUpAtATime(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	data := shownMessage(t, h.tab, "in alpha").data

	h.parts().openDetails(data, chatAnchor{}, false)
	h.parts().openDetails(data, chatAnchor{}, false)

	if got := len(h.window.Canvas().Overlays().List()); got != 1 {
		t.Fatalf("expected one pop-up, got %d", got)
	}
}

func TestChatsTabReplyStripFollowsARenamedSender(t *testing.T) {
	known := true
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	name := "Ann"
	h := newMovesTestTab(t, movesTabOptions{
		messageBus: messageBus,
		nodeName:   func(string) string { return name },
		nodeKnown:  func(string) bool { return known },
	})
	message := incomingMessage("channel:0", "from", "signed", time.Now().Add(time.Hour))
	message.MetaJSON = `{"from":"!00000009"}`
	h.add(t, message)
	h.replyTo(t, "signed")

	name = "Bea"
	publishNodeStoreChanged(messageBus, 200)

	h.ui.waitFor(t, func() bool {
		var drawn strings.Builder
		walkRenderedObjects(composerOf(h.tab).strip, func(object fyne.CanvasObject) {
			if text, ok := object.(*canvas.Text); ok {
				drawn.WriteString(text.Text + " ")
			}
		})

		return strings.Contains(drawn.String(), "Bea")
	})
}

// Neither the focus of a hidden timeline nor a press from before it had the
// focus again counts.
func TestChatTimelineTakesNoKeysWhileLeft(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 3))
	escaped := 0
	r.timeline.events.Escape = func() { escaped++ }
	key := &fyne.KeyEvent{Name: fyne.KeyEscape}
	press := func() {
		r.timeline.KeyDown(key)
		r.timeline.TypedKey(key)
	}

	r.timeline.Hide()
	// A hidden timeline may be given the focus back by a pop-up which closes.
	r.timeline.FocusGained()
	press()
	if escaped != 0 {
		t.Fatal("expected keys to be ignored while hidden")
	}

	r.timeline.Show()
	r.timeline.Leave()
	r.timeline.KeyDown(key)
	r.timeline.FocusGained()
	// The press was before it had the focus again.
	r.timeline.TypedKey(key)
	if escaped != 0 {
		t.Fatal("expected a press from before to be ignored")
	}
	press()
	if escaped != 1 {
		t.Fatalf("expected Escape, got %d", escaped)
	}
}
