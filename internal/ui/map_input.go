package ui

import (
	"image/color"
	"math"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
)

const (
	// mapClickSlop is how far a press on a pin may move and still be a click.
	// Fyne starts a drag, and drops the click, after 2 px.
	mapClickSlop = 5
	// Fyne's DoubleTappable would delay every single click, so a double click is
	// found from the presses.
	mapDoubleClickTime = 300 * time.Millisecond
	mapKeyPanStep      = 100
)

// mapPress is a mouse button held down on the map or on a pin.
type mapPress struct {
	active   bool
	dragging bool
	// item is that of the pin or badge which was pressed, if any.
	item mapSelection
	// held is set while a drag from a marker is still short enough for a click,
	// and dx and dy are how far it went.
	held   bool
	dx, dy float32
	// travel is the whole way of the pointer, which tells a click on the map
	// from a drag.
	travel float64
}

type mapClick struct {
	at  time.Time
	pos fyne.Position
}

// mapInput lies below the pins and controls, and takes the input which the
// map moves by.
type mapInput struct {
	widget.BaseWidget

	tab *mapTabWidget
	// escapeDown tells a press of Escape from the repeats of a held key, which
	// closed a dialog above the map.
	escapeDown bool
	// stoppedGlide marks a press whose click must not close the popup.
	stoppedGlide bool
}

var (
	_ desktop.Mouseable = (*mapInput)(nil)
	_ fyne.Draggable    = (*mapInput)(nil)
	_ fyne.Scrollable   = (*mapInput)(nil)
	_ fyne.Focusable    = (*mapInput)(nil)
	_ fyne.Tappable     = (*mapInput)(nil)
	_ desktop.Keyable   = (*mapInput)(nil)
)

func newMapInput(tab *mapTabWidget) *mapInput {
	i := &mapInput{tab: tab}
	i.ExtendBaseWidget(i)

	return i
}

func (i *mapInput) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (i *mapInput) MouseDown(event *desktop.MouseEvent) {
	t := i.tab
	i.stoppedGlide = t.motion.Sliding()
	t.startPress(event.Position, mapSelection{})
	if event.Button != desktop.MouseButtonPrimary {
		return
	}

	now := t.now()
	last := t.lastPress
	t.lastPress = mapClick{at: now, pos: event.Position}
	since := now.Sub(last.at)
	if since < 0 || since > mapDoubleClickTime || distance(last.pos, event.Position) > mapClickSlop {
		return
	}
	t.lastPress = mapClick{}
	t.zoomBy(1, event.Position)
}

func (i *mapInput) MouseUp(*desktop.MouseEvent) { i.tab.releasePress() }

func (i *mapInput) Dragged(event *fyne.DragEvent) {
	t := i.tab
	// A drag which began on a control doesn't move the map.
	if !t.press.active {
		return
	}
	t.lastPress = mapClick{}
	dx, dy := event.Dragged.DX, event.Dragged.DY
	t.press.travel += math.Hypot(float64(dx), float64(dy))
	if !t.press.dragging {
		t.press.dx += dx
		t.press.dy += dy
		if t.press.item != (mapSelection{}) && math.Hypot(float64(t.press.dx), float64(t.press.dy)) < mapClickSlop {
			t.press.held = true

			return
		}
		t.press.dragging, t.press.held = true, false
		// What was held back moves the map now.
		dx, dy = t.press.dx, t.press.dy
	}
	t.move(func(now time.Time) { t.motion.Drag(float64(dx), float64(dy), now) })
}

func (i *mapInput) DragEnd() {
	t := i.tab
	press := t.press
	t.press = mapPress{}
	if !press.active {
		for _, button := range t.controls.buttons() {
			button.clickAfterDrag()
		}

		return
	}
	if press.dragging {
		t.move(t.motion.DragEnd)
		// Fyne drops the click after 2 px, which a hand easily moves.
		if press.item == (mapSelection{}) && press.travel < mapClickSlop {
			i.clickMap()
		}

		return
	}
	if marker, _ := t.itemMarker(press.item); marker != nil {
		if tappable, ok := marker.(fyne.Tappable); ok {
			tappable.Tapped(nil)
		}
	}
}

func (i *mapInput) Tapped(*fyne.PointEvent) { i.clickMap() }

// clickMap is a click beside all pins and controls.
func (i *mapInput) clickMap() {
	if !i.stoppedGlide {
		i.tab.closePopup()
	}
}

func (i *mapInput) KeyDown(event *fyne.KeyEvent) {
	i.escapeDown = event.Name == fyne.KeyEscape
}

func (i *mapInput) KeyUp(*fyne.KeyEvent) { i.escapeDown = false }

func (i *mapInput) Scrolled(event *fyne.ScrollEvent) {
	t := i.tab
	t.move(func(now time.Time) {
		t.motion.Scroll(float64(event.Scrolled.DY), float64(event.Position.X), float64(event.Position.Y), now)
	})
}

func (i *mapInput) FocusGained() {}

func (i *mapInput) FocusLost() { i.escapeDown = false }

// TypedRune zooms. Plus and minus are taken here only, as their keys send both.
func (i *mapInput) TypedRune(r rune) {
	switch r {
	case '+':
		i.tab.zoomByAtCenter(1)
	case '-':
		i.tab.zoomByAtCenter(-1)
	}
}

func (i *mapInput) TypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyEscape:
		if i.escapeDown {
			i.escapeDown = false
			i.tab.closePopup()
		}
	case fyne.KeyLeft:
		i.tab.panBy(mapKeyPanStep, 0)
	case fyne.KeyRight:
		i.tab.panBy(-mapKeyPanStep, 0)
	case fyne.KeyUp:
		i.tab.panBy(0, mapKeyPanStep)
	case fyne.KeyDown:
		i.tab.panBy(0, -mapKeyPanStep)
	case fyne.KeyHome:
		i.tab.recenter()
	}
}

// startPress stops a glide and gives the map the keys.
func (t *mapTabWidget) startPress(pos fyne.Position, item mapSelection) {
	// A release can get lost, and a second button can go down during a drag.
	// Motion would stay dragging and never settle on a whole zoom level.
	if t.press.dragging {
		t.move(t.motion.DragEnd)
	}
	t.press = mapPress{active: true, item: item}
	if c := t.canvas(); c != nil && c.Focused() != fyne.Focusable(t.input) {
		c.Focus(t.input)
	}
	t.stopMovement(pos)
}

// stopMovement ends a glide or a pan, as a press does.
func (t *mapTabWidget) stopMovement(pos fyne.Position) {
	t.move(func(time.Time) { t.motion.Press(float64(pos.X), float64(pos.Y)) })
}

// releasePress ends a press without a drag. A drag ends in DragEnd, which Fyne
// calls after MouseUp.
func (t *mapTabWidget) releasePress() {
	// A drag held back for a pin still needs its press in DragEnd.
	if !t.press.dragging && !t.press.held {
		t.press = mapPress{}
	}
}

func (t *mapTabWidget) zoomBy(levels float64, at fyne.Position) {
	t.move(func(now time.Time) { t.motion.ZoomBy(levels, float64(at.X), float64(at.Y), now) })
}

func (t *mapTabWidget) zoomByAtCenter(levels float64) {
	size := t.Size()
	t.zoomBy(levels, fyne.NewPos(size.Width/2, size.Height/2))
}

func (t *mapTabWidget) panBy(dx, dy float64) {
	t.move(func(now time.Time) { t.motion.PanBy(dx, dy, now) })
}

func distance(a, b fyne.Position) float64 {
	return math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y))
}
