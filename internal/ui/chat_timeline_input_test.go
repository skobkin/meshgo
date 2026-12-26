package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// chatTimelineFakeRow has its areas at fixed places: the sender and indicator
// at the top, the quote below them and the actions right of the bubble.
type chatTimelineFakeRow struct {
	widget.Label

	data  chatMessageData
	state chatRowState
}

func (r *chatTimelineFakeRow) Bind(data chatMessageData, state chatRowState) {
	r.data, r.state = data, state
	r.SetText(data.Message.Body)
}

func (r *chatTimelineFakeRow) areas() []chatRowHit {
	area := func(a chatRowArea, x, y, w, h float32) chatRowHit {
		return chatRowHit{
			Area: a, Position: fyne.NewPos(x, y), Size: fyne.NewSize(w, h),
			Tooltip: func() fyne.CanvasObject {
				return widget.NewLabel(strings.TrimSpace(fmt.Sprintf("%d %s %s", a, r.data.Key, r.data.SenderName)))
			},
		}
	}
	out := []chatRowHit{
		area(chatRowSender, 16, 0, 60, 16),
		area(chatRowIndicator, 80, 0, 40, 16),
		area(chatRowQuote, 16, 16, 200, 8),
		area(chatRowReact, 320, 0, 28, 24),
		area(chatRowReply, 348, 0, 28, 24),
		area(chatRowMore, 376, 0, 28, 24),
	}
	bubble := area(chatRowBubble, 16, 0, 300, r.Size().Height)
	bubble.Tooltip = nil

	return append(out, bubble)
}

func (r *chatTimelineFakeRow) Hit(position fyne.Position) chatRowHit {
	for _, hit := range r.areas() {
		at := position.Subtract(hit.Position)
		if at.X < 0 || at.Y < 0 || at.X >= hit.Size.Width || at.Y >= hit.Size.Height {
			continue
		}
		switch hit.Area {
		case chatRowReact, chatRowReply, chatRowMore:
			if !r.state.Hovered && !r.state.Active {
				continue
			}
			if hit.Area == chatRowReact && (r.state.SendBlocked || !r.data.Actions.React) {
				bubble, _ := r.AreaBounds(chatRowBubble)

				return bubble
			}
		}

		return hit
	}

	return chatRowHit{}
}

func (r *chatTimelineFakeRow) AreaBounds(area chatRowArea) (chatRowHit, bool) {
	for _, hit := range r.areas() {
		if hit.Area == area {
			return hit, true
		}
	}

	return chatRowHit{}, false
}

// chatTimelineRig records what the timeline reports.
type chatTimelineRig struct {
	timeline *chatTimeline
	window   fyne.Window
	layer    *fyne.Container
	calls    []string
	ends     []bool
	anchors  []chatAnchor
	touched  int
	fade     func()
	onCall   func()
	clock    time.Time
}

func (r *chatTimelineRig) call(name string, data chatMessageData, at *chatAnchor) {
	r.calls = append(r.calls, name+" "+string(data.Key))
	if at != nil {
		r.anchors = append(r.anchors, *at)
	}
	if r.onCall != nil {
		r.onCall()
	}
}

func (r *chatTimelineRig) events() chatTimelineEvents {
	anchored := func(name string) func(chatMessageData, chatAnchor, bool) {
		return func(data chatMessageData, at chatAnchor, byKeyboard bool) {
			r.call(fmt.Sprintf("%s %t", name, byKeyboard), data, &at)
		}
	}

	return chatTimelineEvents{
		Menu:       anchored("menu"),
		React:      anchored("react"),
		Details:    anchored("details"),
		Reply:      func(data chatMessageData) { r.call("reply", data, nil) },
		NodeInfo:   func(data chatMessageData) { r.call("node", data, nil) },
		Escape:     func() { r.call("escape", chatMessageData{}, nil) },
		Interacted: func() { r.touched++ },
		AtEndChanged: func(atEnd bool) {
			r.ends = append(r.ends, atEnd)
			if r.onCall != nil {
				r.onCall()
			}
		},
	}
}

func newChatTimelineRig(t *testing.T) *chatTimelineRig {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()

	r := &chatTimelineRig{layer: container.NewWithoutLayout(), clock: time.Now()}
	r.timeline = newChatTimeline(chatRowKind{
		New: func() chatRowView {
			row := &chatTimelineFakeRow{}
			row.ExtendBaseWidget(row)

			return row
		},
		Height: func(data chatMessageData, width float32) float32 {
			return 24 + 20*float32(len(wrapChatText(data.Message.Body, width*0.8, 14, fyne.TextStyle{})))
		},
	}, r.events(), widgets.NewHoverTooltipManager(r.layer))
	r.timeline.now = func() time.Time { return r.clock }
	r.timeline.after = func(_ time.Duration, done func()) func() {
		r.fade = done

		return func() {}
	}
	r.window = fynetest.NewTempWindow(t, container.NewStack(r.timeline, r.layer))
	r.window.SetPadded(false)
	r.window.Resize(fyne.NewSize(600, 500))

	return r
}

// chatTimelineTestMessages all have a sender, a quote of the first and every
// action.
func chatTimelineTestMessages(from, count int) []chatMessageData {
	out := fakeTimelineMessages(from, count)
	for i := range out {
		out[i].Actions = chatMessageActions{
			CopyText: true, Details: true, React: true, Reply: true, ShowOriginal: true, NodeInfo: true,
		}
		out[i].Quote = &chatQuote{Available: true, Target: "0", TargetID: "0"}
	}

	return out
}

// row is the widget of the message.
func (r *chatTimelineRig) row(t *testing.T, key chatRowKey) *chatTimelineFakeRow {
	t.Helper()
	shown, ok := r.timeline.shown[key]
	if !ok {
		t.Fatalf("%s has no row", key)
	}

	return shown.view.(*chatTimelineFakeRow)
}

// at is a point of a message's row on the canvas.
func (r *chatTimelineRig) at(t *testing.T, key chatRowKey, x, y float32) fyne.Position {
	t.Helper()

	return fyne.NewPos(x, r.row(t, key).Position().Y-r.timeline.scroll.Offset.Y+y)
}

// middle is a message which is fully in view, away from its ends.
func (r *chatTimelineRig) middle() chatRowKey {
	first, last := r.timeline.inView()

	return r.timeline.messages[(first+last)/2].Key
}

// under is the message whose row covers a height of the view.
func (r *chatTimelineRig) under(y float32) chatRowKey {
	y += r.timeline.scroll.Offset.Y
	for i, m := range r.timeline.messages {
		if y >= r.timeline.tops[i] && y < r.timeline.tops[i]+r.timeline.rowHeight(i) {
			return m.Key
		}
	}

	return ""
}

func (r *chatTimelineRig) move(position fyne.Position) {
	fynetest.MoveMouse(r.window.Canvas(), position)
}

// press is MouseDown as the desktop driver sends it before a tap.
func (r *chatTimelineRig) press(position fyne.Position, button desktop.MouseButton) {
	r.timeline.MouseDown(&desktop.MouseEvent{
		PointEvent: fyne.PointEvent{Position: position}, Button: button,
	})
}

// click is a click long after whatever happened before.
func (r *chatTimelineRig) click(position fyne.Position) {
	r.clock = r.clock.Add(time.Minute)
	r.move(position)
	r.press(position, desktop.MouseButtonPrimary)
	fynetest.TapCanvas(r.window.Canvas(), position)
}

func (r *chatTimelineRig) wheel(dy float32) {
	fynetest.Scroll(r.window.Canvas(), fyne.NewPos(100, 100), 0, dy)
}

func (r *chatTimelineRig) tooltip() string {
	if len(r.layer.Objects) == 0 {
		return ""
	}
	for _, object := range fynetest.LaidOutObjects(r.layer.Objects[0]) {
		if label, ok := object.(*widget.Label); ok {
			return label.Text
		}
	}

	return "?"
}

func (r *chatTimelineRig) assertCalls(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(r.calls, want) {
		t.Fatalf("expected calls %q, got %q", want, r.calls)
	}
	r.calls = nil
}

func TestChatTimelineLooksForTheHoveredRowAgain(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	const y = 250
	check := func(change string) {
		t.Helper()
		want := r.under(y)
		data, ok := r.timeline.ReplyTarget()
		if ok != (want != "") || data.Key != want {
			t.Fatalf("after %s: expected target %q, got %q", change, want, data.Key)
		}
		for key, row := range r.timeline.shown {
			if got := row.view.(*chatTimelineFakeRow); got.state.Hovered != (key == want) || got.data.Key != key {
				t.Fatalf("after %s: %s is hovered %t and shows %s", change, key, got.state.Hovered, got.data.Key)
			}
		}
	}

	r.move(fyne.NewPos(100, y))
	check("moving")
	before := r.under(y)
	r.wheel(170)
	if r.under(y) == before {
		t.Fatalf("expected the wheel to bring another row")
	}
	check("the wheel")
	r.timeline.ScrollToEnd()
	check("scrolling to the end")
	r.timeline.Update(append(slices.Clone(messages), chatTimelineTestMessages(100, 3)...))
	check("new messages")
	r.window.Resize(fyne.NewSize(450, 450))
	check("resizing")
	r.timeline.Open(chatTimelineTestMessages(500, 40))
	check("another chat")

	r.timeline.MouseOut()
	if _, ok := r.timeline.ReplyTarget(); ok {
		t.Fatalf("expected no target without a pointer")
	}
}

func TestChatTimelineReportsEveryActionOnce(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	r.wheel(600)
	key := r.middle()
	for _, step := range []struct {
		x, y float32
		want string
	}{
		{20, 4, "node " + string(key)},
		{90, 4, "details false " + string(key)},
		{330, 4, "react false " + string(key)},
		{350, 4, "reply " + string(key)},
		{380, 4, "menu false " + string(key)},
	} {
		r.click(r.at(t, key, step.x, step.y))
		r.assertCalls(t, step.want)
		if r.timeline.marked {
			t.Fatalf("expected no mark after a click")
		}
	}
	// The anchor is the area which was clicked.
	want := chatAnchor{Position: r.at(t, key, 376, 0), Size: fyne.NewSize(28, 24)}
	if got := r.anchors[len(r.anchors)-1]; got != want {
		t.Fatalf("expected the menu at %v, got %v", want, got)
	}
	if r.window.Canvas().Focused() != fyne.Focusable(r.timeline) {
		t.Fatalf("expected a click to focus the timeline")
	}

	// The bubble and empty room do nothing by a click.
	r.click(r.at(t, key, 150, 30))
	r.click(r.at(t, key, 500, 30))
	r.assertCalls(t)

	position := r.at(t, key, 500, 30)
	r.move(position)
	r.press(position, desktop.MouseButtonSecondary)
	r.timeline.TappedSecondary(&fyne.PointEvent{Position: position, AbsolutePosition: position})
	r.assertCalls(t, "menu false "+string(key))
	if got := r.anchors[len(r.anchors)-1]; got != (chatAnchor{Position: position}) {
		t.Fatalf("expected the menu at the pointer, got %v", got)
	}

	// The quote jumps without an event.
	r.click(r.at(t, key, 20, 18))
	r.assertCalls(t)
	if !r.row(t, "0").state.Highlighted {
		t.Fatalf("expected the original to be highlighted")
	}
}

func TestChatTimelineIgnoresWhatAMessageDoesNotAllow(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	for i := range messages {
		messages[i].Actions = chatMessageActions{}
	}
	r.timeline.Open(messages)
	r.wheel(600)
	key := r.middle()
	offset := r.timeline.scroll.Offset.Y
	for _, at := range []fyne.Position{{X: 20, Y: 4}, {X: 90, Y: 4}, {X: 20, Y: 18}, {X: 330, Y: 4}, {X: 350, Y: 4}} {
		r.click(r.at(t, key, at.X, at.Y))
		if r.timeline.Cursor() != desktop.DefaultCursor {
			t.Fatalf("expected the default cursor at %v", at)
		}
	}
	r.assertCalls(t)
	if r.timeline.scroll.Offset.Y != offset {
		t.Fatalf("expected no jump")
	}
	r.move(r.at(t, key, 380, 4))
	if r.timeline.Cursor() != desktop.PointerCursor {
		t.Fatalf("expected a pointer over More")
	}

	for i := range messages {
		messages[i] = chatTimelineTestMessages(i, 1)[0]
	}
	r.timeline.Update(messages)
	r.timeline.SetSendBlocked(true)
	r.click(r.at(t, key, 330, 4))
	r.assertCalls(t)
	if !r.row(t, key).state.SendBlocked {
		t.Fatalf("expected the row to be blocked")
	}
	r.timeline.Update(append(messages, chatTimelineTestMessages(100, 1)...))
	r.timeline.ScrollToEnd()
	if !r.row(t, "100").state.SendBlocked {
		t.Fatalf("expected later rows to be blocked")
	}
}

func TestChatTimelinePressOnAPartWhichMovedDoesNothing(t *testing.T) {
	r := newChatTimelineRig(t)
	r.timeline.Open(chatTimelineTestMessages(0, 100))
	r.wheel(600)
	key := r.middle()
	position := r.at(t, key, 350, 4)
	r.move(position)
	r.press(position, desktop.MouseButtonPrimary)
	r.wheel(100)
	// The release is where a row has another Reply now, or none.
	fynetest.TapCanvas(r.window.Canvas(), position)
	r.assertCalls(t)

	// Nor after another chat was opened under it.
	r.press(position, desktop.MouseButtonPrimary)
	r.timeline.Open(chatTimelineTestMessages(500, 100))
	fynetest.TapCanvas(r.window.Canvas(), position)
	r.assertCalls(t)

	// The next click counts again.
	key = r.middle()
	r.click(r.at(t, key, 350, 4))
	r.assertCalls(t, "reply "+string(key))
}

func TestChatTimelineTooltips(t *testing.T) {
	r := newChatTimelineRig(t)
	messages := chatTimelineTestMessages(0, 100)
	r.timeline.Open(messages)
	r.wheel(600)
	key := r.middle()
	sender := fmt.Sprintf("%d %s", chatRowSender, key)

	r.move(r.at(t, key, 20, 4))
	if got := r.tooltip(); got != sender {
		t.Fatalf("expected %q, got %q", sender, got)
	}
	r.move(r.at(t, key, 90, 4))
	if got := r.tooltip(); got != fmt.Sprintf("%d %s", chatRowIndicator, key) {
		t.Fatalf("expected the indicator's tooltip, got %q", got)
	}
	r.move(r.at(t, key, 150, 30))
	if got := r.tooltip(); got != "" {
		t.Fatalf("expected no tooltip over the bubble, got %q", got)
	}

	// An update which leaves the row where it is keeps the tooltip.
	r.move(r.at(t, key, 20, 4))
	r.timeline.Update(append(slices.Clone(messages), chatTimelineTestMessages(100, 1)...))
	if got := r.tooltip(); got != sender {
		t.Fatalf("expected the tooltip to stay, got %q", got)
	}
	r.wheel(3)
	if got := r.tooltip(); got != "" {
		t.Fatalf("expected the tooltip to go with its row, got %q", got)
	}
	r.move(r.at(t, key, 21, 4))
	if got := r.tooltip(); got != sender {
		t.Fatalf("expected it back on a move, got %q", got)
	}
	r.timeline.Hide()
	if got := r.tooltip(); got != "" {
		t.Fatalf("expected no tooltip of a hidden timeline, got %q", got)
	}
	if _, ok := r.timeline.ReplyTarget(); ok {
		t.Fatalf("expected no target of a hidden timeline")
	}
}

func TestChatTimelineSurvivesHandlersWhichChangeIt(t *testing.T) {
	long := strings.Repeat("some words here ", 100)
	for name, change := range map[string]func(*chatTimeline){
		"open":     func(t *chatTimeline) { t.Open(chatTimelineTestMessages(500, 30)) },
		"clear":    func(t *chatTimeline) { t.Open(nil) },
		"update":   func(t *chatTimeline) { t.Update(chatTimelineTestMessages(0, 3)) },
		"original": func(t *chatTimeline) { t.ShowOriginal("0") },
		"end":      func(t *chatTimeline) { t.ScrollToEnd() },
	} {
		t.Run(name, func(t *testing.T) {
			r := newChatTimelineRig(t)
			messages := chatTimelineTestMessages(0, 100)
			messages[50].Message.Body = long
			busy := false
			r.onCall = func() {
				if !busy {
					busy = true
					change(r.timeline)
					busy = false
				}
			}
			r.timeline.Open(messages)
			r.wheel(600)
			r.timeline.ShowOriginal("10")
			r.window.Canvas().Focus(r.timeline)
			for _, key := range []fyne.KeyName{fyne.KeyHome, fyne.KeyEnd, fyne.KeyPageUp, fyne.KeyReturn, fyne.KeyEscape, fyne.KeyUp} {
				chatTimelinePressKey(r.timeline, key)
				chatTimelineAssertLaidOut(t, r.timeline)
			}
			if len(r.timeline.messages) > 0 {
				r.click(r.at(t, r.middle(), 350, 4))
			}
			if len(r.timeline.messages) > 0 {
				r.click(r.at(t, r.middle(), 380, 4))
			}
			r.timeline.ScrollToEnd()
			r.window.Resize(fyne.NewSize(450, 400))
			chatTimelineAssertLaidOut(t, r.timeline)
		})
	}
}
