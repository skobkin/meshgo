package ui

import (
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
)

// A canvas has a single key handler and a handler can't be compared, so the
// open overviews of a canvas share one. That lets them close in any order and
// still restore the handlers found. All of this runs on the UI thread.
var overviewEscapes = map[fyne.Canvas]*overviewEscape{}

type overviewEscape struct {
	canvas   fyne.Canvas
	previous func(*fyne.KeyEvent)
	layers   []*overviewEscapeLayer
	press    *escapePress
	release  func() // of press
}

type overviewEscapeLayer struct {
	overlay fyne.CanvasObject
	close   func()
	// keys gets the other keys while the overlay is on top. It may be nil.
	keys func(*fyne.KeyEvent)
}

// addOverviewEscape makes Escape close the dialog while its overlay is on top.
// The returned function undoes it.
func addOverviewEscape(canvas fyne.Canvas, overlay fyne.CanvasObject, closeDialog func()) (remove func()) {
	chain := overviewEscapes[canvas]
	if chain == nil {
		chain = &overviewEscape{canvas: canvas, previous: canvas.OnTypedKey()}
		chain.press, chain.release = watchEscapePress(canvas)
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
			chain.release()
			delete(overviewEscapes, canvas)
		}
	}
}

// setOverviewKeys gives the keys which nothing is focused for to an overlay
// added by addOverviewEscape.
func setOverviewKeys(canvas fyne.Canvas, overlay fyne.CanvasObject, keys func(*fyne.KeyEvent)) {
	if chain := overviewEscapes[canvas]; chain != nil {
		for _, layer := range chain.layers {
			if layer.overlay == overlay {
				layer.keys = keys
			}
		}
	}
}

// addCanvasEscapeHandler covers the case when nothing is focused. It stays on
// the canvas for good; the handler found keeps getting all keys.
func addCanvasEscapeHandler(canvas fyne.Canvas, onEscape func()) {
	press, _ := watchEscapePress(canvas)
	previous := canvas.OnTypedKey()
	canvas.SetOnTypedKey(func(event *fyne.KeyEvent) {
		if previous != nil {
			previous(event)
		}
		if event.Name == fyne.KeyEscape && press.take() {
			onEscape()
		}
	})
}

// escapePress tells a press of Escape from the repeats of a held key, which only
// a desktop canvas can. All which closes on Escape from a canvas shares one, so
// that a press counts once.
type escapePress struct {
	desktop bool
	// pressed is used up by the key, so a release which arrives elsewhere leaves
	// nothing behind.
	pressed bool
}

var escapePresses = map[fyne.Canvas]*escapePress{}

// watchEscapePress returns the press of a canvas. release undoes the watching if
// this call started it.
func watchEscapePress(canvas fyne.Canvas) (press *escapePress, release func()) {
	if press = escapePresses[canvas]; press != nil {
		return press, func() {}
	}
	keys, ok := canvas.(desktop.Canvas)
	if !ok {
		return &escapePress{}, func() {}
	}
	press = &escapePress{desktop: true}
	escapePresses[canvas] = press
	previous := keys.OnKeyDown()
	keys.SetOnKeyDown(func(event *fyne.KeyEvent) {
		if event.Name == fyne.KeyEscape {
			press.pressed = true
		}
		if previous != nil {
			previous(event)
		}
	})

	return press, func() {
		keys.SetOnKeyDown(previous)
		delete(escapePresses, canvas)
	}
}

// take reports whether the Escape at hand is a press. Without a desktop canvas
// every one counts.
func (p *escapePress) take() bool {
	pressed := p.pressed || !p.desktop
	p.pressed = false

	return pressed
}

func (c *overviewEscape) typedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape {
		top := c.canvas.Overlays().Top()
		for _, layer := range c.layers {
			if layer.overlay == top {
				if c.press.take() {
					layer.close()
				}

				return
			}
		}
		// With another dialog over an overview, what is under both must not
		// react either.
		for _, layer := range c.layers {
			if slices.Contains(c.canvas.Overlays().List(), layer.overlay) {
				c.press.take()

				return
			}
		}
	} else {
		top := c.canvas.Overlays().Top()
		for _, layer := range c.layers {
			if layer.overlay == top && layer.keys != nil {
				layer.keys(event)
			}
		}
	}
	if c.previous != nil {
		c.previous(event)
	}
}
