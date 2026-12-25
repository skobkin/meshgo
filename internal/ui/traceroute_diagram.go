package ui

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

// Sizes at the default text size; larger text scales them up.
const (
	tracerouteBaseTextSize = 14

	tracerouteCardWidth  = 314
	tracerouteCardHeight = 52
	// Distances from the diagram's center line.
	tracerouteLaneOffset = 175
	tracerouteForkOffset = 108
	traceroutePairOffset = 50
	tracerouteLaneSpace  = 36

	tracerouteMinRowGap = 50
	tracerouteMaxRowGap = 108

	// A fork leaves the centered card straight and then turns to its lane.
	tracerouteForkStem     = 14
	tracerouteForkDiagonal = 6

	tracerouteLabelDistance = 13
	tracerouteLineWidth     = 2
	tracerouteArrowStroke   = 2.4
	tracerouteArrowWidth    = 10
	tracerouteArrowHeight   = 7
	tracerouteArrowGap      = 4
	// Connectors stop just short of the cards.
	tracerouteLineGap = 1

	tracerouteSideMargin = 8
	// The group sits a little above the middle of the space it gets.
	tracerouteMinTop      = 4
	tracerouteCenterShift = 4
	// Vertical room around the rows, at their smallest and when they spread.
	tracerouteMinVerticalMargin     = 16
	tracerouteStretchVerticalMargin = 24
)

// traceroutePalette holds the colors the app theme has no names for.
type traceroutePalette struct {
	endpointFill, endpointBorder, endpointText color.Color
	relayFill, relayBorder                     color.Color
	outbound, returning                        color.Color
}

var (
	traceroutePaletteDark = traceroutePalette{
		endpointFill:   color.NRGBA{R: 0x1e, G: 0x30, B: 0x47, A: 0xff},
		endpointBorder: color.NRGBA{R: 0x46, G: 0x6e, B: 0x9b, A: 0xff},
		endpointText:   color.NRGBA{R: 0xcf, G: 0xe6, B: 0xff, A: 0xff},
		relayFill:      color.NRGBA{R: 0x22, G: 0x2b, B: 0x36, A: 0xff},
		relayBorder:    color.NRGBA{R: 0x48, G: 0x55, B: 0x65, A: 0xff},
		outbound:       color.NRGBA{R: 0x7f, G: 0xb9, B: 0xff, A: 0xff},
		returning:      color.NRGBA{R: 0xc0, G: 0xa1, B: 0xff, A: 0xff},
	}
	traceroutePaletteLight = traceroutePalette{
		endpointFill:   color.NRGBA{R: 0xe3, G: 0xee, B: 0xfb, A: 0xff},
		endpointBorder: color.NRGBA{R: 0x6f, G: 0x9a, B: 0xcb, A: 0xff},
		endpointText:   color.NRGBA{R: 0x12, G: 0x3a, B: 0x63, A: 0xff},
		relayFill:      color.NRGBA{R: 0xf2, G: 0xf4, B: 0xf7, A: 0xff},
		relayBorder:    color.NRGBA{R: 0xb4, G: 0xbe, B: 0xcb, A: 0xff},
		outbound:       color.NRGBA{R: 0x17, G: 0x62, B: 0xbd, A: 0xff},
		returning:      color.NRGBA{R: 0x6b, G: 0x3f, B: 0xc4, A: 0xff},
	}
)

// currentTraceroutePalette picks by the background's luminance, because a theme
// variant doesn't have to be either dark or light.
func currentTraceroutePalette(th fyne.Theme) traceroutePalette {
	background := th.Color(theme.ColorNameBackground, fyne.CurrentApp().Settings().ThemeVariant())
	r, g, b, _ := background.RGBA()
	if 299*r+587*g+114*b < 1000*0x8000 {
		return traceroutePaletteDark
	}

	return traceroutePaletteLight
}

func (p traceroutePalette) direction(direction tracerouteDirection) color.Color {
	if direction == tracerouteReturn {
		return p.returning
	}

	return p.outbound
}

func tracerouteSmallTextSize(textSize float32) float32 {
	return textSize - 1
}

func tracerouteEdgeLabel(raw int32) string {
	if raw == tracerouteUnknownSNR {
		return "SNR ?"
	}

	return fmt.Sprintf("SNR %.2f dB", float64(raw)/4)
}

// tracerouteDiagram draws both directions of a route as one graph of node cards.
type tracerouteDiagram struct {
	widget.BaseWidget

	nodeStore  *domain.NodeStore
	onActivate func(domain.Node)
	// onCardFocused gets the focused card's place in the diagram, so that the
	// owner can scroll it into view.
	onCardFocused func(fyne.Position, fyne.Size)

	graph tracerouteGraph
	// cards matches graph.nodes by index.
	cards []*tracerouteNodeCard
}

// newTracerouteDiagram accepts nil for the store and both callbacks.
func newTracerouteDiagram(
	nodeStore *domain.NodeStore,
	onActivate func(domain.Node),
	onCardFocused func(fyne.Position, fyne.Size),
) *tracerouteDiagram {
	d := &tracerouteDiagram{nodeStore: nodeStore, onActivate: onActivate, onCardFocused: onCardFocused}
	d.ExtendBaseWidget(d)

	return d
}

// SetGraph replaces the diagram's content.
func (d *tracerouteDiagram) SetGraph(graph tracerouteGraph) {
	d.releaseCards()
	d.graph = graph
	d.cards = make([]*tracerouteNodeCard, len(graph.nodes))
	for i, node := range graph.nodes {
		card := newTracerouteNodeCard(newTracerouteCardView(node, d.nodeStore))
		card.onActivate = func() { d.activate(node.id) }
		card.onFocus = func() {
			if d.onCardFocused != nil {
				d.onCardFocused(card.Position(), card.Size())
			}
		}
		d.cards[i] = card
	}
	d.Refresh()
}

// RefreshNodes re-reads the node store and updates the cards in place.
func (d *tracerouteDiagram) RefreshNodes() {
	for i, card := range d.cards {
		card.setView(newTracerouteCardView(d.graph.nodes[i], d.nodeStore))
	}
}

// releaseCards cuts off cards that are going away. The canvas can still hold one
// as its focused object, under an overlay, and give it keys and focus again.
func (d *tracerouteDiagram) releaseCards() {
	for _, card := range d.cards {
		card.onActivate, card.onFocus = nil, nil
		// Canvas.Focus acts on the topmost overlay, so only clear our own focus.
		cnv := fyne.CurrentApp().Driver().CanvasForObject(card)
		if cnv != nil && cnv.Focused() == fyne.Focusable(card) {
			cnv.Focus(nil)
		}
	}
}

func (d *tracerouteDiagram) activate(nodeID string) {
	if d.onActivate == nil || d.nodeStore == nil {
		return
	}
	if node, ok := d.nodeStore.Get(nodeID); ok {
		d.onActivate(node)
	}
}

func (d *tracerouteDiagram) CreateRenderer() fyne.WidgetRenderer {
	r := &tracerouteDiagramRenderer{diagram: d}
	r.Refresh()

	return r
}

type tracerouteDiagramEdge struct {
	// lines run from the upper card to the lower one.
	lines []*canvas.Line
	// arrow is two strokes, each ending at the tip.
	arrow [2]*canvas.Line
	label *canvas.Text
}

type tracerouteDiagramRenderer struct {
	diagram *tracerouteDiagram
	// cards is the set the edges were built for.
	cards   []*tracerouteNodeCard
	edges   []tracerouteDiagramEdge
	objects []fyne.CanvasObject
}

func (r *tracerouteDiagramRenderer) Destroy() {}

func (r *tracerouteDiagramRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *tracerouteDiagramRenderer) rebuild() {
	graph := r.diagram.graph
	r.cards = r.diagram.cards
	r.edges = make([]tracerouteDiagramEdge, len(graph.edges))
	r.objects = r.objects[:0]
	var labels []fyne.CanvasObject
	for i, edge := range graph.edges {
		drawn := &r.edges[i]
		for range tracerouteRouteOf(graph, i).points() - 1 {
			line := canvas.NewLine(color.Transparent)
			drawn.lines = append(drawn.lines, line)
			r.objects = append(r.objects, line)
		}
		for side := range drawn.arrow {
			drawn.arrow[side] = canvas.NewLine(color.Transparent)
			r.objects = append(r.objects, drawn.arrow[side])
		}
		drawn.label = canvas.NewText(tracerouteEdgeLabel(edge.snr), color.Transparent)
		drawn.label.TextStyle = fyne.TextStyle{Monospace: true}
		labels = append(labels, drawn.label)
	}
	r.objects = append(r.objects, labels...)
	for _, card := range r.cards {
		r.objects = append(r.objects, card)
	}
}

func (r *tracerouteDiagramRenderer) Refresh() {
	if !sameTracerouteCards(r.cards, r.diagram.cards) {
		r.rebuild()
	}
	th := r.diagram.Theme()
	variant := fyne.CurrentApp().Settings().ThemeVariant()
	palette := currentTraceroutePalette(th)
	textSize := tracerouteSmallTextSize(th.Size(theme.SizeNameText))
	for i, edge := range r.diagram.graph.edges {
		drawn := r.edges[i]
		stroke := palette.direction(edge.direction)
		for _, line := range drawn.lines {
			line.StrokeColor, line.StrokeWidth = stroke, tracerouteLineWidth
		}
		for _, line := range drawn.arrow {
			line.StrokeColor, line.StrokeWidth = stroke, tracerouteArrowStroke
		}
		colorName := theme.ColorNamePlaceHolder
		if edge.snr != tracerouteUnknownSNR {
			colorName = signalThemeColorForSNR(float64(edge.snr) / 4)
		}
		drawn.label.Color, drawn.label.TextSize = th.Color(colorName, variant), textSize
	}
	for _, card := range r.cards {
		card.Refresh()
	}
	r.Layout(r.diagram.Size())
	canvas.Refresh(r.diagram)
}

func sameTracerouteCards(a, b []*tracerouteNodeCard) bool {
	return len(a) == len(b) && (len(a) == 0 || a[0] == b[0])
}

func (r *tracerouteDiagramRenderer) MinSize() fyne.Size {
	return r.geometry(fyne.Size{}).minSize
}

func (r *tracerouteDiagramRenderer) Layout(size fyne.Size) {
	geometry := r.geometry(size)
	for i, card := range r.cards {
		card.Resize(geometry.cardSize)
		card.Move(geometry.cards[i])
	}
	for i, shape := range geometry.edges {
		drawn := r.edges[i]
		for j, line := range drawn.lines {
			line.Position1, line.Position2 = shape.points[j], shape.points[j+1]
		}
		for side, line := range drawn.arrow {
			line.Position1 = shape.arrow[side]
			line.Position2 = shape.tip
		}
		drawn.label.Resize(shape.labelSize)
		drawn.label.Move(shape.label)
	}
}

// tracerouteMetrics are the measured sizes the diagram is built from.
type tracerouteMetrics struct {
	scale         float32
	card          fyne.Size
	lane          float32
	minGap        float32
	maxGap        float32
	labels        []fyne.Size
	stem, turnEnd float32
}

func (r *tracerouteDiagramRenderer) metrics() tracerouteMetrics {
	textSize := r.diagram.Theme().Size(theme.SizeNameText)
	smallSize := tracerouteSmallTextSize(textSize)
	scale := max(1, textSize/tracerouteBaseTextSize)
	mono := fyne.TextStyle{Monospace: true}

	nameHeight := fyne.MeasureText(tracerouteUnknownNodeText, textSize, fyne.TextStyle{Bold: true}).Height
	// The ID is never truncated.
	id := fyne.MeasureText("!ffffffff", smallSize, mono)
	m := tracerouteMetrics{
		scale: scale,
		card: fyne.NewSize(
			max(tracerouteCardWidth*scale, id.Width+2*tracerouteCardTextPadding),
			max(tracerouteCardHeight*scale, nameHeight+id.Height+tracerouteCardTextPadding*scale),
		),
		stem:    tracerouteForkStem * scale,
		turnEnd: (tracerouteForkStem + tracerouteForkDiagonal) * scale,
	}
	m.lane = max(tracerouteLaneOffset*scale, (m.card.Width+tracerouteLaneSpace*scale)/2)
	var labelHeight float32
	for _, edge := range r.diagram.graph.edges {
		label := fyne.MeasureText(tracerouteEdgeLabel(edge.snr), smallSize, mono)
		m.labels = append(m.labels, label)
		labelHeight = max(labelHeight, label.Height)
	}
	m.minGap = max(tracerouteMinRowGap*scale, 2*m.turnEnd, labelHeight)
	m.maxGap = max(tracerouteMaxRowGap*scale, m.minGap)

	return m
}

// tracerouteRoute says how one connector runs.
type tracerouteRoute struct {
	upper, lower tracerouteGraphNode
	// lane is the side the connector runs along, or center for a straight
	// connector between two centered cards.
	lane tracerouteLane
}

func tracerouteRouteOf(graph tracerouteGraph, index int) tracerouteRoute {
	edge := graph.edges[index]
	route := tracerouteRoute{upper: graph.nodes[edge.from], lower: graph.nodes[edge.to]}
	if route.upper.row > route.lower.row {
		route.upper, route.lower = route.lower, route.upper
	}
	switch {
	case route.upper.lane != tracerouteLaneCenter:
		route.lane = route.upper.lane
	case route.lower.lane != tracerouteLaneCenter:
		route.lane = route.lower.lane
	case route.lower.row-route.upper.row == 1:
		route.lane = tracerouteLaneCenter
	case edge.direction == tracerouteForward:
		route.lane = tracerouteLaneLeft
	default:
		route.lane = tracerouteLaneRight
	}

	return route
}

// forks reports whether the connector leaves a centered card to reach its lane,
// at its upper and lower end.
func (t tracerouteRoute) forks() (upper, lower bool) {
	if t.lane == tracerouteLaneCenter {
		return false, false
	}

	return t.upper.lane == tracerouteLaneCenter, t.lower.lane == tracerouteLaneCenter
}

func (t tracerouteRoute) points() int {
	count := 2
	upper, lower := t.forks()
	if upper {
		count += 2
	}
	if lower {
		count += 2
	}

	return count
}

type tracerouteEdgeShape struct {
	points []fyne.Position
	// tip and arrow are the arrowhead's point and the two ends behind it.
	tip       fyne.Position
	arrow     [2]fyne.Position
	label     fyne.Position
	labelSize fyne.Size
}

type tracerouteGeometry struct {
	minSize  fyne.Size
	cardSize fyne.Size
	cards    []fyne.Position
	edges    []tracerouteEdgeShape
}

// geometry places everything in a space of the given size, or at the smallest
// size if it is zero. Horizontal positions are computed around the center line.
func (r *tracerouteDiagramRenderer) geometry(size fyne.Size) tracerouteGeometry {
	graph := r.diagram.graph
	if len(graph.nodes) == 0 {
		return tracerouteGeometry{}
	}
	m := r.metrics()
	rows := float32(graph.rows)
	cardsHeight := rows * m.card.Height

	gap := m.minGap
	if graph.rows > 1 {
		gap = min(max((size.Height-tracerouteStretchVerticalMargin-cardsHeight)/(rows-1), m.minGap), m.maxGap)
	}
	height := cardsHeight + (rows-1)*gap
	top := max(tracerouteMinTop, (size.Height-height)/2-tracerouteCenterShift)

	g := tracerouteGeometry{cardSize: m.card}
	laneX := func(lane tracerouteLane) float32 {
		return float32(lane-tracerouteLaneCenter) * m.lane
	}
	var halfWidth float32
	cover := func(left, right float32) {
		halfWidth = max(halfWidth, -left, right)
	}
	rowTop := func(row int) float32 { return top + float32(row)*(m.card.Height+gap) }

	for _, node := range graph.nodes {
		position := fyne.NewPos(laneX(node.lane)-m.card.Width/2, rowTop(node.row))
		g.cards = append(g.cards, position)
		cover(position.X, position.X+m.card.Width)
	}

	// Straight connectors between two centered cards share the gap when both
	// directions use it.
	var used [2]map[int]bool
	for direction := range used {
		used[direction] = map[int]bool{}
	}
	for i, edge := range graph.edges {
		if route := tracerouteRouteOf(graph, i); route.lane == tracerouteLaneCenter {
			used[edge.direction][route.upper.row] = true
		}
	}

	for i, edge := range graph.edges {
		route := tracerouteRouteOf(graph, i)
		sign := float32(-1)
		if edge.direction == tracerouteReturn {
			sign = 1
		}
		from := rowTop(route.upper.row) + m.card.Height
		to := rowTop(route.lower.row)

		x := laneX(route.lane)
		if route.lane == tracerouteLaneCenter && used[tracerouteForward][route.upper.row] && used[tracerouteReturn][route.upper.row] {
			x = sign * traceroutePairOffset * m.scale
		}
		forkX := sign * tracerouteForkOffset * m.scale
		forkUpper, forkLower := route.forks()
		startX, endX := x, x
		var shape tracerouteEdgeShape
		if forkUpper {
			startX = forkX
			shape.points = []fyne.Position{{X: forkX, Y: from + tracerouteLineGap}, {X: forkX, Y: from + m.stem}, {X: x, Y: from + m.turnEnd}}
		} else {
			shape.points = []fyne.Position{{X: x, Y: from + tracerouteLineGap}}
		}
		if forkLower {
			endX = forkX
			shape.points = append(shape.points,
				fyne.NewPos(x, to-m.turnEnd), fyne.NewPos(forkX, to-m.stem), fyne.NewPos(forkX, to-tracerouteLineGap))
		} else {
			shape.points = append(shape.points, fyne.NewPos(x, to-tracerouteLineGap))
		}

		// The arrowhead is at the receiving end.
		back := float32(-tracerouteArrowHeight)
		shape.tip = fyne.NewPos(endX, to-tracerouteArrowGap)
		if graph.nodes[edge.to].row < graph.nodes[edge.from].row {
			back = tracerouteArrowHeight
			shape.tip = fyne.NewPos(startX, from+tracerouteArrowGap)
		}
		shape.arrow = [2]fyne.Position{
			shape.tip.AddXY(-tracerouteArrowWidth/2, back),
			shape.tip.AddXY(tracerouteArrowWidth/2, back),
		}

		// The label is on the outer side of the connector.
		shape.labelSize = m.labels[i]
		labelX := x + tracerouteLabelDistance*m.scale
		if edge.direction == tracerouteForward {
			labelX = x - tracerouteLabelDistance*m.scale - shape.labelSize.Width
		}
		shape.label = fyne.NewPos(labelX, (from+to-shape.labelSize.Height)/2)
		cover(labelX, labelX+shape.labelSize.Width)
		for _, end := range []float32{startX, endX} {
			cover(end-tracerouteArrowWidth, end+tracerouteArrowWidth)
		}
		g.edges = append(g.edges, shape)
	}

	g.minSize = fyne.NewSize(2*(halfWidth+tracerouteSideMargin), height+tracerouteMinVerticalMargin)

	center := max(size.Width, g.minSize.Width) / 2
	for i := range g.cards {
		g.cards[i].X += center
	}
	for i := range g.edges {
		shape := &g.edges[i]
		for j := range shape.points {
			shape.points[j].X += center
		}
		shape.tip.X += center
		shape.arrow[0].X += center
		shape.arrow[1].X += center
		shape.label.X += center
	}

	return g
}
