package mapwidgets

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	// A pin's artwork has a viewBox of 30 by 42 with the tip at (15, 36). The
	// marker covers the pin itself, from 1 to 29 and from 0 to the tip, so that
	// the tip is the middle of its bottom edge and clicks next to it miss.
	mapMarkerUnit float32 = 0.9

	// MapMarkerWidth is the width of a marker which is neither hovered nor selected.
	MapMarkerWidth = 28 * mapMarkerUnit
	// MapMarkerHeight is its height.
	MapMarkerHeight = 36 * mapMarkerUnit

	// MapMarkerHoverScale and MapMarkerSelectedScale enlarge a marker.
	MapMarkerHoverScale    float32 = 1.08
	MapMarkerSelectedScale float32 = 1.15

	// mapMarkerTranslucency lets a bit of the map show through a resting pin.
	mapMarkerTranslucency = 0.08
)

type mapMarkerState int

const (
	mapMarkerResting mapMarkerState = iota
	mapMarkerHovered
	mapMarkerSelected
	mapMarkerStates
)

var mapMarkerStateLooks = [mapMarkerStates]struct {
	suffix       string
	scale        float32
	translucency float64
}{
	mapMarkerResting:  {"", 1, mapMarkerTranslucency},
	mapMarkerHovered:  {"_hover", MapMarkerHoverScale, 0},
	mapMarkerSelected: {"_selected", MapMarkerSelectedScale, 0},
}

// MapMarkerWidget is an interactive map marker with hover effects and tooltip support.
type MapMarkerWidget struct {
	widget.BaseWidget

	// Icon is the image which is shown now.
	Icon     *canvas.Image
	resource fyne.Resource
	// images keeps one per state, so that no SVG is rendered again on hover or
	// selection.
	images   [mapMarkerStates]*canvas.Image
	tooltip  string
	manager  *widgets.HoverTooltipManager
	hovered  bool
	selected bool

	onHoverChange func(hovered bool)
	onPress       func(*desktop.MouseEvent)
	onRelease     func()
	onTap         func()
	onMenu        func(position fyne.Position)
}

var _ desktop.Hoverable = (*MapMarkerWidget)(nil)
var _ fyne.Tappable = (*MapMarkerWidget)(nil)
var _ desktop.Mouseable = (*MapMarkerWidget)(nil)

// NewMapMarkerWidget creates a new map marker widget with the specified icon, tooltip, and tooltip manager.
func NewMapMarkerWidget(res fyne.Resource, tooltip string, manager *widgets.HoverTooltipManager) *MapMarkerWidget {
	m := &MapMarkerWidget{
		resource: res,
		tooltip:  tooltip,
		manager:  manager,
	}
	m.ExtendBaseWidget(m)
	m.showState()

	return m
}

func (m *MapMarkerWidget) MinSize() fyne.Size {
	return fyne.NewSize(MapMarkerWidth, MapMarkerHeight)
}

func (m *MapMarkerWidget) CreateRenderer() fyne.WidgetRenderer {
	return &mapMarkerRenderer{marker: m}
}

type mapMarkerRenderer struct{ marker *MapMarkerWidget }

func (r *mapMarkerRenderer) MinSize() fyne.Size { return r.marker.MinSize() }

func (r *mapMarkerRenderer) Layout(fyne.Size) { r.marker.placeIcon() }

// Refresh renders no artwork again: it only changes through SetIcon and
// Rescale.
func (r *mapMarkerRenderer) Refresh() { canvas.Refresh(r.marker) }

func (r *mapMarkerRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.marker.Icon}
}

func (r *mapMarkerRenderer) Destroy() {}

// Rescale renders the artwork again, for another display scale.
func (m *MapMarkerWidget) Rescale() {
	for _, image := range m.images {
		if image != nil {
			image.Refresh()
		}
	}
}

func (m *MapMarkerWidget) state() mapMarkerState {
	switch {
	case m.selected:
		return mapMarkerSelected
	case m.hovered:
		return mapMarkerHovered
	default:
		return mapMarkerResting
	}
}

// showState sizes the marker for its state, with the tip staying where it is.
func (m *MapMarkerWidget) showState() {
	state := m.state()
	look := mapMarkerStateLooks[state]
	size := fyne.NewSize(MapMarkerWidth*look.scale, MapMarkerHeight*look.scale)

	image := m.images[state]
	if image == nil {
		// Fyne keeps one rendered size per resource name, so each state needs
		// its own.
		name := strings.TrimSuffix(m.resource.Name(), ".svg") + look.suffix + ".svg"
		image = canvas.NewImageFromResource(fyne.NewStaticResource(name, m.resource.Content()))
		image.FillMode = canvas.ImageFillContain
		image.Translucency = look.translucency
		image.Resize(mapMarkerIconSize(size))
		m.images[state] = image
	}
	m.Icon = image

	old := m.Size()
	if old != size {
		tip := m.Position().AddXY(old.Width/2, old.Height)
		m.Resize(size)
		if !old.IsZero() {
			m.Move(tip.SubtractXY(size.Width/2, size.Height))
		}
	}
	m.placeIcon()
	canvas.Refresh(m)
}

// mapMarkerIconSize is of the whole viewBox for a marker of this size.
func mapMarkerIconSize(size fyne.Size) fyne.Size {
	return fyne.NewSize(size.Width*30/28, size.Height*42/36)
}

func (m *MapMarkerWidget) placeIcon() {
	size := m.Size()
	m.Icon.Resize(mapMarkerIconSize(size))
	m.Icon.Move(fyne.NewPos(-size.Width/28, 0))
}

func (m *MapMarkerWidget) MouseIn(*desktop.MouseEvent) {
	m.SetHovered(true)
	m.showTooltip()
}

func (m *MapMarkerWidget) MouseMoved(*desktop.MouseEvent) {}

func (m *MapMarkerWidget) MouseOut() {
	m.SetHovered(false)
	if m.manager != nil {
		m.manager.Hide(m)
	}
}

// Tapped runs the tap handler. Without one it shows the tooltip.
func (m *MapMarkerWidget) Tapped(*fyne.PointEvent) {
	if m.onTap == nil {
		m.showTooltip()

		return
	}
	// The handler may open something which the tooltip would cover.
	if m.manager != nil {
		m.manager.Hide(m)
	}
	m.onTap()
}

func (m *MapMarkerWidget) MouseDown(event *desktop.MouseEvent) {
	if m.onPress != nil {
		m.onPress(event)
	}
}

func (m *MapMarkerWidget) MouseUp(*desktop.MouseEvent) {
	if m.onRelease != nil {
		m.onRelease()
	}
}

// SetPressHandler updates the callbacks of a mouse button going down and up.
func (m *MapMarkerWidget) SetPressHandler(press func(*desktop.MouseEvent), release func()) {
	m.onPress, m.onRelease = press, release
}

// SetTapHandler updates the callback of a click.
func (m *MapMarkerWidget) SetTapHandler(handler func()) {
	m.onTap = handler
}

// SetTooltip changes the tooltip and closes an open one.
func (m *MapMarkerWidget) SetTooltip(text string) {
	if m.tooltip == text {
		return
	}
	m.tooltip = text
	m.manager.Hide(m)
}

// SetIcon changes the artwork. The resource's name has to tell its content.
func (m *MapMarkerWidget) SetIcon(res fyne.Resource) {
	if res.Name() == m.resource.Name() {
		return
	}
	m.resource = res
	m.images = [mapMarkerStates]*canvas.Image{}
	m.showState()
}

// SetSelected enlarges the marker of the selected node.
func (m *MapMarkerWidget) SetSelected(selected bool) {
	if m.selected == selected {
		return
	}
	m.selected = selected
	m.showState()
}

// SetMenuHandler updates the callback of a right click, which gets the
// position on the canvas.
func (m *MapMarkerWidget) SetMenuHandler(handler func(position fyne.Position)) {
	m.onMenu = handler
}

func (m *MapMarkerWidget) TappedSecondary(event *fyne.PointEvent) {
	if m.onMenu != nil {
		m.onMenu(event.AbsolutePosition)
	}
}

func (m *MapMarkerWidget) showTooltip() {
	if m.manager == nil || m.tooltip == "" {
		return
	}

	m.manager.Show(m, widget.NewLabel(m.tooltip))
}

// SetHoverChangeHandler updates callback invoked when marker hover state changes.
func (m *MapMarkerWidget) SetHoverChangeHandler(handler func(hovered bool)) {
	if m == nil {
		return
	}
	m.onHoverChange = handler
}

func (m *MapMarkerWidget) SetHovered(hovered bool) {
	if m == nil || m.hovered == hovered {
		return
	}
	m.hovered = hovered
	m.showState()
	if m.onHoverChange != nil {
		m.onHoverChange(hovered)
	}
}
