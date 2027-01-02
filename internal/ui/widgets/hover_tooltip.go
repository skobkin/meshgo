package widgets

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
)

// Tooltip shadow geometry, matching Fyne's pop-up elevation level.
const (
	tooltipShadowBlurRadius = 14
	tooltipShadowOffsetY    = 4
)

// TooltipIdleTime is how long HideWhenIdle keeps a tooltip while the pointer rests.
const TooltipIdleTime = 5 * time.Second

// StartIdleTimer runs done on the UI thread after wait, unless stop is called
// first. Tests replace it, to keep a timer from outliving them.
var StartIdleTimer = func(wait time.Duration, done func()) (stop func()) {
	timer := time.AfterFunc(wait, func() { fyne.Do(done) })

	return func() { timer.Stop() }
}

// tooltipPosition places a popup next to its anchor, inside the canvas.
type tooltipPosition func(anchorPos fyne.Position, anchorSize, popupSize, canvasSize fyne.Size) fyne.Position

// HoverTooltipManager manages the display and positioning of hover tooltips.
type HoverTooltipManager struct {
	layer *fyne.Container
	owner fyne.CanvasObject

	position tooltipPosition // of the open tooltip
	pointerX float32         // of ShowAtPointer, relative to the owner
	areaPos  fyne.Position   // of ShowForArea, relative to the owner
	areaSize fyne.Size

	// expired is the owner whose tooltip was closed by Expire. It is still hovered.
	expired fyne.CanvasObject
	idle    func() // stops the idle timer, nil if none runs
	idleRun int    // tells a stopped timer which has already fired from the current one
}

// NewHoverTooltipManager creates a new HoverTooltipManager with the specified overlay layer.
func NewHoverTooltipManager(layer *fyne.Container) *HoverTooltipManager {
	if layer == nil {
		return nil
	}

	return &HoverTooltipManager{layer: layer}
}

// Show puts the tooltip below the owner, or above it if there is no room.
func (m *HoverTooltipManager) Show(owner fyne.CanvasObject, content fyne.CanvasObject) {
	m.show(owner, content, tooltipPopupPosition)
}

// ShowBeside puts the tooltip right of the owner, or left of it if there is no
// room. It suits an owner at the window's edge with others above and below it.
func (m *HoverTooltipManager) ShowBeside(owner, content fyne.CanvasObject) {
	m.show(owner, content, tooltipBesidePosition)
}

// ShowAtPointer is Show with the tooltip starting at the pointer's x, which is
// relative to the owner. It suits a wide owner.
func (m *HoverTooltipManager) ShowAtPointer(owner, content fyne.CanvasObject, pointerX float32) {
	if m == nil {
		return
	}
	m.pointerX = pointerX
	m.show(owner, content, m.atPointerPosition)
}

// FollowPointer moves the tooltip which ShowAtPointer has open for the owner.
func (m *HoverTooltipManager) FollowPointer(owner fyne.CanvasObject, pointerX float32) {
	if m == nil || owner == nil || owner != m.owner {
		return
	}
	m.pointerX = pointerX
	m.move(owner, m.layer.Objects[0], m.position)
}

func (m *HoverTooltipManager) atPointerPosition(anchorPos fyne.Position, anchorSize, popupSize, canvasSize fyne.Size) fyne.Position {
	anchorPos.X += m.pointerX

	return tooltipPopupPosition(anchorPos, anchorSize, popupSize, canvasSize)
}

// ShowForArea is Show for a part of the owner, given by its bounds relative to
// it. It suits an owner which finds its parts by position. For another part call
// it again, and Hide(owner) where there is nothing to tell.
func (m *HoverTooltipManager) ShowForArea(owner, content fyne.CanvasObject, position fyne.Position, size fyne.Size) {
	if m == nil {
		return
	}
	m.areaPos, m.areaSize = position, size
	m.show(owner, content, m.atAreaPosition)
}

func (m *HoverTooltipManager) atAreaPosition(anchorPos fyne.Position, _, popupSize, canvasSize fyne.Size) fyne.Position {
	return tooltipPopupPosition(anchorPos.Add(m.areaPos), m.areaSize, popupSize, canvasSize)
}

// Update replaces the content of the tooltip which is open for the owner. It
// keeps the placement and leaves the idle time running, and doesn't open one.
func (m *HoverTooltipManager) Update(owner, content fyne.CanvasObject) {
	if m == nil || owner == nil || owner != m.owner {
		return
	}
	m.place(owner, content, m.position)
}

func (m *HoverTooltipManager) show(owner, content fyne.CanvasObject, position tooltipPosition) {
	if m.place(owner, content, position) {
		m.stopIdle()
		// Another owner's expired tooltip is still to come back on a move.
		if owner == m.expired {
			m.expired = nil
		}
	}
}

// place puts the content into the layer and tells whether it could.
func (m *HoverTooltipManager) place(owner, content fyne.CanvasObject, position tooltipPosition) bool {
	if m == nil || m.layer == nil || owner == nil || content == nil {
		return false
	}

	bubble := NewTooltipBubble(content)
	bubble.Resize(bubble.MinSize())
	if !m.move(owner, bubble, position) {
		return false
	}
	m.position = position

	m.layer.Objects = []fyne.CanvasObject{bubble}
	m.owner = owner
	m.layer.Refresh()

	return true
}

// move puts the bubble next to the owner as both are laid out now, and tells
// whether it could.
func (m *HoverTooltipManager) move(owner, bubble fyne.CanvasObject, position tooltipPosition) bool {
	app := fyne.CurrentApp()
	if app == nil {
		return false
	}

	driver := app.Driver()
	if driver == nil {
		return false
	}

	cnv := driver.CanvasForObject(owner)
	if cnv == nil {
		return false
	}
	layerSize := m.layer.Size()
	layerPos := driver.AbsolutePositionForObject(m.layer)
	ownerPos := driver.AbsolutePositionForObject(owner).Subtract(layerPos)
	if layerSize.Width <= 0 || layerSize.Height <= 0 {
		layerSize = cnv.Size()
	}
	bubble.Move(position(ownerPos, owner.Size(), bubble.Size(), layerSize))

	return true
}

// HideWhenIdle closes the owner's tooltip after TooltipIdleTime, unless it is
// called again before. Fyne doesn't tell when the pointer leaves the window, so
// an owner at the window's edge would otherwise keep its tooltip for as long as
// the pointer is outside.
func (m *HoverTooltipManager) HideWhenIdle(owner fyne.CanvasObject) {
	m.HideAfter(owner, TooltipIdleTime)
}

// HideAfter is HideWhenIdle with another time, for a text which takes longer to
// read.
func (m *HoverTooltipManager) HideAfter(owner fyne.CanvasObject, wait time.Duration) {
	if m == nil || owner == nil || owner != m.owner {
		return
	}
	m.stopIdle()
	run := m.idleRun
	m.idle = StartIdleTimer(wait, func() {
		if run == m.idleRun {
			m.Expire()
		}
	})
}

// Expire closes the tooltip until the pointer moves again.
func (m *HoverTooltipManager) Expire() {
	if m == nil || m.owner == nil {
		return
	}
	owner := m.owner
	m.Hide(owner)
	m.expired = owner
}

// PointerMoved keeps the owner's tooltip open, or calls show if it has expired.
func (m *HoverTooltipManager) PointerMoved(owner fyne.CanvasObject, show func()) {
	if m != nil && owner != nil && m.expired == owner {
		show()

		return
	}
	m.HideWhenIdle(owner)
}

func (m *HoverTooltipManager) stopIdle() {
	m.idleRun++
	if m.idle != nil {
		m.idle()
		m.idle = nil
	}
}

func (m *HoverTooltipManager) Hide(owner fyne.CanvasObject) {
	if m == nil {
		return
	}
	if owner == nil || owner == m.expired {
		m.expired = nil
	}
	if m.layer == nil || m.owner == nil {
		return
	}
	if owner != nil && owner != m.owner {
		return
	}

	m.stopIdle()
	m.layer.Objects = nil
	m.owner = nil
	m.layer.Refresh()
}

const tooltipRadius float32 = 8

// NewTooltipBubble creates a tooltip bubble container with styled background for the given content.
func NewTooltipBubble(content fyne.CanvasObject) *fyne.Container {
	th, variant := theme.DefaultTheme(), theme.VariantDark
	if app := fyne.CurrentApp(); app != nil {
		th, variant = app.Settings().Theme(), app.Settings().ThemeVariant()
	}

	fill, _ := WindowColor(th, ChatColorTooltip)
	border, _ := WindowColor(th, ChatColorTooltipBorder)
	bg := canvas.NewRectangle(fill)
	bg.StrokeColor, bg.StrokeWidth = border, 1
	bg.CornerRadius = tooltipRadius
	bg.Shadow = canvas.Shadow{
		Color:      th.Color(theme.ColorNameShadow, variant),
		BlurRadius: tooltipShadowBlurRadius,
		Offset:     fyne.NewPos(0, tooltipShadowOffsetY),
	}

	return container.NewStack(bg, container.NewPadded(content))
}

func tooltipPopupPosition(anchorPos fyne.Position, anchorSize, popupSize, canvasSize fyne.Size) fyne.Position {
	gap := theme.Padding()
	x := anchorPos.X
	yBelow := anchorPos.Y + anchorSize.Height + gap
	yAbove := anchorPos.Y - popupSize.Height - gap

	minX, maxX := tooltipBounds(popupSize.Width, canvasSize.Width)
	minY, maxY := tooltipBounds(popupSize.Height, canvasSize.Height)

	availableBelow := maxY - yBelow
	availableAbove := yAbove - minY

	y := yBelow
	switch {
	case yBelow <= maxY:
		// Keep default below-anchor position.
	case yAbove >= minY:
		y = yAbove
	default:
		// Choose side with more visible space when popup cannot fully fit either side.
		if availableAbove > availableBelow {
			y = minY
		} else {
			y = maxY
		}
	}

	if x > maxX {
		x = maxX
	}
	if x < minX {
		x = minX
	}
	if y > maxY {
		y = maxY
	}
	if y < minY {
		y = minY
	}

	return fyne.NewPos(x, y)
}

func tooltipBesidePosition(anchorPos fyne.Position, anchorSize, popupSize, canvasSize fyne.Size) fyne.Position {
	gap := theme.Padding()
	minX, maxX := tooltipBounds(popupSize.Width, canvasSize.Width)
	minY, maxY := tooltipBounds(popupSize.Height, canvasSize.Height)

	x := anchorPos.X + anchorSize.Width + gap
	if left := anchorPos.X - popupSize.Width - gap; x > maxX && left >= minX {
		x = left
	}
	y := anchorPos.Y + (anchorSize.Height-popupSize.Height)/2

	return fyne.NewPos(max(min(x, maxX), minX), max(min(y, maxY), minY))
}

// tooltipBounds is the range of a popup's position on one axis: inside the
// padding if it fits there.
func tooltipBounds(popup, canvasLength float32) (low, high float32) {
	low, high = theme.Padding(), canvasLength-popup-theme.Padding()
	if high < low {
		low, high = 0, max(canvasLength-popup, 0)
	}

	return low, high
}
