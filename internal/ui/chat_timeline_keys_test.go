package ui

import (
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
)

// key presses and releases a key as the desktop driver does.
func (r *chatTimelineRig) key(name fyne.KeyName) {
	chatTimelinePressKey(r.window.Canvas().Focused(), name)
}

func chatTimelinePressKey(to fyne.Focusable, name fyne.KeyName) {
	event := &fyne.KeyEvent{Name: name}
	if keyable, ok := to.(desktop.Keyable); ok {
		keyable.KeyDown(event)
		defer keyable.KeyUp(event)
	}
	to.TypedKey(event)
}

// assertActive checks that the message is the marked one and in view.
func (r *chatTimelineRig) assertActive(t *testing.T, want chatRowKey) {
	t.Helper()
	if r.timeline.active != want {
		t.Fatalf("expected %s to be active, got %s", want, r.timeline.active)
	}
	row := r.row(t, want)
	top := row.Position().Y - r.timeline.scroll.Offset.Y
	height, view := row.Size().Height, r.timeline.Size().Height
	if !row.state.Active {
		t.Fatalf("expected %s to be marked", want)
	}
	if height <= view && (top < -0.5 || top+height > view+0.5) {
		t.Fatalf("expected %s fully in view, at %v with height %v", want, top, height)
	}
}

func TestChatTimelineKeys(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	r.window.Canvas().Focus(r.timeline)
	r.assertActive(t, "99")

	r.key(fyne.KeyUp)
	r.assertActive(t, "98")
	for range 30 {
		r.key(fyne.KeyUp)
	}
	r.assertActive(t, "68")
	r.key(fyne.KeyDown)
	r.assertActive(t, "69")

	before := r.timeline.index(r.timeline.active)
	r.key(fyne.KeyPageUp)
	after := r.timeline.index(r.timeline.active)
	if before-after < 3 || before-after > 15 {
		t.Fatalf("expected PageUp to pass a view of messages, from %d to %d", before, after)
	}
	r.assertActive(t, r.timeline.active)
	r.key(fyne.KeyPageDown)
	if got := r.timeline.index(r.timeline.active); got <= after || got > before+1 {
		t.Fatalf("expected PageDown to come back, from %d to %d", after, got)
	}
	r.assertActive(t, r.timeline.active)

	r.key(fyne.KeyHome)
	r.assertActive(t, "0")
	if r.timeline.scroll.Offset.Y != 0 || r.timeline.AtEnd() {
		t.Fatalf("expected the start, at %v", r.timeline.scroll.Offset.Y)
	}
	r.key(fyne.KeyUp)
	r.assertActive(t, "0")
	r.key(fyne.KeyEnd)
	r.assertActive(t, "99")
	r.key(fyne.KeyDown)
	if !r.timeline.AtEnd() {
		t.Fatalf("expected the end")
	}
	if r.touched == 0 {
		t.Fatalf("expected keys to count as interaction")
	}
	r.key(fyne.KeyEscape)
	r.assertCalls(t, "escape ")
}

func TestChatTimelineKeysScrollThroughATallMessage(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 20)
	messages[10].Message.Body = strings.Repeat("some words here ", 500)
	messages[19].Message.Body = messages[10].Message.Body
	r.timeline.Open(messages)
	r.window.Canvas().Focus(r.timeline)

	// The tall last message is read from its end upwards.
	for _, name := range []fyne.KeyName{fyne.KeyUp, fyne.KeyPageUp} {
		steps := 0
		for r.timeline.active == "19" && steps < 100 {
			offset := r.timeline.scroll.Offset.Y
			r.key(name)
			if moved := offset - r.timeline.scroll.Offset.Y; r.timeline.active == "19" &&
				(moved <= 0 || moved > r.timeline.Size().Height) {
				t.Fatalf("expected a step up through the message, moved %v", moved)
			}
			steps++
		}
		if steps < 2 || r.timeline.active == "19" {
			t.Fatalf("expected %s to go through the message first, %d steps to %s", name, steps, r.timeline.active)
		}
		r.key(fyne.KeyEnd)
	}

	// Coming from above it shows its start, coming from below its end.
	r.key(fyne.KeyHome)
	for r.timeline.active != "10" {
		r.key(fyne.KeyDown)
	}
	if got, want := r.timeline.scroll.Offset.Y, r.timeline.tops[10]; got != want {
		t.Fatalf("expected the start of the tall message, at %v not %v", got, want)
	}
	steps := 0
	for r.timeline.active == "10" && steps < 100 {
		r.key(fyne.KeyDown)
		steps++
	}
	if steps < 3 || r.timeline.active != "11" {
		t.Fatalf("expected to scroll through the message, %d steps to %s", steps, r.timeline.active)
	}
	r.key(fyne.KeyUp)
	bottom := r.timeline.tops[10] + r.timeline.rowHeight(10)
	if got := r.timeline.scroll.Offset.Y + r.timeline.Size().Height; r.timeline.active != "10" || got != bottom {
		t.Fatalf("expected the end of the tall message, at %v not %v", got, bottom)
	}

	// Its menu opens inside the view.
	r.key(fyne.KeyReturn)
	at := r.anchors[len(r.anchors)-1]
	if at.Position.Y < 0 || at.Position.Y+at.Size.Height > r.timeline.Size().Height {
		t.Fatalf("expected an anchor in view, got %v", at)
	}
}

func TestChatTimelineOpensTheMenuByKeys(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	r.window.Canvas().Focus(r.timeline)
	r.key(fyne.KeyUp)
	held := fyne.KeyModifier(0)
	r.timeline.modifiers = func() fyne.KeyModifier { return held }

	r.key(fyne.KeyF10)
	r.assertCalls(t)
	held = fyne.KeyModifierShift
	for _, name := range []fyne.KeyName{fyne.KeyF10, desktop.KeyMenu, fyne.KeyReturn, fyne.KeyEnter} {
		r.key(name)
		r.assertCalls(t, "menu true 98")
	}
	row := r.row(t, "98")
	want := chatAnchor{Position: r.at(t, "98", 16, 0), Size: fyne.NewSize(300, row.Size().Height)}
	if got := r.anchors[len(r.anchors)-1]; got != want {
		t.Fatalf("expected the bubble %v, got %v", want, got)
	}

	// After the wheel has taken the message out of view, the menu is for one in
	// view and nothing scrolls back.
	r.wheel(2000)
	offset := r.timeline.scroll.Offset.Y
	r.key(fyne.KeyReturn)
	if r.timeline.scroll.Offset.Y != offset || r.timeline.active == "98" {
		t.Fatalf("expected the menu of a message in view, got %s", r.timeline.active)
	}
	r.assertActive(t, r.timeline.active)
	r.assertCalls(t, "menu true "+string(r.timeline.active))
}

func TestChatTimelineMarksOnlyWithTheFocus(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	canvas := r.window.Canvas()
	canvas.Focus(r.timeline)
	r.key(fyne.KeyUp)
	r.key(fyne.KeyUp)
	offset := r.timeline.scroll.Offset.Y
	if data, ok := r.timeline.ReplyTarget(); !ok || data.Key != "97" {
		t.Fatalf("expected the active message as the target, got %s", data.Key)
	}

	canvas.Unfocus()
	if r.row(t, "97").state.Active {
		t.Fatalf("expected no mark without the focus")
	}
	if _, ok := r.timeline.ReplyTarget(); ok {
		t.Fatalf("expected no target without a mark")
	}
	canvas.Focus(r.timeline)
	r.assertActive(t, "97")
	if r.timeline.scroll.Offset.Y != offset {
		t.Fatalf("expected the position to stay")
	}

	// The mark follows its message, and a neighbour takes over a gone one.
	r.timeline.Update(slices.Insert(slices.Clone(messages), 0, chatTimelineTestMessages(200, 3)...))
	r.assertActive(t, "97")
	r.timeline.Update(append(slices.Clone(messages[:97]), messages[98:]...))
	r.assertActive(t, "98")
	r.timeline.Update(messages[:97])
	r.assertActive(t, "96")
	r.timeline.Update(nil)
	r.key(fyne.KeyUp)
	r.key(fyne.KeyReturn)
	r.assertCalls(t)

	// The hovered message goes before the active one.
	r.timeline.Open(messages)
	r.key(fyne.KeyUp)
	key := r.middle()
	r.move(r.at(t, key, 150, 10))
	if data, _ := r.timeline.ReplyTarget(); data.Key != key {
		t.Fatalf("expected the hovered message, got %s", data.Key)
	}

	r.timeline.Hide()
	if canvas.Focused() != nil {
		t.Fatalf("expected a hidden timeline to give up the focus")
	}
}

func TestChatTimelineTooFewAndTooTall(t *testing.T) {
	r := newChatTimelineRig(t)
	r.window.Canvas().Focus(r.timeline)
	for _, name := range []fyne.KeyName{fyne.KeyUp, fyne.KeyDown, fyne.KeyPageUp, fyne.KeyPageDown, fyne.KeyHome, fyne.KeyEnd, fyne.KeyReturn} {
		r.key(name)
	}
	fynetest.Scroll(r.window.Canvas(), fyne.NewPos(100, 100), 0, 50)
	r.move(fyne.NewPos(100, 100))
	r.click(fyne.NewPos(100, 100))
	r.assertCalls(t)
	if !r.timeline.AtEnd() || r.timeline.ShowOriginal("0") {
		t.Fatalf("expected an empty timeline to be at its end")
	}

	one := chatTimelineTestMessages(0, 1)
	r.timeline.Open(one)
	r.key(fyne.KeyUp)
	r.assertActive(t, "0")
	r.key(fyne.KeyPageDown)
	r.assertActive(t, "0")
	if !r.timeline.AtEnd() || r.timeline.jumpLatest.Visible() {
		t.Fatalf("expected the end")
	}

	one[0].Message.Body = strings.Repeat("some words here ", 500)
	r.timeline.Open(one)
	bottom := r.timeline.total() - r.timeline.Size().Height
	if !r.timeline.AtEnd() || r.timeline.scroll.Offset.Y != bottom || bottom <= 0 {
		t.Fatalf("expected to start at the end of a tall message")
	}
	r.key(fyne.KeyUp)
	if r.timeline.AtEnd() || r.timeline.scroll.Offset.Y >= bottom || !r.timeline.jumpLatest.Visible() {
		t.Fatalf("expected to have gone up")
	}
}
