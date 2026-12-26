package ui

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func (r *chatTimelineRig) target() chatRowKey {
	data, ok := r.timeline.ReplyTarget()
	if !ok {
		return ""
	}

	return data.Key
}

// inView reports whether a part of the message is in view.
func (r *chatTimelineRig) inView(key chatRowKey) bool {
	i := r.timeline.index(key)
	offset := r.timeline.scroll.Offset.Y

	return i >= 0 && r.timeline.tops[i]+r.timeline.rowHeight(i) > offset &&
		r.timeline.tops[i] < offset+r.timeline.Size().Height
}

// actionRows are those which show their actions.
func (r *chatTimelineRig) actionRows() []chatRowKey {
	var out []chatRowKey
	for key, row := range r.timeline.shown {
		if row.state.Hovered || row.state.Active {
			out = append(out, key)
		}
	}

	return out
}

func TestChatTimelineNeverTargetsAMessageOutOfView(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	canvas := r.window.Canvas()
	r.wheel(900)
	old := r.middle()
	r.click(r.at(t, old, 150, 10))
	r.timeline.MouseOut()
	for range 20 {
		r.wheel(-300)
	}

	// Another window and back.
	canvas.Focused().FocusLost()
	r.timeline.FocusGained()
	if got := r.target(); got == old || !r.inView(got) {
		t.Fatalf("expected a target in view, got %q", got)
	}

	r.wheel(900)
	if got := r.target(); got != "" && !r.inView(got) {
		t.Fatalf("expected no target out of view, got %q", got)
	}
}

func TestChatTimelineLastInputWins(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	canvas := r.window.Canvas()
	canvas.Focus(r.timeline)
	key := r.middle()
	position := r.at(t, key, 20, 4)
	r.move(position)
	if got := r.actionRows(); len(got) != 1 || got[0] != key || r.target() != key || r.tooltip() == "" {
		t.Fatalf("expected the pointed row alone, got %v", got)
	}

	r.key(fyne.KeyUp)
	active := r.timeline.active
	if got := r.actionRows(); len(got) != 1 || got[0] != active || r.target() != active || r.tooltip() != "" {
		t.Fatalf("expected the active row alone, got %v", got)
	}
	if r.timeline.Cursor() != desktop.DefaultCursor {
		t.Fatalf("expected no hover after a key")
	}

	r.move(r.at(t, key, 21, 4))
	if got := r.actionRows(); len(got) != 1 || got[0] != key || r.target() != key {
		t.Fatalf("expected the pointed row alone again, got %v", got)
	}
}

func TestChatTimelineActsOnceForAHeldKey(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.modifiers = func() fyne.KeyModifier { return fyne.KeyModifierShift }
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	if _, ok := r.timeline.heights["2"]; ok {
		t.Fatalf("expected no height of the chat before")
	}
	r.window.Canvas().Focus(r.timeline)

	for _, name := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, desktop.KeyMenu, fyne.KeyF10, fyne.KeyEscape} {
		event := &fyne.KeyEvent{Name: name}
		// Repeats of a key which was pressed elsewhere.
		r.timeline.TypedKey(event)
		r.assertCalls(t)
		r.timeline.KeyDown(event)
		r.timeline.TypedKey(event)
		r.timeline.TypedKey(event)
		r.timeline.KeyUp(event)
		if len(r.calls) != 1 {
			t.Fatalf("expected one call for %s, got %v", name, r.calls)
		}
		r.calls = nil
	}

	// Arrows repeat.
	r.timeline.KeyDown(&fyne.KeyEvent{Name: fyne.KeyUp})
	r.timeline.TypedKey(&fyne.KeyEvent{Name: fyne.KeyUp})
	r.timeline.TypedKey(&fyne.KeyEvent{Name: fyne.KeyUp})
	if r.timeline.active != "97" {
		t.Fatalf("expected a held arrow to repeat, at %s", r.timeline.active)
	}
}

func TestChatTimelineLeaves(t *testing.T) {
	for name, leave := range map[string]func(*chatTimeline){
		"leave": func(t *chatTimeline) { t.Leave() },
		"hide": func(t *chatTimeline) {
			t.Hide()
			t.Show()
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newChatTimelineRig(t)
			r.timeline.Open(chatTimelineTestMessages(0, 100))
			canvas := r.window.Canvas()
			r.wheel(900)
			button := r.timeline.jumpLatest

			canvas.Focus(button)
			r.move(button.Position().AddXY(4, 4))
			if r.tooltip() == "" {
				t.Fatalf("expected the button's tooltip")
			}
			leave(r.timeline)
			if canvas.Focused() != nil || r.tooltip() != "" {
				t.Fatalf("expected no focus and tooltip left, got %v %q", canvas.Focused(), r.tooltip())
			}

			canvas.Focus(r.timeline)
			key := r.middle()
			position := r.at(t, key, 20, 4)
			r.move(position)
			r.press(position, desktop.MouseButtonPrimary)
			leave(r.timeline)
			if canvas.Focused() != nil || r.tooltip() != "" || r.target() != "" || len(r.actionRows()) != 0 {
				t.Fatalf("expected nothing left, got %v %q %q", canvas.Focused(), r.tooltip(), r.target())
			}
			fynetest.TapCanvas(canvas, position)
			r.assertCalls(t)
		})
	}
}

func TestChatTimelineStacksItsButtons(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 200))
	r.wheel(900)
	r.timeline.ShowOriginal("30")
	back, latest := r.timeline.jumpBack, r.timeline.jumpLatest
	if back.look.Text != "" || back.tooltip != "Back to reply" || back.AccessibilityLabel() != "Back to reply" {
		t.Fatalf("expected an icon button, got %q %q", back.look.Text, back.tooltip)
	}
	if back.Position().X != latest.Position().X || back.Position().Y+back.Size().Height > latest.Position().Y {
		t.Fatalf("expected back above latest: %v %v", back.Position(), latest.Position())
	}
}

func TestChatTimelineComesBackThroughAChainOfQuotes(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 300))
	r.wheel(900)
	var places [][]chatTimelinePlaced
	for _, key := range []chatRowKey{"200", "100", "10"} {
		places = append(places, chatTimelinePlaces(r.timeline))
		r.timeline.ShowOriginal(key)
	}
	for i := len(places) - 1; i >= 0; i-- {
		r.tapButton(t, r.timeline.jumpBack)
		want := places[i][0]
		if got := r.timeline.tops[r.timeline.index(want.key)] - r.timeline.scroll.Offset.Y; got < want.y-0.05 || got > want.y+0.05 {
			t.Fatalf("expected %s at %v, got %v", want.key, want.y, got)
		}
	}
	if r.timeline.jumpBack.Visible() {
		t.Fatalf("expected no way back left")
	}

	// The stack is bounded.
	for i := range 50 {
		r.timeline.ShowOriginal(chatRowKey([]string{"10", "200"}[i%2]))
	}
	if got := len(r.timeline.back); got == 0 || got > 16 {
		t.Fatalf("expected a bounded stack, got %d", got)
	}
}

func TestChatTimelineIgnoresTheSecondClickOfADoubleClick(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 200))
	r.wheel(900)
	position := r.at(t, r.middle(), 20, 18)
	r.click(position)
	if !r.timeline.jumpBack.Visible() {
		t.Fatalf("expected a jump")
	}
	// The same spot has another message's sender or quote now.
	r.move(position)
	for _, x := range []float32{20, 350} {
		at := r.at(t, r.under(position.Y), x, 4)
		r.move(at)
		r.press(at, desktop.MouseButtonPrimary)
		fynetest.TapCanvas(r.window.Canvas(), at)
		r.assertCalls(t)
	}
	at := r.at(t, r.under(position.Y), 350, 4)
	r.click(at)
	if len(r.calls) != 1 {
		t.Fatalf("expected a later click to count, got %v", r.calls)
	}
}

func TestChatTimelineInteractions(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	r.touched = 0
	r.press(fyne.NewPos(100, 100), desktop.MouseButtonPrimary)
	fynetest.TapCanvas(r.window.Canvas(), fyne.NewPos(100, 100))
	if r.touched != 1 {
		t.Fatalf("expected a click to count, got %d", r.touched)
	}
	// Down at the end scrolls nothing.
	r.touched = 0
	r.wheel(-50)
	if r.touched != 1 {
		t.Fatalf("expected a wheel turn to count once, got %d", r.touched)
	}
	r.touched = 0
	r.wheel(50)
	if r.touched != 1 {
		t.Fatalf("expected a scroll to count once, got %d", r.touched)
	}
	r.timeline.Open(nil)
	r.touched = 0
	r.wheel(50)
	if r.touched != 1 {
		t.Fatalf("expected a wheel turn without messages to count, got %d", r.touched)
	}
}

func TestChatTimelineMovesTodayOnWithThePointer(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 3)
	for i := range messages {
		messages[i].Message.At = r.clock
	}
	r.timeline.Open(messages)
	r.clock = r.clock.Add(24 * time.Hour)
	r.move(fyne.NewPos(100, 100))
	if got := r.separators(); len(got) != 1 || got[0] != "Yesterday" {
		t.Fatalf("expected Yesterday, got %q", got)
	}
}

func TestChatTimelineShowsTheOriginalBeforeItHasASize(t *testing.T) {
	r := newChatTimelineRig(t)
	size := r.timeline.Size()
	r.timeline.Resize(fyne.NewSize(0, 0))
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	if !r.timeline.ShowOriginal("20") {
		t.Fatalf("expected the original")
	}
	r.timeline.Resize(size)
	if !r.inView("20") || r.timeline.AtEnd() {
		t.Fatalf("expected the original in view")
	}
	chatTimelineAssertLaidOut(t, r.timeline)
}

func TestChatTimelineForgetsRemovedHeights(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.timeline.Update(messages[:5])
	if got := len(r.timeline.heights); got > 5 {
		t.Fatalf("expected the heights of 5 messages at most, got %d", got)
	}
}

func TestChatTimelineTakesTheFocusOfAGoingButton(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.wheel(900)
	canvas := r.window.Canvas()
	canvas.Focus(r.timeline.jumpLatest)
	r.timeline.ScrollToEnd()
	if canvas.Focused() != fyne.Focusable(r.timeline) {
		t.Fatalf("expected the focus on the timeline, got %v", canvas.Focused())
	}
}

func TestChatTimelineMarksTheHoveredArea(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	r.wheel(900)
	key := r.middle()
	area := func() chatRowArea { return r.row(t, key).state.HoverArea }
	r.move(r.at(t, key, 330, 4))
	if area() != chatRowReact {
		t.Fatalf("expected React, got %v", area())
	}
	r.move(r.at(t, key, 350, 4))
	if area() != chatRowReply {
		t.Fatalf("expected Reply, got %v", area())
	}
	r.timeline.SetSendBlocked(true)
	r.move(r.at(t, key, 330, 4))
	if area() != chatRowBubble {
		t.Fatalf("expected a dimmed action to be the bubble, got %v", area())
	}
	// Scrolled away from under the pointer.
	r.move(r.at(t, key, 350, 4))
	r.wheel(2)
	if area() != chatRowReply {
		t.Fatalf("expected Reply still, got %v", area())
	}
	r.timeline.MouseOut()
	if area() != chatRowNowhere {
		t.Fatalf("expected no area, got %v", area())
	}
}

func TestChatTimelineHasNoScrollShadows(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	transparent := func() bool {
		_, _, _, a := theme.CurrentForWidget(r.timeline.scroll).Color(theme.ColorNameShadow, theme.VariantDark).RGBA()

		return a == 0
	}
	if !transparent() {
		t.Fatalf("expected no shadow")
	}
	if got := theme.CurrentForWidget(r.timeline.scroll).Size(theme.SizeNameText); got != theme.Size(theme.SizeNameText) {
		t.Fatalf("expected the rest of the theme, got text size %v", got)
	}

	// Fyne drops the override of what was hidden for a while.
	container.NewThemeOverride(r.timeline.scroll, theme.DefaultTheme())
	if transparent() {
		t.Fatalf("expected the override to be gone")
	}
	r.move(fyne.NewPos(100, 100))
	if !transparent() {
		t.Fatalf("expected no shadow again")
	}
}

func TestChatTimelineOpenForgetsTheChatBefore(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.wheel(2000)
	r.timeline.ShowOriginal("2")
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	if _, ok := r.timeline.heights["2"]; ok {
		t.Fatalf("expected no height of the chat before")
	}
	r.window.Canvas().Focus(r.timeline)
	r.key(fyne.KeyHome)
	for key, row := range r.timeline.shown {
		if row.state.Highlighted {
			t.Fatalf("expected no highlight, got it on %s", key)
		}
	}
}

func TestChatTimelineKeepsTheWayBackFromAJumpToTheEnd(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 200))
	r.wheel(3000)
	r.timeline.ShowOriginal("198")
	if !r.timeline.AtEnd() || !r.timeline.jumpBack.Visible() {
		t.Fatalf("expected the end with a way back, at end %t", r.timeline.AtEnd())
	}
}

func TestChatTimelineScalesTheWayBack(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	messages[50].Message.Body = strings.Repeat("some words here ", 500)
	r.timeline.Open(messages)
	r.timeline.ShowOriginal("50")
	r.wheel(-float32(int(r.timeline.rowHeight(50) / 2)))
	r.timeline.back = nil
	part := func() float32 {
		return (r.timeline.scroll.Offset.Y - r.timeline.tops[50]) / r.timeline.rowHeight(50)
	}
	before := part()
	r.timeline.ShowOriginal("3")
	r.window.Resize(fyne.NewSize(900, 500))
	r.tapButton(t, r.timeline.jumpBack)
	if got := part(); got < before-0.02 || got > before+0.02 {
		t.Fatalf("expected the same part of the message, %v not %v", before, got)
	}
}

func TestChatTimelineTooltipGoesWithThePointer(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.wheel(900)
	key := r.middle()
	r.move(r.at(t, key, 20, 4))
	before := r.tooltip()

	renamed := append([]chatMessageData(nil), messages...)
	renamed[r.timeline.index(key)].SenderName = "renamed"
	r.timeline.Update(renamed)
	if got := r.tooltip(); got != before+" renamed" {
		t.Fatalf("expected new content, got %q", got)
	}
	r.timeline.MouseOut()
	if got := r.tooltip(); got != "" {
		t.Fatalf("expected no tooltip, got %q", got)
	}
}

func TestChatTimelineForgetsAPointerLeftOutside(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	// With messages below the view.
	r.wheel(900)
	r.move(fyne.NewPos(100, 450))
	if r.target() == "" {
		t.Fatalf("expected a target")
	}
	r.timeline.Resize(fyne.NewSize(600, 300))
	if got := r.target(); got != "" {
		t.Fatalf("expected no target below the timeline, got %q", got)
	}
}

func TestChatTimelineDraggedToTheEnd(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 300)
	for i := range messages {
		messages[i].Message.Body = "short"
		if i >= 100 {
			messages[i].Message.Body = strings.Repeat("some words here ", 30)
		}
	}
	// The long messages come after the estimate was made from short ones.
	r.timeline.Open(messages[:100])
	r.timeline.ShowOriginal("0")
	r.timeline.Update(messages)

	bar := (&timelineFixture{timeline: r.timeline}).scrollbar(t)
	bar.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(0, 2000)})
	bar.DragEnd()

	if !r.timeline.AtEnd() {
		t.Fatalf("expected the end, at %v of %v", r.timeline.scroll.Offset.Y, r.timeline.total())
	}
	chatTimelineAssertLaidOut(t, r.timeline)
}

// Nothing can be measured before there is a width.
func TestChatTimelineMeasuresNothingWithoutASize(t *testing.T) {
	r := newChatTimelineRig(t)
	rows := r.timeline.rows
	timeline := newChatTimeline(chatRowKind{
		New: rows.New,
		Height: func(data chatMessageData, width float32) float32 {
			if width <= 0 {
				t.Errorf("measured %s without a width", data.Key)
			}

			return rows.Height(data, width)
		},
	}, chatTimelineEvents{}, nil)
	// The fade after a jump is not to run on its own.
	timeline.after = func(time.Duration, func()) func() { return func() {} }
	timeline.Open(chatTimelineTestMessages(0, 100))
	timeline.ShowOriginal("20")
	timeline.Update(chatTimelineTestMessages(0, 101))
	window := fynetest.NewTempWindow(t, timeline)
	window.SetPadded(false)
	window.Resize(fyne.NewSize(600, 500))

	if timeline.AtEnd() || timeline.shown["20"] == nil {
		t.Fatalf("expected the original in view")
	}
}

func TestChatTimelineInAPaneWithoutHeight(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.wheel(900)
	r.window.Canvas().Focus(r.timeline)
	place := chatTimelinePlaces(r.timeline)[0]
	r.timeline.Resize(fyne.NewSize(600, 0))
	for _, name := range []fyne.KeyName{fyne.KeyUp, fyne.KeyPageDown, fyne.KeyReturn} {
		r.key(name)
	}
	r.timeline.Update(append(messages, chatTimelineTestMessages(100, 1)...))
	r.timeline.ShowOriginal("10")
	r.timeline.Update(messages)
	r.timeline.Resize(fyne.NewSize(600, 500))
	chatTimelineAssertLaidOut(t, r.timeline)
	if !r.inView("10") {
		t.Fatalf("expected the original, was at %v", place)
	}
}

func TestChatTimelineKeepsTheKeyboardsTargetUnderNewMessages(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.window.Canvas().Focus(r.timeline)
	r.key(fyne.KeyUp)
	// Into the gap above the last row.
	r.move(fyne.NewPos(100, r.timeline.tops[99]-r.timeline.scroll.Offset.Y-2))
	// Tall enough to bring a row under the pointer.
	added := chatTimelineTestMessages(100, 1)
	added[0].Message.Body = strings.Repeat("some words here ", 40)
	r.timeline.Update(append(messages, added...))

	active := r.timeline.active
	if got := r.actionRows(); len(got) != 1 || got[0] != active || r.target() != active {
		t.Fatalf("expected the chosen message %s alone, got %v", active, got)
	}
}

// withComposer puts a focused entry below the timeline.
func (r *chatTimelineRig) withComposer() *widget.Entry {
	entry := widget.NewEntry()
	r.window.SetContent(container.NewBorder(nil, entry, nil, nil, r.window.Content()))
	r.window.Canvas().Focus(entry)

	return entry
}

func TestChatTimelineAnIgnoredClickLeavesTheFocus(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 200))
	entry := r.withComposer()
	canvas := r.window.Canvas()
	r.wheel(900)
	r.timeline.ShowOriginal("30")
	focused := func(what string) {
		t.Helper()
		if canvas.Focused() != fyne.Focusable(entry) {
			t.Fatalf("%s: expected the focus on the composer, got %T", what, canvas.Focused())
		}
	}
	onRow := r.at(t, r.middle(), 20, 4)
	between := fyne.NewPos(500, r.row(t, r.middle()).Position().Y-r.timeline.scroll.Offset.Y-2)
	for what, position := range map[string]fyne.Position{"row": onRow, "gap": between} {
		canvas.Focus(entry)
		r.press(position, desktop.MouseButtonPrimary)
		fynetest.TapCanvas(canvas, position)
		focused(what)
		r.press(position, desktop.MouseButtonSecondary)
		canvas.Unfocus()
		r.timeline.TappedSecondary(&fyne.PointEvent{Position: position})
		focused(what + " secondary")
	}
	r.assertCalls(t)

	offset := r.timeline.scroll.Offset.Y
	for _, button := range []*chatButton{r.timeline.jumpBack, r.timeline.jumpLatest} {
		canvas.Focus(entry)
		button.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
		fynetest.TapCanvas(canvas, button.Position().AddXY(4, 4))
		focused(button.label)
		if r.timeline.scroll.Offset.Y != offset || !r.timeline.jumpBack.Visible() {
			t.Fatalf("expected the second click on %q to be ignored", button.label)
		}
	}

	// Later clicks count again.
	r.tapButton(t, r.timeline.jumpLatest)
	if !r.timeline.AtEnd() {
		t.Fatalf("expected the end")
	}
}

func TestChatTimelineIgnoresKeysOnceLeft(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	canvas := r.window.Canvas()
	canvas.Focus(r.timeline)
	// Under a pop-up the canvas cannot drop the focus of its content.
	popUp := widget.NewModalPopUp(widget.NewLabel("over"), canvas)
	popUp.Show()
	r.timeline.Leave()
	popUp.Hide()
	if canvas.Focused() != fyne.Focusable(r.timeline) {
		t.Fatalf("expected the focus to have stayed, got %T", canvas.Focused())
	}
	offset := r.timeline.scroll.Offset.Y
	for _, name := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyUp, fyne.KeyPageUp, fyne.KeyEscape} {
		r.key(name)
	}
	r.assertCalls(t)
	if r.timeline.scroll.Offset.Y != offset || r.target() != "" {
		t.Fatalf("expected the keys to do nothing")
	}

	// The tab is shown again.
	r.timeline.Refresh()
	r.key(fyne.KeyReturn)
	if len(r.calls) != 1 {
		t.Fatalf("expected a menu, got %v", r.calls)
	}

	// A hidden one stays deaf to keys through a refresh.
	r.calls = nil
	popUp.Show()
	r.timeline.Hide()
	popUp.Hide()
	r.timeline.Refresh()
	chatTimelinePressKey(r.timeline, fyne.KeyReturn)
	r.assertCalls(t)
}
