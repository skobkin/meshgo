package ui

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	nodesRowMinHeight = 60
	// Constant, so that a row can never widen the window.
	nodesRowMinWidth = 240
	nodesRowPaddingY = 8
	nodesRowAccent   = 3
	nodesRowDivider  = 1
	// The accent's alpha over the local row's fill while it is highlighted. More
	// would leave the muted text too little contrast.
	nodesRowLocalHighlight = 0x10

	nodesRowBadgeGap = 12
	nodesRowTagGap   = 7
	nodesRowStarSize = 15
	nodesRowIconGap  = 7
	nodesMoreRadius  = 5
)

// nodesRowModel is what a row shows of one node.
type nodesRowModel struct {
	identity    nodeIdentityView
	board, role string
	signal      nodeSignalReading
	power       nodePowerView
	age         string
}

func nodesRowModelFor(node domain.Node, localNodeID string, now time.Time) nodesRowModel {
	return nodesRowModel{
		identity: nodeIdentity(node, localNodeID),
		board:    nodeEnumText(node.BoardModel),
		role:     nodeEnumText(node.Role),
		signal:   nodeSignal(node.RSSI, node.SNR),
		power:    nodePower(node.BatteryLevel),
		age:      nodeAgeText(node.LastHeardAt, now),
	}
}

// name is the first line. Without a badge the short name goes in front of it.
func (m nodesRowModel) name(mode nodesColumnsMode) string {
	id := m.identity
	if mode == nodesColumnsNarrow && id.ShortName != "" && id.LongName != "" {
		return domain.NodeTaggedName(domain.Node{ShortName: id.ShortName, LongName: id.LongName})
	}

	return id.title()
}

// nodesRowHeight is the height of every row at the theme's text size.
func nodesRowHeight(th fyne.Theme) float32 {
	textSize := th.Size(theme.SizeNameText)
	first := fyne.MeasureText("Ag", textSize+1, fyne.TextStyle{Bold: true}).Height
	second := fyne.MeasureText("Ag", smallTextSize(textSize), fyne.TextStyle{Monospace: true}).Height

	return max(nodesRowMinHeight, first+second+2*nodesRowPaddingY*nodeTextScale(th))
}

// nodesBlend is the opaque color of top drawn over an opaque bottom.
func nodesBlend(top, bottom color.Color) color.NRGBA {
	over, under := toNRGBA(top), toNRGBA(bottom)
	alpha := float32(over.A) / 255
	mix := func(a, b uint8) uint8 {
		return uint8(float32(a)*alpha + float32(b)*(1-alpha) + 0.5)
	}

	return color.NRGBA{R: mix(over.R, under.R), G: mix(over.G, under.G), B: mix(over.B, under.B), A: 255}
}

// nodesRowHighlight is the fill of a row under the pointer or the keys.
func nodesRowHighlight(th fyne.Theme, local bool) color.Color {
	if !local {
		return nodeThemeColor(th, widgets.WindowColorHover)
	}
	accent := toNRGBA(nodeThemeColor(th, widgets.WindowColorAccent))
	accent.A = nodesRowLocalHighlight

	return nodesBlend(accent, nodeThemeColor(th, widgets.WindowColorSelected))
}

// nodeRowItem is a recycled row of the nodes list.
type nodeRowItem struct {
	widget.BaseWidget

	model  nodesRowModel
	nodeID string
	// onOpen and onMenu get the ID bound to the row when it was used.
	onOpen func(nodeID string)
	onMenu func(nodeID string, position fyne.Position)
	// keyboard marks the row the keys act on.
	keyboard bool
	// hovered is the pointer's mark. The row draws it, as the list item's own
	// hover has the app's color on rows made later.
	hovered bool

	hover, tint, accent, divider *canvas.Rectangle

	badge              *nodeShortBadge
	name, id           *themedText
	localTag, infraTag *nodeTag
	star, plug         *nodeGlyphIcon
	board, role        *themedText
	bars               *nodeSignalBars
	level, raw         *themedText
	battery            *nodeBattery
	power, age         *themedText
	more               *nodesMoreButton
}

var (
	_ fyne.Tappable          = (*nodeRowItem)(nil)
	_ fyne.SecondaryTappable = (*nodeRowItem)(nil)
	_ desktop.Hoverable      = (*nodeRowItem)(nil)
)

func newNodeRowItem() *nodeRowItem {
	text := func(colorName fyne.ThemeColorName, sizeOffset float32, style fyne.TextStyle) *themedText {
		t := newThemedText("", colorName)
		t.SizeOffset, t.Style, t.Truncate = sizeOffset, style, true

		return t
	}
	bold := fyne.TextStyle{Bold: true}

	r := &nodeRowItem{
		hover:    canvas.NewRectangle(color.Transparent),
		tint:     canvas.NewRectangle(color.Transparent),
		accent:   canvas.NewRectangle(color.Transparent),
		divider:  canvas.NewRectangle(color.Transparent),
		badge:    newNodeShortBadge(false),
		name:     text(widgets.WindowColorText, 1, bold),
		id:       text(nodeColorMuted, -1, fyne.TextStyle{Monospace: true}),
		localTag: newNodeTag(nodeTagLocal),
		infraTag: newNodeTag(nodeTagInfra),
		star:     newNodeGlyphIcon(resources.GlyphStar, nodeColorFair),
		plug:     newNodeGlyphIcon(resources.GlyphPlug, nodeColorMuted),
		board:    text(widgets.WindowColorText, 0, fyne.TextStyle{}),
		role:     text(nodeColorMuted, -1, fyne.TextStyle{}),
		bars:     newNodeSignalBars(domain.SignalUnknown),
		level:    text(widgets.WindowColorText, 0, bold),
		raw:      text(nodeColorMuted, -2, fyne.TextStyle{}),
		battery:  newNodeBattery(nodePowerView{}),
		power:    text(widgets.WindowColorText, 0, fyne.TextStyle{}),
		age:      text(widgets.WindowColorText, 0, fyne.TextStyle{}),
	}
	r.age.Alignment = fyne.TextAlignTrailing
	r.more = newNodesMoreButton(r)
	r.ExtendBaseWidget(r)

	return r
}

// bind shows a node. It sets everything, as the row may have shown another one.
func (r *nodeRowItem) bind(model nodesRowModel) {
	if r.nodeID != model.identity.ID {
		// The pointer was on the node shown before.
		r.hovered, r.more.hovered = false, false
	}
	r.model, r.nodeID = model, model.identity.ID

	id := model.identity
	r.badge.set(id.ShortName, id.Local)
	r.id.SetText(id.subtitle())
	nameStyle := fyne.TextStyle{Bold: true}
	if id.subtitle() == "" {
		nameStyle = fyne.TextStyle{Monospace: true}
	}
	if r.name.Style != nameStyle {
		r.name.Style = nameStyle
		r.name.Refresh()
	}

	textColor := func(value string) fyne.ThemeColorName {
		if value == nodeMissingText {
			return nodeColorMuted
		}

		return widgets.WindowColorText
	}
	r.board.SetColorName(textColor(model.board))
	r.board.SetText(model.board)
	r.role.SetText(model.role)

	level, levelColor := model.signal.Label, model.signal.Color
	levelStyle := fyne.TextStyle{Bold: true}
	if level == "" {
		level, levelColor, levelStyle = nodeMissingText, nodeColorMuted, fyne.TextStyle{}
	}
	if r.level.Style != levelStyle {
		r.level.Style = levelStyle
		r.level.Refresh()
	}
	r.level.SetColorName(levelColor)
	r.level.SetText(level)
	r.bars.setQuality(model.signal.Quality)
	r.raw.SetText(model.signal.raw())

	r.battery.setPower(model.power)
	r.power.SetColorName(textColor(model.power.short()))
	r.power.SetText(model.power.short())
	r.age.SetColorName(textColor(model.age))
	r.age.SetText(model.age)

	r.Refresh()
}

func (r *nodeRowItem) Tapped(*fyne.PointEvent) {
	if r.onOpen != nil {
		r.onOpen(r.nodeID)
	}
}

func (r *nodeRowItem) TappedSecondary(event *fyne.PointEvent) {
	if r.onMenu != nil && event != nil {
		r.onMenu(r.nodeID, event.AbsolutePosition)
	}
}

func (r *nodeRowItem) MouseIn(*desktop.MouseEvent) { r.setHovered(true) }

// MouseMoved brings the hover back if the row got another node under a resting
// pointer.
func (r *nodeRowItem) MouseMoved(*desktop.MouseEvent) { r.setHovered(true) }

func (r *nodeRowItem) MouseOut() { r.setHovered(false) }

func (r *nodeRowItem) setHovered(hovered bool) {
	if r.hovered != hovered {
		r.hovered = hovered
		r.Refresh()
	}
}

// openMenuAtButton opens the menu below the overflow button.
func (r *nodeRowItem) openMenuAtButton() {
	if r.onMenu == nil {
		return
	}
	position := fyne.CurrentApp().Driver().AbsolutePositionForObject(r.more)
	r.onMenu(r.nodeID, position.AddXY(0, r.more.Size().Height))
}

func (r *nodeRowItem) CreateRenderer() fyne.WidgetRenderer {
	renderer := &nodeRowItemRenderer{row: r}
	renderer.objects = []fyne.CanvasObject{
		r.tint, r.hover, r.accent, r.divider, r.badge, r.name, r.localTag, r.star, r.infraTag, r.id,
		r.board, r.role, r.bars, r.level, r.raw, r.battery, r.plug, r.power, r.age, r.more,
	}
	renderer.Refresh()

	return renderer
}

type nodeRowItemRenderer struct {
	row     *nodeRowItem
	objects []fyne.CanvasObject
}

func (r *nodeRowItemRenderer) Destroy() {}

func (r *nodeRowItemRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodeRowItemRenderer) MinSize() fyne.Size {
	return fyne.NewSize(nodesRowMinWidth, nodesRowHeight(r.row.Theme()))
}

func (r *nodeRowItemRenderer) Refresh() {
	row := r.row
	th := row.Theme()
	local := row.model.identity.Local

	row.tint.FillColor = nodeThemeColor(th, widgets.WindowColorSelected)
	row.hover.FillColor = nodesRowHighlight(th, local)
	row.accent.FillColor = nodeThemeColor(th, widgets.WindowColorAccent)
	row.divider.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
	row.hover.Hidden = !row.keyboard && !row.hovered && !row.more.hovered
	row.tint.Hidden = !local
	row.accent.Hidden = !local

	// Recycled widgets may have missed a theme change.
	row.badge.sync()
	row.localTag.sync()
	row.infraTag.sync()
	row.star.sync()
	row.plug.sync()
	row.bars.sync()
	row.battery.sync()
	row.more.Refresh()

	r.Layout(row.Size())
	canvas.Refresh(row.hover)
	canvas.Refresh(row.tint)
	canvas.Refresh(row.accent)
	canvas.Refresh(row.divider)
}

func (r *nodeRowItemRenderer) Layout(size fyne.Size) {
	row := r.row
	th := row.Theme()
	s := nodeTextScale(th)
	columns := nodeColumns(size.Width, s, th.Size(theme.SizeNameScrollBar))
	narrow := columns.Mode == nodesColumnsNarrow
	identity := row.model.identity

	row.hover.Resize(size)
	row.tint.Resize(size)
	row.accent.Resize(fyne.NewSize(nodesRowAccent*s, size.Height))
	row.divider.Move(fyne.NewPos(0, size.Height-nodesRowDivider))
	row.divider.Resize(fyne.NewSize(size.Width, nodesRowDivider))

	textHeight := func(t *themedText) float32 {
		return fyne.MeasureText("Ag", th.Size(theme.SizeNameText)+t.SizeOffset, t.Style).Height
	}
	textWidth := func(t *themedText) float32 {
		// A little room keeps rounding from cutting a text that fits.
		return fyne.MeasureText(t.Text, th.Size(theme.SizeNameText)+t.SizeOffset, t.Style).Width + 0.5
	}
	place := func(o fyne.CanvasObject, x, y, width, height float32) {
		o.Move(fyne.NewPos(x, y))
		o.Resize(fyne.NewSize(max(width, 0), height))
		o.Show()
	}
	// Two lines sit around the row's middle, a single one in it.
	first := fyne.MeasureText("Ag", th.Size(theme.SizeNameText)+1, fyne.TextStyle{Bold: true}).Height
	second := fyne.MeasureText("Ag", smallTextSize(th.Size(theme.SizeNameText)), fyne.TextStyle{Monospace: true}).Height
	top := (size.Height - first - second) / 2
	centers := [2]float32{top + first/2, top + first + second/2}
	middle := size.Height / 2
	line := func(t *themedText, x, width, center float32) {
		height := textHeight(t)
		place(t, x, center-height/2, width, height)
	}

	textX := columns.Identity.X
	if !narrow {
		badge := row.badge.MinSize()
		if identity.ShortName != "" {
			place(row.badge, textX, middle-badge.Height/2, badge.Width, badge.Height)
		} else {
			row.badge.Hide()
		}
		textX += badge.Width + nodesRowBadgeGap*s
	} else {
		row.badge.Hide()
	}
	textWidthAvailable := max(columns.Identity.end()-textX, 0)

	nameCenter := centers[0]
	if identity.subtitle() == "" {
		nameCenter = middle
		row.id.Hide()
	} else {
		line(row.id, textX, textWidthAvailable, centers[1])
	}

	// The tags stay whole, so the name gives way to them.
	type mark struct {
		object fyne.CanvasObject
		size   fyne.Size
		shown  bool
	}
	star := fyne.NewSquareSize(nodesRowStarSize * s)
	marks := []mark{
		{object: row.localTag, size: row.localTag.MinSize(), shown: identity.Local},
		{object: row.star, size: star, shown: identity.Favorite},
		{object: row.infraTag, size: row.infraTag.MinSize(), shown: identity.Infra},
	}
	if identity.Infra {
		// The reference puts the star after the INFRA tag.
		marks[1], marks[2] = marks[2], marks[1]
	}
	var marksWidth float32
	for _, m := range marks {
		if m.shown {
			marksWidth += nodesRowTagGap*s + m.size.Width
		}
	}
	row.name.SetText(row.model.name(columns.Mode))
	nameWidth := min(textWidth(row.name), max(textWidthAvailable-marksWidth, 0))
	line(row.name, textX, nameWidth, nameCenter)
	x := textX + nameWidth
	for _, m := range marks {
		// A mark that would reach into the next column is left out.
		if !m.shown || x+nodesRowTagGap*s+m.size.Width > columns.Identity.end()+0.5 {
			m.object.Hide()

			continue
		}
		x += nodesRowTagGap * s
		place(m.object, x, nameCenter-m.size.Height/2, m.size.Width, m.size.Height)
		x += m.size.Width
	}

	switch {
	case narrow:
		row.board.Hide()
		row.role.Hide()
	case row.model.board == nodeMissingText && row.model.role == nodeMissingText:
		line(row.board, columns.Board.X, columns.Board.Width, middle)
		row.role.Hide()
	default:
		line(row.board, columns.Board.X, columns.Board.Width, centers[0])
		line(row.role, columns.Board.X, columns.Board.Width, centers[1])
	}

	rawShown := columns.Mode == nodesColumnsWide && row.model.signal.raw() != ""
	signalCenter := middle
	if rawShown || narrow {
		signalCenter = centers[0]
	}
	levelX := columns.Signal.X
	if row.model.signal.Label != "" {
		bars := row.bars.MinSize()
		place(row.bars, levelX, signalCenter-bars.Height/2, bars.Width, bars.Height)
		levelX += bars.Width + nodesRowIconGap*s
	} else {
		row.bars.Hide()
	}
	line(row.level, levelX, columns.Signal.end()-levelX, signalCenter)
	if rawShown {
		line(row.raw, columns.Signal.X, columns.Signal.Width, centers[1])
	} else {
		row.raw.Hide()
	}

	// A narrow row has the power line always: a single dash would read as the
	// signal's.
	powerCenter := middle
	if narrow {
		powerCenter = centers[1]
	}
	powerX := columns.Power.X
	row.battery.Hide()
	row.plug.Hide()
	switch row.model.power.Kind {
	case nodePowerPercent:
		battery := row.battery.MinSize()
		place(row.battery, powerX, powerCenter-battery.Height/2, battery.Width, battery.Height)
		powerX += battery.Width + nodesRowIconGap*s
	case nodePowerExternal:
		plug := fyne.NewSquareSize(th.Size(theme.SizeNameInlineIcon) * 0.9)
		place(row.plug, powerX, powerCenter-plug.Height/2, plug.Width, plug.Height)
		powerX += plug.Width + nodesRowIconGap*s
	}
	line(row.power, powerX, columns.Power.end()-powerX, powerCenter)

	line(row.age, columns.Age.X, columns.Age.Width, middle)
	more := row.more.MinSize()
	place(row.more, columns.Menu.X+(columns.Menu.Width-more.Width)/2, middle-more.Height/2, more.Width, more.Height)
}

// nodesMoreButton is the "…" of a row. It isn't a Button, which would take the
// focus from the list and add a Tab stop to every row.
type nodesMoreButton struct {
	widget.BaseWidget

	row     *nodeRowItem
	hovered bool
}

var (
	_ fyne.Tappable          = (*nodesMoreButton)(nil)
	_ fyne.SecondaryTappable = (*nodesMoreButton)(nil)
	_ desktop.Hoverable      = (*nodesMoreButton)(nil)
)

func newNodesMoreButton(row *nodeRowItem) *nodesMoreButton {
	b := &nodesMoreButton{row: row}
	b.ExtendBaseWidget(b)

	return b
}

func (b *nodesMoreButton) Tapped(*fyne.PointEvent) { b.row.openMenuAtButton() }

func (b *nodesMoreButton) TappedSecondary(*fyne.PointEvent) { b.row.openMenuAtButton() }

// MouseIn takes the hover away from the list item, so the row draws it itself.
func (b *nodesMoreButton) MouseIn(*desktop.MouseEvent) { b.setHovered(true) }

func (b *nodesMoreButton) MouseMoved(*desktop.MouseEvent) {
	if !b.hovered {
		b.setHovered(true)
	}
}

func (b *nodesMoreButton) MouseOut() { b.setHovered(false) }

func (b *nodesMoreButton) setHovered(hovered bool) {
	b.hovered = hovered
	b.row.Refresh()
}

func (b *nodesMoreButton) CreateRenderer() fyne.WidgetRenderer {
	r := &nodesMoreRenderer{button: b, background: canvas.NewRectangle(color.Transparent)}
	r.objects = []fyne.CanvasObject{r.background}
	for i := range r.dots {
		r.dots[i] = canvas.NewCircle(color.Transparent)
		r.objects = append(r.objects, r.dots[i])
	}
	r.Refresh()

	return r
}

type nodesMoreRenderer struct {
	button     *nodesMoreButton
	background *canvas.Rectangle
	dots       [3]*canvas.Circle
	objects    []fyne.CanvasObject
}

func (r *nodesMoreRenderer) Destroy() {}

func (r *nodesMoreRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodesMoreRenderer) MinSize() fyne.Size {
	return fyne.NewSquareSize(30 * nodeTextScale(r.button.Theme()))
}

func (r *nodesMoreRenderer) Layout(size fyne.Size) {
	s := nodeTextScale(r.button.Theme())
	r.background.Resize(size)
	dot := 3.2 * s
	for i, circle := range r.dots {
		circle.Resize(fyne.NewSquareSize(dot))
		circle.Move(fyne.NewPos(size.Width/2+float32(i-1)*5*s-dot/2, (size.Height-dot)/2))
	}
}

func (r *nodesMoreRenderer) Refresh() {
	th := r.button.Theme()
	// Visible on the highlighted row, which has the hover color already.
	r.background.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
	r.background.CornerRadius = nodesMoreRadius
	r.background.Hidden = !r.button.hovered
	for _, circle := range r.dots {
		circle.FillColor = nodeThemeColor(th, nodeColorMuted)
		circle.Refresh()
	}
	r.background.Refresh()
	r.Layout(r.button.Size())
}
