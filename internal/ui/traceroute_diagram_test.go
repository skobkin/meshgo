package ui

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// tracerouteTestTheme is Fyne's default theme in a fixed variant, with scaled text.
type tracerouteTestTheme struct {
	fyne.Theme
	variant   fyne.ThemeVariant
	textScale float32
}

func (t tracerouteTestTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return t.Theme.Color(name, t.variant)
}

func (t tracerouteTestTheme) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameText {
		return t.Theme.Size(name) * t.textScale
	}

	return t.Theme.Size(name)
}

func newTracerouteTestApp(t *testing.T, textScale float32) fyne.App {
	t.Helper()
	app := fynetest.NewTempApp(t)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: textScale})

	return app
}

// drawTraceroute returns a diagram laid out like in a scroll area of the given size.
func drawTraceroute(
	t *testing.T,
	graph tracerouteGraph,
	store *domain.NodeStore,
	area fyne.Size,
) (*tracerouteDiagram, *tracerouteDiagramRenderer) {
	t.Helper()
	diagram := newTracerouteDiagram(store, nil, nil)
	diagram.SetGraph(graph)
	diagram.Resize(diagram.MinSize().Max(area))
	renderer, ok := fynetest.TempWidgetRenderer(t, diagram).(*tracerouteDiagramRenderer)
	if !ok {
		t.Fatal("unexpected diagram renderer")
	}

	return diagram, renderer
}

func tracerouteCardRendererOf(t *testing.T, card *tracerouteNodeCard) *tracerouteNodeCardRenderer {
	t.Helper()
	renderer, ok := fynetest.TempWidgetRenderer(t, card).(*tracerouteNodeCardRenderer)
	if !ok {
		t.Fatal("unexpected card renderer")
	}

	return renderer
}

type tracerouteRect struct{ left, top, right, bottom float32 }

func tracerouteRectOf(object fyne.CanvasObject) tracerouteRect {
	position, size := object.Position(), object.Size()

	return tracerouteRect{position.X, position.Y, position.X + size.Width, position.Y + size.Height}
}

func (r tracerouteRect) grow(by float32) tracerouteRect {
	return tracerouteRect{r.left - by, r.top - by, r.right + by, r.bottom + by}
}

func (r tracerouteRect) overlaps(o tracerouteRect) bool {
	return r.left < o.right && o.left < r.right && r.top < o.bottom && o.top < r.bottom
}

func (r tracerouteRect) contains(o tracerouteRect) bool {
	return o.left >= r.left && o.top >= r.top && o.right <= r.right && o.bottom <= r.bottom
}

// crosses reports whether a line's segment enters the rectangle.
func (r tracerouteRect) crosses(line *canvas.Line) bool {
	from, to := line.Position1, line.Position2
	start, end := float32(0), float32(1)
	clip := func(origin, delta, low, high float32) bool {
		if delta == 0 {
			return origin > low && origin < high
		}
		a, b := (low-origin)/delta, (high-origin)/delta
		if a > b {
			a, b = b, a
		}
		start, end = max(start, a), min(end, b)

		return start < end
	}

	return clip(from.X, to.X-from.X, r.left, r.right) && clip(from.Y, to.Y-from.Y, r.top, r.bottom)
}

// Strokes of different connectors keep at least this far apart.
const tracerouteStrokeClearance = 8

func tracerouteLineDistance(a, b *canvas.Line) float32 {
	if tracerouteLinesCross(a, b) {
		return 0
	}
	toLine := func(point fyne.Position, line *canvas.Line) float32 {
		dx, dy := line.Position2.X-line.Position1.X, line.Position2.Y-line.Position1.Y
		var along float32
		if length := dx*dx + dy*dy; length > 0 {
			along = ((point.X-line.Position1.X)*dx + (point.Y-line.Position1.Y)*dy) / length
			along = max(0, min(1, along))
		}
		nearest := line.Position1.AddXY(along*dx, along*dy)

		return float32(math.Hypot(float64(point.X-nearest.X), float64(point.Y-nearest.Y)))
	}

	return min(toLine(a.Position1, b), toLine(a.Position2, b), toLine(b.Position1, a), toLine(b.Position2, a))
}

func tracerouteLinesCross(a, b *canvas.Line) bool {
	side := func(from, to, point fyne.Position) float32 {
		return (to.X-from.X)*(point.Y-from.Y) - (to.Y-from.Y)*(point.X-from.X)
	}

	return side(a.Position1, a.Position2, b.Position1)*side(a.Position1, a.Position2, b.Position2) < 0 &&
		side(b.Position1, b.Position2, a.Position1)*side(b.Position1, b.Position2, a.Position2) < 0
}

// checkTracerouteDrawing inspects the drawn objects for anything that collides
// or sticks out.
func checkTracerouteDrawing(t *testing.T, diagram *tracerouteDiagram, renderer *tracerouteDiagramRenderer) {
	t.Helper()
	bounds := tracerouteRect{0, 0, diagram.Size().Width, diagram.Size().Height}
	var cards []*tracerouteNodeCard
	var labels []*canvas.Text
	var lines []*canvas.Line
	for _, object := range renderer.Objects() {
		switch object := object.(type) {
		case *tracerouteNodeCard:
			cards = append(cards, object)
		case *canvas.Text:
			labels = append(labels, object)
		case *canvas.Line:
			lines = append(lines, object)
		default:
			t.Fatalf("unexpected object %T", object)
		}
	}
	if len(cards) != len(diagram.graph.nodes) || len(labels) != len(diagram.graph.edges) {
		t.Fatalf("drew %d cards and %d labels", len(cards), len(labels))
	}

	for i, card := range cards {
		if !bounds.contains(tracerouteRectOf(card)) {
			t.Errorf("card %q is outside the diagram: %v", card.view.title, tracerouteRectOf(card))
		}
		for _, other := range cards[i+1:] {
			if tracerouteRectOf(card).overlaps(tracerouteRectOf(other)) {
				t.Errorf("cards %q and %q overlap", card.view.title, other.view.title)
			}
		}
		inside := tracerouteRect{0, 0, card.Size().Width, card.Size().Height}
		drawn := tracerouteCardRendererOf(t, card)
		for _, text := range []*canvas.Text{drawn.title, drawn.subtitle} {
			if text.Visible() && !inside.contains(tracerouteRectOf(text)) {
				t.Errorf("text %q sticks out of its card: %v in %v", text.Text, tracerouteRectOf(text), inside)
			}
		}
		if drawn.subtitle.Visible() && tracerouteRectOf(drawn.title).overlaps(tracerouteRectOf(drawn.subtitle)) {
			t.Errorf("name and ID overlap on card %q", card.view.title)
		}
	}
	for i, label := range labels {
		rect := tracerouteRectOf(label)
		if label.Size().Width < label.MinSize().Width || !bounds.contains(rect) {
			t.Errorf("label %q is clipped: %v", label.Text, rect)
		}
		for _, other := range labels[i+1:] {
			if rect.overlaps(tracerouteRectOf(other)) {
				t.Errorf("labels %q and %q overlap", label.Text, other.Text)
			}
		}
		for _, card := range cards {
			if rect.overlaps(tracerouteRectOf(card)) {
				t.Errorf("label %q overlaps card %q", label.Text, card.view.title)
			}
		}
		for _, line := range lines {
			if rect.grow(1).crosses(line) {
				t.Errorf("a line %v-%v crosses label %q at %v", line.Position1, line.Position2, label.Text, rect)
			}
		}
	}
	for _, line := range lines {
		for _, point := range []fyne.Position{line.Position1, line.Position2} {
			if point.X < 0 || point.Y < 0 || point.X > bounds.right || point.Y > bounds.bottom {
				t.Errorf("a line ends outside the diagram at %v", point)
			}
		}
		for _, card := range cards {
			if tracerouteRectOf(card).grow(0.5).crosses(line) {
				t.Errorf("a line %v-%v crosses card %q", line.Position1, line.Position2, card.view.title)
			}
		}
	}
	for i, edge := range renderer.edges {
		for _, other := range renderer.edges[i+1:] {
			for _, a := range slices.Concat(edge.lines, edge.arrow[:]) {
				for _, b := range slices.Concat(other.lines, other.arrow[:]) {
					if distance := tracerouteLineDistance(a, b); distance < tracerouteStrokeClearance {
						t.Errorf("connectors %v-%v and %v-%v are %v apart",
							a.Position1, a.Position2, b.Position1, b.Position2, distance)
					}
				}
			}
		}
	}
}

func tracerouteLayoutCases() []tracerouteFixture {
	const (
		local  = tracerouteFixtureLocalID
		target = tracerouteFixtureTargetID
		knkr   = tracerouteFixtureKnkrID
		asol   = tracerouteFixtureAsolID
	)
	update := func(name string, forward, back []string) tracerouteFixture {
		snr := func(route []string) []int32 {
			values := make([]int32, max(len(route)-1, 0))
			for i := range values {
				values[i] = int32(-120 + 7*i)
			}

			return values
		}

		return tracerouteFixture{name: name, update: busmsg.TracerouteUpdate{
			TargetNodeID: target,
			ForwardRoute: forward,
			ForwardSNR:   snr(forward),
			ReturnRoute:  back,
			ReturnSNR:    snr(back),
		}}
	}
	long := []string{local}
	for i := range 7 {
		long = append(long, fmt.Sprintf("!000000%02x", i+1))
	}
	long = append(long, target)

	return append(tracerouteFixtures(),
		update("multiple splits",
			[]string{local, "!00000001", knkr, "!00000002", "!00000003", asol, "!00000004", target},
			[]string{target, "!00000005", asol, knkr, "!00000006", "!00000007", local}),
		update("no shared nodes", []string{"!00000001", "!00000002", "!00000003"}, []string{"!00000004", "!00000005"}),
		update("return without endpoints", []string{local, target}, []string{"!00000001", "!00000002", "!00000003"}),
		update("return is one relay", []string{local, knkr, target}, []string{asol}),
		update("repeated IDs", []string{local, knkr, asol, knkr, target}, []string{target, knkr, asol, knkr, local}),
		update("conflicting order", []string{local, knkr, asol, target}, []string{target, knkr, asol, local}),
		update("anonymous hops", []string{local, "", "!ffffffff", target}, []string{target, "unknown", local}),
		update("long lone return", nil, long),
		update("long against direct", long, []string{target, local}),
		update("one node", []string{local}, nil),
	)
}

func tracerouteLongNameStore() *domain.NodeStore {
	store := tracerouteFixtureStore()
	store.Upsert(domain.Node{NodeID: tracerouteFixtureKnkrID, ShortName: "knkr", LongName: strings.Repeat("Wide Name ", 12)})

	return store
}

func TestTracerouteDiagramNeverOverlaps(t *testing.T) {
	for _, textScale := range []float32{1, 1.3, 2} {
		for _, fixture := range tracerouteLayoutCases() {
			t.Run(fmt.Sprintf("%s at %v", fixture.name, textScale), func(t *testing.T) {
				newTracerouteTestApp(t, textScale)
				graph := buildTracerouteGraph(fixture.update, tracerouteFixtureLocalID)
				for _, area := range []fyne.Size{{}, fyne.NewSize(740, 382), fyne.NewSize(900, 800)} {
					diagram, renderer := drawTraceroute(t, graph, tracerouteLongNameStore(), area)
					checkTracerouteDrawing(t, diagram, renderer)
				}
			})
		}
	}
}

// The positions are those of the references, relative to the diagram's area.
func TestTracerouteDiagramPlacesCardsLikeTheReference(t *testing.T) {
	tests := []struct {
		fixture int
		want    []fyne.Position
	}{
		{0, []fyne.Position{{X: 213, Y: 8}, {X: 213, Y: 110}, {X: 38, Y: 212}, {X: 388, Y: 212}, {X: 213, Y: 314}}},
		{3, []fyne.Position{{X: 213, Y: 81}, {X: 213, Y: 241}}},
	}
	newTracerouteTestApp(t, 1)
	for _, tt := range tests {
		graph := buildTracerouteGraph(tracerouteFixtures()[tt.fixture].update, tracerouteFixtureLocalID)
		diagram, _ := drawTraceroute(t, graph, tracerouteFixtureStore(), fyne.NewSize(740, 382))
		var got []fyne.Position
		for _, card := range diagram.cards {
			got = append(got, card.Position())
			if card.Size() != fyne.NewSize(314, 52) {
				t.Errorf("unexpected card size %v", card.Size())
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("fixture %d: cards at %v, want %v", tt.fixture, got, tt.want)
		}
	}
}

// The horizontal positions are those of the references, in a 740 wide area.
func TestTracerouteDiagramPlacesConnectorsLikeTheReference(t *testing.T) {
	type connector struct {
		// lines are the x positions along the connector, from the upper card down.
		lines []float32
		// label is the edge of the label that faces the connector.
		label float32
	}
	outbound := []connector{
		{[]float32{320, 320}, 307},
		{[]float32{262, 262, 195, 195}, 182},
		{[]float32{195, 195, 262, 262}, 182},
	}
	tests := []struct {
		fixture int
		want    []connector
	}{
		{0, append(slices.Clone(outbound),
			connector{[]float32{545, 545, 478, 478}, 558},
			connector{[]float32{478, 478, 545, 545}, 558},
			connector{[]float32{420, 420}, 433},
		)},
		{1, append(slices.Clone(outbound),
			connector{[]float32{478, 478, 545, 545, 478, 478}, 558},
			connector{[]float32{420, 420}, 433},
		)},
	}
	newTracerouteTestApp(t, 1)
	for _, tt := range tests {
		graph := buildTracerouteGraph(tracerouteFixtures()[tt.fixture].update, tracerouteFixtureLocalID)
		_, renderer := drawTraceroute(t, graph, tracerouteFixtureStore(), fyne.NewSize(740, 382))
		if len(renderer.edges) != len(tt.want) {
			t.Fatalf("fixture %d: %d connectors", tt.fixture, len(renderer.edges))
		}
		for i, drawn := range renderer.edges {
			lines := []float32{drawn.lines[0].Position1.X}
			for _, line := range drawn.lines {
				lines = append(lines, line.Position2.X)
			}
			if !slices.Equal(lines, tt.want[i].lines) {
				t.Errorf("fixture %d edge %d: line at %v, want %v", tt.fixture, i, lines, tt.want[i].lines)
			}
			label := drawn.label.Position().X
			if graph.edges[i].direction == tracerouteForward {
				label += drawn.label.Size().Width
			}
			if math.Abs(float64(label-tt.want[i].label)) > 0.01 {
				t.Errorf("fixture %d edge %d: label at %v, want %v", tt.fixture, i, label, tt.want[i].label)
			}
		}
	}
}

func TestTracerouteDiagramEmptyGraph(t *testing.T) {
	newTracerouteTestApp(t, 1)
	diagram, renderer := drawTraceroute(t, tracerouteGraph{}, nil, fyne.NewSize(740, 382))
	if len(renderer.Objects()) != 0 || diagram.MinSize() != (fyne.Size{}) {
		t.Fatalf("expected nothing to draw, got %d objects, min %v", len(renderer.Objects()), diagram.MinSize())
	}

	diagram.SetGraph(buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID))
	if len(renderer.Objects()) == 0 {
		t.Fatal("a new graph was not drawn")
	}
	diagram.SetGraph(tracerouteGraph{})
	if len(renderer.Objects()) != 0 {
		t.Fatal("the old graph is still drawn")
	}
}

func TestTracerouteDiagramConnectors(t *testing.T) {
	app := newTracerouteTestApp(t, 1)
	th := app.Settings().Theme()
	for _, fixture := range tracerouteLayoutCases() {
		graph := buildTracerouteGraph(fixture.update, tracerouteFixtureLocalID)
		diagram, renderer := drawTraceroute(t, graph, tracerouteFixtureStore(), fyne.NewSize(740, 382))
		for i, edge := range graph.edges {
			drawn := renderer.edges[i]
			from, to := tracerouteRectOf(diagram.cards[edge.from]), tracerouteRectOf(diagram.cards[edge.to])
			down := edge.direction == tracerouteForward

			// The arrowhead points at the receiving card.
			tip := drawn.arrow[0].Position2
			if drawn.arrow[1].Position2 != tip {
				t.Fatalf("%s: arrow strokes don't meet", fixture.name)
			}
			for _, stroke := range drawn.arrow {
				if (stroke.Position1.Y < tip.Y) != down {
					t.Errorf("%s edge %d: arrow points the wrong way", fixture.name, i)
				}
			}
			distance := to.top - tip.Y
			if !down {
				distance = tip.Y - to.bottom
			}
			if distance != tracerouteArrowGap || tip.X < to.left || tip.X > to.right {
				t.Errorf("%s edge %d: arrow tip %v is not at the receiving card %v", fixture.name, i, tip, to)
			}

			// The connector joins the two cards without gaps.
			upper, lower := from, to
			if !down {
				upper, lower = to, from
			}
			first, last := drawn.lines[0].Position1, drawn.lines[len(drawn.lines)-1].Position2
			if first.Y != upper.bottom+tracerouteLineGap || first.X < upper.left || first.X > upper.right ||
				last.Y != lower.top-tracerouteLineGap || last.X < lower.left || last.X > lower.right {
				t.Errorf("%s edge %d: line %v-%v doesn't join %v and %v", fixture.name, i, first, last, upper, lower)
			}
			for j := 1; j < len(drawn.lines); j++ {
				if drawn.lines[j].Position1 != drawn.lines[j-1].Position2 {
					t.Errorf("%s edge %d: broken line", fixture.name, i)
				}
			}

			wantStroke := traceroutePaletteDark.outbound
			if !down {
				wantStroke = traceroutePaletteDark.returning
			}
			if drawn.lines[0].StrokeColor != wantStroke || drawn.arrow[0].StrokeColor != wantStroke {
				t.Errorf("%s edge %d: unexpected direction color", fixture.name, i)
			}

			colorName := theme.ColorNamePlaceHolder
			want := "SNR ?"
			if edge.snr != tracerouteUnknownSNR {
				want = fmt.Sprintf("SNR %.2f dB", float64(edge.snr)/4)
				colorName = signalThemeColorForSNR(float64(edge.snr) / 4)
			}
			if drawn.label.Text != want || drawn.label.Color != th.Color(colorName, theme.VariantDark) {
				t.Errorf("%s edge %d: label %q in %v, want %q", fixture.name, i, drawn.label.Text, drawn.label.Color, want)
			}
			// Request labels are left of their line, reply labels right of it.
			for _, line := range drawn.lines {
				if line.Position1.X != line.Position2.X {
					continue
				}
				label := tracerouteRectOf(drawn.label)
				if label.top < line.Position2.Y && line.Position1.Y < label.bottom && (label.right < line.Position1.X) != down {
					t.Errorf("%s edge %d: label is on the wrong side", fixture.name, i)
				}
			}
		}
	}
}

func TestTracerouteNodeCardContent(t *testing.T) {
	const unnamed = "!00000001"
	unmessageable := true
	store := tracerouteFixtureStore()
	store.Upsert(domain.Node{NodeID: unnamed, IsUnmessageable: &unmessageable})

	tests := []struct {
		name            string
		id              string
		title, subtitle string
		dashed          bool
	}{
		{"named", tracerouteFixtureKnkrID, "[knkr] nearly sphrbrd kanaker", tracerouteFixtureKnkrID, false},
		{"stored without a name", unnamed, unnamed + " {INFRA}", "", false},
		{"not stored", tracerouteFixtureUnstoredID, tracerouteFixtureUnstoredID, "", true},
		{"anonymous", "", "Unknown node", "", true},
	}
	newTracerouteTestApp(t, 1)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			card := newTracerouteNodeCard(newTracerouteCardView(tracerouteGraphNode{id: tt.id}, store))
			card.Resize(fyne.NewSize(tracerouteCardWidth, tracerouteCardHeight))
			drawn := tracerouteCardRendererOf(t, card)
			if drawn.title.Text != tt.title {
				t.Errorf("title %q, want %q", drawn.title.Text, tt.title)
			}
			if drawn.subtitle.Visible() != (tt.subtitle != "") || drawn.subtitle.Text != tt.subtitle {
				t.Errorf("subtitle %q, want %q", drawn.subtitle.Text, tt.subtitle)
			}
			if dashed := len(drawn.dashes) > 0; dashed != tt.dashed || (drawn.background.StrokeWidth == 0) != tt.dashed {
				t.Errorf("dashed outline %t, want %t", dashed, tt.dashed)
			}
			if card.Disabled() != tt.dashed {
				t.Errorf("disabled %t", card.Disabled())
			}
		})
	}
}

func TestTracerouteNodeCardTruncatesLongName(t *testing.T) {
	newTracerouteTestApp(t, 1)
	node := tracerouteGraphNode{id: tracerouteFixtureKnkrID}
	card := newTracerouteNodeCard(newTracerouteCardView(node, tracerouteLongNameStore()))
	card.Resize(fyne.NewSize(tracerouteCardWidth, tracerouteCardHeight))

	drawn := tracerouteCardRendererOf(t, card)
	if !strings.HasPrefix(drawn.title.Text, "[knkr] Wide") || !strings.HasSuffix(drawn.title.Text, "…") {
		t.Errorf("unexpected title %q", drawn.title.Text)
	}
	if drawn.subtitle.Text != tracerouteFixtureKnkrID {
		t.Errorf("unexpected ID %q", drawn.subtitle.Text)
	}
}

func TestTracerouteDiagramActivation(t *testing.T) {
	newTracerouteTestApp(t, 1)
	var activated []string
	diagram := newTracerouteDiagram(tracerouteFixtureStore(), func(node domain.Node) {
		activated = append(activated, node.LongName)
	}, nil)
	diagram.SetGraph(buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID))

	activate := func(card *tracerouteNodeCard) {
		card.Tapped(&fyne.PointEvent{})
		for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace, fyne.KeyA} {
			card.TypedKey(&fyne.KeyEvent{Name: key})
		}
	}
	// Cards are in row order: local, knkr, the unstored relay, ASOL, target.
	activate(diagram.cards[1])
	if want := slices.Repeat([]string{"nearly sphrbrd kanaker"}, 4); !slices.Equal(activated, want) {
		t.Errorf("activations %q, want %q", activated, want)
	}

	activated = nil
	activate(diagram.cards[2])
	if len(activated) != 0 {
		t.Errorf("an unresolved card activated %q", activated)
	}

	silent := newTracerouteDiagram(tracerouteFixtureStore(), nil, nil)
	silent.SetGraph(diagram.graph)
	activate(silent.cards[1])
}

func TestTracerouteDiagramFocus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	newTracerouteTestApp(t, 1)
	var focused []fyne.Position
	var diagram *tracerouteDiagram
	diagram = newTracerouteDiagram(tracerouteFixtureStore(), nil, func(position fyne.Position, size fyne.Size) {
		if size != diagram.cards[0].Size() {
			t.Errorf("unexpected size %v", size)
		}
		focused = append(focused, position)
	})
	diagram.SetGraph(buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID))
	window := fynetest.NewTempWindow(t, diagram)
	window.Resize(fyne.NewSize(740, 382))

	// Tab order leaves out the unresolved card.
	var want []fyne.Position
	for _, i := range []int{0, 1, 3, 4} {
		window.Canvas().FocusNext()
		if window.Canvas().Focused() != diagram.cards[i] {
			t.Fatalf("card %d is not focused", i)
		}
		want = append(want, diagram.cards[i].Position())
	}
	if !slices.Equal(focused, want) {
		t.Errorf("focus reported at %v, want %v", focused, want)
	}

	diagram.SetGraph(diagram.graph)
	if window.Canvas().Focused() != nil {
		t.Error("a removed card kept the focus")
	}

	window.Canvas().Focus(diagram.cards[1])
	diagram.cards[1].Tapped(&fyne.PointEvent{})
	if window.Canvas().Focused() != nil {
		t.Error("a tap left a card focused")
	}
}

func TestTracerouteDiagramRemovedCardsAreInert(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	graph := buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID)
	newFocused := func(t *testing.T) (*tracerouteDiagram, fyne.Canvas, *widget.PopUp, *[]string) {
		t.Helper()
		newTracerouteTestApp(t, 1)
		calls := &[]string{}
		diagram := newTracerouteDiagram(tracerouteFixtureStore(),
			func(domain.Node) { *calls = append(*calls, "activate") },
			func(fyne.Position, fyne.Size) { *calls = append(*calls, "scroll") },
		)
		diagram.SetGraph(graph)
		window := fynetest.NewTempWindow(t, widget.NewLabel(""))
		window.Resize(fyne.NewSize(900, 700))
		popup := widget.NewModalPopUp(diagram, window.Canvas())
		popup.Show()
		window.Canvas().Focus(diagram.cards[1])
		*calls = nil

		return diagram, window.Canvas(), popup, calls
	}
	press := func(target fyne.Focusable) {
		if target != nil {
			target.FocusGained()
			target.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
		}
	}

	t.Run("under another overlay", func(t *testing.T) {
		diagram, cnv, _, calls := newFocused(t)
		entry := widget.NewEntry()
		overlay := widget.NewModalPopUp(entry, cnv)
		overlay.Show()
		cnv.Focus(entry)

		diagram.SetGraph(graph)
		if cnv.Focused() != fyne.Focusable(entry) {
			t.Error("the overlay lost its focus")
		}
		overlay.Hide()
		press(cnv.Focused())
		if len(*calls) != 0 {
			t.Errorf("a removed card still reacts: %q", *calls)
		}
	})

	t.Run("while the window is not focused", func(t *testing.T) {
		diagram, cnv, _, calls := newFocused(t)
		old := diagram.cards[1]
		old.FocusLost()

		diagram.SetGraph(graph)
		if cnv.Focused() != nil {
			t.Error("a removed card is still the focused object")
		}
		press(old)
		if len(*calls) != 0 {
			t.Errorf("a removed card still reacts: %q", *calls)
		}
	})
}

func TestTracerouteNodeCardHighlight(t *testing.T) {
	newTracerouteTestApp(t, 1)
	diagram, _ := drawTraceroute(t,
		buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID), tracerouteFixtureStore(), fyne.Size{})

	for index, wantHighlight := range map[int]bool{1: true, 2: false} {
		card := diagram.cards[index]
		fill := func() color.Color { return tracerouteCardRendererOf(t, card).background.FillColor }
		idle := fill()
		card.MouseIn(nil)
		hovered := fill()
		card.FocusGained()
		focused := fill()
		border := func() color.Color { return tracerouteCardRendererOf(t, card).background.StrokeColor }
		focusedBorder := border()
		card.FocusLost()
		card.MouseOut()

		if (hovered != idle) != wantHighlight || (focused != hovered) != wantHighlight {
			t.Errorf("card %d: idle %v, hovered %v, focused %v", index, idle, hovered, focused)
		}
		if fill() != idle {
			t.Errorf("card %d stayed highlighted", index)
		}
		primary := theme.DefaultTheme().Color(theme.ColorNamePrimary, theme.VariantDark)
		if (focusedBorder == primary) != wantHighlight || border() == primary {
			t.Errorf("card %d: border %v focused, %v idle", index, focusedBorder, border())
		}
	}
}

func TestTracerouteDiagramRefreshNodesKeepsCards(t *testing.T) {
	newTracerouteTestApp(t, 1)
	store := tracerouteFixtureStore()
	diagram, renderer := drawTraceroute(t,
		buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID), store, fyne.Size{})
	cards := slices.Clone(diagram.cards)
	objects := slices.Clone(renderer.Objects())
	unstored := tracerouteCardRendererOf(t, cards[2])

	store.Upsert(domain.Node{NodeID: tracerouteFixtureKnkrID, ShortName: "knkr", LongName: "renamed"})
	store.Upsert(domain.Node{NodeID: tracerouteFixtureUnstoredID, LongName: "arrived"})
	diagram.RefreshNodes()

	if !slices.Equal(diagram.cards, cards) || !slices.Equal(renderer.Objects(), objects) {
		t.Fatal("cards were replaced")
	}
	if got := tracerouteCardRendererOf(t, cards[1]).title.Text; got != "[knkr] renamed" {
		t.Errorf("unexpected title %q", got)
	}
	if cards[2].Disabled() || unstored.title.Text != "arrived" || len(unstored.dashes) != 0 ||
		unstored.subtitle.Text != tracerouteFixtureUnstoredID {
		t.Errorf("the arrived node is not shown: %+v", cards[2].view)
	}
}

func TestTracerouteDiagramRefreshNodesSkipsUnchangedCards(t *testing.T) {
	newTracerouteTestApp(t, 1)
	store := tracerouteFixtureStore()
	diagram, _ := drawTraceroute(t,
		buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID), store, fyne.Size{})
	title := tracerouteCardRendererOf(t, diagram.cards[1]).title
	// A refresh would overwrite this.
	title.Text = "untouched"

	channel := uint32(3)
	store.Upsert(domain.Node{NodeID: tracerouteFixtureKnkrID, Channel: &channel})
	diagram.RefreshNodes()

	if title.Text != "untouched" {
		t.Errorf("the card was refreshed: %q", title.Text)
	}
}

func TestTracerouteDiagramRefreshNodesDropsRemovedNode(t *testing.T) {
	newTracerouteTestApp(t, 1)
	store := tracerouteFixtureStore()
	diagram, _ := drawTraceroute(t,
		buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID), store, fyne.Size{})
	card := diagram.cards[1]

	store.Reset()
	diagram.RefreshNodes()

	drawn := tracerouteCardRendererOf(t, card)
	if !card.Disabled() || drawn.title.Text != tracerouteFixtureKnkrID || drawn.subtitle.Visible() || len(drawn.dashes) == 0 {
		t.Errorf("the removed node is still shown: %+v", card.view)
	}
	if !slices.ContainsFunc(drawn.Objects(), func(o fyne.CanvasObject) bool { return o == drawn.dashes[0] }) {
		t.Error("the dashed outline is not among the card's objects")
	}
}

func TestTracerouteDiagramFollowsTheme(t *testing.T) {
	app := newTracerouteTestApp(t, 1)
	diagram, renderer := drawTraceroute(t,
		buildTracerouteGraph(tracerouteFixtures()[0].update, tracerouteFixtureLocalID), tracerouteFixtureStore(), fyne.Size{})

	for variant, palette := range map[fyne.ThemeVariant]traceroutePalette{
		theme.VariantLight: traceroutePaletteLight,
		theme.VariantDark:  traceroutePaletteDark,
	} {
		th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1.5}
		app.Settings().SetTheme(th)
		diagram.Refresh()

		if got := renderer.edges[0].lines[0].StrokeColor; got != palette.outbound {
			t.Errorf("variant %d: line color %v", variant, got)
		}
		relay := tracerouteCardRendererOf(t, diagram.cards[1])
		if relay.background.FillColor != palette.relayFill || relay.title.Color != th.Color(theme.ColorNameForeground, variant) {
			t.Errorf("variant %d: card colors %v, %v", variant, relay.background.FillColor, relay.title.Color)
		}
		if relay.subtitle.Color != th.Color(theme.ColorNamePlaceHolder, variant) {
			t.Errorf("variant %d: ID color %v", variant, relay.subtitle.Color)
		}
		unstored := tracerouteCardRendererOf(t, diagram.cards[2])
		if got := unstored.dashes[0].StrokeColor; got != palette.relayBorder {
			t.Errorf("variant %d: dash color %v", variant, got)
		}
		if got := renderer.edges[0].label.TextSize; got != tracerouteSmallTextSize(th.Size(theme.SizeNameText)) {
			t.Errorf("variant %d: label text size %v", variant, got)
		}
		endpoint := tracerouteCardRendererOf(t, diagram.cards[0])
		if endpoint.background.FillColor != palette.endpointFill {
			t.Errorf("variant %d: endpoint fill %v", variant, endpoint.background.FillColor)
		}
	}
}
