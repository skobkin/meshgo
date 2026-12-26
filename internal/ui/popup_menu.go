package ui

import (
	"image/color"
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	popupMenuPadX    float32 = 10
	popupMenuPadY    float32 = 4
	popupMenuIcon    float32 = 16
	popupMenuIconGap float32 = 8
	popupMenuRadius  float32 = 5
)

// showPopupMenu opens a menu at the anchor in the look of the other pop-ups, and
// returns what closes it. closed may be nil; it is called before the action
// chosen. A menu without entries is not shown.
//
// widget.PopUpMenu is not used because a theme can change its colors only, not
// its row gaps, side padding or border. Submenus and check marks are not
// supported.
func showPopupMenu(fyneCanvas fyne.Canvas, menu *fyne.Menu, at chatAnchor, closed func()) (closeMenu func()) {
	if fyneCanvas == nil || len(menu.Items) == 0 {
		return nil
	}

	return openChatPopup(fyneCanvas, at, true, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		list := newPopupMenu(menu, controls.Close)
		// A click on the face takes the focus from the list. The first key brings it
		// back, so that the list also gets the character of Space.
		controls.SetKeys(func(event *fyne.KeyEvent) {
			fyneCanvas.Focus(list)
			list.TypedKey(event)
		})

		return list, list
	}, closed)
}

// popupMenu is the entries of a menu. It has the focus itself; Up and Down move
// the mark which the pointer moves too.
type popupMenu struct {
	widget.BaseWidget

	rows   []*popupMenuRow
	active *popupMenuRow
	close  func()
}

var _ fyne.Focusable = (*popupMenu)(nil)

func newPopupMenu(menu *fyne.Menu, closeMenu func()) *popupMenu {
	m := &popupMenu{close: closeMenu}
	for _, item := range menu.Items {
		row := &popupMenuRow{Item: item, menu: m}
		row.ExtendBaseWidget(row)
		m.rows = append(m.rows, row)
	}
	m.ExtendBaseWidget(m)

	return m
}

func (m *popupMenu) FocusGained() {}

func (m *popupMenu) FocusLost() {}

// TypedRune chooses for Space: the driver sends its character after the key, to
// what has the focus then, which would be the composer after Reply.
func (m *popupMenu) TypedRune(r rune) {
	if r == ' ' {
		m.choose()
	}
}

func (m *popupMenu) TypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyDown:
		m.step(1)
	case fyne.KeyUp:
		m.step(-1)
	case fyne.KeyReturn, fyne.KeyEnter:
		m.choose()
	case fyne.KeyEscape:
		m.close()
	}
}

// choose takes the marked entry, if there is one.
func (m *popupMenu) choose() {
	if m.active != nil {
		m.active.choose()
	}
}

// step moves the mark to the next entry which can be chosen, if there is one.
func (m *popupMenu) step(by int) {
	at := slices.Index(m.rows, m.active)
	if at < 0 && by < 0 {
		at = len(m.rows)
	}
	for at += by; at >= 0 && at < len(m.rows); at += by {
		if !m.rows[at].Item.Disabled {
			m.activate(m.rows[at])

			return
		}
	}
}

func (m *popupMenu) activate(row *popupMenuRow) {
	previous := m.active
	if previous == row {
		return
	}
	m.active = row
	for _, changed := range []*popupMenuRow{previous, row} {
		if changed != nil {
			changed.Refresh()
		}
	}
}

func (m *popupMenu) CreateRenderer() fyne.WidgetRenderer { return &popupMenuRenderer{menu: m} }

type popupMenuRenderer struct {
	menu *popupMenu
}

func (r *popupMenuRenderer) Destroy() {}

func (r *popupMenuRenderer) Objects() []fyne.CanvasObject {
	objects := make([]fyne.CanvasObject, 0, len(r.menu.rows))
	for _, row := range r.menu.rows {
		objects = append(objects, row)
	}

	return objects
}

func (r *popupMenuRenderer) MinSize() fyne.Size {
	var size fyne.Size
	for _, row := range r.menu.rows {
		least := row.MinSize()
		size = fyne.NewSize(max(size.Width, least.Width), size.Height+least.Height)
	}

	return size
}

func (r *popupMenuRenderer) Layout(size fyne.Size) {
	var y float32
	for _, row := range r.menu.rows {
		height := row.MinSize().Height
		row.Move(fyne.NewPos(0, y))
		row.Resize(fyne.NewSize(size.Width, height))
		y += height
	}
}

func (r *popupMenuRenderer) Refresh() {
	for _, row := range r.menu.rows {
		row.Refresh()
	}
	r.Layout(r.menu.Size())
}

// popupMenuRow is one entry of a menu.
type popupMenuRow struct {
	widget.BaseWidget

	Item *fyne.MenuItem
	menu *popupMenu
}

var (
	_ fyne.Tappable     = (*popupMenuRow)(nil)
	_ desktop.Hoverable = (*popupMenuRow)(nil)
)

func (w *popupMenuRow) Tapped(*fyne.PointEvent) { w.choose() }

// choose closes the menu first: closing also removes what the action opens on
// top.
func (w *popupMenuRow) choose() {
	if w.Item.Disabled {
		return
	}
	w.menu.close()
	if w.Item.Action != nil {
		w.Item.Action()
	}
}

func (w *popupMenuRow) MouseIn(*desktop.MouseEvent) {
	if !w.Item.Disabled {
		w.menu.activate(w)
	}
}

func (w *popupMenuRow) MouseMoved(*desktop.MouseEvent) {}

func (w *popupMenuRow) MouseOut() {
	if w.menu.active == w {
		w.menu.activate(nil)
	}
}

func (w *popupMenuRow) CreateRenderer() fyne.WidgetRenderer {
	r := &popupMenuRowRenderer{row: w, mark: canvas.NewRectangle(color.Transparent), text: canvas.NewText("", color.Transparent)}
	r.mark.CornerRadius = popupMenuRadius
	r.objects = []fyne.CanvasObject{r.mark, r.text}
	if icon := w.Item.Icon; icon != nil {
		if w.Item.Disabled {
			if glyph, ok := icon.(*nodeGlyphResource); ok {
				icon = newNodeGlyph(glyph.glyph, widgets.WindowColorDisabled)
			} else {
				icon = theme.NewDisabledResource(icon)
			}
		}
		r.icon = canvas.NewImageFromResource(icon)
		r.icon.FillMode = canvas.ImageFillContain
		r.objects = append(r.objects, r.icon)
	}
	r.Refresh()

	return r
}

type popupMenuRowRenderer struct {
	row     *popupMenuRow
	mark    *canvas.Rectangle
	text    *canvas.Text
	icon    *canvas.Image // nil without one
	objects []fyne.CanvasObject
}

func (r *popupMenuRowRenderer) Destroy() {}

func (r *popupMenuRowRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *popupMenuRowRenderer) MinSize() fyne.Size {
	size := r.text.MinSize()
	if r.icon != nil {
		size = fyne.NewSize(size.Width+popupMenuIcon+popupMenuIconGap, max(size.Height, popupMenuIcon))
	}

	return size.AddWidthHeight(2*popupMenuPadX, 2*popupMenuPadY)
}

func (r *popupMenuRowRenderer) Layout(size fyne.Size) {
	r.mark.Resize(size)
	x := popupMenuPadX
	if r.icon != nil {
		r.icon.Resize(fyne.NewSquareSize(popupMenuIcon))
		r.icon.Move(fyne.NewPos(x, (size.Height-popupMenuIcon)/2))
		x += popupMenuIcon + popupMenuIconGap
	}
	text := r.text.MinSize()
	r.text.Resize(text)
	r.text.Move(fyne.NewPos(x, (size.Height-text.Height)/2))
}

func (r *popupMenuRowRenderer) Refresh() {
	th := r.row.Theme()
	r.mark.FillColor = color.Transparent
	if r.row.menu.active == r.row {
		r.mark.FillColor = nodeThemeColor(th, widgets.ChatColorDialogButton)
	}
	r.mark.Refresh()
	name := widgets.WindowColorText
	if r.row.Item.Disabled {
		name = widgets.WindowColorDisabled
	}
	r.text.Text = r.row.Item.Label
	r.text.TextSize = th.Size(theme.SizeNameText)
	r.text.Color = nodeThemeColor(th, name)
	r.text.Refresh()
	if r.icon != nil {
		r.icon.Refresh()
	}
}
