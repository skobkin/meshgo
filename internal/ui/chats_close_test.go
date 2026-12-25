package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

const closeTestPlaceholder = "Type message (max 200 bytes)"

type closeTestTab struct {
	store    *domain.ChatStore
	window   fyne.Window
	tab      fyne.CanvasObject
	entry    *widget.Entry
	requests chan string
	selected []string
}

// newCloseTestTab builds the tab with two chats and opens "Alpha" the way a user
// does, by tapping its row.
func newCloseTestTab(t *testing.T, previousOnKey func(*fyne.KeyEvent)) *closeTestTab {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)

	now := time.Now()
	h := &closeTestTab{store: domain.NewChatStore(), requests: make(chan string)}
	h.store.Load(
		[]domain.Chat{
			{Key: "dm:!00000001", Title: "Alpha", Type: domain.ChatTypeDM, UpdatedAt: now},
			{Key: "ch:beta", Title: "Beta", Type: domain.ChatTypeChannel, UpdatedAt: now.Add(-time.Minute)},
		},
		map[string][]domain.ChatMessage{
			"dm:!00000001": {{
				ChatKey: "dm:!00000001", DeviceMessageID: "1", Direction: domain.MessageDirectionIn,
				Body: "hello", At: now,
			}},
		},
	)
	// The test driver runs fyne.Do on the calling goroutine, so a refresh for
	// the load above would run concurrently with the test.
	select {
	case <-h.store.Changes():
	default:
	}
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.window.Canvas().SetOnTypedKey(previousOnKey)
	h.tab = newChatsTab(
		h.window,
		h.store,
		sendTextFunc(func(string, string, radio.TextSendOptions) <-chan radio.SendResult {
			return make(chan radio.SendResult)
		}),
		nil, nil, nil, nil,
		"dm:!00000001", 0,
		h.requests,
		func(key string, _ uint64) { h.selected = append(h.selected, key) },
		nil, nil, nil,
		nil,
	)
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	h.entry = mustFindEntryByPlaceholder(t, h.tab, closeTestPlaceholder)
	// Tapping the already open row does nothing, so go through the other chat.
	h.tapChat(t, "Beta")
	h.tapChat(t, "Alpha")

	return h
}

func (h *closeTestTab) tapChat(t *testing.T, title string) {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(h.tab) {
		row, ok := object.(*chatRowItem)
		if ok && findLabelByPrefix(row, title) != nil {
			row.Tapped(&fyne.PointEvent{})

			return
		}
	}
	t.Fatalf("chat row %q not found", title)
}

// press delivers a key the way the desktop driver does.
func (h *closeTestTab) press(key fyne.KeyName) {
	c := h.window.Canvas()
	if focused := c.Focused(); focused != nil {
		focused.TypedKey(&fyne.KeyEvent{Name: key})
	} else if handler := c.OnTypedKey(); handler != nil {
		handler(&fyne.KeyEvent{Name: key})
	}
}

func (h *closeTestTab) lists(t *testing.T) (chatList, messageList *escList) {
	t.Helper()
	var found []*escList
	for _, object := range fynetest.LaidOutObjects(h.tab) {
		if list, ok := object.(*escList); ok {
			found = append(found, list)
		}
	}
	if len(found) != 2 {
		t.Fatalf("expected chat and message lists, got %d", len(found))
	}

	return found[0], found[1]
}

func (h *closeTestTab) assertOpen(t *testing.T) {
	t.Helper()
	if findLabelByPrefix(h.tab, "No chat selected") != nil {
		t.Fatalf("expected a chat to stay open")
	}
	if h.entry.Disabled() {
		t.Fatalf("expected composer to stay enabled")
	}
}

func (h *closeTestTab) assertClosed(t *testing.T) {
	t.Helper()
	if findLabelByPrefix(h.tab, "No chat selected") == nil {
		t.Fatalf("expected no chat to be selected")
	}
	_, messages := h.lists(t)
	if got := messages.Length(); got != 0 {
		t.Fatalf("expected empty message list, got %d items", got)
	}
	if !h.entry.Disabled() || !mustFindButtonByText(t, h.tab, "Send").Disabled() {
		t.Fatalf("expected composer to be disabled")
	}
	if focused := h.window.Canvas().Focused(); focused != nil {
		t.Fatalf("expected focus to be removed, got %T", focused)
	}
}

func TestChatsTabEscClosesChat(t *testing.T) {
	tests := []struct {
		name  string
		focus func(*testing.T, *closeTestTab)
	}{
		{name: "from entry", focus: func(*testing.T, *closeTestTab) {}},
		{name: "from chat list", focus: func(t *testing.T, h *closeTestTab) {
			chats, _ := h.lists(t)
			h.window.Canvas().Focus(chats)
		}},
		{name: "from message list", focus: func(t *testing.T, h *closeTestTab) {
			_, messages := h.lists(t)
			h.window.Canvas().Focus(messages)
		}},
		{name: "from canvas", focus: func(_ *testing.T, h *closeTestTab) {
			h.window.Canvas().Unfocus()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newCloseTestTab(t, nil)
			tc.focus(t, h)
			selections := len(h.selected)

			h.press(fyne.KeyEscape)

			h.assertClosed(t)
			if len(h.selected) != selections {
				t.Fatalf("closing must not change the saved selection: %v", h.selected)
			}
		})
	}
}

func TestChatsTabEscCancelsReplyFirst(t *testing.T) {
	h := newCloseTestTab(t, nil)
	for _, object := range fynetest.LaidOutObjects(h.tab) {
		if row, ok := object.(*chatMessageRowItem); ok {
			row.TappedSecondary(&fyne.PointEvent{})

			break
		}
	}
	// "Reply" is the first item of the message context menu.
	h.press(fyne.KeyDown)
	h.press(fyne.KeyReturn)
	reply := findLabelByPrefix(h.tab, "Replying to")
	if reply == nil {
		t.Fatalf("expected an active reply")
	}

	h.press(fyne.KeyEscape)

	if reply.Text != "" {
		t.Fatalf("expected reply to be cancelled, got %q", reply.Text)
	}
	h.assertOpen(t)

	h.press(fyne.KeyEscape)

	h.assertClosed(t)
}

func TestChatsTabClosedChatStaysClosedOnNewMessage(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.entry.SetText("draft")
	h.press(fyne.KeyEscape)

	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "dm:!00000001", DeviceMessageID: "2", Direction: domain.MessageDirectionIn,
		Body: "again", At: time.Now().Add(time.Second),
	})
	waitForCondition(t, func() bool { return findLabelByPrefix(h.tab, chatUnreadMarker(true)) != nil })

	fyne.DoAndWait(func() {
		h.assertClosed(t)
		if h.entry.Text != "draft" {
			t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
		}
	})
}

func TestChatsTabClosedChatCanBeReopened(t *testing.T) {
	t.Run("by tapping its row", func(t *testing.T) {
		h := newCloseTestTab(t, nil)
		h.entry.SetText("draft")
		h.press(fyne.KeyEscape)

		h.tapChat(t, "Alpha")

		h.assertOpen(t)
		if h.entry.Text != "draft" {
			t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
		}
		h.press(fyne.KeyEscape)
		h.assertClosed(t)
	})

	t.Run("by an open request", func(t *testing.T) {
		h := newCloseTestTab(t, nil)
		h.press(fyne.KeyEscape)

		h.requests <- "dm:!00000001"

		waitForCondition(t, func() bool { return findLabelByPrefix(h.tab, "No chat selected") == nil })
		fyne.DoAndWait(func() { h.assertOpen(t) })
	})
}

func TestChatsTabEscDropsPendingOpenRequest(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.requests <- "dm:!00000002"
	// The channel is unbuffered: this returns once the request above is handled.
	h.requests <- ""
	h.press(fyne.KeyEscape)

	h.store.UpsertChat(domain.Chat{Key: "dm:!00000002", Title: "Gamma", Type: domain.ChatTypeDM})
	waitForCondition(t, func() bool { return findLabelByPrefix(h.tab, "Gamma") != nil })

	fyne.DoAndWait(func() { h.assertClosed(t) })
}

func TestChatsTabSecondTapKeepsChatOpen(t *testing.T) {
	h := newCloseTestTab(t, nil)

	h.tapChat(t, "Alpha")

	h.assertOpen(t)
}

func TestChatsTabEscIgnored(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*closeTestTab)
	}{
		{name: "hidden tab", setup: func(h *closeTestTab) { h.tab.Hide() }},
		{name: "open overlay", setup: func(h *closeTestTab) {
			widget.NewModalPopUp(widget.NewLabel("dialog"), h.window.Canvas()).Show()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newCloseTestTab(t, nil)
			// Held from before the overlay opens: Fyne keeps focus per overlay.
			entry := h.window.Canvas().Focused()
			if entry == nil {
				t.Fatalf("expected the composer to be focused")
			}
			tc.setup(h)

			entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
			h.assertOpen(t)

			h.window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
			h.assertOpen(t)
		})
	}
}

func TestChatsTabKeepsPreviousCanvasKeyHandler(t *testing.T) {
	var got []fyne.KeyName
	h := newCloseTestTab(t, func(event *fyne.KeyEvent) { got = append(got, event.Name) })
	h.window.Canvas().Unfocus()

	h.press(fyne.KeyF1)
	h.assertOpen(t)
	h.press(fyne.KeyEscape)

	h.assertClosed(t)
	if len(got) != 2 {
		t.Fatalf("expected the previous handler to get every key, got %v", got)
	}
}

func TestChatsTabDeletedChatStillClearsDraft(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.entry.SetText("draft")

	h.store.DeleteChat("dm:!00000001")

	waitForCondition(t, func() bool { return h.entry.Text == "" })
}

func TestChatsTabReopenedThenDeletedChatClearsDraft(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.press(fyne.KeyEscape)
	h.tapChat(t, "Alpha")
	h.entry.SetText("draft")

	h.store.DeleteChat("dm:!00000001")

	waitForCondition(t, func() bool { return h.entry.Text == "" })
}
