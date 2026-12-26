package ui

import (
	"slices"
	"sort"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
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
// An update keeps the first message which starts in view where it is, so that
// what changes above it, also in a row cut by the top edge, moves nothing below.
//
// Only rows in view are measured and have a widget. The others are estimated,
// with their last measured height if they have one. A day separator is an item
// of its own above the first message of a day. The anchor is always a message.
//
// Events are called last, when the state is settled, so a handler may open,
// update or jump.
type chatTimeline struct {
	widget.BaseWidget

	rows   chatRowKind
	scroll *container.Scroll
	body   *fyne.Container
	// surface is the scroll in a theme without the scroll shadows.
	surface *container.ThemeOverride
	wheel   *chatTimelineWheel

	messages []chatMessageData
	// dayStart[i] is set if a day separator stands above message i.
	dayStart []bool
	// tops[i] is the top of message i, below its separator; the last entry is
	// the height of the content. A gap stands before the first and after the
	// last item.
	tops    []float32
	heights map[chatRowKey]*chatRowHeight
	// estimate stands for rows never measured. It stays the same until the
	// width or the theme change: a running average would move every unmeasured
	// row, and with them the scrollbar while it is dragged.
	estimate float32
	look     chatTimelineLook

	atEnd  bool
	anchor chatRowKey
	// delta is how far the view starts below the anchor's top. It is negative if
	// the view starts above it.
	delta float32

	shown   map[chatRowKey]*chatShownRow
	spare   []chatRowView
	blocked bool
	// viewed is the offset the rows were last arranged for.
	viewed float32
	// placing is set while the timeline moves the scroll itself.
	placing bool
	// wasAtEnd and reported are atEnd as it was last settled and last told.
	wasAtEnd, reported bool

	events   chatTimelineEvents
	tooltips *widgets.HoverTooltipManager

	days     []*themedText
	usedDays int
	// dayTimes are those of the separators in view.
	dayTimes             []time.Time
	jumpLatest, jumpBack *chatButton

	// pointer is relative to the timeline and counts while inside is set.
	pointer  fyne.Position
	inside   bool
	hoverKey chatRowKey
	press    *chatTimelinePart
	tip      *chatTimelineTip
	// covered is set while a pop-up is open over the messages, which have no
	// tooltips then.
	covered bool

	// active is the message of the keyboard. It is marked while the timeline is
	// focused and was last used by keys, not by the pointer.
	active                 chatRowKey
	focused, marked, quiet bool
	// armed is the key pressed on the timeline and not yet acted on. Repeats of
	// a held key come without a KeyDown.
	armed fyne.KeyName
	// left ignores keys after Leave or Hide: under a pop-up the focus cannot be
	// dropped and stays with the timeline.
	left bool
	// ignored is the held press if it is one to ignore.
	ignored *chatTimelineIgnored

	highlight    chatRowKey
	highlightRun int
	stopFade     func()
	// back are the places to return to from jumps, the latest last.
	back []chatTimelinePlace
	// deaf is until when presses are ignored after a jump.
	deaf time.Time

	// modifiers reports the held keys, which key events don't carry.
	modifiers func() fyne.KeyModifier
	now       func() time.Time
	after     func(time.Duration, func()) (stop func())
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

// newChatTimeline makes an empty timeline. tooltips may be nil.
//
// The highlight of an original fades by a timer, which hands over to
// scheduleOnUI. Tests of the tab which jump to a quote need useQueuedUI, which
// replaces that.
func newChatTimeline(
	rows chatRowKind, events chatTimelineEvents, tooltips *widgets.HoverTooltipManager,
) *chatTimeline {
	t := &chatTimeline{
		rows:      rows,
		events:    events,
		tooltips:  tooltips,
		atEnd:     true,
		wasAtEnd:  true,
		reported:  true,
		heights:   make(map[chatRowKey]*chatRowHeight),
		shown:     make(map[chatRowKey]*chatShownRow),
		tops:      []float32{0},
		modifiers: nodesKeyModifiers,
		now:       time.Now,
		after:     chatTimelineAfter,
	}
	t.body = container.New(&chatTimelineBodyLayout{timeline: t})
	t.scroll = container.NewVScroll(t.body)
	t.scroll.OnScrolled = t.scrolled
	t.surface = container.NewThemeOverride(t.scroll, chatTimelineTheme{})
	t.wheel = newChatTimelineWheel(t)
	t.newButtons()
	t.ExtendBaseWidget(t)

	return t
}

// Open shows another chat, or none, at its end. It forgets the active message
// and the way back from a quote.
func (t *chatTimeline) Open(messages []chatMessageData) {
	clear(t.heights)
	t.estimate = 0
	t.atEnd = true
	t.active, t.back = "", nil
	t.forgetPress()
	t.unhighlight()
	t.hideTip()
	t.setMessages(messages)
	t.recompute()
	t.place()
	t.settle(false)
}

// Update shows a new snapshot of the same chat. What was in view stays in view.
func (t *chatTimeline) Update(messages []chatMessageData) {
	before := t.messages
	t.pinFirstStart(messages)
	t.setMessages(messages)
	t.keepKeys(before)
	t.forgetHeights()
	t.recompute()
	t.place()
	t.settle(false)
}

// firstStart is the first message which starts in view and passes keep, else
// the one cut by the top edge. delta is that of the view from its top.
func (t *chatTimeline) firstStart(keep func(chatRowKey) bool) (i int, delta float32, starts bool) {
	offset := t.scroll.Offset.Y
	first := t.rowAt(offset)
	for i := first; i < len(t.messages) && t.tops[i] < offset+t.Size().Height; i++ {
		if t.tops[i] >= offset-chatEndSlack && keep(t.messages[i].Key) {
			return i, offset - t.tops[i], true
		}
	}

	return first, offset - t.tops[first], false
}

// pinFirstStart anchors the view, before an update, to what stays in place.
func (t *chatTimeline) pinFirstStart(next []chatMessageData) {
	if t.atEnd || len(t.messages) == 0 || t.Size().Height <= 0 {
		return
	}
	stays := func(key chatRowKey) bool {
		return slices.ContainsFunc(next, func(m chatMessageData) bool { return m.Key == key })
	}
	if i, delta, starts := t.firstStart(stays); starts {
		t.anchor, t.delta = t.messages[i].Key, delta
	}
}

// forgetHeights drops those of removed messages.
func (t *chatTimeline) forgetHeights() {
	found := 0
	for _, m := range t.messages {
		if _, ok := t.heights[m.Key]; ok {
			found++
		}
	}
	// Mostly nothing is gone, which needs no new map.
	if found == len(t.heights) {
		return
	}
	kept := make(map[chatRowKey]*chatRowHeight, found)
	for _, m := range t.messages {
		if known, ok := t.heights[m.Key]; ok {
			kept[m.Key] = known
		}
	}
	t.heights = kept
}

// ScrollToEnd shows the newest message and follows the chat from then on.
func (t *chatTimeline) ScrollToEnd() {
	t.atEnd = true
	t.back = nil
	t.place()
	t.settle(false)
}

// AtEnd reports whether the newest message is in view.
func (t *chatTimeline) AtEnd() bool {
	return t.atEnd
}

// SetSendBlocked disables React in the rows.
func (t *chatTimeline) SetSendBlocked(blocked bool) {
	t.blocked = blocked
	t.restate()
	t.settle(false)
}

// settle follows every change of what is shown. pointerMoved is set if the
// pointer caused it, which alone may open a tooltip.
func (t *chatTimeline) settle(pointerMoved bool) {
	if t.atEnd && !t.wasAtEnd {
		t.back = nil
	}
	t.wasAtEnd = t.atEnd
	// The keys need a message to start from, also after the old ones are gone.
	if t.focused && t.active == "" && len(t.messages) > 0 && len(t.shown) > 0 {
		t.activateInView(false)
		t.restate()
	}
	t.keepShadowsOff()
	t.placeButtons()
	t.syncTip(pointerMoved)
	if t.atEnd != t.reported {
		t.reported = t.atEnd
		if t.events.AtEndChanged != nil {
			t.events.AtEndChanged(t.atEnd)
		}
	}
}

func (t *chatTimeline) setMessages(messages []chatMessageData) {
	t.messages = messages
	t.dayStart = chatTimelineDayStarts(messages)
}

// keepKeys moves what names a message to a neighbour if the message is gone.
func (t *chatTimeline) keepKeys(before []chatMessageData) {
	// Built only if something is gone, which is rare and the chat may be long.
	var left map[chatRowKey]bool
	survivor := func(key chatRowKey) (chatRowKey, bool) {
		if t.index(key) >= 0 {
			return key, true
		}
		if left == nil {
			left = make(map[chatRowKey]bool, len(t.messages))
			for _, m := range t.messages {
				left[m.Key] = true
			}
		}

		return chatTimelineSurvivor(before, left, key)
	}
	if !t.atEnd {
		if key, ok := survivor(t.anchor); !ok {
			t.atEnd = true
		} else if key != t.anchor {
			t.anchor, t.delta = key, 0
		}
	}
	if t.active != "" {
		t.active, _ = survivor(t.active)
	}
	places := t.back[:0]
	for _, place := range t.back {
		key, ok := survivor(place.key)
		if !ok {
			continue
		}
		if key != place.key {
			place.key, place.delta, place.height = key, 0, 0
		}
		if place.active != "" {
			place.active, _ = survivor(place.active)
		}
		places = append(places, place)
	}
	t.back = places
	if len(t.messages) == 0 {
		t.atEnd = true
	}
}

// chatTimelineSurvivor is the message which takes the place of a gone one: the
// next one of before which is left, else the previous one.
func chatTimelineSurvivor(before []chatMessageData, left map[chatRowKey]bool, key chatRowKey) (chatRowKey, bool) {
	at := slices.IndexFunc(before, func(m chatMessageData) bool { return m.Key == key })
	if at < 0 {
		return "", false
	}
	for _, old := range before[at+1:] {
		if left[old.Key] {
			return old.Key, true
		}
	}
	for i := at - 1; i >= 0; i-- {
		if left[before[i].Key] {
			return before[i].Key, true
		}
	}

	return "", false
}

func (t *chatTimeline) CreateRenderer() fyne.WidgetRenderer {
	return &chatTimelineRenderer{timeline: t}
}

func (t *chatTimeline) index(key chatRowKey) int {
	return slices.IndexFunc(t.messages, func(m chatMessageData) bool { return m.Key == key })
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
	top := chatRowGap
	for i := range t.messages {
		top += t.lead(i)
		t.tops = append(t.tops, top)
		top += t.rowHeight(i) + chatRowGap
	}
	t.tops = append(t.tops, top)
}

func (t *chatTimeline) total() float32 {
	if len(t.messages) == 0 {
		return 0
	}

	return t.tops[len(t.tops)-1]
}

// dayHeight is that of a day separator.
func (t *chatTimeline) dayHeight() float32 {
	return 2 * t.look.textSize
}

// headroom is how far above message i the view can start and still be its.
func (t *chatTimeline) headroom(i int) float32 {
	if i == 0 {
		return t.lead(i) + chatRowGap
	}

	return t.lead(i)
}

// lead is the room above message i which its day separator takes.
func (t *chatTimeline) lead(i int) float32 {
	if i < len(t.dayStart) && t.dayStart[i] {
		return t.dayHeight() + chatRowGap
	}

	return 0
}

// rowAt is the message which has the content position y, in its row, the gap
// below it or its separator above.
func (t *chatTimeline) rowAt(y float32) int {
	i := sort.Search(len(t.messages), func(i int) bool { return t.tops[i+1]-t.lead(i+1) > y })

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
		if known.look != t.look && t.delta > 0 {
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
		t.anchor, t.delta = t.messages[0].Key, -t.headroom(0)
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
	t.settle(false)
	t.interacted()
}

// walk moves dy from the view at offset, whose top row is i. It goes row by row
// and measures them, so the content moves by exactly dy however wrong the
// estimates are.
func (t *chatTimeline) walk(i int, offset, dy float32) (int, float32) {
	delta := offset - t.tops[i] + dy
	changed := false
	for delta < -t.lead(i) && i > 0 {
		i--
		changed = t.measure(i) || changed
		delta += t.rowHeight(i) + chatRowGap + t.lead(i+1)
	}
	for i < len(t.messages)-1 && delta >= t.rowHeight(i)+chatRowGap {
		delta -= t.rowHeight(i) + chatRowGap + t.lead(i+1)
		i++
		changed = t.measure(i) || changed
	}
	if changed {
		t.recompute()
	}

	return i, delta
}

// jump finds the position for an offset which is too far to walk to, as the
// scrollbar asks for.
func (t *chatTimeline) jump(y float32) (int, float32) {
	i := t.rowAt(y)
	delta := y - t.tops[i]
	// A row seen for the first time gets the same part of its real height, so
	// that dragging does not skip back.
	if before := t.rowHeight(i); t.measure(i) {
		if delta > 0 {
			delta *= t.rowHeight(i) / before
		}
		t.recompute()
	}

	return i, delta
}

// place applies the position after a change which did not come from the scroll.
func (t *chatTimeline) place() {
	t.arrange()
	placing := t.placing
	t.placing = true
	t.scroll.Refresh()
	t.placing = placing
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
		t.recompute()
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

	t.scroll.Offset = fyne.NewPos(0, offset)
	t.viewed = offset
	t.hoverKey = t.keyUnderPointer(offset)
	t.show(first, end, size.Width)
	t.markArea()
	t.body.Resize(fyne.NewSize(size.Width, max(t.total(), size.Height)))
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
	t.usedDays = 0
	for i := first; i < end; i++ {
		data := t.messages[i]
		if t.dayStart[i] {
			objects = append(objects, t.day(i, width))
		}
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
		state := t.rowState(data.Key)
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
	t := r.timeline

	return []fyne.CanvasObject{t.surface, t.wheel, t.jumpBack, t.jumpLatest}
}

func (r *chatTimelineRenderer) MinSize() fyne.Size {
	return r.timeline.surface.MinSize()
}

func (r *chatTimelineRenderer) Layout(size fyne.Size) {
	r.timeline.placing = true
	r.timeline.surface.Resize(size)
	r.timeline.wheel.Resize(size)
	r.timeline.placing = false
	r.timeline.place()
	r.timeline.settle(false)
}

// Refresh follows a theme change.
func (r *chatTimelineRenderer) Refresh() {
	for _, row := range r.timeline.shown {
		row.stale = true
	}
	// The tab refreshes what it shows again.
	if r.timeline.Visible() {
		r.timeline.left = false
	}
	r.timeline.refreshSurface()
	r.timeline.jumpBack.Refresh()
	r.timeline.jumpLatest.Refresh()
	r.timeline.place()
	r.timeline.settle(false)
}
