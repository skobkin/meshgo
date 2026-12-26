package ui

import (
	"slices"
	"sort"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	// chatRowGap separates the message rows.
	chatRowGap float32 = 5
	// chatRowDefaultHeight is used until a first row has been measured.
	chatRowDefaultHeight float32 = 56
	// chatEndSlack is the part of a unit which still counts as the end.
	chatEndSlack float32 = 0.5
)

// chatTimeline is a virtualized list of messages. Unlike widget.List it keeps
// its position as "at the end" or "message X, n units below its top", and
// derives the scroll offset from that. So remeasuring, resizing, new and deleted
// messages don't shift what is read.
//
// Only rows in view are measured and have a widget. The others are estimated,
// with their last measured height if they have one.
type chatTimeline struct {
	widget.BaseWidget

	rows   chatRowKind
	scroll *container.Scroll
	body   *fyne.Container

	messages []chatMessageData
	// tops[i] is the top of row i; the last entry is the height of all rows.
	tops    []float32
	heights map[chatRowKey]*chatRowHeight
	// estimate stands for rows never measured. It stays the same until the
	// width or the theme change: a running average would move every unmeasured
	// row, and with them the scrollbar while it is dragged.
	estimate float32
	look     chatTimelineLook

	atEnd  bool
	anchor chatRowKey
	// delta is how far the view starts below the anchor's top.
	delta float32

	shown   map[chatRowKey]*chatShownRow
	spare   []chatRowView
	blocked bool
	// viewed is the offset the rows were last arranged for.
	viewed float32
	// placing is set while the timeline moves the scroll itself.
	placing bool
}

type chatTimelineLook struct {
	width, textSize float32
}

type chatRowHeight struct {
	height float32
	look   chatTimelineLook
	data   chatMessageData
}

type chatShownRow struct {
	view  chatRowView
	data  chatMessageData
	state chatRowState
	bound fyne.Size
	// stale asks for a new Bind, for the colors of a new theme.
	stale bool
}

func newChatTimeline(rows chatRowKind) *chatTimeline {
	t := &chatTimeline{
		rows:    rows,
		atEnd:   true,
		heights: make(map[chatRowKey]*chatRowHeight),
		shown:   make(map[chatRowKey]*chatShownRow),
		tops:    []float32{0},
	}
	t.body = container.New(&chatTimelineBodyLayout{timeline: t})
	t.scroll = container.NewVScroll(t.body)
	t.scroll.OnScrolled = t.scrolled
	t.ExtendBaseWidget(t)

	return t
}

// Open shows another chat, or none, at its end.
func (t *chatTimeline) Open(messages []chatMessageData) {
	clear(t.heights)
	t.estimate = 0
	t.atEnd = true
	t.messages = messages
	t.recompute()
	t.place()
}

// Update shows a new snapshot of the same chat. What was in view stays in view.
func (t *chatTimeline) Update(messages []chatMessageData) {
	before := t.messages
	t.messages = messages
	if !t.atEnd {
		t.keepAnchor(before)
	}
	t.recompute()
	t.place()
}

// ScrollToEnd shows the newest message and follows the chat from then on.
func (t *chatTimeline) ScrollToEnd() {
	t.atEnd = true
	t.place()
}

// AtEnd reports whether the newest message is in view.
func (t *chatTimeline) AtEnd() bool {
	return t.atEnd
}

// SetSendBlocked disables React in the rows.
func (t *chatTimeline) SetSendBlocked(blocked bool) {
	t.blocked = blocked
	t.place()
}

func (t *chatTimeline) CreateRenderer() fyne.WidgetRenderer {
	return &chatTimelineRenderer{timeline: t}
}

func (t *chatTimeline) index(key chatRowKey) int {
	return slices.IndexFunc(t.messages, func(m chatMessageData) bool { return m.Key == key })
}

// keepAnchor moves the position to a neighbour if the anchor is gone.
func (t *chatTimeline) keepAnchor(before []chatMessageData) {
	if t.index(t.anchor) >= 0 {
		return
	}
	at := slices.IndexFunc(before, func(m chatMessageData) bool { return m.Key == t.anchor })
	if at >= 0 {
		left := make(map[chatRowKey]bool, len(t.messages))
		for _, m := range t.messages {
			left[m.Key] = true
		}
		for _, old := range before[at+1:] {
			if left[old.Key] {
				t.anchor, t.delta = old.Key, 0

				return
			}
		}
		for i := at - 1; i >= 0; i-- {
			if left[before[i].Key] {
				t.anchor, t.delta = before[i].Key, 0

				return
			}
		}
	}
	t.atEnd = true
}

func (t *chatTimeline) rowHeight(i int) float32 {
	if known, ok := t.heights[t.messages[i].Key]; ok {
		return known.height
	}
	if t.estimate > 0 {
		return t.estimate
	}

	return chatRowDefaultHeight
}

// recompute rebuilds tops. It is linear, which takes microseconds for the
// thousands of messages of a long session.
func (t *chatTimeline) recompute() {
	t.tops = slices.Grow(t.tops[:0], len(t.messages)+1)
	top := float32(0)
	for i := range t.messages {
		t.tops = append(t.tops, top)
		top += t.rowHeight(i) + chatRowGap
	}
	t.tops = append(t.tops, top)
}

func (t *chatTimeline) total() float32 {
	return max(t.tops[len(t.tops)-1]-chatRowGap, 0)
}

// rowAt is the row which has the content position y.
func (t *chatTimeline) rowAt(y float32) int {
	i := sort.Search(len(t.messages), func(i int) bool { return t.tops[i+1] > y })

	return min(i, len(t.messages)-1)
}

// offset is where the position of the timeline puts the view.
func (t *chatTimeline) offset() float32 {
	last := max(t.total()-t.Size().Height, 0)
	if t.atEnd {
		return last
	}
	i := t.index(t.anchor)
	if i < 0 {
		return last
	}

	return min(max(t.tops[i]+t.delta, 0), last)
}

// measure measures row i unless its height is known for what it shows now, and
// reports whether the height changed.
func (t *chatTimeline) measure(i int) bool {
	data := t.messages[i]
	known, ok := t.heights[data.Key]
	if ok && known.look == t.look && known.data.equal(data) {
		return false
	}
	before := t.rowHeight(i)
	height := t.rows.Height(data, t.look.width)
	t.heights[data.Key] = &chatRowHeight{height: height, look: t.look, data: data}
	if ok && !t.atEnd && data.Key == t.anchor {
		// The view stays inside the anchor: at the same part of it if the row
		// was laid out anew, else as far down as the row still goes.
		if known.look != t.look {
			t.delta *= height / known.height
		}
		t.delta = min(t.delta, height)
	}

	return height != before
}

// scrolled follows the user. Fyne calls it for the wheel and the scrollbar, and
// draws with the offset which the timeline leaves behind.
func (t *chatTimeline) scrolled(position fyne.Position) {
	if t.placing || len(t.messages) == 0 {
		return
	}
	y, height := position.Y, t.Size().Height
	dy := y - t.viewed
	// Small steps are walked, also where Fyne has cut them off at the top or the
	// bottom of the estimated content.
	small := dy > -height && dy < height
	t.atEnd = false
	switch {
	case small:
		i, delta := t.walk(t.rowAt(t.viewed), t.viewed, dy)
		t.anchor, t.delta = t.messages[i].Key, delta
	case y <= 0:
		t.anchor, t.delta = t.messages[0].Key, 0
	case dy > 0 && y >= t.total()-height-chatEndSlack:
		t.atEnd = true
	default:
		i, delta := t.jump(y)
		t.anchor, t.delta = t.messages[i].Key, delta
	}
	t.arrange()
	// Coming down to within a rounding error of the end is coming to the end. A
	// step upwards never is, however small.
	if !t.atEnd && dy > 0 && t.viewed >= t.total()-height-chatEndSlack {
		t.atEnd = true
		t.arrange()
	}
}

// walk moves dy from the view at offset, whose top row is i. It goes row by row
// and measures them, so the content moves by exactly dy however wrong the
// estimates are.
func (t *chatTimeline) walk(i int, offset, dy float32) (int, float32) {
	delta := offset - t.tops[i] + dy
	changed := false
	for delta < 0 && i > 0 {
		i--
		changed = t.measure(i) || changed
		delta += t.rowHeight(i) + chatRowGap
	}
	for i < len(t.messages)-1 && delta >= t.rowHeight(i)+chatRowGap {
		delta -= t.rowHeight(i) + chatRowGap
		i++
		changed = t.measure(i) || changed
	}
	if changed {
		t.recompute()
	}

	return i, max(delta, 0)
}

// jump finds the position for an offset which is too far to walk to, as the
// scrollbar asks for.
func (t *chatTimeline) jump(y float32) (int, float32) {
	i := t.rowAt(y)
	delta := y - t.tops[i]
	// A row seen for the first time gets the same part of its real height, so
	// that dragging does not skip back.
	if before := t.rowHeight(i); t.measure(i) {
		delta *= t.rowHeight(i) / before
		t.recompute()
	}

	return i, delta
}

// place applies the position after a change which did not come from the scroll.
func (t *chatTimeline) place() {
	t.arrange()
	t.placing = true
	t.scroll.Refresh()
	t.placing = false
}

// arrange measures what is in view, shows its rows and sets the offset.
func (t *chatTimeline) arrange() {
	size := t.Size()
	if size.Width <= 0 || size.Height <= 0 {
		return
	}
	look := chatTimelineLook{width: size.Width, textSize: t.Theme().Size(theme.SizeNameText)}
	if look != t.look {
		// The old heights stay as estimates, which are close.
		t.look, t.estimate = look, 0
	}

	first, end := 0, 0
	var offset float32
	// Each row is measured once, which also ends the loop if two messages have
	// the same key.
	measured := make(map[chatRowKey]bool)
	for {
		offset = t.offset()
		first, end = 0, 0
		if len(t.messages) > 0 {
			first, end = t.rowAt(offset), t.rowAt(offset+size.Height)+1
		}
		changed := false
		sum := float32(0)
		for i := first; i < end; i++ {
			if key := t.messages[i].Key; !measured[key] {
				measured[key] = true
				changed = t.measure(i) || changed
			}
			sum += t.rowHeight(i)
		}
		if t.estimate == 0 && end > first {
			t.estimate = sum / float32(end-first)
			changed = true
		}
		if !changed {
			break
		}
		t.recompute()
	}
	// A view which reaches the end follows the chat.
	t.atEnd = t.atEnd || offset >= t.total()-size.Height
	if !t.atEnd && len(t.messages) > 0 {
		// Kept in terms of the first row in view.
		t.anchor, t.delta = t.messages[first].Key, offset-t.tops[first]
	}

	t.show(first, end, size.Width)
	t.body.Resize(fyne.NewSize(size.Width, max(t.total(), size.Height)))
	t.scroll.Offset = fyne.NewPos(0, offset)
	t.viewed = offset
	canvas.Refresh(t.body)
}

// show gives rows first to end a widget, reusing those of rows out of view.
func (t *chatTimeline) show(first, end int, width float32) {
	wanted := make(map[chatRowKey]bool, end-first)
	for _, data := range t.messages[first:end] {
		wanted[data.Key] = true
	}
	for key, row := range t.shown {
		if !wanted[key] {
			t.spare = append(t.spare, row.view)
			delete(t.shown, key)
		}
	}
	objects := make([]fyne.CanvasObject, 0, end-first)
	for i := first; i < end; i++ {
		data := t.messages[i]
		state := chatRowState{SendBlocked: t.blocked}
		row, ok := t.shown[data.Key]
		if !ok {
			row = &chatShownRow{}
			if n := len(t.spare); n > 0 {
				row.view, t.spare = t.spare[n-1], t.spare[:n-1]
			} else {
				row.view = t.rows.New()
			}
			t.shown[data.Key] = row
		}
		row.view.Move(fyne.NewPos(0, t.tops[i]))
		row.view.Resize(fyne.NewSize(width, t.rowHeight(i)))
		size := row.view.Size()
		if !ok || row.stale || row.state != state || row.bound != size || !row.data.equal(data) {
			row.data, row.state, row.bound, row.stale = data, state, size, false
			row.view.Bind(data, state)
		}
		objects = append(objects, row.view)
	}
	t.body.Objects = objects
}

// chatTimelineBodyLayout gives the scrolled content the height of all rows. The
// timeline places the rows itself.
type chatTimelineBodyLayout struct {
	timeline *chatTimeline
}

func (l *chatTimelineBodyLayout) MinSize([]fyne.CanvasObject) fyne.Size {
	return fyne.NewSize(0, l.timeline.total())
}

func (l *chatTimelineBodyLayout) Layout([]fyne.CanvasObject, fyne.Size) {}

type chatTimelineRenderer struct {
	timeline *chatTimeline
}

func (r *chatTimelineRenderer) Destroy() {}

func (r *chatTimelineRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.timeline.scroll}
}

func (r *chatTimelineRenderer) MinSize() fyne.Size {
	return r.timeline.scroll.MinSize()
}

func (r *chatTimelineRenderer) Layout(size fyne.Size) {
	r.timeline.placing = true
	r.timeline.scroll.Resize(size)
	r.timeline.placing = false
	r.timeline.place()
}

// Refresh follows a theme change.
func (r *chatTimelineRenderer) Refresh() {
	for _, row := range r.timeline.shown {
		row.stale = true
	}
	r.timeline.place()
}
