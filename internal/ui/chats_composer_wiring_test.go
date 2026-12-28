package ui

import (
	"errors"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
)

// down presses a key on what has the focus, repeat is what follows while it is
// held.
func (h *closeTestTab) down(key fyne.KeyName) {
	event := &fyne.KeyEvent{Name: key}
	if keys, ok := h.focusedOn().(desktop.Keyable); ok {
		keys.KeyDown(event)
	}
	h.focusedOn().TypedKey(event)
}

// With nothing focused the repeats go to the canvas, where only a desktop one
// can tell them from presses, see TestCanvasEscapeFallbackActsOnAPressOnly.
func (h *closeTestTab) repeat(key fyne.KeyName) {
	if focused := h.focusedOn(); focused != nil {
		focused.TypedKey(&fyne.KeyEvent{Name: key})
	}
}

func TestChatsTabHeldEnterInTheListSendsNothing(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.entry.SetText("draft")
	list, _ := h.lists(t)
	h.window.Canvas().Focus(list)
	list.TypedKey(&fyne.KeyEvent{Name: fyne.KeyUp})

	h.down(fyne.KeyReturn)
	h.repeat(fyne.KeyReturn)
	h.repeat(fyne.KeyReturn)

	if !h.composerFocused() || h.selected[len(h.selected)-1] != "channel:1" {
		t.Fatalf("expected Beta to be open with the composer focused, saved %v", h.selected)
	}
	if len(h.sent) != 0 || h.entry.Text != "" {
		t.Fatalf("expected nothing to be sent")
	}
	h.tapChat(t, "Alpha")
	if h.entry.Text != "draft" {
		t.Fatalf("expected the draft to be kept, got %q", h.entry.Text)
	}
}

func TestChatsTabHeldEscapeClosesOneLayer(t *testing.T) {
	for _, from := range []string{"composer", "cancel button"} {
		t.Run(from, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.replyTo(t, "in alpha")
			target := fyne.Focusable(h.entry)
			if from == "cancel button" {
				target = composerOf(h.tab).strip.cancel
			}
			h.window.Canvas().Focus(target)

			h.down(fyne.KeyEscape)
			h.repeat(fyne.KeyEscape)
			h.repeat(fyne.KeyEscape)

			if h.replyShown() {
				t.Fatalf("expected the reply to be cancelled")
			}
			h.assertOpen(t)
		})
	}
}

func TestChatsTabSpaceCancelsTheReply(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.replyTo(t, "in alpha")
	h.entry.SetText("draft")
	h.window.Canvas().Focus(composerOf(h.tab).strip.cancel)

	h.down(fyne.KeySpace)
	h.focusedOn().TypedRune(' ')

	if h.replyShown() || !h.composerFocused() || h.entry.Text != "draft" {
		t.Fatalf("expected the reply cancelled and the draft as it was, got %q", h.entry.Text)
	}
}

func TestChatsTabLateFailureStaysWithItsChat(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New("boom")
	h.send(t, "hello")

	h.press(fyne.KeyEscape)
	h.awaitFailure(t)
	h.tapChat(t, "Beta")

	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected no notice in another chat, got %v", got)
	}
	h.tapChat(t, "Alpha")
	want := []string{"Message may not have been sent: boom."}
	if got := noticeTexts(h.tab); !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	// The notice follows its channel to another slot.
	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")
	if got := noticeTexts(h.tab); !slices.Equal(got, want) {
		t.Fatalf("expected %v after the move, got %v", want, got)
	}
	h.tapChat(t, "Beta")
	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected no notice in the other channel, got %v", got)
	}
}

func TestChatsTabFailureInAnotherChatTakesNoFocus(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New("boom")
	h.send(t, "hello")
	h.tapChat(t, "Beta")
	// Nothing has the focus, which the failure must not take for the composer.
	h.window.Canvas().Unfocus()

	h.awaitFailure(t)

	if h.focusedOn() != nil || len(noticeTexts(h.tab)) != 0 {
		t.Fatalf("expected the failure to stay in its own chat, focus %T", h.focusedOn())
	}
}

func TestChatsTabFocusesTheComposerAfterARefusedSend(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New("boom")

	h.tapSend(t)
	h.awaitNotice(t, "Message may not have been sent: boom.")

	if !h.composerFocused() {
		t.Fatalf("expected the composer to be focused, got %T", h.focusedOn())
	}
}

func TestChatsTabFinishedSendKeepsAnotherText(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.send(t, "hello")
	h.entry.SetText("something else")

	h.awaitSendResult(t)

	if h.entry.Text != "something else" {
		t.Fatalf("expected the text to be kept, got %q", h.entry.Text)
	}
}

func TestChatsTabDismissesNotices(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New("boom")
	h.send(t, "hello")
	h.awaitFailure(t)
	row := h.parts().notices.shown[0]
	h.window.Canvas().Focus(row.dismiss)

	h.down(fyne.KeyReturn)

	if len(noticeTexts(h.tab)) != 0 || !h.composerFocused() {
		t.Fatalf("expected no notice and the composer focused, got %T", h.focusedOn())
	}
}

func TestChatsTabSendingAgainClearsTheNotice(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New("boom")
	h.send(t, "hello")
	h.awaitFailure(t)

	h.sendErr = nil
	h.send(t, "hello")

	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected the old notice to be gone, got %v", got)
	}
	h.awaitSendResult(t)
	if h.entry.Text != "" || len(noticeTexts(h.tab)) != 0 {
		t.Fatalf("expected a sent message, got %q and %v", h.entry.Text, noticeTexts(h.tab))
	}
}

func TestChatsTabRecountsWhenShownAgain(t *testing.T) {
	h := newDayTestTab(t, nil)
	compact := false
	parts := h.parts()
	parts.opts.CompactCyrillic = func() bool { return compact }
	composerOf(h.tab).SetText("А")
	compact = true

	h.tab.(*chatsTabWidget).OnShow()

	if got := composerOf(h.tab).counter.Text; got != "1 / 200 B" {
		t.Fatalf("expected the new count, got %q", got)
	}
}

// awaitFailure waits for the notice of a failed send. The next callback alone
// may be the timer of a tooltip.
func (h *movesTestTab) awaitFailure(t *testing.T) {
	t.Helper()
	h.ui.waitFor(t, func() bool { return len(h.parts().book.entries) > 0 })
}

// awaitSendResult waits for the tab to hear how a message went.
func (h *movesTestTab) awaitSendResult(t *testing.T) {
	t.Helper()
	h.ui.waitFor(t, func() bool { return !h.parts().isSending })
}
