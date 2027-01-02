package ui

import (
	"cmp"
	"hash/fnv"
	"image/color"
	"math"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	// mapMarkerOutsidePad keeps a pin which reaches into the view from outside.
	mapMarkerOutsidePad     = float32(45)
	mapMinCirclePixelRadius = 1.0
	mapMaxCirclePixelRadius = 5000.0

	mapNoPositionsText       = "No node positions yet"
	mapNoRecentPositionsText = "No recent node positions"
)

// The order of pins, from the bottom to the top.
const (
	mapRankOther = iota
	mapRankHovered
	mapRankOwn
	mapRankSelected
)

// mapNode is a node on the map. Its pin, circle and label are kept and moved.
type mapNode struct {
	node       domain.Node
	coordinate mapwidgets.Coordinate
	// x and y are the place in world units, which doesn't depend on the view.
	x, y    float64
	tooltip string
	name    string
	// radiusMeters of the precision circle is 0 without one.
	radiusMeters float64

	// own and hidden are what the pin was last styled with.
	own, hidden bool
	icon        string

	pin    *mapwidgets.MapMarkerWidget
	circle *canvas.Circle
	// label is nil until the node has a short name.
	label *mapPinLabel
}

func (t *mapTabWidget) newMapNode(nodeID string, node domain.Node) *mapNode {
	icon := mapPinIcon(node, t.now(), false)
	pin := mapwidgets.NewMapMarkerWidget(icon, "", t.tooltipManager)
	pin.SetPressHandler(func(event *desktop.MouseEvent) {
		t.startPress(pin.Position().Add(event.Position), nodeSelection(nodeID))
	}, t.releasePress)
	pin.SetTapHandler(func() { t.selectNode(nodeID) })
	pin.SetMenuHandler(func(position fyne.Position) {
		if t.onPinMenu == nil {
			return
		}
		t.tooltipManager.Hide(pin)
		t.onPinMenu(nodeID, position)
	})
	pin.SetHoverChangeHandler(func(hovered bool) { t.handleMarkerHoverChanged(nodeID, hovered) })

	fill := mapCircleColorForNode(nodeID)
	stroke := fill
	fill.A, stroke.A = 48, 90
	circle := canvas.NewCircle(fill)
	circle.StrokeColor, circle.StrokeWidth = stroke, 1.5
	circle.Hide()

	return &mapNode{pin: pin, circle: circle, icon: icon.Name()}
}

// update takes the node's data and tells whether the map shows it differently.
// The pin's look is left to styleNode.
func (n *mapNode) update(node domain.Node, coordinate mapwidgets.Coordinate) bool {
	n.node = node
	tooltip := nodeNameWithID(node)
	radius := 0.0
	if node.PositionPrecisionBits != nil {
		radius, _ = precisionBitsToRadiusMeters(*node.PositionPrecisionBits)
	}
	if n.coordinate == coordinate && n.tooltip == tooltip && n.radiusMeters == radius {
		return false
	}
	n.coordinate, n.tooltip, n.radiusMeters = coordinate, tooltip, radius
	n.x, n.y = mapwidgets.WorldPoint(coordinate)
	n.pin.SetTooltip(tooltip)

	return true
}

// styleNode gives the pin the look which the node has now, and tells whether it
// changed.
func (t *mapTabWidget) styleNode(nodeID string, n *mapNode, now time.Time) bool {
	changed := false
	own := isLocalNode(n.node, localNodeIDValue(t.localNodeID))
	selected := t.selected == nodeSelection(nodeID)
	if own != n.own {
		n.own, changed = own, true
	}

	if icon := mapPinIcon(n.node, now, own); icon.Name() != n.icon {
		n.pin.SetIcon(icon)
		n.icon, changed = icon.Name(), true
	}
	n.pin.SetSelected(selected)

	if name := strings.TrimSpace(n.node.ShortName); name != n.name {
		n.name, changed = name, true
		if name != "" {
			if n.label == nil {
				n.label = newMapPinLabel()
				n.label.setColors(t.Theme(), t.markerVariant)
			}
			n.label.setName(name, t.Theme())
		} else if n.label != nil {
			n.label.hide()
		}
	}

	if hidden := !own && !selected && mapPositionTooOld(n.node, now); hidden != n.hidden {
		n.hidden, changed = hidden, true
		t.links.stale = true
		if hidden {
			t.dropPin(nodeID, n)
		}
	}

	return changed
}

// dropPin forgets the hover and the tooltip of a pin which goes away.
func (t *mapTabWidget) dropPin(nodeID string, n *mapNode) {
	// Cleared first, so that the hover handler does nothing.
	if t.hovered == nodeSelection(nodeID) {
		t.hovered = mapSelection{}
		// Or the next hover of it would count as the same one.
		t.links.hover = ""
	}
	n.pin.SetHovered(false)
	t.tooltipManager.Hide(n.pin)
}

// setNodes shows the nodes as they are now. It is also how pins age.
func (t *mapTabWidget) setNodes(nodes []domain.Node) {
	t.nodes = slices.Clone(nodes)
	now := t.now()

	changed := false
	present := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		coordinate, ok := nodeCoordinate(node)
		if !ok {
			continue
		}
		present[node.NodeID] = true
		entry := t.pins[node.NodeID]
		if entry == nil {
			entry = t.newMapNode(node.NodeID, node)
			t.pins[node.NodeID] = entry
			changed, t.links.stale = true, true
		}
		// A move can part two nodes which were too close for a line, or join them.
		t.links.stale = t.links.stale || entry.coordinate != coordinate
		changed = entry.update(node, coordinate) || changed
		changed = t.styleNode(node.NodeID, entry, now) || changed
	}
	deselected := false
	for id, entry := range t.pins {
		if present[id] {
			continue
		}
		t.dropPin(id, entry)
		delete(t.pins, id)
		changed, t.links.stale = true, true
		if t.selected == nodeSelection(id) {
			t.selected, deselected = mapSelection{}, true
		}
	}

	changed = t.listNodeObjects() || changed
	t.updateEmptyNote()
	t.syncLinks()
	if changed {
		t.render()
	}
	t.rest()
	if deselected && t.onNodeSelected != nil {
		t.onNodeSelected("")
	}
}

func (t *mapTabWidget) pinRank(nodeID string, n *mapNode) int {
	switch {
	case t.selected == nodeSelection(nodeID):
		return mapRankSelected
	case n.own:
		return mapRankOwn
	case t.hovered == nodeSelection(nodeID):
		return mapRankHovered
	default:
		return mapRankOther
	}
}

// listNodeObjects puts all circles below all pins, and the pins heard later on
// top of older ones. It tells whether the list changed.
func (t *mapTabWidget) listNodeObjects() bool {
	entries := make([]*mapNode, 0, len(t.pins))
	for _, node := range t.nodes {
		if entry := t.pins[node.NodeID]; entry != nil {
			entries = append(entries, entry)
		}
	}
	now := t.now()
	heard := func(n *mapNode) time.Time {
		if n.node.LastHeardAt.After(now) {
			return now
		}

		return n.node.LastHeardAt
	}
	slices.SortStableFunc(entries, func(a, b *mapNode) int {
		return cmp.Or(
			cmp.Compare(t.pinRank(a.node.NodeID, a), t.pinRank(b.node.NodeID, b)),
			heard(a).Compare(heard(b)),
		)
	})

	objects := []fyne.CanvasObject{t.repaint}
	for _, entry := range entries {
		objects = append(objects, entry.circle)
	}
	// Connections and the rings of packets lie between circles and pins.
	if len(entries) > 0 {
		objects = append(objects, t.links.layer, t.activity.under)
	}
	for _, entry := range entries {
		if entry.name != "" {
			objects = append(objects, entry.label.face, entry.label.text)
		}
		objects = append(objects, entry.pin)
	}
	if slices.Equal(objects, t.nodeLayer.Objects) {
		return false
	}
	t.nodeLayer.Objects = objects

	return true
}

func (t *mapTabWidget) updateEmptyNote() {
	// Or the note would lie over the badges.
	if len(t.wp.items) > 0 {
		t.emptyNote.Hide()

		return
	}
	text := mapNoPositionsText
	if len(t.pins) > 0 {
		text = mapNoRecentPositionsText
	}
	for _, entry := range t.pins {
		if !entry.hidden {
			t.emptyNote.Hide()

			return
		}
	}
	t.emptyNote.setText(text, t.Size())
	t.emptyNote.Show()
}

// styleLabels follows the theme.
func (t *mapTabWidget) styleLabels() {
	for _, entry := range t.pins {
		if entry.label != nil {
			entry.label.setColors(t.Theme(), t.markerVariant)
		}
	}
	for _, item := range t.wp.items {
		item.label.setColors(t.Theme(), t.markerVariant)
	}
}

// autoCenter shows the nodes, once, if the user has no saved position.
func (t *mapTabWidget) autoCenter() bool {
	if t.autoCentered {
		return false
	}
	zoom := t.motion.View().Zoom
	if zoom == 0 {
		zoom = mapDefaultZoom
	}
	view, ok := t.preferredView(zoom)
	if !ok {
		return false
	}
	t.motion.SetView(view)
	t.autoCentered = true
	mapLogger.Info("auto-centered map viewport", "zoom", zoom)
	// Moving the map before there were positions has saved a view which this one
	// replaces, or the next start would bring it back.
	if t.userMoved {
		t.viewDirty = true
	}

	return true
}

func (t *mapTabWidget) preferredView(zoom float64) (mapwidgets.Viewport, bool) {
	localID := ""
	if t.localNodeID != nil {
		localID = t.localNodeID()
	}
	// Old positions which are not shown say nothing about where to look, unless
	// there are no others.
	shown := slices.DeleteFunc(slices.Clone(t.nodes), func(node domain.Node) bool {
		entry := t.pins[node.NodeID]

		return entry == nil || entry.hidden
	})
	if len(shown) == 0 {
		shown = t.nodes
	}
	center, ok := chooseMapCenter(shown, localID)
	if !ok {
		return mapwidgets.Viewport{}, false
	}

	return mapwidgets.NewViewport(center, zoom), true
}

// recenter goes back to the own node or to the middle of the nodes.
func (t *mapTabWidget) recenter() {
	view, ok := t.preferredView(t.motion.TargetView().Zoom)
	// Without positions there is nothing to save: a saved view would keep the
	// next start from centring the map.
	if !ok {
		return
	}
	t.markViewMoved()
	t.move(func(now time.Time) { t.motion.MoveTo(view, now) })
}

// setSelection marks the marker of the item, and none for the zero value.
func (t *mapTabWidget) setSelection(item mapSelection) {
	previous := t.selected
	if previous == item {
		return
	}
	t.selected = item
	now := t.now()
	for _, changed := range []mapSelection{previous, item} {
		if entry := t.pins[changed.id]; changed.kind == mapItemNode && entry != nil {
			t.styleNode(changed.id, entry, now)
		}
	}
	t.listNodeObjects()
	t.listWaypointObjects()
	t.updateEmptyNote()
	t.relink()
	t.render()
}

// selectNode is a click on a pin.
func (t *mapTabWidget) selectNode(nodeID string) {
	t.setSelection(nodeSelection(nodeID))
	if t.onNodeSelected != nil {
		t.onNodeSelected(nodeID)
	}
}

func (t *mapTabWidget) handleMarkerHoverChanged(nodeID string, hovered bool) {
	switch {
	case hovered:
		t.hovered = nodeSelection(nodeID)
	case t.hovered == nodeSelection(nodeID):
		t.hovered = mapSelection{}
	default:
		return
	}
	t.linkHover()
	// The hovered pin comes to the top, and may get its circle.
	if t.listNodeObjects() || t.showPrecisionCirclesOnlyOnHover {
		t.render()
	}
}

func (t *mapTabWidget) placeNodes(view mapwidgets.Viewport, size fyne.Size) {
	// During a zoom the names already follow the level it goes to.
	names := t.motion.TargetView().Zoom >= mapLabelZoom-1e-6
	for id, node := range t.pins {
		x, y := view.ProjectWorld(node.x, node.y, size, t.tileSize)
		pos := fyne.NewPos(float32(x), float32(y))

		pin := node.pin.Size()
		node.pin.Move(pos.SubtractXY(pin.Width/2, pin.Height))
		inView := !node.hidden && pos.X >= -mapMarkerOutsidePad && pos.Y >= -mapMarkerOutsidePad &&
			pos.X <= size.Width+mapMarkerOutsidePad && pos.Y <= size.Height+mapMarkerOutsidePad
		setShown(node.pin, inView)

		if node.name != "" {
			if inView && (names || node.own || t.selected == nodeSelection(id)) {
				node.label.moveUnder(pos)
				node.label.show()
			} else {
				node.label.hide()
			}
		}

		show := !node.hidden && t.showPrecisionCircles && node.radiusMeters > 0 &&
			(!t.showPrecisionCirclesOnlyOnHover ||
				t.hovered == nodeSelection(id) || t.selected == nodeSelection(id))
		radius := 0.0
		if show {
			radius = node.radiusMeters / view.MetersPerPixel(node.coordinate.Latitude, t.tileSize)
			show = radius >= mapMinCirclePixelRadius
		}
		if show {
			r := float32(min(radius, mapMaxCirclePixelRadius))
			node.circle.Resize(fyne.NewSize(2*r, 2*r))
			node.circle.Move(pos.SubtractXY(r, r))
		}
		setShown(node.circle, show)
	}
}

// setShown avoids the repaint which Show and Hide ask for every time.
func setShown(object fyne.CanvasObject, shown bool) {
	switch {
	case shown && !object.Visible():
		object.Show()
	case !shown && object.Visible():
		object.Hide()
	}
}

func precisionBitsToRadiusMeters(bits uint32) (float64, bool) {
	if bits == 0 || bits > 31 {
		return 0, false
	}

	return 23905787.925008 * math.Pow(0.5, float64(bits)), true
}

func mapCircleColorForNode(nodeID string) color.NRGBA {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(nodeID))
	hue := float64(hasher.Sum32() % 360)

	return hsvToNRGBA(hue, 0.68, 0.92)
}

func hsvToNRGBA(h, s, v float64) color.NRGBA {
	if s <= 0 {
		gray := clampColorByte(v * 255)

		return color.NRGBA{R: gray, G: gray, B: gray, A: 255}
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}

	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}

	return color.NRGBA{
		R: clampColorByte((r + m) * 255),
		G: clampColorByte((g + m) * 255),
		B: clampColorByte((b + m) * 255),
		A: 255,
	}
}

func clampColorByte(value float64) uint8 {
	if math.IsNaN(value) || value <= 0 {
		return 0
	}
	if value >= 255 {
		return 255
	}

	// #nosec G115 -- value is clamped to [0,255] before converting to uint8.
	return uint8(math.Round(value))
}
