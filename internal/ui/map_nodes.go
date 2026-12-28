package ui

import (
	"fmt"
	"hash/fnv"
	"image/color"
	"math"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	// mapMarkerOutsidePad keeps a pin which reaches into the view from outside.
	mapMarkerOutsidePad     = float32(20)
	mapMinCirclePixelRadius = 1.0
	mapMaxCirclePixelRadius = 5000.0
)

// mapNode is a node on the map. Its pin and circle are kept and moved.
type mapNode struct {
	coordinate mapwidgets.Coordinate
	// x and y are the place in world units, which doesn't depend on the view.
	x, y    float64
	tooltip string
	// radiusMeters of the precision circle is 0 without one.
	radiusMeters float64

	pin    *mapwidgets.MapMarkerWidget
	circle *canvas.Circle
}

func (t *mapTabWidget) newMapNode(nodeID string) *mapNode {
	pin := mapwidgets.NewMapMarkerWidget(mapMarkerResource(t.markerVariant), "", t.tooltipManager)
	pin.Resize(pin.MinSize())
	pin.SetPressHandler(func(event *desktop.MouseEvent) {
		t.startPress(pin.Position().Add(event.Position), nodeID)
	}, t.releasePress)
	pin.SetTapHandler(func() { t.selectNode(nodeID) })
	pin.SetHoverChangeHandler(func(hovered bool) { t.handleMarkerHoverChanged(nodeID, hovered) })

	fill := mapCircleColorForNode(nodeID)
	stroke := fill
	fill.A, stroke.A = 48, 90
	circle := canvas.NewCircle(fill)
	circle.StrokeColor, circle.StrokeWidth = stroke, 1.5
	circle.Hide()

	return &mapNode{pin: pin, circle: circle}
}

// update takes the node's data and tells whether the map shows it differently.
func (n *mapNode) update(node domain.Node, coordinate mapwidgets.Coordinate) bool {
	tooltip := mapMarkerTooltip(node)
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

func (t *mapTabWidget) setNodes(nodes []domain.Node) {
	t.nodes = slices.Clone(nodes)

	changed, listChanged := false, false
	present := make(map[string]bool, len(nodes))
	for _, node := range nodes {
		coordinate, ok := nodeCoordinate(node)
		if !ok {
			continue
		}
		present[node.NodeID] = true
		entry := t.pins[node.NodeID]
		if entry == nil {
			entry = t.newMapNode(node.NodeID)
			t.pins[node.NodeID] = entry
			listChanged = true
		}
		changed = entry.update(node, coordinate) || changed
	}
	for id, entry := range t.pins {
		if present[id] {
			continue
		}
		t.tooltipManager.Hide(entry.pin)
		delete(t.pins, id)
		listChanged = true
		if t.hoveredNodeID == id {
			t.hoveredNodeID = ""
		}
	}

	if listChanged {
		t.listNodeObjects()
	}
	if len(t.pins) == 0 {
		t.emptyNote.Show()
	} else {
		t.emptyNote.Hide()
	}
	if changed || listChanged {
		t.render()
	}
	t.rest()
}

// listNodeObjects puts all circles below all pins, in the order of the nodes.
func (t *mapTabWidget) listNodeObjects() {
	circles := []fyne.CanvasObject{t.repaint}
	pins := make([]fyne.CanvasObject, 0, len(t.pins))
	for _, node := range t.nodes {
		if entry := t.pins[node.NodeID]; entry != nil {
			circles = append(circles, entry.circle)
			pins = append(pins, entry.pin)
		}
	}
	circles = append(circles, pins...)
	t.nodeLayer.Objects = circles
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
	center, ok := chooseMapCenter(t.nodes, localID)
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

// selectNode is a click on a pin.
func (t *mapTabWidget) selectNode(nodeID string) {
	t.selectedNode = nodeID
	if t.onNodeSelected != nil {
		t.onNodeSelected(nodeID)
	}
}

func (t *mapTabWidget) handleMarkerHoverChanged(nodeID string, hovered bool) {
	switch {
	case hovered:
		t.hoveredNodeID = nodeID
	case t.hoveredNodeID == nodeID:
		t.hoveredNodeID = ""
	default:
		return
	}
	if t.showPrecisionCirclesOnlyOnHover {
		t.render()
	}
}

func (t *mapTabWidget) placeNodes(view mapwidgets.Viewport, size fyne.Size) {
	for id, node := range t.pins {
		x, y := view.ProjectWorld(node.x, node.y, size, t.tileSize)
		pos := fyne.NewPos(float32(x), float32(y))

		pin := node.pin.Size()
		node.pin.Move(pos.SubtractXY(pin.Width/2, pin.Height))
		setShown(node.pin, pos.X >= -mapMarkerOutsidePad && pos.Y >= -mapMarkerOutsidePad &&
			pos.X <= size.Width+mapMarkerOutsidePad && pos.Y <= size.Height+mapMarkerOutsidePad)

		show := t.showPrecisionCircles && node.radiusMeters > 0 &&
			(!t.showPrecisionCirclesOnlyOnHover || id == t.hoveredNodeID)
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

func mapMarkerResource(variant fyne.ThemeVariant) fyne.Resource {
	res := resources.UIIconResource(resources.UIIconMapNodeMarker, variant)
	if res != nil {
		return res
	}

	return resources.UIIconResource(resources.UIIconMapNodeMarker, theme.VariantDark)
}

func mapMarkerTooltip(node domain.Node) string {
	name := nodeDisplayName(node)
	if name == "" {
		name = node.NodeID
	}
	if name == node.NodeID {
		return name
	}

	return fmt.Sprintf("%s (%s)", name, node.NodeID)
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
