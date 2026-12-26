//nolint:unused // The tab of the later stages uses it.
package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const (
	chatReactionPickerCell float32 = 36
	// The focus mark reaches out of its cell and would be cut off at the edge.
	chatReactionPickerEdge      float32 = 2
	chatReactionPickerEmojiSize float32 = 5 // next to the theme's text size
)

var _ chatReactionPickerOpener = openChatReactionPicker

// openChatReactionPicker is the chatReactionPickerOpener.
func openChatReactionPicker(
	fyneCanvas fyne.Canvas, at chatAnchor, takeFocus bool, selected func(emoji string), closed func(),
) (closePicker func()) {
	var done, choosing bool
	finish := func() {
		done = true
		if closed != nil {
			closed()
		}
	}

	return openChatPopup(fyneCanvas, at, takeFocus, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		grid := newChatReactionPickerGrid(fyneCanvas, controls.Close, func(emoji string) {
			if done {
				return
			}
			// Closed first: closing also removes what selected opens on top.
			choosing = true
			controls.Close()
			if selected != nil {
				selected(emoji)
			}
			finish()
		})

		return grid, grid.cells[0]
	}, func() {
		if !choosing {
			finish()
		}
	})
}

// chatReactionPickerText is what draws an emoji in the middle of its place.
// Fyne sets the baseline of a text of emoji alone by the emoji font, whose
// descent is small, which puts it too high. A zero width space in front brings
// the text font's baseline.
func chatReactionPickerText(emoji string) string {
	return "\u200b" + emoji
}

// chatReactionPickerGrid is the emojis in as many columns as the canvas has
// room for.
type chatReactionPickerGrid struct {
	widget.BaseWidget

	canvas fyne.Canvas
	cells  []*chatButton
	// pictures lie over their cells, and are hidden where an emoji has none.
	pictures []*canvas.Image
}

func newChatReactionPickerGrid(fyneCanvas fyne.Canvas, closePicker func(), choose func(string)) *chatReactionPickerGrid {
	g := &chatReactionPickerGrid{canvas: fyneCanvas}
	size := fyne.CurrentApp().Settings().Theme().Size(theme.SizeNameText) + chatReactionPickerEmojiSize
	for i, emoji := range defaultReactionEmojis {
		look := chatButtonLook{TextSize: size, Size: fyne.NewSquareSize(chatReactionPickerCell)}
		picture := &canvas.Image{FillMode: canvas.ImageFillContain}
		if resource := chatEmojiResource(emoji); resource != nil {
			picture.Resource = resource
		} else {
			look.Text = chatReactionPickerText(emoji)
			picture.Hide()
		}
		cell := newChatButton("React with "+emoji, look, func(fyne.Focusable) { choose(emoji) })
		cell.onEscape = closePicker
		cell.onKey = func(event *fyne.KeyEvent) { g.move(i, event.Name) }
		g.cells = append(g.cells, cell)
		g.pictures = append(g.pictures, picture)
	}
	g.ExtendBaseWidget(g)

	return g
}

// move takes the focus from a cell to another one. Left and Right go round all
// of them; Up and Down stay in the column.
func (g *chatReactionPickerGrid) move(from int, key fyne.KeyName) {
	count := len(g.cells)
	to := from
	switch key {
	case fyne.KeyLeft:
		to = (from + count - 1) % count
	case fyne.KeyRight:
		to = (from + 1) % count
	case fyne.KeyUp:
		to = from - g.columns()
	case fyne.KeyDown:
		to = from + g.columns()
	case fyne.KeyHome:
		to = 0
	case fyne.KeyEnd:
		to = count - 1
	}
	if to >= 0 && to < count && to != from {
		g.canvas.Focus(g.cells[to])
	}
}

func (g *chatReactionPickerGrid) pictureSize() float32 {
	return g.Theme().Size(theme.SizeNameText) + chatReactionPickerEmojiSize
}

// cell is the size of one emoji, which the text size may have made wider.
func (g *chatReactionPickerGrid) cell() fyne.Size {
	size := fyne.NewSquareSize(chatReactionPickerCell)
	for _, cell := range g.cells {
		size = size.Max(cell.MinSize())
	}

	return size
}

func (g *chatReactionPickerGrid) columns() int {
	// The pop-up keeps a padding inside its face and around it, on both sides.
	room := g.canvas.Size().Width - 4*theme.Padding() - 2*chatReactionPickerEdge

	return max(min(int(room/g.cell().Width), len(g.cells)), 1)
}

func (g *chatReactionPickerGrid) CreateRenderer() fyne.WidgetRenderer {
	return &chatReactionPickerRenderer{grid: g}
}

type chatReactionPickerRenderer struct {
	grid *chatReactionPickerGrid
}

func (r *chatReactionPickerRenderer) Destroy() {}

func (r *chatReactionPickerRenderer) Objects() []fyne.CanvasObject {
	objects := make([]fyne.CanvasObject, 0, 2*len(r.grid.cells))
	for i, cell := range r.grid.cells {
		objects = append(objects, cell, r.grid.pictures[i])
	}

	return objects
}

func (r *chatReactionPickerRenderer) MinSize() fyne.Size {
	columns := r.grid.columns()
	rows := (len(r.grid.cells) + columns - 1) / columns
	cell := r.grid.cell()

	return fyne.NewSize(cell.Width*float32(columns), cell.Height*float32(rows)).
		AddWidthHeight(2*chatReactionPickerEdge, 2*chatReactionPickerEdge)
}

func (r *chatReactionPickerRenderer) Layout(fyne.Size) {
	columns := r.grid.columns()
	cell := r.grid.cell()
	for i, button := range r.grid.cells {
		button.Resize(cell)
		at := fyne.NewPos(cell.Width*float32(i%columns), cell.Height*float32(i/columns)).
			AddXY(chatReactionPickerEdge, chatReactionPickerEdge)
		button.Move(at)
		// As large as an emoji of text would be drawn.
		side := r.grid.pictureSize()
		r.grid.pictures[i].Resize(fyne.NewSquareSize(side))
		r.grid.pictures[i].Move(at.AddXY((cell.Width-side)/2, (cell.Height-side)/2))
	}
}

func (r *chatReactionPickerRenderer) Refresh() {
	for _, cell := range r.grid.cells {
		cell.Refresh()
	}
	r.Layout(r.grid.Size())
}
