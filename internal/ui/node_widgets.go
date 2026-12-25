package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

// Sizes are for the default text size; nodeTextScale grows them with it.
const (
	nodeBaseTextSize = 14

	nodeSignalBarWidth  = 4
	nodeSignalBarGap    = 2
	nodeSignalBarHeight = 14
	// Opacity of the bars the rating doesn't reach.
	nodeSignalDimAlpha = 0.22

	nodeBatteryWidth  = 21
	nodeBatteryHeight = 11
	nodeBatteryStroke = 1.5
	nodeBatteryInset  = 3

	nodeTagPaddingX = 6
	nodeTagPaddingY = 1
	nodeTagRadius   = 4

	nodeBadgeRadius = 6
	// How far a badge's text may shrink before it is cut.
	nodeBadgeShrink = 3
	nodeCardRadius  = 8
)

var (
	nodeSignalBarHeights = [3]float32{5, 9, nodeSignalBarHeight}

	nodeBadgeSize      = fyne.NewSize(52, 34)
	nodeBadgeLargeSize = fyne.NewSize(62, 44)
)

// nodePalette holds the node view colors the app theme has no names for.
type nodePalette struct {
	// local marks our own node: its row, badge and tag.
	localFill, localBorder, localText color.Color
	badgeFill, badgeBorder            color.Color
	cardFill, cardBorder              color.Color
	infraFill, infraText              color.Color
}

var (
	nodePaletteDark = newNodePalette(traceroutePaletteDark,
		color.NRGBA{R: 0x1e, G: 0x27, B: 0x32, A: 0xff},
		color.NRGBA{R: 0x33, G: 0x40, B: 0x4f, A: 0xff},
		color.NRGBA{R: 0x30, G: 0x2b, B: 0x45, A: 0xff},
	)
	nodePaletteLight = newNodePalette(traceroutePaletteLight,
		color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
		color.NRGBA{R: 0xcc, G: 0xd6, B: 0xe2, A: 0xff},
		color.NRGBA{R: 0xf1, G: 0xea, B: 0xfa, A: 0xff},
	)
)

func newNodePalette(route traceroutePalette, cardFill, cardBorder, infraFill color.Color) nodePalette {
	return nodePalette{
		localFill:   route.endpointFill,
		localBorder: route.endpointBorder,
		localText:   route.outbound,
		badgeFill:   route.relayFill,
		badgeBorder: route.relayBorder,
		cardFill:    cardFill,
		cardBorder:  cardBorder,
		infraFill:   infraFill,
		infraText:   route.returning,
	}
}

// currentNodePalette picks dark or light the same way the traceroute does.
func currentNodePalette(th fyne.Theme) nodePalette {
	if currentTraceroutePalette(th) == traceroutePaletteDark {
		return nodePaletteDark
	}

	return nodePaletteLight
}

func nodeTextScale(th fyne.Theme) float32 {
	return th.Size(theme.SizeNameText) / nodeBaseTextSize
}

// nodeSignalBars draws a rating as three bars.
type nodeSignalBars struct {
	widget.BaseWidget

	quality domain.SignalQuality
	drawn   nodeLook
}

func newNodeSignalBars(quality domain.SignalQuality) *nodeSignalBars {
	b := &nodeSignalBars{quality: quality}
	b.ExtendBaseWidget(b)

	return b
}

func (b *nodeSignalBars) setQuality(quality domain.SignalQuality) {
	if b.quality == quality {
		b.sync()

		return
	}
	b.quality = quality
	b.Refresh()
}

// sync redraws if the theme changed while the widget was out of the tree.
func (b *nodeSignalBars) sync() {
	if b.drawn != b.look() {
		b.Refresh()
	}
}

func (b *nodeSignalBars) look() nodeLook {
	th := b.Theme()
	name := nodeSignalColorName(signalThemeColorForQuality(b.quality))

	return nodeLook{first: toNRGBA(nodeThemeColor(th, name)), textSize: th.Size(theme.SizeNameText)}
}

func (b *nodeSignalBars) CreateRenderer() fyne.WidgetRenderer {
	r := &nodeSignalBarsRenderer{widget: b}
	for i := range r.bars {
		r.bars[i] = canvas.NewRectangle(color.Transparent)
		r.objects = append(r.objects, r.bars[i])
	}
	r.Refresh()

	return r
}

type nodeSignalBarsRenderer struct {
	widget  *nodeSignalBars
	bars    [3]*canvas.Rectangle
	objects []fyne.CanvasObject
}

func (r *nodeSignalBarsRenderer) Destroy() {}

func (r *nodeSignalBarsRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodeSignalBarsRenderer) MinSize() fyne.Size {
	count := float32(len(r.bars))
	scale := nodeTextScale(r.widget.Theme())

	return fyne.NewSize(
		(count*nodeSignalBarWidth+(count-1)*nodeSignalBarGap)*scale,
		nodeSignalBarHeight*scale,
	)
}

func (r *nodeSignalBarsRenderer) Layout(size fyne.Size) {
	scale := nodeTextScale(r.widget.Theme())
	bottom := (size.Height + nodeSignalBarHeight*scale) / 2
	for i, bar := range r.bars {
		height := nodeSignalBarHeights[i] * scale
		bar.Resize(fyne.NewSize(nodeSignalBarWidth*scale, height))
		bar.Move(fyne.NewPos(float32(i)*(nodeSignalBarWidth+nodeSignalBarGap)*scale, bottom-height))
	}
}

func (r *nodeSignalBarsRenderer) Refresh() {
	th := r.widget.Theme()
	r.widget.drawn = r.widget.look()
	lit := r.widget.drawn.first
	dim := lit
	dim.A = uint8(float32(lit.A) * nodeSignalDimAlpha)
	reached := map[domain.SignalQuality]int{domain.SignalBad: 1, domain.SignalFair: 2, domain.SignalGood: 3}[r.widget.quality]
	for i, bar := range r.bars {
		bar.FillColor = dim
		if i < reached {
			bar.FillColor = lit
		}
		bar.CornerRadius = nodeTextScale(th)
		bar.Refresh()
	}
	r.Layout(r.widget.Size())
}

// nodeBattery draws a charge level. Other power kinds give an empty outline, so
// callers show something else for them.
type nodeBattery struct {
	widget.BaseWidget

	power nodePowerView
	drawn nodeLook
}

func newNodeBattery(power nodePowerView) *nodeBattery {
	b := &nodeBattery{power: power}
	b.ExtendBaseWidget(b)

	return b
}

func (b *nodeBattery) setPower(power nodePowerView) {
	if b.power == power {
		b.sync()

		return
	}
	b.power = power
	b.Refresh()
}

// sync redraws if the theme changed while the widget was out of the tree.
func (b *nodeBattery) sync() {
	if b.drawn != b.look() {
		b.Refresh()
	}
}

func (b *nodeBattery) look() nodeLook {
	th := b.Theme()
	name := nodeColorMuted
	if b.power.Low {
		name = nodeColorBad
	}

	return nodeLook{first: toNRGBA(nodeThemeColor(th, name)), textSize: th.Size(theme.SizeNameText)}
}

func (b *nodeBattery) CreateRenderer() fyne.WidgetRenderer {
	r := &nodeBatteryRenderer{
		widget: b,
		body:   canvas.NewRectangle(color.Transparent),
		nub:    canvas.NewRectangle(color.Transparent),
		level:  canvas.NewRectangle(color.Transparent),
	}
	r.objects = []fyne.CanvasObject{r.body, r.nub, r.level}
	r.Refresh()

	return r
}

type nodeBatteryRenderer struct {
	widget           *nodeBattery
	body, nub, level *canvas.Rectangle
	objects          []fyne.CanvasObject
}

func (r *nodeBatteryRenderer) Destroy() {}

func (r *nodeBatteryRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodeBatteryRenderer) MinSize() fyne.Size {
	scale := nodeTextScale(r.widget.Theme())

	// Three more units hold the nub.
	return fyne.NewSize((nodeBatteryWidth+3)*scale, nodeBatteryHeight*scale)
}

func (r *nodeBatteryRenderer) Layout(size fyne.Size) {
	scale := nodeTextScale(r.widget.Theme())
	top := (size.Height - nodeBatteryHeight*scale) / 2
	r.body.Move(fyne.NewPos(0, top))
	r.body.Resize(fyne.NewSize(nodeBatteryWidth*scale, nodeBatteryHeight*scale))
	r.nub.Move(fyne.NewPos((nodeBatteryWidth+1)*scale, top+3*scale))
	r.nub.Resize(fyne.NewSize(2*scale, (nodeBatteryHeight-6)*scale))
	full := float32(nodeBatteryWidth - 2*nodeBatteryInset)
	r.level.Move(fyne.NewPos(nodeBatteryInset*scale, top+nodeBatteryInset*scale))
	r.level.Resize(fyne.NewSize(
		full*float32(r.widget.power.Percent)/100*scale,
		(nodeBatteryHeight-2*nodeBatteryInset)*scale,
	))
}

func (r *nodeBatteryRenderer) Refresh() {
	th := r.widget.Theme()
	scale := nodeTextScale(th)
	r.widget.drawn = r.widget.look()
	tint := r.widget.drawn.first
	r.body.StrokeColor, r.body.StrokeWidth = tint, nodeBatteryStroke*scale
	r.body.CornerRadius = 2.5 * scale
	r.nub.FillColor, r.level.FillColor = tint, tint
	r.level.Hidden = r.widget.power.Percent == 0
	r.Layout(r.widget.Size())
	r.body.Refresh()
	r.nub.Refresh()
	r.level.Refresh()
}

type nodeTagKind int

const (
	nodeTagLocal nodeTagKind = iota
	nodeTagInfra
)

// nodeTag is the small "Local" or "INFRA" mark next to a name.
type nodeTag struct {
	widget.BaseWidget

	kind  nodeTagKind
	drawn nodeLook
}

func newNodeTag(kind nodeTagKind) *nodeTag {
	t := &nodeTag{kind: kind}
	t.ExtendBaseWidget(t)

	return t
}

func (t *nodeTag) text() string {
	if t.kind == nodeTagInfra {
		return "INFRA"
	}

	return "Local"
}

// sync redraws if the theme changed while the widget was out of the tree.
func (t *nodeTag) sync() {
	if t.drawn != t.look() {
		t.Refresh()
	}
}

func (t *nodeTag) look() nodeLook {
	th := t.Theme()
	palette := currentNodePalette(th)
	fill, textColor := palette.localFill, palette.localText
	if t.kind == nodeTagInfra {
		fill, textColor = palette.infraFill, palette.infraText
	}

	return nodeLook{first: toNRGBA(textColor), second: toNRGBA(fill), textSize: th.Size(theme.SizeNameText)}
}

func (t *nodeTag) CreateRenderer() fyne.WidgetRenderer {
	r := &nodeTagRenderer{
		tag:        t,
		background: canvas.NewRectangle(color.Transparent),
		label:      canvas.NewText(t.text(), color.Transparent),
	}
	r.label.TextStyle = fyne.TextStyle{Bold: true}
	r.objects = []fyne.CanvasObject{r.background, r.label}
	r.Refresh()

	return r
}

type nodeTagRenderer struct {
	tag        *nodeTag
	background *canvas.Rectangle
	label      *canvas.Text
	objects    []fyne.CanvasObject
}

func (r *nodeTagRenderer) Destroy() {}

func (r *nodeTagRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodeTagRenderer) MinSize() fyne.Size {
	scale := nodeTextScale(r.tag.Theme())

	return r.label.MinSize().AddWidthHeight(2*nodeTagPaddingX*scale, 2*nodeTagPaddingY*scale)
}

// Layout keeps the tag at its own height in a taller line.
func (r *nodeTagRenderer) Layout(size fyne.Size) {
	own := r.MinSize()
	top := (size.Height - own.Height) / 2
	r.background.Move(fyne.NewPos(0, top))
	r.background.Resize(fyne.NewSize(size.Width, own.Height))
	text := r.label.MinSize()
	r.label.Resize(text)
	r.label.Move(fyne.NewPos((size.Width-text.Width)/2, (size.Height-text.Height)/2))
}

func (r *nodeTagRenderer) Refresh() {
	th := r.tag.Theme()
	r.tag.drawn = r.tag.look()
	border := currentNodePalette(th).localBorder
	var stroke float32 = 1
	if r.tag.kind == nodeTagInfra {
		border, stroke = color.Transparent, 0
	}
	r.background.FillColor = r.tag.drawn.second
	r.background.StrokeColor, r.background.StrokeWidth = border, stroke
	r.background.CornerRadius = nodeTagRadius
	r.label.Color = r.tag.drawn.first
	r.label.TextSize = th.Size(theme.SizeNameText) - 3
	r.Layout(r.tag.Size())
	r.background.Refresh()
	r.label.Refresh()
}

// nodeShortBadge boxes a short name. It has a fixed size, so long names are cut.
type nodeShortBadge struct {
	widget.BaseWidget

	shortName string
	local     bool
	// large is the overview header's variant.
	large bool
	drawn nodeLook
}

func newNodeShortBadge(large bool) *nodeShortBadge {
	b := &nodeShortBadge{large: large}
	b.ExtendBaseWidget(b)

	return b
}

func (b *nodeShortBadge) set(shortName string, local bool) {
	if b.shortName == shortName && b.local == local {
		b.sync()

		return
	}
	b.shortName, b.local = shortName, local
	b.Refresh()
}

// sync redraws if the theme changed while the widget was out of the tree.
func (b *nodeShortBadge) sync() {
	if b.drawn != b.look() {
		b.Refresh()
	}
}

func (b *nodeShortBadge) look() nodeLook {
	th := b.Theme()
	palette := currentNodePalette(th)
	fill, textColor := palette.badgeFill, th.Color(theme.ColorNameForeground, currentThemeVariant())
	if b.local {
		fill, textColor = palette.localFill, palette.localText
	}
	textSize := smallTextSize(th.Size(theme.SizeNameText))
	if b.large {
		textSize = th.Size(theme.SizeNameText) + 1
	}

	return nodeLook{first: toNRGBA(textColor), second: toNRGBA(fill), textSize: textSize}
}

func (b *nodeShortBadge) CreateRenderer() fyne.WidgetRenderer {
	r := &nodeShortBadgeRenderer{
		badge:      b,
		background: canvas.NewRectangle(color.Transparent),
		label:      canvas.NewText("", color.Transparent),
	}
	r.label.TextStyle = fyne.TextStyle{Bold: true}
	r.label.Alignment = fyne.TextAlignCenter
	r.objects = []fyne.CanvasObject{r.background, r.label}
	r.Refresh()

	return r
}

type nodeShortBadgeRenderer struct {
	badge      *nodeShortBadge
	background *canvas.Rectangle
	label      *canvas.Text
	objects    []fyne.CanvasObject
}

func (r *nodeShortBadgeRenderer) Destroy() {}

func (r *nodeShortBadgeRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodeShortBadgeRenderer) MinSize() fyne.Size {
	size := nodeBadgeSize
	if r.badge.large {
		size = nodeBadgeLargeSize
	}
	scale := nodeTextScale(r.badge.Theme())

	return fyne.NewSize(size.Width*scale, size.Height*scale)
}

// Layout keeps the badge at its own size, centered in what it gets.
func (r *nodeShortBadgeRenderer) Layout(size fyne.Size) {
	own := r.MinSize()
	at := fyne.NewPos((size.Width-own.Width)/2, (size.Height-own.Height)/2)
	r.background.Move(at)
	r.background.Resize(own)
	// A short name is up to four characters: wide ones get a smaller size, and
	// only what still doesn't fit is cut.
	width := own.Width - 2
	textSize := r.badge.drawn.textSize
	for smallest := textSize - nodeBadgeShrink; textSize > smallest &&
		fyne.MeasureText(r.badge.shortName, textSize, r.label.TextStyle).Width > width; {
		textSize -= 0.5
	}
	if textSize != r.label.TextSize {
		r.label.TextSize = textSize
		r.label.Refresh()
	}
	r.label.Text = truncateText(r.badge.shortName, width, textSize, r.label.TextStyle)
	height := r.label.MinSize().Height
	r.label.Resize(fyne.NewSize(own.Width, height))
	r.label.Move(at.AddXY(0, (own.Height-height)/2))
}

func (r *nodeShortBadgeRenderer) Refresh() {
	palette := currentNodePalette(r.badge.Theme())
	r.badge.drawn = r.badge.look()
	border := palette.badgeBorder
	if r.badge.local {
		border = palette.localBorder
	}
	r.background.FillColor = r.badge.drawn.second
	r.background.StrokeColor, r.background.StrokeWidth = border, 1
	r.background.CornerRadius = nodeBadgeRadius
	r.label.Color = r.badge.drawn.first
	r.Layout(r.badge.Size())
	r.background.Refresh()
	r.label.Refresh()
}

func setObjectShown(object fyne.CanvasObject, shown bool) {
	if shown {
		object.Show()
	} else {
		object.Hide()
	}
}

// nodeCard is a rounded, bordered surface around its content.
type nodeCard struct {
	widget.BaseWidget

	content            fyne.CanvasObject
	paddingX, paddingY float32
}

func newNodeCard(content fyne.CanvasObject, paddingX, paddingY float32) *nodeCard {
	c := &nodeCard{content: content, paddingX: paddingX, paddingY: paddingY}
	c.ExtendBaseWidget(c)

	return c
}

func (c *nodeCard) CreateRenderer() fyne.WidgetRenderer {
	r := &nodeCardRenderer{card: c, background: canvas.NewRectangle(color.Transparent)}
	r.objects = []fyne.CanvasObject{r.background, c.content}
	r.Refresh()
	r.Layout(c.Size())

	return r
}

type nodeCardRenderer struct {
	card       *nodeCard
	background *canvas.Rectangle
	objects    []fyne.CanvasObject
}

func (r *nodeCardRenderer) Destroy() {}

func (r *nodeCardRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodeCardRenderer) MinSize() fyne.Size {
	return r.card.content.MinSize().AddWidthHeight(2*r.card.paddingX, 2*r.card.paddingY)
}

func (r *nodeCardRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)
	r.card.content.Move(fyne.NewPos(r.card.paddingX, r.card.paddingY))
	r.card.content.Resize(size.SubtractWidthHeight(2*r.card.paddingX, 2*r.card.paddingY))
}

func (r *nodeCardRenderer) Refresh() {
	palette := currentNodePalette(r.card.Theme())
	r.background.FillColor = toNRGBA(palette.cardFill)
	r.background.StrokeColor, r.background.StrokeWidth = toNRGBA(palette.cardBorder), 1
	r.background.CornerRadius = nodeCardRadius
	r.background.Refresh()
}
