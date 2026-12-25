package widgets

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
)

var (
	_ fyne.Focusable    = (*IconNavButton)(nil)
	_ fyne.Accessible   = (*IconNavButton)(nil)
	_ fyne.Tappable     = (*IconNavButton)(nil)
	_ desktop.Hoverable = (*IconNavButton)(nil)
)

// NavButtonInset is the room left of a nav button, where the selected marker is
// drawn: outside the button, at the sidebar's edge.
const NavButtonInset float32 = 7

const (
	navButtonSize         float32 = 46
	navButtonIconSize     float32 = 24
	navButtonRadius       float32 = 9
	navButtonMarkerWidth  float32 = 3
	navButtonMarkerHeight float32 = 24
	navButtonDotSize      float32 = 7
)

// IconNavButton is an icon-only sidebar button. Its label is the tooltip and the
// accessible name.
type IconNavButton struct {
	widget.DisableableWidget

	icon     fyne.Resource
	label    string
	tooltips *HoverTooltipManager
	onTap    func()
	selected bool
	badge    bool
	hovered  bool
	focused  bool
}

func NewIconNavButton(icon fyne.Resource, onTap func()) *IconNavButton {
	b := &IconNavButton{
		icon:  icon,
		onTap: onTap,
	}
	b.ExtendBaseWidget(b)

	return b
}

func (b *IconNavButton) SetIcon(icon fyne.Resource) {
	b.icon = icon
	b.Refresh()
}

func (b *IconNavButton) Icon() fyne.Resource {
	return b.icon
}

func (b *IconNavButton) SetLabel(label string) {
	if b.label == label {
		return
	}
	b.label = label
	b.tooltips.Hide(b)
}

// SetTooltips sets where the label is shown; nil turns the tooltip off.
func (b *IconNavButton) SetTooltips(manager *HoverTooltipManager) {
	b.tooltips.Hide(b)
	b.tooltips = manager
}

// HideTooltip closes the button's tooltip if it is the one shown.
func (b *IconNavButton) HideTooltip() {
	b.tooltips.Hide(b)
}

func (b *IconNavButton) SetSelected(selected bool) {
	if b.selected == selected {
		return
	}
	b.selected = selected
	b.Refresh()
}

// SetBadge marks the button as having something new: tinted, with a dot.
func (b *IconNavButton) SetBadge(badge bool) {
	if b.badge == badge {
		return
	}
	b.badge = badge
	b.Refresh()
}

func (b *IconNavButton) AccessibilityLabel() string {
	return b.label
}

func (b *IconNavButton) AccessibilityRole() fyne.AccessibleRole {
	return fyne.AccessibleRoleButton
}

func (b *IconNavButton) MinSize() fyne.Size {
	return fyne.NewSquareSize(navButtonSize)
}

// Hide also drops the focus and tooltip, which would otherwise outlive the button.
func (b *IconNavButton) Hide() {
	b.tooltips.Hide(b)
	b.hovered = false
	if c := fyne.CurrentApp().Driver().CanvasForObject(b); c != nil && c.Focused() == fyne.Focusable(b) {
		c.Unfocus()
	}
	b.DisableableWidget.Hide()
}

func (b *IconNavButton) Tapped(_ *fyne.PointEvent) {
	b.activate()
}

func (b *IconNavButton) TappedSecondary(_ *fyne.PointEvent) {}

func (b *IconNavButton) FocusGained() {
	b.focused = true
	b.Refresh()
	b.showTooltip()
}

func (b *IconNavButton) FocusLost() {
	b.focused = false
	b.Refresh()
	b.hideTooltipIfLeft()
}

func (b *IconNavButton) TypedRune(rune) {}

func (b *IconNavButton) TypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		b.activate()
	}
}

func (b *IconNavButton) MouseIn(_ *desktop.MouseEvent) {
	b.hovered = true
	b.Refresh()
	b.showTooltip()
}

func (b *IconNavButton) MouseMoved(_ *desktop.MouseEvent) {
	if !b.focused {
		b.tooltips.PointerMoved(b, b.showTooltip)
	}
}

func (b *IconNavButton) MouseOut() {
	b.hovered = false
	b.Refresh()
	b.hideTooltipIfLeft()
}

func (b *IconNavButton) activate() {
	if b.Disabled() {
		return
	}
	b.tooltips.Hide(b)
	if b.onTap != nil {
		b.onTap()
	}
}

// hideTooltipIfLeft keeps the tooltip while the pointer or the focus is on the button.
func (b *IconNavButton) hideTooltipIfLeft() {
	switch {
	case b.focused:
	case b.hovered:
		b.tooltips.HideWhenIdle(b)
	default:
		b.HideTooltip()
	}
}

func (b *IconNavButton) showTooltip() {
	if b.tooltips == nil || b.label == "" {
		return
	}
	b.tooltips.ShowBeside(b, widget.NewLabel(b.label))
	if !b.focused {
		b.tooltips.HideWhenIdle(b)
	}
}

func (b *IconNavButton) CreateRenderer() fyne.WidgetRenderer {
	background := canvas.NewRectangle(color.Transparent)
	background.CornerRadius = navButtonRadius
	marker := canvas.NewRectangle(color.Transparent)
	marker.CornerRadius = navButtonMarkerWidth / 2
	icon := canvas.NewImageFromResource(b.icon)
	icon.FillMode = canvas.ImageFillContain
	dot := canvas.NewCircle(color.Transparent)

	r := &iconNavButtonRenderer{
		button:     b,
		background: background,
		marker:     marker,
		icon:       icon,
		dot:        dot,
		objects:    []fyne.CanvasObject{background, marker, icon, dot},
	}
	r.Refresh()

	return r
}

type iconNavButtonRenderer struct {
	button     *IconNavButton
	background *canvas.Rectangle
	marker     *canvas.Rectangle
	icon       *canvas.Image
	dot        *canvas.Circle
	objects    []fyne.CanvasObject
}

func (r *iconNavButtonRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)

	r.icon.Resize(fyne.NewSquareSize(navButtonIconSize))
	r.icon.Move(fyne.NewPos((size.Width-navButtonIconSize)/2, (size.Height-navButtonIconSize)/2))
	r.marker.Resize(fyne.NewSize(navButtonMarkerWidth, navButtonMarkerHeight))
	r.marker.Move(fyne.NewPos(-NavButtonInset, (size.Height-navButtonMarkerHeight)/2))
	r.dot.Resize(fyne.NewSquareSize(navButtonDotSize))
	r.dot.Move(fyne.NewPos(size.Width-navButtonDotSize-5, 6))
}

func (r *iconNavButtonRenderer) MinSize() fyne.Size {
	return r.button.MinSize()
}

func (r *iconNavButtonRenderer) Refresh() {
	b := r.button
	th := b.Theme()
	windowColor := func(name fyne.ThemeColorName) color.Color {
		c, _ := WindowColor(th, name)

		return c
	}
	disabled := b.Disabled()
	selected := b.selected && !disabled
	tinted := selected || b.badge && !disabled

	switch {
	case tinted:
		r.background.FillColor = windowColor(WindowColorSelected)
	case b.hovered && !disabled:
		r.background.FillColor = windowColor(WindowColorHover)
	default:
		r.background.FillColor = color.Transparent
	}
	r.background.StrokeColor = windowColor(WindowColorFocusBorder)
	r.background.StrokeWidth = 0
	if b.focused && !disabled {
		r.background.StrokeWidth = 1
	}
	r.background.Refresh()

	r.marker.FillColor = windowColor(WindowColorAccent)
	r.marker.Hidden = !selected
	r.marker.Refresh()

	switch {
	case disabled:
		r.icon.Resource = resources.RecoloredIcon(b.icon, windowColor(WindowColorDisabled))
	case (b.hovered || b.focused) && !tinted:
		r.icon.Resource = resources.RecoloredIcon(b.icon, windowColor(WindowColorText))
	default:
		r.icon.Resource = b.icon
	}
	r.icon.Refresh()

	r.dot.FillColor = windowColor(WindowColorGood)
	r.dot.Hidden = !b.badge || disabled
	r.dot.Refresh()
}

func (r *iconNavButtonRenderer) Objects() []fyne.CanvasObject {
	return r.objects
}

func (r *iconNavButtonRenderer) Destroy() {}
