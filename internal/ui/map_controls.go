package ui

import (
	"fmt"
	"image/color"
	"math"
	"net/url"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	mapButtonSize     float32 = 34
	mapButtonGap      float32 = 4
	mapProgressHeight float32 = 3
	mapScaleMaxWidth          = 100
	mapScaleTick      float32 = 6
	mapScaleLine      float32 = 2
	mapOverlayRadius  float32 = 6
	mapOverlayPadding float32 = 6
	// mapOverlayAlpha lets the map show through, with the text still readable.
	mapOverlayAlpha uint8 = 0xd8

	mapCopyrightURL = "https://www.openstreetmap.org/copyright"
)

// mapControls are the buttons at the right side.
type mapControls struct {
	box                       *fyne.Container
	zoomIn, zoomOut, recentre *chatButton
	layers                    *chatButton
}

func newMapControls(t *mapTabWidget) *mapControls {
	button := func(label string, glyph resources.Glyph, action func()) *chatButton {
		b := newChatButton(label, chatButtonLook{
			Glyph:  glyph,
			Size:   fyne.NewSquareSize(mapButtonSize),
			Color:  widgets.WindowColorText,
			Fill:   widgets.WindowColorHeader,
			Border: widgets.WindowColorDivider,
		}, func(fyne.Focusable) { action() })
		b.SetTooltips(t.tooltipManager)
		// Below, the tooltip would cover the next button.
		b.tooltipBeside = true

		return b
	}
	c := &mapControls{
		zoomIn:   button("Zoom in", resources.GlyphPlus, func() { t.zoomByAtCenter(1) }),
		zoomOut:  button("Zoom out", resources.GlyphMinus, func() { t.zoomByAtCenter(-1) }),
		recentre: button("Center the map", resources.GlyphLocate, t.recenter),
	}
	// It needs what the focus goes back to, which the others don't.
	c.layers = button("Layers", resources.GlyphLayers, func() {})
	c.layers.activate = func(restore fyne.Focusable) { t.openLayers(restore, c.layers.byKey) }
	c.box = container.New(layoutColumn{gap: mapButtonGap}, c.zoomIn, c.zoomOut, c.recentre, c.layers)

	return c
}

func (c *mapControls) buttons() []*chatButton {
	return []*chatButton{c.zoomIn, c.zoomOut, c.recentre, c.layers}
}

// layoutColumn stacks the objects with a gap, each at its smallest height.
type layoutColumn struct{ gap float32 }

func (l layoutColumn) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	for _, object := range objects {
		least := object.MinSize()
		size.Width = max(size.Width, least.Width)
		size.Height += least.Height
	}
	size.Height += l.gap * float32(max(0, len(objects)-1))

	return size
}

func (l layoutColumn) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	var y float32
	for _, object := range objects {
		height := object.MinSize().Height
		object.Move(fyne.NewPos(0, y))
		object.Resize(fyne.NewSize(size.Width, height))
		y += height + l.gap
	}
}

// mapOverlayColors are of the small boxes drawn over the tiles.
func mapOverlayColors(th fyne.Theme) (fill, text color.Color) {
	backing := toNRGBA(nodeThemeColor(th, widgets.WindowColorHeader))
	backing.A = mapOverlayAlpha

	return backing, nodeThemeColor(th, widgets.WindowColorText)
}

// mapChip is a short note over the map. It takes no input.
type mapChip struct {
	widget.BaseWidget

	text string
}

func newMapChip(text string) *mapChip {
	c := &mapChip{text: text}
	c.ExtendBaseWidget(c)

	return c
}

func (c *mapChip) CreateRenderer() fyne.WidgetRenderer {
	r := &mapChipRenderer{chip: c, face: canvas.NewRectangle(color.Transparent), text: canvas.NewText(c.text, color.Transparent)}
	r.Refresh()

	return r
}

type mapChipRenderer struct {
	chip *mapChip
	face *canvas.Rectangle
	text *canvas.Text
}

func (r *mapChipRenderer) MinSize() fyne.Size {
	return r.text.MinSize().AddWidthHeight(4*mapOverlayPadding, 2*mapOverlayPadding)
}

func (r *mapChipRenderer) Layout(size fyne.Size) {
	r.face.Resize(size)
	text := r.text.MinSize()
	r.text.Resize(text)
	r.text.Move(fyne.NewPos((size.Width-text.Width)/2, (size.Height-text.Height)/2))
}

func (r *mapChipRenderer) Refresh() {
	th := r.chip.Theme()
	r.text.Text = r.chip.text
	r.face.FillColor, r.text.Color = mapOverlayColors(th)
	r.face.CornerRadius = mapOverlayRadius
	r.text.TextSize = th.Size(theme.SizeNameText)
	r.face.Refresh()
	r.text.Refresh()
}

func (r *mapChipRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.face, r.text} }

func (r *mapChipRenderer) Destroy() {}

// setText changes the note, and keeps it in the middle of the given size.
func (c *mapChip) setText(text string, within fyne.Size) {
	if c.text == text {
		return
	}
	c.text = text
	c.Refresh()
	size := c.MinSize()
	c.Resize(size)
	c.Move(fyne.NewPos((within.Width-size.Width)/2, (within.Height-size.Height)/2))
}

// mapScaleLength is the longest 1, 2 or 5 times a power of ten which fits.
func mapScaleLength(metersPerPixel float64) float64 {
	limit := metersPerPixel * mapScaleMaxWidth
	if !(limit > 0) || math.IsInf(limit, 0) {
		return 0
	}
	power := math.Pow(10, math.Floor(math.Log10(limit)))
	for _, factor := range []float64{5, 2} {
		if factor*power <= limit {
			return factor * power
		}
	}

	return power
}

func mapScaleText(meters float64) string {
	if meters >= 1000 {
		return fmt.Sprintf("%g km", meters/1000)
	}

	return fmt.Sprintf("%g m", meters)
}

// mapScaleBar shows what distance its line covers on the map.
type mapScaleBar struct {
	widget.BaseWidget

	label string
	width float32
}

func newMapScaleBar() *mapScaleBar {
	s := &mapScaleBar{}
	s.ExtendBaseWidget(s)

	return s
}

func (s *mapScaleBar) update(metersPerPixel float64) {
	meters := mapScaleLength(metersPerPixel)
	label, width := "", float32(0)
	if meters > 0 {
		label, width = mapScaleText(meters), float32(meters/metersPerPixel)
	}
	if s.label == label && s.width == width {
		return
	}
	s.label, s.width = label, width
	s.Refresh()
}

func (s *mapScaleBar) CreateRenderer() fyne.WidgetRenderer {
	r := &mapScaleBarRenderer{
		bar:   s,
		face:  canvas.NewRectangle(color.Transparent),
		line:  canvas.NewRectangle(color.Transparent),
		left:  canvas.NewRectangle(color.Transparent),
		right: canvas.NewRectangle(color.Transparent),
		text:  canvas.NewText("", color.Transparent),
	}
	r.Refresh()

	return r
}

type mapScaleBarRenderer struct {
	bar                     *mapScaleBar
	face, line, left, right *canvas.Rectangle
	text                    *canvas.Text
}

// MinSize doesn't follow the line's width, so that zooming lays out nothing.
func (r *mapScaleBarRenderer) MinSize() fyne.Size {
	return fyne.NewSize(mapScaleMaxWidth+2*mapOverlayPadding, r.text.MinSize().Height+mapScaleTick+2*mapButtonGap)
}

func (r *mapScaleBarRenderer) Layout(size fyne.Size) {
	width := r.bar.width
	r.face.Resize(fyne.NewSize(max(width, r.text.MinSize().Width)+2*mapOverlayPadding, size.Height))
	r.text.Resize(r.text.MinSize())
	r.text.Move(fyne.NewPos(mapOverlayPadding, mapButtonGap/2))

	bottom := size.Height - mapButtonGap
	r.line.Resize(fyne.NewSize(width, mapScaleLine))
	r.line.Move(fyne.NewPos(mapOverlayPadding, bottom-mapScaleLine))
	for tick, x := range map[*canvas.Rectangle]float32{r.left: 0, r.right: width - mapScaleLine} {
		tick.Resize(fyne.NewSize(mapScaleLine, mapScaleTick))
		tick.Move(fyne.NewPos(mapOverlayPadding+x, bottom-mapScaleTick))
	}
}

func (r *mapScaleBarRenderer) Refresh() {
	th := r.bar.Theme()
	fill, ink := mapOverlayColors(th)
	r.face.FillColor, r.face.CornerRadius = fill, mapOverlayRadius
	r.line.FillColor, r.left.FillColor, r.right.FillColor = ink, ink, ink
	r.text.Text, r.text.Color = r.bar.label, ink
	r.text.TextSize = th.Size(theme.SizeNameCaptionText)
	r.Layout(r.bar.Size())
	for _, object := range r.Objects() {
		object.Refresh()
	}
}

func (r *mapScaleBarRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face, r.line, r.left, r.right, r.text}
}

func (r *mapScaleBarRenderer) Destroy() {}

// mapAttribution credits OpenStreetMap, as its licence asks.
type mapAttribution struct {
	widget.BaseWidget

	link *widget.Hyperlink
	// themed gives the link a color which reads on the overlay in both themes.
	themed *container.ThemeOverride
}

func newMapAttribution() *mapAttribution {
	target, err := url.Parse(mapCopyrightURL)
	if err != nil {
		mapLogger.Warn("invalid copyright URL", "url", mapCopyrightURL, "error", err)
	}
	a := &mapAttribution{link: widget.NewHyperlink("© OpenStreetMap contributors", target)}
	a.link.SizeName = theme.SizeNameCaptionText
	a.themed = container.NewThemeOverride(a.link, mapLinkTheme{})
	a.ExtendBaseWidget(a)

	return a
}

func (a *mapAttribution) CreateRenderer() fyne.WidgetRenderer {
	r := &mapAttributionRenderer{attribution: a, face: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type mapAttributionRenderer struct {
	attribution *mapAttribution
	face        *canvas.Rectangle
}

func (r *mapAttributionRenderer) MinSize() fyne.Size { return r.attribution.themed.MinSize() }

func (r *mapAttributionRenderer) Layout(size fyne.Size) {
	r.face.Resize(size)
	r.attribution.themed.Resize(size)
}

func (r *mapAttributionRenderer) Refresh() {
	r.face.FillColor, _ = mapOverlayColors(r.attribution.Theme())
	r.face.Refresh()
	r.attribution.themed.Refresh()
}

func (r *mapAttributionRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face, r.attribution.themed}
}

func (r *mapAttributionRenderer) Destroy() {}

type mapLinkTheme struct{}

func (mapLinkTheme) base() fyne.Theme { return fyne.CurrentApp().Settings().Theme() }

func (t mapLinkTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameHyperlink {
		return nodeThemeColor(t.base(), widgets.WindowColorAccent)
	}

	return t.base().Color(name, variant)
}

func (t mapLinkTheme) Font(style fyne.TextStyle) fyne.Resource { return t.base().Font(style) }

func (t mapLinkTheme) Icon(name fyne.ThemeIconName) fyne.Resource { return t.base().Icon(name) }

func (t mapLinkTheme) Size(name fyne.ThemeSizeName) float32 { return t.base().Size(name) }

// mapProgressBar is a thin line which grows while tiles load.
type mapProgressBar struct {
	widget.BaseWidget

	value float32
}

func newMapProgressBar() *mapProgressBar {
	p := &mapProgressBar{}
	p.ExtendBaseWidget(p)

	return p
}

// SetValue takes a part of 0..1.
func (p *mapProgressBar) SetValue(value float32) {
	value = max(0, min(1, value))
	if p.value == value {
		return
	}
	p.value = value
	p.Refresh()
}

func (p *mapProgressBar) CreateRenderer() fyne.WidgetRenderer {
	r := &mapProgressBarRenderer{
		bar:   p,
		track: canvas.NewRectangle(color.Transparent),
		fill:  canvas.NewRectangle(color.Transparent),
	}
	r.Refresh()

	return r
}

type mapProgressBarRenderer struct {
	bar         *mapProgressBar
	track, fill *canvas.Rectangle
}

func (r *mapProgressBarRenderer) MinSize() fyne.Size { return fyne.NewSize(1, mapProgressHeight) }

func (r *mapProgressBarRenderer) Layout(size fyne.Size) {
	r.track.Resize(size)
	r.fill.Resize(fyne.NewSize(size.Width*r.bar.value, size.Height))
}

func (r *mapProgressBarRenderer) Refresh() {
	th := r.bar.Theme()
	r.track.FillColor = nodeThemeColor(th, widgets.WindowColorProgressTrack)
	r.fill.FillColor = nodeThemeColor(th, widgets.WindowColorAccent)
	r.Layout(r.bar.Size())
	r.track.Refresh()
	r.fill.Refresh()
}

func (r *mapProgressBarRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.track, r.fill}
}

func (r *mapProgressBarRenderer) Destroy() {}
