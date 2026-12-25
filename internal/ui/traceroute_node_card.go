package ui

import (
	"image/color"
	"math"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

const (
	tracerouteUnknownNodeText = "Unknown node"

	tracerouteCardRadius      = 7
	tracerouteCardTextPadding = 12
	tracerouteCardDash        = 5
	tracerouteCardDashGap     = 4
	// Chords per rounded corner of a dashed outline.
	tracerouteCardCornerSteps = 4
)

// tracerouteCardView is everything a node card shows.
type tracerouteCardView struct {
	// title is the display name, or the ID alone when there is no name.
	title string
	// subtitle is the ID below a display name, or empty.
	subtitle string
	// resolved means the node is in the node store, so it can be opened.
	resolved  bool
	anonymous bool
	endpoint  bool
}

func newTracerouteCardView(node tracerouteGraphNode, nodeStore *domain.NodeStore) tracerouteCardView {
	view := tracerouteCardView{
		title:     node.id,
		anonymous: node.id == "",
		endpoint:  node.isLocal || node.isTarget,
	}
	if view.anonymous {
		view.title = tracerouteUnknownNodeText

		return view
	}
	if nodeStore == nil {
		return view
	}
	stored, ok := nodeStore.Get(node.id)
	if !ok {
		return view
	}
	view.resolved = true
	view.title = nodeDisplayName(stored)
	if strings.TrimSpace(stored.ShortName) != "" || strings.TrimSpace(stored.LongName) != "" {
		view.subtitle = node.id
	}

	return view
}

// tracerouteNodeCard is one node of the route diagram. It is inert unless the
// node is known.
type tracerouteNodeCard struct {
	widget.BaseWidget

	view             tracerouteCardView
	hovered, focused bool

	onActivate func()
	onFocus    func()
}

var (
	_ fyne.Tappable     = (*tracerouteNodeCard)(nil)
	_ fyne.Focusable    = (*tracerouteNodeCard)(nil)
	_ fyne.Disableable  = (*tracerouteNodeCard)(nil)
	_ desktop.Hoverable = (*tracerouteNodeCard)(nil)
)

func newTracerouteNodeCard(view tracerouteCardView) *tracerouteNodeCard {
	c := &tracerouteNodeCard{view: view}
	c.ExtendBaseWidget(c)

	return c
}

func (c *tracerouteNodeCard) setView(view tracerouteCardView) {
	if c.view == view {
		return
	}
	c.view = view
	c.Refresh()
}

// Disabled also takes an unresolved card out of the focus chain.
func (c *tracerouteNodeCard) Disabled() bool { return !c.view.resolved }

// Enable does nothing: only the node store decides whether a card is active.
func (c *tracerouteNodeCard) Enable() {}

// Disable does nothing, for the same reason as Enable.
func (c *tracerouteNodeCard) Disable() {}

func (c *tracerouteNodeCard) Tapped(*fyne.PointEvent) {
	// As with buttons, a tap doesn't leave another widget focused.
	if app := fyne.CurrentApp(); app != nil {
		if cnv := app.Driver().CanvasForObject(c); cnv != nil {
			cnv.Focus(nil)
		}
	}
	c.activate()
}

func (c *tracerouteNodeCard) activate() {
	if !c.Disabled() && c.onActivate != nil {
		c.onActivate()
	}
}

func (c *tracerouteNodeCard) FocusGained() {
	c.focused = true
	c.Refresh()
	if c.onFocus != nil {
		c.onFocus()
	}
}

func (c *tracerouteNodeCard) FocusLost() {
	c.focused = false
	c.Refresh()
}

func (c *tracerouteNodeCard) TypedRune(rune) {}

func (c *tracerouteNodeCard) TypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		c.activate()
	}
}

func (c *tracerouteNodeCard) MouseIn(*desktop.MouseEvent) {
	c.hovered = true
	c.Refresh()
}

func (c *tracerouteNodeCard) MouseMoved(*desktop.MouseEvent) {}

func (c *tracerouteNodeCard) MouseOut() {
	c.hovered = false
	c.Refresh()
}

func (c *tracerouteNodeCard) CreateRenderer() fyne.WidgetRenderer {
	r := &tracerouteNodeCardRenderer{
		card:       c,
		background: canvas.NewRectangle(color.Transparent),
		title:      canvas.NewText("", color.Transparent),
		subtitle:   canvas.NewText("", color.Transparent),
	}
	r.title.TextStyle = fyne.TextStyle{Bold: true}
	r.subtitle.TextStyle = fyne.TextStyle{Monospace: true}
	r.rebuildObjects()
	r.Refresh()

	return r
}

type tracerouteNodeCardRenderer struct {
	card            *tracerouteNodeCard
	background      *canvas.Rectangle
	dashes          []*canvas.Line
	title, subtitle *canvas.Text
	outlineColor    color.Color
	// objects is kept, because Fyne asks for it on every tree walk.
	objects []fyne.CanvasObject
}

func (r *tracerouteNodeCardRenderer) Destroy() {}

func (r *tracerouteNodeCardRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *tracerouteNodeCardRenderer) rebuildObjects() {
	r.objects = []fyne.CanvasObject{r.background}
	for _, dash := range r.dashes {
		r.objects = append(r.objects, dash)
	}
	r.objects = append(r.objects, r.title, r.subtitle)
}

func (r *tracerouteNodeCardRenderer) MinSize() fyne.Size {
	titleHeight := fyne.MeasureText(r.title.Text, r.title.TextSize, r.title.TextStyle).Height
	subtitleHeight := fyne.MeasureText(r.subtitle.Text, r.subtitle.TextSize, r.subtitle.TextStyle).Height

	return fyne.NewSize(2*tracerouteCardTextPadding, titleHeight+subtitleHeight)
}

func (r *tracerouteNodeCardRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)
	r.layoutDashes(size)

	width := size.Width - 2*tracerouteCardTextPadding
	view := r.card.view
	r.title.Text = truncateTracerouteText(view.title, width, r.title.TextSize, r.title.TextStyle)
	r.subtitle.Text = view.subtitle
	r.subtitle.Hidden = view.subtitle == ""

	texts := []*canvas.Text{r.title}
	if !r.subtitle.Hidden {
		texts = append(texts, r.subtitle)
	}
	var height float32
	for _, text := range texts {
		height += text.MinSize().Height
	}
	y := (size.Height - height) / 2
	for _, text := range texts {
		textSize := text.MinSize()
		text.Resize(textSize)
		text.Move(fyne.NewPos((size.Width-textSize.Width)/2, y))
		y += textSize.Height
	}
}

func (r *tracerouteNodeCardRenderer) layoutDashes(size fyne.Size) {
	var segments [][2]fyne.Position
	if !r.card.view.resolved {
		segments = dashTracerouteOutline(roundedTracerouteOutline(size, tracerouteCardRadius))
	}
	if len(r.dashes) != len(segments) {
		for len(r.dashes) < len(segments) {
			r.dashes = append(r.dashes, canvas.NewLine(color.Transparent))
		}
		r.dashes = r.dashes[:len(segments)]
		r.rebuildObjects()
	}
	for i, segment := range segments {
		r.dashes[i].Position1, r.dashes[i].Position2 = segment[0], segment[1]
		r.dashes[i].StrokeColor = r.outlineColor
		r.dashes[i].StrokeWidth = 1
	}
}

func (r *tracerouteNodeCardRenderer) Refresh() {
	th := r.card.Theme()
	variant := fyne.CurrentApp().Settings().ThemeVariant()
	palette := currentTraceroutePalette(th)
	view := r.card.view

	fill, border := palette.relayFill, palette.relayBorder
	titleColor := th.Color(theme.ColorNameForeground, variant)
	if view.endpoint {
		fill, border, titleColor = palette.endpointFill, palette.endpointBorder, palette.endpointText
	}
	if view.anonymous {
		titleColor = th.Color(theme.ColorNamePlaceHolder, variant)
	}
	// Focus wins over hover, as on buttons.
	switch {
	case view.resolved && r.card.focused:
		fill = blendTracerouteColor(fill, th.Color(theme.ColorNameFocus, variant))
	case view.resolved && r.card.hovered:
		fill = blendTracerouteColor(fill, th.Color(theme.ColorNameHover, variant))
	}

	// The fill alone would make a focused relay look like an idle endpoint.
	if view.resolved && r.card.focused {
		border = th.Color(theme.ColorNamePrimary, variant)
	}

	r.outlineColor = border
	r.background.FillColor = fill
	r.background.CornerRadius = tracerouteCardRadius
	r.background.StrokeColor = border
	r.background.StrokeWidth = 0
	if view.resolved {
		r.background.StrokeWidth = 1
	}
	textSize := th.Size(theme.SizeNameText)
	r.title.Color, r.title.TextSize = titleColor, textSize
	r.subtitle.Color, r.subtitle.TextSize = th.Color(theme.ColorNamePlaceHolder, variant), tracerouteSmallTextSize(textSize)

	r.Layout(r.card.Size())
	canvas.Refresh(r.card)
}

// truncateTracerouteText shortens text with an ellipsis until it fits the width.
func truncateTracerouteText(text string, width, textSize float32, style fyne.TextStyle) string {
	if fyne.MeasureText(text, textSize, style).Width <= width {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 {
		runes = runes[:len(runes)-1]
		short := strings.TrimRight(string(runes), " ") + "…"
		if fyne.MeasureText(short, textSize, style).Width <= width {
			return short
		}
	}

	return "…"
}

// roundedTracerouteOutline returns a closed polyline along the card's border.
func roundedTracerouteOutline(size fyne.Size, radius float32) []fyne.Position {
	// Half a unit inside, where a rectangle's one unit stroke would be.
	const inset = 0.5
	left, top := float32(inset), float32(inset)
	right, bottom := size.Width-inset, size.Height-inset
	corners := []struct{ x, y, from float32 }{
		{right - radius, top + radius, -math.Pi / 2},
		{right - radius, bottom - radius, 0},
		{left + radius, bottom - radius, math.Pi / 2},
		{left + radius, top + radius, math.Pi},
	}
	var points []fyne.Position
	for _, corner := range corners {
		for step := range tracerouteCardCornerSteps + 1 {
			angle := float64(corner.from) + math.Pi/2*float64(step)/tracerouteCardCornerSteps
			points = append(points, fyne.NewPos(
				corner.x+radius*float32(math.Cos(angle)),
				corner.y+radius*float32(math.Sin(angle)),
			))
		}
	}

	return append(points, points[0])
}

// dashTracerouteOutline cuts a polyline into dashes, carrying the pattern over
// its vertices.
func dashTracerouteOutline(points []fyne.Position) [][2]fyne.Position {
	var segments [][2]fyne.Position
	drawing := true
	left := float32(tracerouteCardDash)
	for i := 1; i < len(points); i++ {
		from, to := points[i-1], points[i]
		length := float32(math.Hypot(float64(to.X-from.X), float64(to.Y-from.Y)))
		at := func(distance float32) fyne.Position {
			return fyne.NewPos(from.X+(to.X-from.X)*distance/length, from.Y+(to.Y-from.Y)*distance/length)
		}
		for done := float32(0); done < length; {
			step := min(left, length-done)
			if drawing {
				segments = append(segments, [2]fyne.Position{at(done), at(done + step)})
			}
			done += step
			left -= step
			if left <= 0 {
				drawing = !drawing
				left = tracerouteCardDash
				if !drawing {
					left = tracerouteCardDashGap
				}
			}
		}
	}

	return segments
}

// blendTracerouteColor paints a translucent color over an opaque one.
func blendTracerouteColor(under, over color.Color) color.Color {
	bottom := color.NRGBAModel.Convert(under).(color.NRGBA)
	top := color.NRGBAModel.Convert(over).(color.NRGBA)
	alpha := int(top.A)
	mix := func(bottom, top uint8) uint8 {
		return uint8((int(top)*alpha + int(bottom)*(0xff-alpha)) / 0xff & 0xff)
	}

	return color.NRGBA{R: mix(bottom.R, top.R), G: mix(bottom.G, top.G), B: mix(bottom.B, top.B), A: 0xff}
}
