package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const headerAreaRadius = 5

// headerArea is a clickable part of the header. It only draws its hover and focus
// marks, or a button's face; the header draws the text over it.
type headerArea struct {
	widget.BaseWidget

	button bool
	label  func() string
	// activate gets the widget which should have the focus after what it opens
	// is closed, or nil.
	activate func(restore fyne.Focusable)
	hover    func(bool)
	moved    func()  // the pointer moved over the area
	pointerX float32 // last pointer position over the area

	hovered, focused bool
	beforePress      fyne.Focusable
	// armed is the key pressed on the area and not yet acted on. Repeats of a
	// held key come to TypedKey without a KeyDown, so they don't activate.
	armed fyne.KeyName
}

var (
	_ fyne.Tappable     = (*headerArea)(nil)
	_ fyne.Focusable    = (*headerArea)(nil)
	_ desktop.Keyable   = (*headerArea)(nil)
	_ fyne.Accessible   = (*headerArea)(nil)
	_ desktop.Hoverable = (*headerArea)(nil)
	_ desktop.Mouseable = (*headerArea)(nil)
)

func newHeaderArea(label func() string, activate func(fyne.Focusable)) *headerArea {
	a := &headerArea{label: label, activate: activate}
	a.ExtendBaseWidget(a)

	return a
}

func (a *headerArea) AccessibilityLabel() string { return a.label() }

func (a *headerArea) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleButton }

// MouseDown remembers the focus: the driver drops it right after this call.
func (a *headerArea) MouseDown(*desktop.MouseEvent) {
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(a); canvas != nil {
		a.beforePress = canvas.Focused()
	}
}

func (a *headerArea) MouseUp(*desktop.MouseEvent) {}

func (a *headerArea) Tapped(*fyne.PointEvent) {
	restore := a.beforePress
	a.beforePress = nil
	a.activate(restore)
}

func (a *headerArea) FocusGained() {
	a.focused = true
	a.Refresh()
}

func (a *headerArea) FocusLost() {
	a.focused = false
	a.armed = ""
	a.Refresh()
}

func (a *headerArea) TypedRune(rune) {}

func (a *headerArea) KeyDown(event *fyne.KeyEvent) { a.armed = event.Name }

func (a *headerArea) KeyUp(*fyne.KeyEvent) { a.armed = "" }

func (a *headerArea) TypedKey(event *fyne.KeyEvent) {
	armed := a.armed
	a.armed = ""
	// A dialog can keep the focus on an area which got hidden meanwhile.
	if event.Name != armed || !a.Visible() {
		return
	}
	switch event.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		a.activate(a)
	}
}

func (a *headerArea) MouseIn(event *desktop.MouseEvent) {
	a.trackPointer(event)
	a.hovered = true
	a.Refresh()
	if a.hover != nil {
		a.hover(true)
	}
}

func (a *headerArea) MouseMoved(event *desktop.MouseEvent) {
	a.trackPointer(event)
	if a.moved != nil {
		a.moved()
	}
}

func (a *headerArea) trackPointer(event *desktop.MouseEvent) {
	if event != nil {
		a.pointerX = event.Position.X
	}
}

func (a *headerArea) MouseOut() {
	a.hovered = false
	a.Refresh()
	if a.hover != nil {
		a.hover(false)
	}
}

func (a *headerArea) CreateRenderer() fyne.WidgetRenderer {
	r := &headerAreaRenderer{area: a, face: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type headerAreaRenderer struct {
	area *headerArea
	face *canvas.Rectangle
}

func (r *headerAreaRenderer) Destroy() {}

func (r *headerAreaRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.face} }

func (r *headerAreaRenderer) MinSize() fyne.Size { return fyne.Size{} }

func (r *headerAreaRenderer) Layout(size fyne.Size) { r.face.Resize(size) }

func (r *headerAreaRenderer) Refresh() {
	th := r.area.Theme()
	var fill, stroke color.Color = color.Transparent, color.Transparent
	var width float32
	if r.area.button {
		fill = nodeThemeColor(th, widgets.WindowColorButton)
		stroke, width = nodeThemeColor(th, widgets.WindowColorButtonBorder), 1
		if r.area.hovered {
			stroke = nodeThemeColor(th, widgets.WindowColorAccent)
		}
	} else if r.area.hovered {
		fill = th.Color(theme.ColorNameHover, currentThemeVariant())
	}
	if r.area.focused {
		stroke, width = nodeThemeColor(th, widgets.WindowColorFocusBorder), 2
	}
	r.face.FillColor = fill
	r.face.StrokeColor = stroke
	r.face.StrokeWidth = width
	r.face.CornerRadius = headerAreaRadius
	r.face.Refresh()
}
