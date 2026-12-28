package ui

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
)

const (
	// A node heard within mapFreshAge is active, and after mapStaleAge it is old.
	mapFreshAge = 2 * time.Hour
	mapStaleAge = 7 * 24 * time.Hour
	// mapHideAge is how old a position may be to still be shown.
	mapHideAge = 14 * 24 * time.Hour
	// mapAgeInterval is how often pins are checked for their age.
	mapAgeInterval = time.Minute

	// mapLabelZoom is from where the short names are shown.
	mapLabelZoom              = 13
	mapLabelPadding   float32 = 3
	mapLabelRadius    float32 = 4
	mapLabelTipGap    float32 = 1
	mapLabelFillAlpha         = 0xd8
)

type mapPinColors struct{ fill, border color.NRGBA }

var (
	mapPinFresh = mapPinColors{rgb(0x4f, 0xbc, 0x6a), rgb(0x2f, 0x81, 0x42)}
	mapPinStale = mapPinColors{rgb(0x1f, 0x6a, 0xe5), rgb(0x0b, 0x3f, 0x97)}
	mapPinOld   = mapPinColors{rgb(0x7b, 0x87, 0x94), rgb(0x4b, 0x55, 0x63)}
	// mapPinOwn stands out from the age colors and from the colors of OSM tiles.
	mapPinOwn = mapPinColors{rgb(0xc0, 0x26, 0xd3), rgb(0x70, 0x1a, 0x75)}
)

func rgb(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 255} }

func mapPinColorsFor(lastHeard, now time.Time, own bool) mapPinColors {
	// A time in the future comes from a wrong clock and counts as now.
	age := now.Sub(lastHeard)
	switch {
	case own:
		return mapPinOwn
	case lastHeard.IsZero() || age > mapStaleAge:
		return mapPinOld
	case age < mapFreshAge:
		return mapPinFresh
	default:
		return mapPinStale
	}
}

func mapPinIcon(node domain.Node, now time.Time, own bool) fyne.Resource {
	colors := mapPinColorsFor(node.LastHeardAt, now, own)

	return resources.MapMarkerIcon(resources.MapMarkerShapeForRole(node.Role), colors.fill, colors.border)
}

func mapPositionTooOld(node domain.Node, now time.Time) bool {
	at, ok := node.PositionCurrentAt(now)

	return ok && now.Sub(at) > mapHideAge
}

// mapPinLabel is a short name under a pin. It is measured when the name changes
// only, and just moved afterwards.
type mapPinLabel struct {
	face *canvas.Rectangle
	text *canvas.Text
}

func newMapPinLabel() *mapPinLabel {
	l := &mapPinLabel{face: canvas.NewRectangle(color.Transparent), text: canvas.NewText("", color.Transparent)}
	l.face.CornerRadius = mapLabelRadius
	l.hide()

	return l
}

func (l *mapPinLabel) setName(name string, th fyne.Theme) {
	l.text.Text = name
	l.text.TextSize = th.Size(theme.SizeNameCaptionText)
	size := l.text.MinSize()
	l.text.Resize(size)
	l.face.Resize(size.AddWidthHeight(2*mapLabelPadding, 0))
	l.text.Refresh()
}

func (l *mapPinLabel) setColors(th fyne.Theme, variant fyne.ThemeVariant) {
	fill := toNRGBA(th.Color(theme.ColorNameBackground, variant))
	fill.A = mapLabelFillAlpha
	l.face.FillColor, l.text.Color = fill, th.Color(theme.ColorNameForeground, variant)
	l.face.Refresh()
	l.text.Refresh()
}

// moveUnder centers the label below a pin's tip.
func (l *mapPinLabel) moveUnder(tip fyne.Position) {
	pos := tip.AddXY(-l.face.Size().Width/2, mapLabelTipGap)
	l.face.Move(pos)
	l.text.Move(pos.AddXY(mapLabelPadding, 0))
}

func (l *mapPinLabel) show() {
	setShown(l.face, true)
	setShown(l.text, true)
}

func (l *mapPinLabel) hide() {
	setShown(l.face, false)
	setShown(l.text, false)
}

// rescalePins renders the pins again for a new display scale. It runs before
// every repaint, as not every driver refreshes the widgets on such a change.
func (t *mapTabWidget) rescalePins() {
	c := fyne.CurrentApp().Driver().CanvasForObject(t)
	if c == nil {
		// Whatever canvas comes next, its scale is unknown.
		t.pinPixels = 0

		return
	}
	// The pixels of a long line, which also covers a texture scale.
	pixels, _ := c.PixelCoordinateForPosition(fyne.NewPos(1000, 0))
	if pixels == t.pinPixels {
		return
	}
	// Set first: rendering asks for a repaint, which comes here again.
	t.pinPixels = pixels
	for _, node := range t.pins {
		node.pin.Rescale()
	}
}

// startMapAgeTimer runs done on the UI thread after wait, unless stop is called
// first. Tests replace it.
var startMapAgeTimer = func(wait time.Duration, done func()) (stop func()) {
	timer := time.AfterFunc(wait, func() { fyne.Do(done) })

	return func() { timer.Stop() }
}

// mapAgeing is the timer which lets pins age without new packets.
type mapAgeing struct {
	stop func()
	// run tells a stopped timer which has already fired from the current one.
	run int
}

func (t *mapTabWidget) startAgeing() {
	if t.ageing.stop != nil {
		return
	}
	t.ageing.run++
	run := t.ageing.run
	var tick func()
	tick = func() {
		if run != t.ageing.run {
			return
		}
		t.setNodes(t.nodes)
		t.ageing.stop = startMapAgeTimer(mapAgeInterval, tick)
	}
	t.ageing.stop = startMapAgeTimer(mapAgeInterval, tick)
}

func (t *mapTabWidget) stopAgeing() {
	t.ageing.run++
	if t.ageing.stop != nil {
		t.ageing.stop()
		t.ageing.stop = nil
	}
}
