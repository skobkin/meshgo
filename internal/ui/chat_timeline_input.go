package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
)

// chatTimelinePart is one area of one message.
type chatTimelinePart struct {
	key   chatRowKey
	area  chatRowArea
	emoji string
}

// chatTimelineTip is the tooltip which was opened last.
type chatTimelineTip struct {
	part  chatTimelinePart
	owner chatRowView
	// position is that of the area in the timeline.
	position fyne.Position
	size     fyne.Size
	data     chatMessageData
}

// chatTimelineIgnored is a press which does nothing.
type chatTimelineIgnored struct {
	focused fyne.Focusable
}

// chatTimelineUnder is what the pointer is over.
type chatTimelineUnder struct {
	chatTimelinePart
	data chatMessageData
	row  chatRowView
	hit  chatRowHit
	// position is that of the area in the timeline.
	position fyne.Position
}

var (
	_ desktop.Hoverable      = (*chatTimeline)(nil)
	_ desktop.Mouseable      = (*chatTimeline)(nil)
	_ desktop.Cursorable     = (*chatTimeline)(nil)
	_ fyne.Tappable          = (*chatTimeline)(nil)
	_ fyne.SecondaryTappable = (*chatTimeline)(nil)
)

// keyUnderPointer is the message whose row has the pointer, with the view at
// offset. It is empty over a gap or a separator.
func (t *chatTimeline) keyUnderPointer(offset float32) chatRowKey {
	// A shrunk timeline may have left the pointer behind.
	if !t.inside || len(t.messages) == 0 || t.pointer.X >= t.Size().Width || t.pointer.Y >= t.Size().Height {
		return ""
	}
	y := offset + t.pointer.Y
	i := t.rowAt(y)
	if y < t.tops[i] || y >= t.tops[i]+t.rowHeight(i) {
		return ""
	}

	return t.messages[i].Key
}

// rowState keeps the area of the hovered row, which markArea then corrects.
func (t *chatTimeline) rowState(key chatRowKey) chatRowState {
	area := chatRowNowhere
	if row, ok := t.shown[key]; ok && key == t.hoverKey && row.state.Hovered {
		area = row.state.HoverArea
	}

	return chatRowState{
		HoverArea:   area,
		Hovered:     key == t.hoverKey,
		Active:      t.focused && t.marked && key == t.active,
		Highlighted: key == t.highlight,
		SendBlocked: t.blocked,
	}
}

// restate binds the rows whose state changed, without arranging anything.
func (t *chatTimeline) restate() {
	for key, row := range t.shown {
		if state := t.rowState(key); state != row.state {
			row.state = state
			row.view.Bind(row.data, state)
		}
	}
	t.markArea()
}

// markArea tells the hovered row which of its areas has the pointer. It is asked
// after the row is bound as hovered, without which it has no actions.
func (t *chatTimeline) markArea() {
	under, ok := t.under()
	if !ok {
		return
	}
	if row := t.shown[under.key]; row.state.HoverArea != under.area {
		row.state.HoverArea = under.area
		row.view.Bind(row.data, row.state)
	}
}

// under finds the row and its area by the pointer's position, never by an
// earlier answer, as rows get other messages.
func (t *chatTimeline) under() (chatTimelineUnder, bool) {
	row, ok := t.shown[t.hoverKey]
	if !ok || t.hoverKey == "" {
		return chatTimelineUnder{}, false
	}
	at := row.view.Position().SubtractXY(0, t.scroll.Offset.Y)
	hit := row.view.Hit(t.pointer.Subtract(at))

	return chatTimelineUnder{
		chatTimelinePart: chatTimelinePart{key: t.hoverKey, area: hit.Area, emoji: hit.Emoji},
		data:             row.data,
		row:              row.view,
		hit:              hit,
		position:         at.Add(hit.Position),
	}, true
}

// pointAt moves the pointer, which may change the hovered row.
func (t *chatTimeline) pointAt(position fyne.Position) {
	t.pointer, t.inside = position, true
	t.hoverKey = t.keyUnderPointer(t.scroll.Offset.Y)
	// Only one row shows actions: that of the input used last. Over a gap the
	// keys still have it, also when a new message then comes under the pointer.
	if t.hoverKey != "" {
		t.marked = false
	} else if t.marked {
		t.inside = false
	}
	t.restate()
}

func (t *chatTimeline) interacted() {
	if t.events.Interacted != nil {
		t.events.Interacted()
	}
}

func (t *chatTimeline) MouseIn(event *desktop.MouseEvent) { t.MouseMoved(event) }

func (t *chatTimeline) MouseMoved(event *desktop.MouseEvent) {
	t.pointAt(event.Position)
	t.relabelDays()
	t.settle(true)
	t.interacted()
}

func (t *chatTimeline) MouseOut() {
	t.inside, t.hoverKey = false, ""
	t.restate()
	t.hideTip()
}

// Cursor is asked before the move it belongs to is delivered, so it follows one
// move late.
func (t *chatTimeline) Cursor() desktop.Cursor {
	if under, ok := t.under(); ok && t.clickable(under.data, under.area) {
		return desktop.PointerCursor
	}

	return desktop.DefaultCursor
}

// clickable says whether a click on the area does something.
func (t *chatTimeline) clickable(data chatMessageData, area chatRowArea) bool {
	switch area {
	case chatRowReact:
		return data.Actions.React && !t.blocked
	case chatRowReply:
		return data.Actions.Reply
	case chatRowMore:
		return true
	case chatRowWaypoint:
		return data.Actions.ShowWaypoint
	case chatRowSender:
		return data.Actions.NodeInfo
	case chatRowQuote:
		return data.Actions.ShowOriginal && data.Quote != nil
	// The status of an own message is where the indicator of an incoming one is.
	case chatRowIndicator, chatRowStatus:
		return data.Actions.Details
	default:
		return false
	}
}

// syncTip opens, keeps or closes the tooltip of the area under the pointer. A
// change which did not come from the pointer only ever closes it.
func (t *chatTimeline) syncTip(pointerMoved bool) {
	under, ok := t.under()
	if !ok || under.hit.Tooltip == nil || t.covered {
		t.hideTip()

		return
	}
	show := func() {
		t.tooltips.ShowForArea(under.row, under.hit.Tooltip(), under.hit.Position, under.hit.Size)
		t.tooltips.HideWhenIdle(under.row)
	}
	tip := t.tip
	if tip != nil && tip.part == under.chatTimelinePart && tip.owner == under.row &&
		tip.position == under.position && tip.size == under.hit.Size {
		if !tip.data.equal(under.data) {
			tip.data = under.data
			t.tooltips.Update(under.row, under.hit.Tooltip())
		}
		if pointerMoved {
			t.tooltips.PointerMoved(under.row, show)
		}

		return
	}
	t.hideTip()
	if !pointerMoved {
		return
	}
	t.tip = &chatTimelineTip{
		part: under.chatTimelinePart, owner: under.row,
		position: under.position, size: under.hit.Size, data: under.data,
	}
	show()
}

func (t *chatTimeline) setCovered(covered bool) {
	t.covered = covered
	if covered {
		t.hideTip()
	}
}

func (t *chatTimeline) hideTip() {
	if t.tip != nil {
		t.tooltips.Hide(t.tip.owner)
		t.tip = nil
	}
}

// Leave drops the focus, the hover, a held press, the tooltip and with them the
// target of Ctrl+R. The tab calls it when it is left: hiding the tab does not
// call Hide here.
func (t *chatTimeline) Leave() {
	t.marked, t.armed, t.left = false, "", true
	t.forgetPress()
	if c := fyne.CurrentApp().Driver().CanvasForObject(t); c != nil {
		switch c.Focused() {
		case fyne.Focusable(t), fyne.Focusable(t.jumpBack), fyne.Focusable(t.jumpLatest):
			c.Unfocus()
		}
	}
	for _, button := range []*chatButton{t.jumpBack, t.jumpLatest} {
		button.MouseOut()
	}
	t.pointerAway()
}

func (t *chatTimeline) Hide() {
	t.Leave()
	t.BaseWidget.Hide()
}

func (t *chatTimeline) MouseDown(event *desktop.MouseEvent) {
	t.pointAt(event.Position)
	under, _ := t.under()
	t.press = &under.chatTimelinePart
	// A press just after a jump is ignored. The driver drops the focus right
	// after this call, so it is kept to give back.
	t.ignored = nil
	if t.justJumped() {
		c := fyne.CurrentApp().Driver().CanvasForObject(t)
		t.ignored = &chatTimelineIgnored{}
		if c != nil {
			t.ignored.focused = c.Focused()
		}
	}
}

// refocus reports whether the released press is one to ignore, and if so gives
// the focus back.
func (t *chatTimeline) refocus() bool {
	ignored := t.ignored
	if ignored == nil {
		return false
	}
	t.ignored, t.press = nil, nil
	c := fyne.CurrentApp().Driver().CanvasForObject(t)
	if c != nil && ignored.focused != nil && c.Focused() != ignored.focused {
		c.Focus(ignored.focused)
	}

	return true
}

func (t *chatTimeline) MouseUp(*desktop.MouseEvent) {}

// forgetPress makes a held press match no part of a message.
func (t *chatTimeline) forgetPress() {
	if t.press != nil {
		*t.press = chatTimelinePart{}
	}
}

// released checks that the release is on what was pressed: rows move under a
// resting pointer.
func (t *chatTimeline) released(position fyne.Position) (chatTimelineUnder, bool) {
	press := t.press
	t.press = nil
	t.pointAt(position)
	under, _ := t.under()

	return under, press == nil || *press == under.chatTimelinePart
}

// focusByPointer takes the focus without the keyboard's mark, which a key shows.
func (t *chatTimeline) focusByPointer(key chatRowKey) {
	if key != "" {
		t.active = key
	}
	t.marked = false
	c := fyne.CurrentApp().Driver().CanvasForObject(t)
	if c != nil && c.Focused() != fyne.Focusable(t) {
		t.quiet = true
		c.Focus(t)
		t.quiet = false
	}
	t.restate()
}

func (t *chatTimeline) Tapped(event *fyne.PointEvent) {
	// A click counts also without a move; last, as the tab may act on it.
	defer t.interacted()
	if t.refocus() {
		return
	}
	under, same := t.released(event.Position)
	if !same {
		return
	}
	// Before the event, so that the focus it moves stays moved.
	t.focusByPointer(under.key)
	t.settle(false)
	if under.row == nil || !t.clickable(under.data, under.area) {
		return
	}
	data := under.data
	anchor := t.anchorAt(under.position, under.hit.Size)
	t.hideTip()
	switch under.area {
	case chatRowReact:
		if t.events.React != nil {
			t.events.React(data, anchor, false)
		}
	case chatRowReply:
		if t.events.Reply != nil {
			t.events.Reply(data)
		}
	case chatRowMore:
		t.menu(data, anchor, false)
	case chatRowWaypoint:
		if t.events.ShowWaypoint != nil {
			t.events.ShowWaypoint(data)
		}
	case chatRowSender:
		if t.events.NodeInfo != nil {
			t.events.NodeInfo(data)
		}
	case chatRowQuote:
		t.ShowOriginal(data.Quote.Target)
	case chatRowIndicator, chatRowStatus:
		if t.events.Details != nil {
			t.events.Details(data, anchor, false)
		}
	}
}

func (t *chatTimeline) TappedSecondary(event *fyne.PointEvent) {
	defer t.interacted()
	if t.refocus() {
		return
	}
	under, same := t.released(event.Position)
	if !same {
		return
	}
	t.focusByPointer(under.key)
	t.settle(false)
	if under.row == nil {
		return
	}
	t.hideTip()
	t.menu(under.data, chatAnchor{Position: event.AbsolutePosition}, false)
}

func (t *chatTimeline) menu(data chatMessageData, at chatAnchor, byKeyboard bool) {
	if t.events.Menu != nil {
		t.events.Menu(data, at, byKeyboard)
	}
}

// anchorAt turns bounds in the timeline into those on the canvas.
func (t *chatTimeline) anchorAt(position fyne.Position, size fyne.Size) chatAnchor {
	return chatAnchor{
		Position: fyne.CurrentApp().Driver().AbsolutePositionForObject(t).Add(position),
		Size:     size,
	}
}

// ReplyTarget is the hovered message, else the marked one.
func (t *chatTimeline) ReplyTarget() (chatMessageData, bool) {
	if !t.Visible() {
		return chatMessageData{}, false
	}
	key := t.hoverKey
	if key == "" && t.focused && t.marked && t.seen(t.index(t.active)) {
		key = t.active
	}
	if i := t.index(key); key != "" && i >= 0 {
		return t.messages[i], true
	}

	return chatMessageData{}, false
}
