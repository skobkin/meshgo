package ui

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapPopupWidth float32 = 280
	// mapPopupGap keeps the card off its marker, and also parts what is in it.
	mapPopupGap float32 = 6
)

// mapItemKind is what can be selected on the map and has a card.
type mapItemKind uint8

const (
	mapItemNone mapItemKind = iota
	mapItemNode
	mapItemWaypoint
)

// mapSelection names one item of the map; the zero value names none.
type mapSelection struct {
	kind mapItemKind
	id   string
}

// nodeSelection names a node, or nothing if the ID is empty.
func nodeSelection(nodeID string) mapSelection {
	if nodeID == "" {
		return mapSelection{}
	}

	return mapSelection{kind: mapItemNode, id: nodeID}
}

// mapPopupContent is what a card shows. The popup around it does the placing,
// the input and the closing.
type mapPopupContent interface {
	body() *nodeCard
	// buttons are those which can have the focus.
	buttons() []*chatButton
	// refresh reads the item again. changed tells that the card was rewritten,
	// and found is false if the item is gone.
	refresh() (changed, found bool)
}

// mapPopup is the card about the selected item. It takes the input on itself, or
// a click on its background would reach the map.
type mapPopup struct {
	widget.BaseWidget

	tab     *mapTabWidget
	item    mapSelection
	content mapPopupContent
	scroll  *mapPopupScroll
	// settling keeps the card above the marker while the map makes room for it.
	settling  bool
	stopTimer func()
}

var (
	_ fyne.Tappable          = (*mapPopup)(nil)
	_ fyne.SecondaryTappable = (*mapPopup)(nil)
	_ fyne.Draggable         = (*mapPopup)(nil)
	_ desktop.Mouseable      = (*mapPopup)(nil)
	_ desktop.Hoverable      = (*mapPopup)(nil)
)

func newMapPopup(tab *mapTabWidget, item mapSelection, content mapPopupContent) *mapPopup {
	p := &mapPopup{tab: tab, item: item, content: content}
	p.ExtendBaseWidget(p)
	p.scroll = &mapPopupScroll{popup: p}
	p.scroll.ExtendBaseWidget(p.scroll)

	return p
}

// newPopupContent makes the content of the item's card.
func (t *mapTabWidget) newPopupContent(item mapSelection) mapPopupContent {
	switch item.kind {
	case mapItemNode:
		return newMapNodeCard(t, item.id)
	case mapItemWaypoint:
		return newMapWaypointCard(t, waypointID(item))
	default:
		// Only a kind without a card gets here, which is a mistake in the code.
		panic(fmt.Sprintf("no card for map item kind %d", item.kind))
	}
}

// newPopupButton is a button of a card.
func (t *mapTabWidget) newPopupButton(label string, look chatButtonLook, action func()) *chatButton {
	b := newChatButton(label, look, func(fyne.Focusable) { action() })
	b.onEscape = t.closePopup
	// Or a glide could take the card from under the pointer.
	b.onPress = func(event *desktop.MouseEvent) {
		driver := fyne.CurrentApp().Driver()
		t.stopMovement(event.AbsolutePosition.Subtract(driver.AbsolutePositionForObject(t)))
	}

	return b
}

func (p *mapPopup) CreateRenderer() fyne.WidgetRenderer {
	// The scroll catcher lies below the card, which takes no scrolling.
	return widget.NewSimpleRenderer(container.NewStack(p.scroll, p.content.body()))
}

// mapPopupScroll zooms the map by scrolling over the card. It is apart from the
// popup because Fyne clips a scrollable widget to its bounds, which would cut
// the card's border.
type mapPopupScroll struct {
	widget.BaseWidget

	popup *mapPopup
}

var _ fyne.Scrollable = (*mapPopupScroll)(nil)

func (s *mapPopupScroll) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (s *mapPopupScroll) Scrolled(event *fyne.ScrollEvent) {
	onMap := *event
	onMap.Position = event.Position.Add(s.popup.Position())
	s.popup.tab.input.Scrolled(&onMap)
}

// wantedSize is the card's size on a tab of this size.
func (p *mapPopup) wantedSize(tab fyne.Size) fyne.Size {
	width := min(mapPopupWidth*nodeTextScale(p.Theme()), tab.Width-2*mapEdgeGap)

	return fyne.NewSize(max(0, width), p.content.body().MinSize().Height)
}

// focused is the card's button which has the focus, or nil.
func (p *mapPopup) focused(c fyne.Canvas) *chatButton {
	for _, b := range p.content.buttons() {
		if c.Focused() == fyne.Focusable(b) {
			return b
		}
	}

	return nil
}

func (p *mapPopup) Tapped(*fyne.PointEvent) {}

func (p *mapPopup) TappedSecondary(*fyne.PointEvent) {}

// MouseDown stops a glide, as a press on the map does.
func (p *mapPopup) MouseDown(event *desktop.MouseEvent) {
	p.tab.startPress(p.Position().Add(event.Position), mapSelection{})
}

func (p *mapPopup) MouseUp(*desktop.MouseEvent) { p.tab.releasePress() }

// Dragged keeps a drag on the card from the map below.
func (p *mapPopup) Dragged(*fyne.DragEvent) {}

func (p *mapPopup) DragEnd() {
	p.tab.releasePress()
	for _, button := range p.content.buttons() {
		button.clickAfterDrag()
	}
}

// Being hoverable keeps the pins under the card quiet.
func (p *mapPopup) MouseIn(*desktop.MouseEvent) {}

func (p *mapPopup) MouseMoved(*desktop.MouseEvent) {}

func (p *mapPopup) MouseOut() {}

// mapPopupPlace puts the card above the marker, else below it, else beside it,
// inside the tab. labelRoom is what a name under the marker takes. fits is false if
// no side has room, or the marker reaches out of the tab.
func mapPopupPlace(
	pin fyne.Position,
	pinSize, card, tab fyne.Size,
	labelRoom float32,
) (at fyne.Position, fits bool) {
	inside := func(value, size, limit float32) float32 {
		return max(mapEdgeGap, min(value, limit-mapEdgeGap-size))
	}
	x := inside(pin.X+pinSize.Width/2-card.Width/2, card.Width, tab.Width)
	y := inside(pin.Y+pinSize.Height/2-card.Height/2, card.Height, tab.Height)
	above := pin.Y - mapPopupGap - card.Height
	below := pin.Y + pinSize.Height + labelRoom + mapPopupGap
	right := pin.X + pinSize.Width + mapPopupGap
	left := pin.X - mapPopupGap - card.Width

	pinInside := pin.X >= 0 && pin.Y >= 0 &&
		pin.X+pinSize.Width <= tab.Width && pin.Y+pinSize.Height <= tab.Height
	roomForHeight := card.Height <= tab.Height-2*mapEdgeGap
	switch {
	case above >= mapEdgeGap:
		return fyne.NewPos(x, above), pinInside
	case below+card.Height <= tab.Height-mapEdgeGap:
		return fyne.NewPos(x, below), pinInside
	case roomForHeight && right+card.Width <= tab.Width-mapEdgeGap:
		return fyne.NewPos(right, y), pinInside
	case roomForHeight && left >= mapEdgeGap:
		return fyne.NewPos(left, y), pinInside
	default:
		return fyne.NewPos(x, inside(above, card.Height, tab.Height)), false
	}
}

// mapPopupRoom is where the marker has to be for the card to fit above it.
func mapPopupRoom(pin fyne.Position, pinSize, card, tab fyne.Size) fyne.Position {
	lowest := tab.Height - mapEdgeGap - pinSize.Height
	highest := min(mapEdgeGap+card.Height+mapPopupGap, lowest)

	return fyne.NewPos(
		max(mapEdgeGap, min(pin.X, tab.Width-mapEdgeGap-pinSize.Width)),
		max(highest, min(pin.Y, lowest)),
	)
}

// itemMarker is what stands for the item on the map, nil if it isn't there.
// shown is false if it is there but hidden.
func (t *mapTabWidget) itemMarker(item mapSelection) (marker fyne.CanvasObject, shown bool) {
	switch item.kind {
	case mapItemNode:
		if node := t.pins[item.id]; node != nil {
			return node.pin, !node.hidden
		}
	case mapItemWaypoint:
		if waypoint := t.wp.items[waypointID(item)]; waypoint != nil {
			return waypoint.badge, true
		}
	case mapItemNone:
	}

	return nil, false
}

// itemRect is where the item's marker is in the tab. ok is false if the item
// isn't shown on the map.
func (t *mapTabWidget) itemRect(item mapSelection) (position fyne.Position, size fyne.Size, ok bool) {
	marker, shown := t.itemMarker(item)
	if !shown || t.Size().IsZero() {
		return fyne.Position{}, fyne.Size{}, false
	}

	return marker.Position(), marker.Size(), true
}

// itemLabelRoom is the height of what is written under the item's marker.
func (t *mapTabWidget) itemLabelRoom(item mapSelection) float32 {
	switch item.kind {
	case mapItemNode:
		return t.labelRoom(item.id)
	case mapItemWaypoint:
		if waypoint := t.wp.items[waypointID(item)]; waypoint != nil {
			return mapLabelTipGap + waypoint.label.face.Size().Height
		}
	case mapItemNone:
	}

	return 0
}

// nodeSelected follows the selection made on the map.
func (t *mapTabWidget) nodeSelected(nodeID string) {
	switch {
	case nodeID == "", t.popup != nil && t.popup.item == nodeSelection(nodeID):
		t.closePopup()
	default:
		t.openPopup(nodeSelection(nodeID), true)
	}
}

// openPopup shows the card of an item. makeRoom moves the map if the card
// doesn't fit beside the marker.
func (t *mapTabWidget) openPopup(item mapSelection, makeRoom bool) {
	t.removePopup()
	t.setSelection(item)
	popup := newMapPopup(t, item, t.newPopupContent(item))
	t.popup = popup
	t.popupLayer.Objects = []fyne.CanvasObject{popup}
	t.refreshPopup()
	if t.popup != popup {
		return
	}
	t.keepPopupAge(popup)

	position, size, ok := t.itemRect(item)
	if !makeRoom || !ok {
		return
	}
	card := popup.wantedSize(t.Size())
	if _, fits := mapPopupPlace(position, size, card, t.Size(), t.itemLabelRoom(item)); fits {
		return
	}
	move := mapPopupRoom(position, size, card, t.Size()).Subtract(position)
	if move.IsZero() {
		return
	}
	popup.settling = true
	t.panBy(float64(move.X), float64(move.Y))
}

// makeRoom is the view which shows the item's place in its middle, or lower or
// to the side if the card of its marker doesn't fit there.
func (t *mapTabWidget) makeRoom(view mapwidgets.Viewport, item mapSelection) mapwidgets.Viewport {
	size := t.Size()
	marker, _ := t.itemMarker(item)
	if size.IsZero() || t.popup == nil || marker == nil {
		return view
	}
	pinSize := marker.Size()
	// A pin points at the place with its foot, a badge lies on it.
	foot := pinSize.Height
	if item.kind == mapItemWaypoint {
		foot /= 2
	}
	pin := fyne.NewPos(size.Width/2-pinSize.Width/2, size.Height/2-foot)
	card := t.popup.wantedSize(size)
	if _, fits := mapPopupPlace(pin, pinSize, card, size, t.itemLabelRoom(item)); fits {
		return view
	}
	move := mapPopupRoom(pin, pinSize, card, size).Subtract(pin)

	return view.PanBy(float64(move.X), float64(move.Y), t.tileSize)
}

// refreshPopup reads the item again, and closes the card of one which is gone.
func (t *mapTabWidget) refreshPopup() {
	popup := t.popup
	if popup == nil {
		return
	}
	held := t.popupFocus()
	changed, found := popup.content.refresh()
	if !found {
		t.closePopup()

		return
	}
	if !changed {
		return
	}
	// The focused button may be gone.
	if held != nil && !held.Visible() {
		t.focusMap()
	}
	t.placePopup()
}

// keepPopupAge renews the ages once a minute.
func (t *mapTabWidget) keepPopupAge(popup *mapPopup) {
	popup.stopTimer = startMapAgeTimer(mapAgeInterval, func() {
		if t.popup != popup {
			return
		}
		t.refreshPopup()
		if t.popup == popup {
			t.keepPopupAge(popup)
		}
	})
}

// placePopup moves the card with its pin, and hides it while the pin is out of
// view. It runs in every frame of a movement.
func (t *mapTabWidget) placePopup() {
	popup := t.popup
	if popup == nil {
		return
	}
	tab := t.Size()
	pin, size, ok := t.itemRect(popup.item)
	if !ok || pin.X+size.Width <= 0 || pin.Y+size.Height <= 0 || pin.X >= tab.Width || pin.Y >= tab.Height {
		if t.popupFocus() != nil {
			t.focusMap()
		}
		setShown(popup, false)

		return
	}
	card := popup.wantedSize(tab)
	at, _ := mapPopupPlace(pin, size, card, tab, t.itemLabelRoom(popup.item))
	popup.settling = popup.settling && t.motion.Active()
	if popup.settling {
		// Or the card would jump between the sides on the way.
		at.Y = max(mapEdgeGap, pin.Y-mapPopupGap-card.Height)
	}
	popup.Resize(card)
	popup.Move(at)
	setShown(popup, true)
}

func (t *mapTabWidget) popupFocus() *chatButton {
	c := t.canvas()
	if t.popup == nil || c == nil {
		return nil
	}

	return t.popup.focused(c)
}

// canvas is the window's. The driver only knows the canvas of an object which
// was painted lately, so it is the last resort.
func (t *mapTabWidget) canvas() fyne.Canvas {
	if t.window != nil {
		return t.window
	}

	return fyne.CurrentApp().Driver().CanvasForObject(t.input)
}

// focusMap gives the map the keys, unless a dialog or a menu is above it.
func (t *mapTabWidget) focusMap() {
	c := t.canvas()
	if c == nil || c.Overlays().Top() != nil {
		return
	}
	if !t.Visible() {
		c.Unfocus()

		return
	}
	c.Focus(t.input)
}

// removePopup takes the card away, and keeps the selection.
func (t *mapTabWidget) removePopup() {
	popup := t.popup
	if popup == nil {
		return
	}
	held := t.popupFocus() != nil
	// Under a dialog or a menu the focus of the content is out of reach. A
	// disabled button gives it up at the next key.
	for _, button := range popup.content.buttons() {
		button.Disable()
	}
	if popup.stopTimer != nil {
		popup.stopTimer()
	}
	t.tooltipManager.Hide(nil)
	t.popup = nil
	t.popupLayer.Objects = nil
	if held {
		t.focusMap()
	}
	canvas.Refresh(t.repaint)
}

// takeEscape closes the popup for an Escape with nothing focused, and tells
// whether the map is in front.
func (t *mapTabWidget) takeEscape() bool {
	if !t.Visible() {
		return false
	}
	if c := t.canvas(); c != nil && c.Overlays().Top() == nil {
		t.closePopup()
	}

	return true
}

// closePopup also ends the selection.
func (t *mapTabWidget) closePopup() {
	if t.popup == nil {
		return
	}
	t.removePopup()
	t.setSelection(mapSelection{})
}
