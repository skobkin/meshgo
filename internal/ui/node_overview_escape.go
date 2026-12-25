package ui

import (
	"slices"

	"fyne.io/fyne/v2"
)

// A canvas has a single key handler and a handler can't be compared, so the
// open overviews of a canvas share one. That lets them close in any order and
// still restore the handler they found. All of this runs on the UI thread.
var overviewEscapes = map[fyne.Canvas]*overviewEscape{}

type overviewEscape struct {
	canvas   fyne.Canvas
	previous func(*fyne.KeyEvent)
	layers   []*overviewEscapeLayer
}

type overviewEscapeLayer struct {
	overlay fyne.CanvasObject
	close   func()
}

// addOverviewEscape makes Escape close the dialog while its overlay is on top.
// The returned function undoes it.
func addOverviewEscape(canvas fyne.Canvas, overlay fyne.CanvasObject, closeDialog func()) (remove func()) {
	chain := overviewEscapes[canvas]
	if chain == nil {
		chain = &overviewEscape{canvas: canvas, previous: canvas.OnTypedKey()}
		overviewEscapes[canvas] = chain
		canvas.SetOnTypedKey(chain.typedKey)
	}
	layer := &overviewEscapeLayer{overlay: overlay, close: closeDialog}
	chain.layers = append(chain.layers, layer)

	return func() {
		// Removing an overlay also drops the ones above it, so forget those too.
		chain.layers = slices.DeleteFunc(chain.layers, func(l *overviewEscapeLayer) bool {
			return l == layer || !slices.Contains(canvas.Overlays().List(), l.overlay)
		})
		if len(chain.layers) == 0 && overviewEscapes[canvas] == chain {
			canvas.SetOnTypedKey(chain.previous)
			delete(overviewEscapes, canvas)
		}
	}
}

func (c *overviewEscape) typedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape {
		top := c.canvas.Overlays().Top()
		for _, layer := range c.layers {
			if layer.overlay == top {
				layer.close()

				return
			}
		}
		// With another dialog over an overview, what is under both must not
		// react either.
		for _, layer := range c.layers {
			if slices.Contains(c.canvas.Overlays().List(), layer.overlay) {
				return
			}
		}
	}
	if c.previous != nil {
		c.previous(event)
	}
}
