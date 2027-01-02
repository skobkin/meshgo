package ui

import (
	"cmp"
	"image/color"
	"slices"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapWaypointSize         float32 = 30
	mapWaypointHoverSize    float32 = 33
	mapWaypointSelectedSize float32 = 38
	// mapWaypointLabelRunes cuts a long name under a badge.
	mapWaypointLabelRunes = 20
)

// The badge is neutral, as the colors over the map tell of nodes and of the
// radio: the emoji brings the color. It reads on the light tiles in both themes.
var (
	mapWaypointFill = rgb(0xff, 0xff, 0xff)
	mapWaypointRing = rgb(0x1f, 0x29, 0x33)
)

// mapWaypointLayer is what the map knows about the waypoints. The badges lie
// above the pins: a badge covers only the foot of a pin at the same place, so
// that both can be clicked, while a pin above it would hide the badge.
type mapWaypointLayer struct {
	// source is nil without a waypoint service.
	source WaypointAction
	// nodeName and channelTitle may be nil.
	nodeName     func(string) string
	channelTitle func(string) string

	box   *fyne.Container
	clip  *container.Clip
	items map[uint32]*mapWaypoint
	// ui opens the dialogs; nil where waypoints can't be changed.
	ui   *waypointUI
	note *mapChip
	// noteStop stops the timer which hides the note.
	noteStop func()
}

type mapWaypoint struct {
	waypoint domain.Waypoint
	x, y     float64
	badge    *mapWaypointBadge
	// label is nil until the first name.
	label *mapPinLabel
	name  string
}

func newMapWaypointLayer() mapWaypointLayer {
	box := container.NewWithoutLayout()

	note := newMapChip("")
	note.Hide()

	return mapWaypointLayer{box: box, clip: container.NewClip(box), items: make(map[uint32]*mapWaypoint), note: note}
}

func waypointSelection(id uint32) mapSelection {
	return mapSelection{kind: mapItemWaypoint, id: strconv.FormatUint(uint64(id), 10)}
}

// waypointID is 0 for a selection which names no waypoint.
func waypointID(item mapSelection) uint32 {
	if item.kind != mapItemWaypoint {
		return 0
	}
	id, err := strconv.ParseUint(item.id, 10, 32)
	if err != nil {
		return 0
	}

	return uint32(id)
}

// setWaypoints is how the map reads the waypoints. nodeName and channelTitle
// may be nil.
func (t *mapTabWidget) setWaypoints(source WaypointAction, nodeName, channelTitle func(string) string) {
	t.wp.source, t.wp.nodeName, t.wp.channelTitle = source, nodeName, channelTitle
	t.reloadWaypoints()
}

// reloadWaypoints shows the waypoints as they are now, and none while their
// layer is off.
func (t *mapTabWidget) reloadWaypoints() {
	var list []domain.Waypoint
	if t.wp.source != nil && t.layers.Waypoints {
		list = t.wp.source.List()
	}
	present := make(map[uint32]bool, len(list))
	for _, waypoint := range list {
		present[waypoint.ID] = true
		item := t.wp.items[waypoint.ID]
		if item == nil {
			item = &mapWaypoint{badge: newMapWaypointBadge(t, waypoint.ID)}
			t.wp.items[waypoint.ID] = item
		}
		t.updateWaypoint(item, waypoint)
	}
	for id, item := range t.wp.items {
		if present[id] {
			continue
		}
		t.tooltipManager.Hide(item.badge)
		delete(t.wp.items, id)
	}
	if id := waypointID(t.selected); id != 0 && t.wp.items[id] == nil {
		if t.popup != nil && t.popup.item == t.selected {
			t.closePopup()
		} else {
			t.setSelection(mapSelection{})
		}
	}
	t.listWaypointObjects()
	t.updateEmptyNote()
	t.render()
	t.refreshPopup()
	if t.wp.ui != nil {
		t.wp.ui.changed()
	}
}

func (t *mapTabWidget) updateWaypoint(item *mapWaypoint, waypoint domain.Waypoint) {
	item.waypoint = waypoint
	item.x, item.y = mapwidgets.WorldPoint(mapwidgets.Coordinate{Latitude: waypoint.Latitude, Longitude: waypoint.Longitude})
	item.badge.set(waypoint.Icon, waypointName(waypoint))
	name := truncateRunes(waypointName(waypoint), mapWaypointLabelRunes)
	if name == item.name {
		return
	}
	item.name = name
	if item.label == nil {
		item.label = newMapPinLabel()
		item.label.setColors(t.Theme(), t.markerVariant)
	}
	item.label.setName(name, t.Theme())
}

// truncateRunes cuts between characters as the user sees them.
func truncateRunes(text string, limit int) string {
	ends := graphemeEnds(text)
	if len(ends) <= limit {
		return text
	}

	return text[:ends[limit-1]] + "…"
}

// listWaypointObjects puts the newer badges above the older ones, and the
// selected one on top.
func (t *mapTabWidget) listWaypointObjects() {
	items := make([]*mapWaypoint, 0, len(t.wp.items))
	for _, item := range t.wp.items {
		items = append(items, item)
	}
	selected := waypointID(t.selected)
	rank := func(item *mapWaypoint) int {
		if item.waypoint.ID == selected {
			return 1
		}

		return 0
	}
	slices.SortFunc(items, func(a, b *mapWaypoint) int {
		return cmp.Or(
			cmp.Compare(rank(a), rank(b)),
			a.waypoint.UpdatedAt.Compare(b.waypoint.UpdatedAt),
			cmp.Compare(a.waypoint.ID, b.waypoint.ID),
		)
	})
	objects := make([]fyne.CanvasObject, 0, 3*len(items))
	for _, item := range items {
		item.badge.setSelected(item.waypoint.ID == selected)
		objects = append(objects, item.label.face, item.label.text, item.badge)
	}
	if !slices.Equal(objects, t.wp.box.Objects) {
		t.wp.box.Objects = objects
		t.wp.box.Refresh()
	}
}

func (t *mapTabWidget) placeWaypoints(view mapwidgets.Viewport, size fyne.Size) {
	t.placeWaypointNote(size)
	names := t.motion.TargetView().Zoom >= mapLabelZoom-1e-6
	selected := waypointID(t.selected)
	for id, item := range t.wp.items {
		x, y := view.ProjectWorld(item.x, item.y, size, t.tileSize)
		center := fyne.NewPos(float32(x), float32(y))
		side := item.badge.side()
		item.badge.Resize(fyne.NewSquareSize(side))
		item.badge.Move(center.SubtractXY(side/2, side/2))
		inView := center.X >= -mapMarkerOutsidePad && center.Y >= -mapMarkerOutsidePad &&
			center.X <= size.Width+mapMarkerOutsidePad && center.Y <= size.Height+mapMarkerOutsidePad
		setShown(item.badge, inView)
		if inView && (names || id == selected) {
			item.label.moveUnder(center.AddXY(0, side/2))
			item.label.show()
		} else {
			item.label.hide()
		}
	}
}

// selectWaypoint is a click on a badge.
func (t *mapTabWidget) selectWaypoint(id uint32) {
	item := waypointSelection(id)
	if t.popup != nil && t.popup.item == item {
		t.closePopup()

		return
	}
	t.openPopup(item, true)
}

// mapWaypointBadge stands for a waypoint on the map.
type mapWaypointBadge struct {
	widget.BaseWidget

	tab               *mapTabWidget
	id                uint32
	icon              uint32
	name              string
	hovered, selected bool
}

var (
	_ fyne.Tappable          = (*mapWaypointBadge)(nil)
	_ fyne.SecondaryTappable = (*mapWaypointBadge)(nil)
	_ desktop.Mouseable      = (*mapWaypointBadge)(nil)
	_ desktop.Hoverable      = (*mapWaypointBadge)(nil)
	_ fyne.Accessible        = (*mapWaypointBadge)(nil)
)

func newMapWaypointBadge(tab *mapTabWidget, id uint32) *mapWaypointBadge {
	b := &mapWaypointBadge{tab: tab, id: id}
	b.ExtendBaseWidget(b)

	return b
}

func (b *mapWaypointBadge) set(icon uint32, name string) {
	if b.icon == icon && b.name == name {
		return
	}
	b.icon, b.name = icon, name
	b.tab.tooltipManager.Hide(b)
	b.Refresh()
}

func (b *mapWaypointBadge) side() float32 {
	switch {
	case b.selected:
		return mapWaypointSelectedSize
	case b.hovered:
		return mapWaypointHoverSize
	default:
		return mapWaypointSize
	}
}

func (b *mapWaypointBadge) setSelected(selected bool) {
	if b.selected != selected {
		b.selected = selected
		b.resize()
	}
}

// resize keeps the middle of the badge in place.
func (b *mapWaypointBadge) resize() {
	side, old := b.side(), b.Size()
	if !old.IsZero() {
		b.Move(b.Position().AddXY((old.Width-side)/2, (old.Height-side)/2))
	}
	b.Resize(fyne.NewSquareSize(side))
	b.Refresh()
}

func (b *mapWaypointBadge) AccessibilityLabel() string { return "Waypoint " + b.name }

func (b *mapWaypointBadge) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleButton }

func (b *mapWaypointBadge) Tapped(*fyne.PointEvent) {
	b.tab.tooltipManager.Hide(b)
	b.tab.selectWaypoint(b.id)
}

// TappedSecondary keeps the map's menu from the badge.
func (b *mapWaypointBadge) TappedSecondary(event *fyne.PointEvent) { b.Tapped(event) }

func (b *mapWaypointBadge) MouseDown(event *desktop.MouseEvent) {
	b.tab.startPress(b.Position().Add(event.Position), waypointSelection(b.id))
}

func (b *mapWaypointBadge) MouseUp(*desktop.MouseEvent) { b.tab.releasePress() }

func (b *mapWaypointBadge) MouseIn(*desktop.MouseEvent) {
	b.hovered = true
	b.resize()
	b.tab.tooltipManager.Show(b, widget.NewLabel(b.name))
}

func (b *mapWaypointBadge) MouseMoved(*desktop.MouseEvent) {}

func (b *mapWaypointBadge) MouseOut() {
	b.hovered = false
	b.resize()
	b.tab.tooltipManager.Hide(b)
}

func (b *mapWaypointBadge) CreateRenderer() fyne.WidgetRenderer {
	r := &mapWaypointBadgeRenderer{
		badge:   b,
		face:    canvas.NewCircle(color.Transparent),
		picture: &canvas.Image{FillMode: canvas.ImageFillContain},
	}
	r.Refresh()

	return r
}

type mapWaypointBadgeRenderer struct {
	badge   *mapWaypointBadge
	face    *canvas.Circle
	picture *canvas.Image
}

func (r *mapWaypointBadgeRenderer) Destroy() {}

func (r *mapWaypointBadgeRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face, r.picture}
}

func (r *mapWaypointBadgeRenderer) MinSize() fyne.Size { return fyne.NewSquareSize(mapWaypointSize) }

func (r *mapWaypointBadgeRenderer) Layout(size fyne.Size) {
	r.face.Resize(size)
	side := size.Width * 0.64
	r.picture.Resize(fyne.NewSquareSize(side))
	r.picture.Move(fyne.NewPos((size.Width-side)/2, (size.Height-side)/2))
}

func (r *mapWaypointBadgeRenderer) Refresh() {
	r.face.FillColor, r.face.StrokeColor = mapWaypointFill, mapWaypointRing
	r.face.StrokeWidth = 2
	if r.badge.selected {
		r.face.StrokeWidth = 4
	}
	if picture := waypointPicture(r.badge.icon); r.picture.Resource != picture {
		r.picture.Resource = picture
		r.picture.Refresh()
	}
	r.Layout(r.badge.Size())
	r.face.Refresh()
}

// waypointPicture is never nil: a symbol without a picture would leave an empty
// badge, so it is shown as a pin.
func waypointPicture(icon uint32) fyne.Resource {
	if picture := chatEmojiResource(domain.WaypointSymbol(icon)); picture != nil {
		return picture
	}
	if picture := chatEmojiResource(domain.DefaultWaypointSymbol); picture != nil {
		return picture
	}

	// A build without the emoji font.
	return waypointFallbackPicture
}

// waypointFallbackPicture is one value, so that a renderer sees no change.
var waypointFallbackPicture fyne.Resource = newNodeGlyph(resources.GlyphPin, widgets.WindowColorAccent)
