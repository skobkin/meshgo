package ui

import (
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatTimelineHighlightTime         = 2 * time.Second
	chatTimelineButtonSize    float32 = 32
	// The buttons keep off the scroll bar and the composer.
	chatTimelineButtonRight  float32 = 16
	chatTimelineButtonBottom float32 = 8
	chatTimelineButtonGap    float32 = 6
	// chatTimelineBackLimit is how many jumps can be taken back.
	chatTimelineBackLimit = 8
)

// chatTimelinePlace is a position to come back to.
type chatTimelinePlace struct {
	key   chatRowKey
	delta float32
	// height and look are those of the message then, to scale delta by.
	height float32
	look   chatTimelineLook
	active chatRowKey
}

func chatTimelineAfter(wait time.Duration, done func()) func() {
	// Read now: tests replace it, and put it back while a timer may still run.
	schedule := scheduleOnUI
	timer := time.AfterFunc(wait, func() { schedule(done) })

	return func() { timer.Stop() }
}

func (t *chatTimeline) newButtons() {
	look := chatButtonLook{
		Glyph:  resources.GlyphDown,
		Size:   fyne.NewSquareSize(chatTimelineButtonSize),
		Color:  widgets.WindowColorText,
		Fill:   widgets.ChatColorDialog,
		Border: widgets.ChatColorDialogBorder,
	}
	t.jumpLatest = newChatButton("Jump to latest", look, func(restore fyne.Focusable) {
		// The second click of a double click on a quote would go straight back.
		if t.secondClick(t.jumpLatest, restore) {
			return
		}
		t.restoreFocus(t.jumpLatest, restore)
		// Used by keys, the mark goes to what the jump shows.
		if restore == fyne.Focusable(t.jumpLatest) {
			t.active = ""
		}
		t.jumped()
		t.ScrollToEnd()
		t.interacted()
	})
	look.Glyph = resources.GlyphBack
	t.jumpBack = newChatButton("Back to reply", look, func(restore fyne.Focusable) {
		// The second click of a double click would go back twice.
		if t.secondClick(t.jumpBack, restore) {
			return
		}
		t.restoreFocus(t.jumpBack, restore)
		t.goBack()
		t.interacted()
	})
	for _, button := range []*chatButton{t.jumpLatest, t.jumpBack} {
		button.SetTooltips(t.tooltips)
		button.onEscape = func() {
			if t.events.Escape != nil {
				t.events.Escape()
			}
		}
		button.Hide()
	}
}

// secondClick reports whether a click on a button comes too soon after a jump,
// and gives the focus back then. Keys are not held back.
func (t *chatTimeline) secondClick(button *chatButton, restore fyne.Focusable) bool {
	if restore == fyne.Focusable(button) || !t.justJumped() {
		return false
	}
	t.restoreFocus(button, restore)

	return true
}

// restoreFocus gives the focus back after a click. A button used by keys is about
// to go, so the timeline takes over.
func (t *chatTimeline) restoreFocus(button *chatButton, restore fyne.Focusable) {
	c := fyne.CurrentApp().Driver().CanvasForObject(t)
	switch {
	case c == nil || restore == nil:
	case restore == fyne.Focusable(button):
		c.Focus(t)
	default:
		c.Focus(restore)
	}
}

// jumped makes the timeline ignore presses for a moment: the second click of a
// double click would hit whatever the jump brought there.
func (t *chatTimeline) jumped() {
	t.deaf = t.now().Add(fyne.CurrentApp().Driver().DoubleTapDelay())
}

func (t *chatTimeline) justJumped() bool {
	return t.now().Before(t.deaf)
}

// placeButtons shows the buttons which have a use, stacked over the lower right
// corner.
func (t *chatTimeline) placeButtons() {
	y := t.Size().Height - chatTimelineButtonBottom
	for _, b := range []struct {
		button *chatButton
		wanted bool
	}{
		{t.jumpLatest, !t.atEnd && len(t.messages) > 0},
		{t.jumpBack, len(t.back) > 0},
	} {
		if !b.wanted {
			if b.button.Visible() {
				t.dismiss(b.button)
			}

			continue
		}
		size := b.button.MinSize()
		y -= size.Height
		b.button.Resize(size)
		b.button.Move(fyne.NewPos(t.Size().Width-chatTimelineButtonRight-size.Width, y))
		y -= chatTimelineButtonGap
		if !b.button.Visible() {
			b.button.Show()
		}
	}
}

// dismiss hides a button, whose focus the timeline takes over.
func (t *chatTimeline) dismiss(button *chatButton) {
	c := fyne.CurrentApp().Driver().CanvasForObject(t)
	focused := c != nil && c.Focused() == fyne.Focusable(button)
	button.Hide()
	if focused && t.Visible() {
		c.Focus(t)
	}
}

// ShowOriginal scrolls to the message and marks it for a while. It reports
// false if the message is not there.
func (t *chatTimeline) ShowOriginal(key chatRowKey) bool {
	i := t.index(key)
	if i < 0 {
		return false
	}
	var from *chatTimelinePlace
	view := t.Size().Height
	if view <= 0 {
		// Shown once there is a size.
		t.pin(i, 0)
	} else {
		height := t.measured(i)
		if offset := t.scroll.Offset.Y; t.tops[i] < offset || t.tops[i]+height > offset+view {
			from = t.placeNow()
			// A third of the free room is left above, to show what led to it.
			delta := float32(0)
			if height < view {
				delta = -(view - height) / 3
			}
			t.pin(i, delta)
		}
	}
	offset := t.scroll.Offset.Y
	t.active = key
	t.fadeLater(key)
	t.place()
	if from != nil && t.scroll.Offset.Y != offset {
		// Arriving at the end by this jump must not drop the way back.
		t.wasAtEnd = t.atEnd
		t.back = append(t.back[max(len(t.back)-chatTimelineBackLimit+1, 0):], *from)
		t.jumped()
	}
	t.settle(false)

	return true
}

// placeNow is the position to come back to.
func (t *chatTimeline) placeNow() *chatTimelinePlace {
	i, delta, _ := t.firstStart(func(chatRowKey) bool { return true })

	return &chatTimelinePlace{
		key: t.messages[i].Key, delta: delta,
		height: t.rowHeight(i), look: t.look, active: t.active,
	}
}

// goBack returns to where the last jump from a quote started.
func (t *chatTimeline) goBack() {
	if len(t.back) == 0 {
		return
	}
	from := t.back[len(t.back)-1]
	t.back = t.back[:len(t.back)-1]
	i := t.index(from.key)
	height, delta := t.measured(i), from.delta
	if from.look != t.look && delta > 0 && from.height > 0 {
		delta *= height / from.height
	}
	t.pin(i, min(delta, height+chatRowGap))
	t.active = from.active
	t.unhighlight()
	t.jumped()
	t.place()
	t.settle(false)
}

func (t *chatTimeline) fadeLater(key chatRowKey) {
	t.unhighlight()
	t.highlight = key
	run := t.highlightRun
	t.stopFade = t.after(chatTimelineHighlightTime, func() {
		if run == t.highlightRun {
			t.unhighlight()
			t.restate()
		}
	})
}

func (t *chatTimeline) unhighlight() {
	t.highlightRun++
	t.highlight = ""
	if t.stopFade != nil {
		t.stopFade()
		t.stopFade = nil
	}
}
