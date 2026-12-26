package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

type fakeChatRow struct {
	widget.Label

	key chatRowKey
	// boundSize is the size the row had in its last Bind.
	boundSize fyne.Size
	binds     int
}

func (r *fakeChatRow) Bind(data chatMessageData, _ chatRowState) {
	r.key = data.Key
	r.boundSize = r.Size()
	r.binds++
	r.SetText(data.Message.Body)
}

func (r *fakeChatRow) Hit(fyne.Position) chatRowHit { return chatRowHit{} }

func (r *fakeChatRow) AreaBounds(chatRowArea) (chatRowHit, bool) { return chatRowHit{}, false }

type timelineFixture struct {
	timeline *chatTimeline
	window   fyne.Window
	measured int
	made     int
}

// newTimelineFixture builds a timeline whose rows are as high as their wrapped
// text, as a message row would be.
func newTimelineFixture(t *testing.T) *timelineFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	// Else Fyne drops renderers in between, and with them the scrollbar in use.
	refreshFyneCacheClock()

	f := &timelineFixture{}
	f.timeline = newChatTimeline(chatRowKind{
		New: func() chatRowView {
			f.made++
			row := &fakeChatRow{}
			row.ExtendBaseWidget(row)

			return row
		},
		Height: func(data chatMessageData, width float32) float32 {
			f.measured++

			return 24 + 20*float32(len(wrapChatText(data.Message.Body, width*0.8, 14, fyne.TextStyle{})))
		},
	}, chatTimelineEvents{}, nil)
	f.window = fynetest.NewTempWindow(t, f.timeline)
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(600, 500))

	return f
}

// fakeTimelineMessages have bodies of one to about six lines.
func fakeTimelineMessages(from, count int) []chatMessageData {
	out := make([]chatMessageData, 0, count)
	for i := from; i < from+count; i++ {
		data := chatMessageData{Key: chatRowKey(fmt.Sprint(i))}
		data.Message.Body = fmt.Sprintf("message %d ", i) + strings.Repeat("some words here ", (i*7)%16)
		out = append(out, data)
	}

	return out
}

// top is the message at the top of the view and where its top is from there.
func (f *timelineFixture) top(t *testing.T) (chatRowKey, float32) {
	t.Helper()
	offset := f.timeline.scroll.Offset.Y
	for _, object := range f.timeline.body.Objects {
		row := object.(*fakeChatRow)
		// Above the first message is only its gap.
		if y := row.Position().Y; (y <= offset || offset < chatRowGap) && y+row.Size().Height+chatRowGap > offset {
			return row.key, y - offset
		}
	}
	t.Fatalf("no row at %v", offset)

	return "", 0
}

// assertFilled checks that the view has no hole and that the end is where the
// timeline says.
func (f *timelineFixture) assertFilled(t *testing.T) {
	t.Helper()
	offset, height := f.timeline.scroll.Offset.Y, f.timeline.Size().Height
	objects := f.timeline.body.Objects
	if len(objects) == 0 {
		t.Fatalf("no rows")
	}
	first, last := objects[0], objects[len(objects)-1]
	if first.Position().Y > offset+chatRowGap {
		t.Fatalf("hole above the first row: %v below %v", first.Position().Y, offset)
	}
	bottom := last.Position().Y + last.Size().Height
	if f.timeline.AtEnd() {
		if d := bottom + chatRowGap - (offset + height); d > 0.5 || d < -0.5 {
			t.Fatalf("expected the last row at the bottom, off by %v", d)
		}
	} else if bottom+chatRowGap < offset+height {
		t.Fatalf("hole below the last row")
	}
}

func (f *timelineFixture) wheel(dy float32) {
	fynetest.Scroll(f.window.Canvas(), fyne.NewPos(100, 100), 0, dy)
}

// scrollbar is the thumb of the timeline, which is only reachable as Draggable.
// It comes from the renderers in use: fynetest.LaidOutObjects would build
// detached ones.
func (f *timelineFixture) scrollbar(t *testing.T) fyne.Draggable {
	t.Helper()
	for _, area := range fynetest.WidgetRenderer(f.timeline.scroll).Objects() {
		widget, ok := area.(fyne.Widget)
		if !ok || !area.Visible() || !strings.HasSuffix(fmt.Sprintf("%T", area), ".scrollBarArea") {
			continue
		}
		for _, object := range fynetest.WidgetRenderer(widget).Objects() {
			if drag, ok := object.(fyne.Draggable); ok {
				return drag
			}
		}
	}
	t.Fatalf("scrollbar not found")

	return nil
}

func TestChatTimelineMeasuresOnlyRowsInView(t *testing.T) {
	f := newTimelineFixture(t)

	f.timeline.Open(fakeTimelineMessages(0, 5000))
	f.assertFilled(t)
	if !f.timeline.AtEnd() || f.measured > 30 || f.made > 30 {
		t.Fatalf("expected only rows in view: measured %d, widgets %d", f.measured, f.made)
	}
	if got := f.timeline.body.Objects[len(f.timeline.body.Objects)-1].(*fakeChatRow).key; got != "4999" {
		t.Fatalf("expected the newest message last, got %s", got)
	}

	f.measured = 0
	f.window.Resize(fyne.NewSize(450, 500))
	f.assertFilled(t)
	if !f.timeline.AtEnd() || f.measured > 30 {
		t.Fatalf("expected only rows in view after resizing, measured %d", f.measured)
	}
}

func TestChatTimelineKeepsPosition(t *testing.T) {
	f := newTimelineFixture(t)
	messages := fakeTimelineMessages(100, 200)
	f.timeline.Open(messages)
	f.wheel(900)
	if f.timeline.AtEnd() {
		t.Fatalf("expected to have scrolled up")
	}
	key, y := f.top(t)
	check := func(change string) {
		t.Helper()
		f.assertFilled(t)
		gotKey, gotY := f.top(t)
		if gotKey != key || gotY < y-0.01 || gotY > y+0.01 {
			t.Fatalf("after %s: expected %s at %v, got %s at %v", change, key, y, gotKey, gotY)
		}
	}

	messages = append(messages, fakeTimelineMessages(300, 5)...)
	f.timeline.Update(messages)
	check("new messages")

	messages = append(fakeTimelineMessages(50, 50), messages...)
	f.timeline.Update(messages)
	check("messages inserted above")

	messages = messages[60:]
	f.timeline.Update(messages)
	check("messages deleted above")

	f.window.Resize(fyne.NewSize(600, 400))
	check("a lower window")

	longer := append([]chatMessageData(nil), messages...)
	for i := range longer {
		if longer[i].Key < key {
			longer[i].Message.Body += strings.Repeat(" grown", 40)
		}
	}
	f.timeline.Update(longer)
	check("rows above growing")

	f.window.Resize(fyne.NewSize(350, 500))
	f.assertFilled(t)
	if got, _ := f.top(t); got != key {
		t.Fatalf("expected %s to stay on top of a narrower window, got %s", key, got)
	}

	f.timeline.ScrollToEnd()
	f.assertFilled(t)
	if !f.timeline.AtEnd() {
		t.Fatalf("expected the end")
	}
	f.timeline.Update(append(longer, fakeTimelineMessages(400, 1)...))
	f.assertFilled(t)
	if got := f.timeline.body.Objects[len(f.timeline.body.Objects)-1].(*fakeChatRow).key; got != "400" {
		t.Fatalf("expected a timeline at its end to follow, got %s", got)
	}
}

func TestChatTimelineKeepsItsPlaceWhenTheAnchorGoes(t *testing.T) {
	f := newTimelineFixture(t)
	messages := fakeTimelineMessages(0, 100)
	f.timeline.Open(messages)
	f.wheel(900)
	key, _ := f.top(t)
	at := f.timeline.index(key)

	next := messages[at+1].Key
	y := f.timeline.shown[next].view.Position().Y - f.timeline.scroll.Offset.Y

	f.timeline.Update(append(append([]chatMessageData(nil), messages[:at]...), messages[at+1:]...))

	f.assertFilled(t)
	if got := f.timeline.shown[next].view.Position().Y - f.timeline.scroll.Offset.Y; got < y-0.01 || got > y+0.01 {
		t.Fatalf("expected the next message to stay at %v, got %v", y, got)
	}
}

func TestChatTimelineScrolling(t *testing.T) {
	f := newTimelineFixture(t)
	f.timeline.Open(fakeTimelineMessages(0, 500))

	// The wheel moves the content by what it says, also over unmeasured rows.
	for range 20 {
		key, y := f.top(t)
		f.wheel(60)
		f.assertFilled(t)
		row, ok := f.timeline.shown[key]
		if !ok {
			t.Fatalf("expected %s to stay in view", key)
		}
		moved := row.view.Position().Y - f.timeline.scroll.Offset.Y - y
		if moved < 59 || moved > 61 {
			t.Fatalf("expected the content to move by 60, got %v", moved)
		}
	}
	for range 40 {
		f.wheel(-60)
	}
	f.assertFilled(t)
	if !f.timeline.AtEnd() {
		t.Fatalf("expected to reach the end by the wheel")
	}

	// Dragging the thumb up never goes back down.
	bar := f.scrollbar(t)
	last := 500
	for range 150 {
		bar.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(0, -4)})
		f.assertFilled(t)
		key, _ := f.top(t)
		at := f.timeline.index(key)
		if at > last {
			t.Fatalf("the view went back from message %d to %d", last, at)
		}
		last = at
	}
	bar.DragEnd()
	if last != 0 {
		t.Fatalf("expected to reach the first message, got %d", last)
	}
}

func TestChatTimelineStaysInTheTopRowWhenItsHeightChanges(t *testing.T) {
	f := newTimelineFixture(t)
	f.window.Resize(fyne.NewSize(350, 500))
	messages := fakeTimelineMessages(100, 100)
	messages[50].Message.Body = strings.Repeat("some words here ", 60)
	f.timeline.Open(messages)
	// Up to where much of the long message is above the view.
	for range 500 {
		f.wheel(20)
		if key, y := f.top(t); key == "150" && y >= -300 {
			break
		}
	}
	key, y := f.top(t)
	if key != "150" || y > -200 {
		t.Fatalf("expected to be inside the long message, got %s at %v", key, y)
	}

	f.window.Resize(fyne.NewSize(900, 500))
	f.assertFilled(t)
	if got, _ := f.top(t); got != key {
		t.Fatalf("expected %s to stay on top of a wider window, got %s", key, got)
	}
	f.window.Resize(fyne.NewSize(350, 500))
	if got, gotY := f.top(t); got != key || gotY < y-1 || gotY > y+1 {
		t.Fatalf("expected %s at %v again, got %s at %v", key, y, got, gotY)
	}

	// The next message stays where it is when the top one gets short.
	next := func() float32 { return f.timeline.tops[f.timeline.index("151")] - f.timeline.scroll.Offset.Y }
	before := next()
	shorter := slices.Clone(messages)
	shorter[50].Message.Body = "short"
	f.timeline.Update(shorter)
	f.assertFilled(t)
	if got := next(); got < before-0.01 || got > before+0.01 {
		t.Fatalf("expected the next message to stay at %v, got %v", before, got)
	}
}

func TestChatTimelineLeavesTheEndInSmallSteps(t *testing.T) {
	f := newTimelineFixture(t)
	f.timeline.Open(fakeTimelineMessages(0, 100))
	end := f.timeline.scroll.Offset.Y

	// Touchpads send less than a unit at a time.
	for range 100 {
		f.wheel(0.4)
	}

	if moved := end - f.timeline.scroll.Offset.Y; moved < 39 || moved > 41 || f.timeline.AtEnd() {
		t.Fatalf("expected to have moved by 40, got %v, at end %t", moved, f.timeline.AtEnd())
	}
	for range 100 {
		f.wheel(-0.4)
	}
	if !f.timeline.AtEnd() {
		t.Fatalf("expected to reach the end again")
	}
}

func TestChatTimelineWheelStopsAtTheEstimatedTop(t *testing.T) {
	f := newTimelineFixture(t)
	messages := fakeTimelineMessages(0, 12)
	for i := range messages {
		messages[i].Message.Body = "x"
	}
	messages[0].Message.Body = strings.Repeat("some words here ", 200)
	f.timeline.Open(messages)
	if offset := f.timeline.scroll.Offset.Y; offset <= 0 || offset >= 100 {
		t.Fatalf("expected little estimated content above, got %v", offset)
	}
	key, y := f.top(t)

	f.wheel(100)

	f.assertFilled(t)
	row, ok := f.timeline.shown[key]
	if !ok {
		t.Fatalf("expected %s to stay in view", key)
	}
	moved := row.view.Position().Y - f.timeline.scroll.Offset.Y - y
	if moved <= 0 || moved > 101 {
		t.Fatalf("expected the content to move by at most 100, got %v", moved)
	}
}

func TestChatTimelineBindsRowsAfterSizingThem(t *testing.T) {
	f := newTimelineFixture(t)
	f.timeline.Open(fakeTimelineMessages(0, 100))
	check := func(change string) {
		t.Helper()
		for _, object := range f.timeline.body.Objects {
			if row := object.(*fakeChatRow); row.boundSize != row.Size() {
				t.Fatalf("after %s: bound at %v, has %v", change, row.boundSize, row.Size())
			}
		}
	}
	check("opening")
	f.window.Resize(fyne.NewSize(400, 500))
	check("resizing")

	// New colors reach the rows only through Bind.
	row := f.timeline.body.Objects[0].(*fakeChatRow)
	binds := row.binds
	f.timeline.Refresh()
	if row.binds == binds {
		t.Fatalf("expected a refresh to bind the rows again")
	}
}

func TestChatTimelineSurvivesDuplicateKeys(t *testing.T) {
	f := newTimelineFixture(t)
	messages := fakeTimelineMessages(0, 2)
	messages[1].Key = messages[0].Key

	f.timeline.Open(messages)

	if len(f.timeline.body.Objects) == 0 {
		t.Fatalf("expected rows")
	}
}
