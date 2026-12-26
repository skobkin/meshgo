package ui

import (
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

// tapButton is a click as the driver makes it.
func (r *chatTimelineRig) tapButton(t *testing.T, button *chatButton) {
	t.Helper()
	if !button.Visible() {
		t.Fatalf("%s is not shown", button.label)
	}
	r.clock = r.clock.Add(time.Minute)
	position := button.Position().AddXY(button.Size().Width/2, button.Size().Height/2)
	fynetest.TapCanvas(r.window.Canvas(), position)
}

// place is the first message in view and where it is from the view's top.
func (r *chatTimelineRig) place() (chatRowKey, float32) {
	offset := r.timeline.scroll.Offset.Y
	i := r.timeline.rowAt(offset)

	return r.timeline.messages[i].Key, r.timeline.tops[i] - offset
}

func TestChatTimelineJumpsToLatest(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	if r.timeline.jumpLatest.Visible() || r.timeline.jumpBack.Visible() {
		t.Fatalf("expected no buttons at the end")
	}
	r.wheel(600)
	if !r.timeline.jumpLatest.Visible() || r.timeline.jumpBack.Visible() {
		t.Fatalf("expected the jump button alone")
	}
	button := r.timeline.jumpLatest
	right := button.Position().X + button.Size().Width
	bottom := button.Position().Y + button.Size().Height
	if right > 600-12 || right < 500 || bottom > 500 || bottom < 450 {
		t.Fatalf("expected the lower right corner, got %v %v", button.Position(), button.Size())
	}
	r.tapButton(t, button)
	if !r.timeline.AtEnd() || button.Visible() {
		t.Fatalf("expected the end")
	}
	if !slices.Equal(r.ends, []bool{false, true}) {
		t.Fatalf("expected the end to be reported, got %v", r.ends)
	}

	// Escape goes on, and keys leave the focus on the timeline.
	r.wheel(600)
	canvas := r.window.Canvas()
	canvas.Focus(button)
	button.KeyDown(&fyne.KeyEvent{Name: fyne.KeyEscape})
	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	r.assertCalls(t, "escape ")
	button.KeyDown(&fyne.KeyEvent{Name: fyne.KeyReturn})
	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if !r.timeline.AtEnd() || canvas.Focused() != fyne.Focusable(r.timeline) {
		t.Fatalf("expected the end and the focus on the timeline, got %v", canvas.Focused())
	}
	r.assertActive(t, "99")
}

func TestChatTimelineShowsTheOriginalAndComesBack(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 200)
	r.timeline.Open(messages)
	r.wheel(900)
	key, y := r.place()

	if !r.timeline.ShowOriginal("30") {
		t.Fatalf("expected the original")
	}
	row := r.row(t, "30")
	at := row.Position().Y - r.timeline.scroll.Offset.Y
	if at < 0 || at+row.Size().Height > 500 || !row.state.Highlighted || !r.timeline.jumpBack.Visible() {
		t.Fatalf("expected a highlighted original in view, at %v", at)
	}
	r.fade()
	if r.row(t, "30").state.Highlighted {
		t.Fatalf("expected the highlight to go")
	}

	// New traffic and another width don't move the way back.
	messages = append(messages, chatTimelineTestMessages(200, 10)...)
	r.timeline.Update(messages)
	r.window.Resize(fyne.NewSize(450, 500))
	r.window.Resize(fyne.NewSize(600, 500))
	r.tapButton(t, r.timeline.jumpBack)
	if gotKey, gotY := r.place(); gotKey != key || gotY < y-1 || gotY > y+1 {
		t.Fatalf("expected %s at %v again, got %s at %v", key, y, gotKey, gotY)
	}
	if r.timeline.jumpBack.Visible() {
		t.Fatalf("expected the way back to be used up")
	}

	// From the end it returns to the same messages, not to newer ones.
	r.timeline.ScrollToEnd()
	key, y = r.place()
	r.timeline.ShowOriginal("30")
	r.timeline.Update(append(messages, chatTimelineTestMessages(210, 5)...))
	r.tapButton(t, r.timeline.jumpBack)
	if gotKey, gotY := r.place(); gotKey != key || gotY != y {
		t.Fatalf("expected %s at %v again, got %s at %v", key, y, gotKey, gotY)
	}

	// The end and another chat drop it.
	r.timeline.ShowOriginal("30")
	r.tapButton(t, r.timeline.jumpLatest)
	if r.timeline.jumpBack.Visible() {
		t.Fatalf("expected the end to drop the way back")
	}
	r.timeline.ShowOriginal("30")
	for range 200 {
		r.wheel(-300)
	}
	if !r.timeline.AtEnd() || r.timeline.jumpBack.Visible() {
		t.Fatalf("expected reaching the end to drop the way back")
	}
	r.timeline.ShowOriginal("30")
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	if r.timeline.jumpBack.Visible() {
		t.Fatalf("expected another chat to drop the way back")
	}

	// A deleted original, and one which is in view already.
	r.wheel(900)
	offset := r.timeline.scroll.Offset.Y
	if r.timeline.ShowOriginal("500") || r.timeline.scroll.Offset.Y != offset {
		t.Fatalf("expected no jump to a missing message")
	}
	visible := r.middle()
	if !r.timeline.ShowOriginal(visible) || r.timeline.scroll.Offset.Y != offset || r.timeline.jumpBack.Visible() {
		t.Fatalf("expected only a highlight for a message in view")
	}
}

func TestChatTimelineComesBackWhenTheMessageThereIsGone(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 200)
	r.timeline.Open(messages)
	r.wheel(900)
	// The place is that of the first message which starts in view.
	at := r.timeline.index(chatTimelinePlaces(r.timeline)[0].key)
	r.timeline.ShowOriginal("30")

	r.timeline.Update(append(slices.Clone(messages[:at]), messages[at+1:]...))
	r.tapButton(t, r.timeline.jumpBack)

	if got := r.timeline.scroll.Offset.Y; got != r.timeline.tops[at] {
		t.Fatalf("expected the next message on top, at %v not %v", got, r.timeline.tops[at])
	}
}
