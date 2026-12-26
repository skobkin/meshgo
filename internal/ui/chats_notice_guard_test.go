package ui

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/radio"
)

// stepClock lets the notices settle between any two actions of a test.
func stepClock() func() time.Time {
	at := time.Now()

	return func() time.Time {
		at = at.Add(chatNoticeSettle)

		return at
	}
}

// manualClock moves only as the test says.
type manualClock struct{ at time.Time }

func useManualClock(tab fyne.CanvasObject) *manualClock {
	c := &manualClock{at: time.Now().Add(time.Hour)}
	chatsTabParts(tab).notices.now = func() time.Time { return c.at }

	return c
}

func (c *manualClock) settle() { c.at = c.at.Add(chatNoticeSettle) }

// refuseBoth leaves a reaction and a message which can be tried again.
func refuseBoth(t *testing.T) (*gateTestTab, *manualClock) {
	t.Helper()
	h := newGateTestTab(t)
	h.ready()
	h.finish(t, h.react(t), radio.ErrChannelsUnknown)
	h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)
	clock := useManualClock(h.tab)
	layOut(h.tab)
	clock.settle()

	return h, clock
}

// layOut does what the driver does after a change of a height.
func layOut(tab fyne.CanvasObject) {
	parts := chatsTabParts(tab)
	parts.right.Refresh()
	parts.composerBox.Refresh()
	parts.composerArea.Refresh()
	parts.composerArea.Objects[1].Refresh()
}

func centerOf(object fyne.CanvasObject) fyne.Position {
	size := object.Size()

	return fyne.CurrentApp().Driver().AbsolutePositionForObject(object).AddXY(size.Width/2, size.Height/2)
}

// A double click must not reach what moved under the pointer.
func TestChatsTabDoubleClickOnANotice(t *testing.T) {
	button := func(h *gateTestTab, kind chatNoticeKind, retry bool) *chatButton {
		if retry {
			return h.retryRow(kind).retry
		}

		return h.retryRow(kind).dismiss
	}
	for _, kind := range []chatNoticeKind{chatNoticeMessage, chatNoticeReaction} {
		for _, retry := range []bool{true, false} {
			t.Run(fmt.Sprintf("kind %d, retry %v", kind, retry), func(t *testing.T) {
				h, _ := refuseBoth(t)
				at := centerOf(button(h, kind, retry))

				fynetest.TapCanvas(h.window.Canvas(), at)
				layOut(h.tab)
				fynetest.TapCanvas(h.window.Canvas(), at)

				if retry {
					h.awaitSend(t)
					h.expectNoSend(t)

					return
				}
				h.expectNoSend(t)
				if got := noticeTexts(h.tab); len(got) != 1 {
					t.Fatalf("expected one notice to be left, got %q", got)
				}
			})
		}
	}
}

func TestChatsTabNoticeButtonsSettle(t *testing.T) {
	h, clock := refuseBoth(t)
	reaction, message := h.retryRow(chatNoticeReaction), h.retryRow(chatNoticeMessage)
	if reaction.Position().Y >= message.Position().Y {
		t.Fatal("expected the reaction above the message")
	}

	// The message row goes, and the reaction row takes its place.
	at := centerOf(message.dismiss)
	fynetest.TapCanvas(h.window.Canvas(), at)
	layOut(h.tab)
	if got := centerOf(reaction.dismiss); got != at {
		t.Fatalf("expected the other Dismiss under the pointer, got %v for %v", got, at)
	}
	clock.at = clock.at.Add(chatNoticeSettle - time.Millisecond)
	fynetest.TapCanvas(h.window.Canvas(), at)
	if got := len(noticeTexts(h.tab)); got != 1 {
		t.Fatalf("expected the reaction notice to be left, got %d", got)
	}
	clock.at = clock.at.Add(time.Millisecond)
	fynetest.TapCanvas(h.window.Canvas(), at)
	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected no notice, got %q", got)
	}
}

// Whatever changes under the pointer holds the buttons for a moment.
func TestChatsTabNoticesSettleAfterAChange(t *testing.T) {
	for name, change := range map[string]func(*gateTestTab){
		"taller composer": func(h *gateTestTab) { h.entry.SetText("hello\nhello\nhello") },
		"moved list": func(h *gateTestTab) {
			notices := h.parts().notices
			notices.Move(notices.Position().AddXY(0, 1))
		},
		"other text": func(h *gateTestTab) {
			h.parts().addNotice(chatNoticeEntry{
				chatKey: "channel:0", kind: chatNoticeMessage, text: "Other.", cause: errors.New("other"),
			})
		},
		"other width": func(h *gateTestTab) { h.window.Resize(fyne.NewSize(700, 600)) },
	} {
		h, clock := refuseBoth(t)
		change(h)
		dismiss := h.retryRow(chatNoticeReaction).dismiss

		fynetest.Tap(dismiss)
		if got := len(noticeTexts(h.tab)); got != 2 {
			t.Fatalf("%s: expected the click to be ignored, got %d notices", name, got)
		}
		clock.settle()
		fynetest.Tap(dismiss)
		if got := len(noticeTexts(h.tab)); got != 1 {
			t.Fatalf("%s: expected a dismissal, got %d notices", name, got)
		}
	}
}

func TestChatsTabKeysAfterANoticeButton(t *testing.T) {
	for _, name := range []string{"Retry", "Dismiss"} {
		for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeySpace} {
			h := newGateTestTab(t)
			h.ready()
			h.finish(t, h.react(t), radio.ErrChannelsUnknown)
			h.entry.SetText("draft")
			clock := useManualClock(h.tab)
			clock.settle()
			row := h.retryRow(chatNoticeReaction)
			button := row.retry
			if name == "Dismiss" {
				button = row.dismiss
			}
			h.window.Canvas().Focus(button)

			h.down(key)
			if key == fyne.KeySpace {
				h.focusedOn().TypedRune(' ')
			}
			if name == "Retry" {
				h.awaitSend(t)
			}
			if h.focusedOn() != fyne.Focusable(h.entry) || len(noticeTexts(h.tab)) != 0 {
				t.Fatalf("%s: expected no notice and the composer focused, got %T", name, h.focusedOn())
			}
			// The key is held, then pressed again at once.
			h.repeat(fyne.KeyReturn)
			h.down(fyne.KeyReturn)
			h.expectNoSend(t)

			clock.settle()
			h.down(fyne.KeyReturn)
			if got := h.awaitSend(t); got.text != "draft" {
				t.Fatalf("expected the draft, got %+v", got)
			}
		}
	}
}

// Retry of one notice must not send the other, nor go out beside a message
// which is on its way.
func TestChatsTabRetryKeepsToItsKind(t *testing.T) {
	h, clock := refuseBoth(t)

	fynetest.Tap(h.retryRow(chatNoticeMessage).retry)

	message := h.awaitSend(t)
	if message.text != "hello" {
		t.Fatalf("expected the message, got %+v", message)
	}
	// A button which is out of date, while the message is on its way.
	clock.settle()
	h.parts().retry(chatNoticeReaction)
	h.expectNoSend(t)
}

func TestChatsTabReactionResultLeavesTheMessageOnItsWay(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	reaction := h.react(t)
	h.sendDraft(t, "hello")

	h.finish(t, reaction, errors.New("boom"))

	if !h.parts().isSending || !h.entry.Disabled() {
		t.Fatal("expected the composer to wait for the message")
	}
}

func TestChatsTabReactionAfterAChannelMove(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")

	messageMenu(t, h.window, h.tab, "in alpha")["Add reaction"].Action()
	pickReaction(t, h.window, defaultReactionEmojis[1])

	got := h.awaitSent(t)
	if want := h.store.Snapshot(0).Revision; got.chatKey != "channel:1" || got.opts.ChatRevision != want || want == 0 {
		t.Fatalf("expected channel:1 at revision %d, got %+v", want, got)
	}
}

// The composer moves the notices above it also when they stay the same.
func TestChatsTabNoticesSettleAfterTheComposerChanged(t *testing.T) {
	ignored := func(t *testing.T, tab fyne.CanvasObject, clock *manualClock, change func()) {
		t.Helper()
		parts := chatsTabParts(tab)
		parts.openChatNotice("refused")
		clock.settle()
		change()
		dismiss := parts.notices.rows[chatNoticeMessage].dismiss

		fynetest.Tap(dismiss)
		if got := len(noticeTexts(tab)); got != 1 {
			t.Fatalf("expected the click to be ignored, got %d notices", got)
		}
		clock.settle()
		fynetest.Tap(dismiss)
		if got := len(noticeTexts(tab)); got != 0 {
			t.Fatalf("expected a dismissal, got %d notices", got)
		}
	}

	t.Run("taller", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		ignored(t, h.tab, useManualClock(h.tab), func() { h.entry.SetText("one\ntwo\nthree") })
	})
	t.Run("gone", func(t *testing.T) {
		h := newMovesTestTab(t, movesTabOptions{})
		ignored(t, h.tab, useManualClock(h.tab), func() { h.removeAlpha(t) })
	})
}

// The hold is for a key pressed again, not for what the user writes next.
func TestChatsTabTypingAfterANoticeButton(t *testing.T) {
	for _, name := range []string{"Retry", "Dismiss"} {
		h := newGateTestTab(t)
		h.ready()
		h.finish(t, h.react(t), radio.ErrChannelsUnknown)
		clock := useManualClock(h.tab)
		clock.settle()
		row := h.retryRow(chatNoticeReaction)
		button := row.retry
		if name == "Dismiss" {
			button = row.dismiss
		}
		h.window.Canvas().Focus(button)
		h.down(fyne.KeyReturn)
		if name == "Retry" {
			h.awaitSend(t)
		}

		h.focusedOn().TypedRune('o')
		h.focusedOn().TypedRune('k')
		h.down(fyne.KeyReturn)

		if got := h.awaitSend(t); got.text != "ok" {
			t.Fatalf("%s: expected what was typed, got %+v", name, got)
		}
	}
}

// A click holds nothing, also on a button which already had the focus.
func TestChatsTabClickOnAFocusedNoticeButton(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.finish(t, h.react(t), radio.ErrChannelsUnknown)
	clock := useManualClock(h.tab)
	clock.settle()
	dismiss := h.retryRow(chatNoticeReaction).dismiss
	// The button has been pressed by key before.
	h.window.Canvas().Focus(dismiss)
	h.down(fyne.KeyReturn)
	h.finish(t, h.react(t), radio.ErrChannelsUnknown)
	h.entry.SetText("draft")
	clock.settle()
	h.window.Canvas().Focus(dismiss)

	dismiss.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	dismiss.MouseUp(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	fynetest.Tap(dismiss)

	if len(noticeTexts(h.tab)) != 0 || h.focusedOn() != fyne.Focusable(h.entry) {
		t.Fatalf("expected no notice and the composer focused, got %T", h.focusedOn())
	}
	h.down(fyne.KeyReturn)
	if got := h.awaitSend(t); got.text != "draft" {
		t.Fatalf("expected the draft, got %+v", got)
	}
}

func TestChatsTabTabOrderOfNotices(t *testing.T) {
	h, _ := refuseBoth(t)
	reaction, message := h.retryRow(chatNoticeReaction), h.retryRow(chatNoticeMessage)
	h.window.Canvas().Focus(reaction.retry)

	for _, want := range []*chatButton{reaction.dismiss, message.retry, message.dismiss} {
		h.window.Canvas().FocusNext()
		if got := h.focusedOn(); got != fyne.Focusable(want) {
			t.Fatalf("expected %q, got %T %v", want.label, got, got)
		}
	}
}

// A Retry by key takes its button away, with the focus on it.
func TestChatsTabFocusAfterRetryOfAMessage(t *testing.T) {
	press := func(h *gateTestTab) {
		h.window.Canvas().Focus(h.retryRow(chatNoticeMessage).retry)
		h.down(fyne.KeyReturn)
	}
	t.Run("sent", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)

		press(h)

		send := h.awaitSend(t)
		if got := h.focusedOn(); got != nil {
			t.Fatalf("expected no focus while sending, got %T", got)
		}
		h.finish(t, send, nil)
		if got := h.focusedOn(); got != fyne.Focusable(h.entry) {
			t.Fatalf("expected the composer focused, got %T", got)
		}
	})
	t.Run("refused at once", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)
		// The button was drawn for the node before.
		h.node = otherNode

		press(h)

		h.expectNoSend(t)
		if got := h.focusedOn(); got != fyne.Focusable(h.entry) {
			t.Fatalf("expected the composer focused, got %T", got)
		}
	})
}
