package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

type closeTestTab struct {
	store    *domain.ChatStore
	ui       *uiQueue
	window   fyne.Window
	tab      fyne.CanvasObject
	entry    *chatComposerEntry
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
	ui := useQueuedUI(t)

	now := time.Now()
	h := &closeTestTab{store: domain.NewChatStore(), ui: ui, requests: make(chan string)}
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
	drainChatChanges(h.store)
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.window.Canvas().SetOnTypedKey(previousOnKey)
	h.tab = newChatsTab(chatsTabOptions{
		Window: h.window,
		Store:  h.store,
		Sender: sendTextFunc(func(string, string, radio.TextSendOptions) <-chan radio.SendResult {
			return make(chan radio.SendResult)
		}),
		SelectedKey:    "dm:!00000001",
		OpenRequests:   h.requests,
		OnChatSelected: func(key string, _ uint64) { h.selected = append(h.selected, key) },
	})
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	ui.run()
	h.entry = composerOf(h.tab).entry
	// Tapping the already open row does nothing, so go through the other chat.
	h.tapChat(t, "Beta")
	h.tapChat(t, "Alpha")

	return h
}

func (h *closeTestTab) tapChat(t *testing.T, title string) {
	t.Helper()
	h.chatRow(t, title).Tapped(&fyne.PointEvent{})
}

// press delivers a key the way the desktop driver does.
func (h *closeTestTab) press(key fyne.KeyName) {
	c := h.window.Canvas()
	if focused := c.Focused(); focused != nil {
		event := &fyne.KeyEvent{Name: key}
		keys, held := focused.(desktop.Keyable)
		if held {
			keys.KeyDown(event)
		}
		focused.TypedKey(event)
		if held {
			keys.KeyUp(event)
		}
	} else if handler := c.OnTypedKey(); handler != nil {
		handler(&fyne.KeyEvent{Name: key})
	}
}

func (h *closeTestTab) lists(t *testing.T) (chatList *chatListRows, messageList *chatTimeline) {
	t.Helper()
	parts := chatsTabParts(h.tab)

	return parts.list.rows, parts.timeline
}

func (h *closeTestTab) assertOpen(t *testing.T) {
	t.Helper()
	if h.noChatShown() || !h.composerShown() {
		t.Fatalf("expected a chat to stay open")
	}
	if h.entry.Disabled() {
		t.Fatalf("expected composer to stay enabled")
	}
}

func (h *closeTestTab) assertClosed(t *testing.T) {
	t.Helper()
	h.assertClosedWithFocus(t, nil)
}

// assertClosedWithFocus is for closing while the chat list has the focus, which
// it keeps.
func (h *closeTestTab) assertClosedWithFocus(t *testing.T, want fyne.Focusable) {
	t.Helper()
	if !h.noChatShown() || h.composerShown() {
		t.Fatalf("expected a hint in the place of the chat and its composer")
	}
	_, messages := h.lists(t)
	if got := len(messages.messages); got != 0 || len(messages.shown) != 0 {
		t.Fatalf("expected empty message list, got %d items", got)
	}
	if !h.entry.Disabled() || !h.sendButton().Disabled() {
		t.Fatalf("expected composer to be disabled")
	}
	if focused := h.window.Canvas().Focused(); focused != want {
		t.Fatalf("expected the focus on %T, got %T", want, focused)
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

			if tc.name == "from chat list" {
				list, _ := h.lists(t)
				h.assertClosedWithFocus(t, list)
			} else {
				h.assertClosed(t)
			}
			if len(h.selected) != selections {
				t.Fatalf("closing must not change the saved selection: %v", h.selected)
			}
		})
	}
}

func TestChatsTabEscCancelsReplyFirst(t *testing.T) {
	h := newCloseTestTab(t, nil)
	rightClickMessage(t, h.tab, "hello")
	// "Reply" is the first item of the message context menu.
	h.press(fyne.KeyDown)
	h.press(fyne.KeyReturn)
	if !h.replyShown() {
		t.Fatalf("expected an active reply")
	}

	h.press(fyne.KeyEscape)

	if h.replyShown() {
		t.Fatalf("expected reply to be cancelled")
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
	h.ui.waitFor(t, func() bool { return h.unread(t, "Alpha") })

	h.assertClosed(t)
	h.tapChat(t, "Alpha")
	if h.entry.Text != "draft" {
		t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
	}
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

		h.ui.waitFor(t, func() bool { return !h.noChatShown() })
		h.assertOpen(t)
	})
}

func TestChatsTabEscDropsPendingOpenRequest(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.requests <- "dm:!00000002"
	// The channel is unbuffered: this returns once the request above is handled.
	h.requests <- ""
	h.ui.run()
	h.press(fyne.KeyEscape)

	h.store.UpsertChat(domain.Chat{Key: "dm:!00000002", Title: "Gamma", Type: domain.ChatTypeDM})
	h.ui.waitFor(t, func() bool { return h.listed("Gamma") })

	h.assertClosed(t)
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

			escape := &fyne.KeyEvent{Name: fyne.KeyEscape}
			if keys, ok := entry.(desktop.Keyable); ok {
				keys.KeyDown(escape)
			}
			entry.TypedKey(escape)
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

	h.ui.waitFor(t, func() bool { return !h.listed("Alpha") })

	h.assertDraftGone(t)
}

func TestChatsTabReopenedThenDeletedChatClearsDraft(t *testing.T) {
	h := newCloseTestTab(t, nil)
	h.press(fyne.KeyEscape)
	h.tapChat(t, "Alpha")
	h.entry.SetText("draft")

	h.store.DeleteChat("dm:!00000001")

	h.ui.waitFor(t, func() bool { return !h.listed("Alpha") })

	h.assertDraftGone(t)
}

// assertDraftGone brings the deleted chat "Alpha" back and opens it.
func (h *closeTestTab) assertDraftGone(t *testing.T) {
	t.Helper()
	if h.entry.Text != "" {
		t.Fatalf("expected an empty composer, got %q", h.entry.Text)
	}
	h.store.UpsertChat(domain.Chat{Key: "dm:!00000001", Title: "Alpha", Type: domain.ChatTypeDM})
	h.ui.waitFor(t, func() bool { return h.listed("Alpha") })
	h.tapChat(t, "Alpha")
	if h.entry.Text != "" {
		t.Fatalf("expected nothing to return, got %q", h.entry.Text)
	}
}
