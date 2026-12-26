package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// surfaceCard is a card in the color of the content surface. Fyne fills a card
// with its background color, which is darker than the surface. A theme override
// per card would do the same, but it pushes to a global stack on each layout.
type surfaceCard struct {
	widget.Card
}

func newSurfaceCard(title string, content fyne.CanvasObject) *surfaceCard {
	c := &surfaceCard{Card: widget.Card{Title: title, Content: content}}
	c.ExtendBaseWidget(c)

	return c
}

func (c *surfaceCard) CreateRenderer() fyne.WidgetRenderer {
	r := &surfaceCardRenderer{WidgetRenderer: c.Card.CreateRenderer(), card: c}
	r.paint()

	return r
}

type surfaceCardRenderer struct {
	fyne.WidgetRenderer
	card *surfaceCard
}

func (r *surfaceCardRenderer) Refresh() {
	r.WidgetRenderer.Refresh()
	r.paint()
}

// paint recolors the background, which Fyne's renderer keeps first.
func (r *surfaceCardRenderer) paint() {
	objects := r.Objects()
	if len(objects) == 0 {
		return
	}
	background, ok := objects[0].(*canvas.Rectangle)
	if !ok {
		return
	}
	background.FillColor = nodeThemeColor(r.card.Theme(), widgets.WindowColorContent)
	background.Refresh()
}
