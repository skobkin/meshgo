package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
)

const (
	// chatTimelineLineStep and chatTimelinePageStep are the parts of the view by
	// which the keys go through a message which is taller than it.
	chatTimelineLineStep float32 = 0.25
	chatTimelinePageStep float32 = 0.9
)

func (t *chatTimeline) FocusGained() {
	if t.Visible() {
		t.left = false
	}
	t.focused, t.marked = true, !t.quiet
	if t.marked {
		t.pointerAway()
	}
	// What was chosen may have been scrolled or left away from since.
	if !t.seen(t.index(t.active)) && len(t.shown) > 0 {
		t.activateInView(false)
	}
	t.restate()
}

func (t *chatTimeline) FocusLost() {
	t.focused, t.marked, t.armed = false, false, ""
	t.restate()
}

func (t *chatTimeline) TypedRune(rune) {}

func (t *chatTimeline) KeyDown(event *fyne.KeyEvent) {
	if !t.left {
		t.armed = event.Name
	}
}

func (t *chatTimeline) KeyUp(*fyne.KeyEvent) {
	t.armed = ""
}

// once reports whether the key was pressed here and not acted on yet, so that a
// key held since before the timeline had the focus does nothing.
func (t *chatTimeline) once(name fyne.KeyName) bool {
	if t.armed != name {
		return false
	}
	t.armed = ""

	return true
}

// pointerAway lets the keys win over a resting pointer, until it moves again.
func (t *chatTimeline) pointerAway() {
	t.inside, t.hoverKey = false, ""
	t.restate()
	t.hideTip()
}

func (t *chatTimeline) TypedKey(event *fyne.KeyEvent) {
	if t.left {
		return
	}
	switch event.Name {
	case fyne.KeyUp, fyne.KeyDown, fyne.KeyPageUp, fyne.KeyPageDown, fyne.KeyHome, fyne.KeyEnd:
		t.pointerAway()
		t.navigate(event.Name)
	case fyne.KeyReturn, fyne.KeyEnter, desktop.KeyMenu, fyne.KeyF10:
		shift := t.modifiers != nil && t.modifiers()&fyne.KeyModifierShift != 0
		if t.once(event.Name) && (event.Name != fyne.KeyF10 || shift) {
			t.pointerAway()
			t.keyboardMenu()
		}
	case fyne.KeyEscape:
		if t.once(event.Name) {
			t.pointerAway()
			t.interacted()
			if t.events.Escape != nil {
				t.events.Escape()
			}

			return
		}
	}
	t.interacted()
}

// seen reports whether a part of message i is in view. Without a size yet,
// every message counts.
func (t *chatTimeline) seen(i int) bool {
	if i < 0 {
		return false
	}
	offset, view := t.scroll.Offset.Y, t.Size().Height

	return view <= 0 || t.tops[i]+t.rowHeight(i) > offset && t.tops[i] < offset+view
}

// inView are the first and the last message which have a part in the view.
func (t *chatTimeline) inView() (first, last int) {
	top := t.scroll.Offset.Y
	bottom := top + t.Size().Height
	first, last = t.rowAt(top), t.rowAt(bottom)
	// The gap below one or the separator above the other may be all there is.
	if first < len(t.messages)-1 && t.tops[first]+t.rowHeight(first) <= top {
		first++
	}
	if last > first && t.tops[last] >= bottom {
		last--
	}

	return first, last
}

// activateInView makes the newest message which is fully in view the active one,
// or the oldest with fromTop set.
func (t *chatTimeline) activateInView(fromTop bool) {
	if len(t.messages) == 0 {
		t.active = ""

		return
	}
	first, last := t.inView()
	i := last
	if fromTop {
		i = first
		if first < last && t.tops[first] < t.scroll.Offset.Y {
			i++
		}
	} else if last > first && t.tops[last]+t.rowHeight(last) > t.scroll.Offset.Y+t.Size().Height+chatEndSlack {
		i--
	}
	t.active = t.messages[i].Key
}

// measured is the height of message i, measured now. A new height can move
// every message below, so the offset moves along with what is in view.
func (t *chatTimeline) measured(i int) float32 {
	if t.measure(i) {
		t.recompute()
		t.scroll.Offset.Y = t.offset()
		t.viewed = t.scroll.Offset.Y
	}

	return t.rowHeight(i)
}

// pin puts the view delta below the top of message i.
func (t *chatTimeline) pin(i int, delta float32) {
	t.atEnd = false
	t.anchor, t.delta = t.messages[i].Key, delta
}

// scrollBy moves the view by dy, which arrange limits to the content.
func (t *chatTimeline) scrollBy(dy float32) {
	offset := t.scroll.Offset.Y
	i, delta := t.walk(t.rowAt(offset), offset, dy)
	t.pin(i, delta)
}

// reveal scrolls message i into view as little as it takes. One which is taller
// than the view shows its start when coming from above, else its end.
func (t *chatTimeline) reveal(i int, fromAbove bool) {
	height, view := t.measured(i), t.Size().Height
	top := t.tops[i] - t.scroll.Offset.Y
	switch {
	case height > view && fromAbove:
		t.pin(i, 0)
	case height > view:
		t.pin(i, height-view)
	case top < 0:
		t.pin(i, -min(t.headroom(i), view-height))
	// The newest message is shown with the gap below it.
	case top+height > view && i == len(t.messages)-1:
		t.atEnd = true
	case top+height > view:
		t.pin(i, height-view)
	}
}

// navigate moves the active message, or the view inside a tall one.
func (t *chatTimeline) navigate(name fyne.KeyName) {
	if len(t.messages) == 0 || t.Size().Height <= 0 {
		return
	}
	t.marked = true
	last := len(t.messages) - 1
	view := t.Size().Height
	up := name == fyne.KeyUp || name == fyne.KeyPageUp
	i := t.index(t.active)
	offset := t.scroll.Offset.Y
	switch {
	case name == fyne.KeyHome:
		t.active = t.messages[0].Key
		t.measured(0)
		t.pin(0, -t.headroom(0))
	case name == fyne.KeyEnd:
		t.active = t.messages[last].Key
		t.atEnd, t.back = true, nil
	// The user has scrolled away: the keys go on from what is read.
	case !t.seen(i):
		t.activateInView(i >= 0 && t.tops[i] < offset)
	default:
		height := t.measured(i)
		offset = t.scroll.Offset.Y
		step := view * chatTimelineLineStep
		if name == fyne.KeyPageUp || name == fyne.KeyPageDown {
			step = view * chatTimelinePageStep
		}
		above := offset - (t.tops[i] - t.headroom(i))
		below := t.tops[i] + height - (offset + view)
		switch {
		case up && height > view && above > chatEndSlack:
			t.scrollBy(-min(step, above))
		case !up && height > view && below > chatEndSlack:
			t.scrollBy(min(step, below))
		default:
			t.moveActive(i, name)
		}
	}
	t.place()
	t.settle(false)
}

func (t *chatTimeline) moveActive(i int, name fyne.KeyName) {
	last := len(t.messages) - 1
	view := t.Size().Height
	to := i
	switch name {
	case fyne.KeyUp:
		to = max(i-1, 0)
	case fyne.KeyDown:
		to = min(i+1, last)
	case fyne.KeyPageUp:
		for passed := float32(0); to > 0; to-- {
			passed += t.measured(to-1) + chatRowGap
			if passed > view && to < i {
				break
			}
		}
	case fyne.KeyPageDown:
		for passed := float32(0); to < last; to++ {
			passed += t.measured(to+1) + chatRowGap
			if passed > view && to > i {
				break
			}
		}
	}
	t.active = t.messages[to].Key
	switch {
	case to != i:
		t.reveal(to, to > i)
	// Past the first and the last message there is only its own room.
	case to == 0 && (name == fyne.KeyUp || name == fyne.KeyPageUp):
		t.pin(0, -t.headroom(0))
	case to == last && (name == fyne.KeyDown || name == fyne.KeyPageDown):
		t.atEnd = true
	}
}

// keyboardMenu opens the menu at the bubble of the active message.
func (t *chatTimeline) keyboardMenu() {
	if len(t.messages) == 0 || t.Size().Height <= 0 {
		return
	}
	t.marked = true
	if !t.seen(t.index(t.active)) {
		t.activateInView(false)
	}
	t.place()
	t.settle(false)
	// Settling may have told the tab, which may have changed the messages.
	i := t.index(t.active)
	if i < 0 {
		return
	}
	row, ok := t.shown[t.active]
	if !ok {
		return
	}
	t.menu(t.messages[i], t.bubbleInView(row), true)
}

// bubbleAnchor is where the bubble of a shown message is on the canvas.
func (t *chatTimeline) bubbleAnchor(key chatRowKey) (chatAnchor, bool) {
	row, ok := t.shown[key]
	if !ok {
		return chatAnchor{}, false
	}

	return t.bubbleInView(row), true
}

// bubbleInView is the part of the row's bubble which is in view. A tall bubble
// reaches out of it, where no menu or pop-up belongs.
func (t *chatTimeline) bubbleInView(row *chatShownRow) chatAnchor {
	position := row.view.Position().SubtractXY(0, t.scroll.Offset.Y)
	size := row.view.Size()
	if hit, found := row.view.AreaBounds(chatRowBubble); found {
		position, size = position.Add(hit.Position), hit.Size
	}
	top := max(position.Y, 0)
	bottom := min(position.Y+size.Height, t.Size().Height)
	position.Y, size.Height = top, max(bottom-top, 0)

	return t.anchorAt(position, size)
}
