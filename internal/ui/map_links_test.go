package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	linkA = "!00000001"
	linkB = "!00000002"
	linkC = "!00000003"
)

func linkPlace(east, north float64) mapwidgets.Coordinate {
	return mapwidgets.Coordinate{
		Latitude: testMapPlace.Latitude + north, Longitude: testMapPlace.Longitude + east,
	}
}

func observeLink(store *domain.NodeLinkStore, from, to string, snr ...float64) {
	now := time.Now()
	link := domain.NodeLink{From: from, To: to, Source: domain.NodeLinkTraceroute, HeardAt: now}
	if len(snr) > 0 {
		link.SNR, link.SNRAt = &snr[0], now
	}
	store.Observe(link, now)
}

// linksFixture shows three nodes with the links A-B and B-C.
func linksFixture(t *testing.T, mode config.MapConnections) (*mapFixture, *domain.NodeLinkStore, *activityTimers) {
	t.Helper()
	f := newMapFixture(t, mapFixtureOptions{
		viewport: config.MapViewportConfig{
			Set: true, Zoom: 14, Latitude: testMapPlace.Latitude, Longitude: testMapPlace.Longitude,
		},
		nodes: []domain.Node{
			testMapNode(linkA, testMapPlace),
			testMapNode(linkB, linkPlace(0.02, 0)),
			testMapNode(linkC, linkPlace(0.02, 0.01)),
		},
	})
	timers := &activityTimers{f: f}
	f.tab.links.after = timers.after
	f.tab.setMapLayers(config.MapLayersConfig{Connections: mode}, nil)
	store := domain.NewNodeLinkStore()
	observeLink(store, linkA, linkB, 5)
	observeLink(store, linkB, linkC, -20)
	f.tab.setNodeLinks(store)

	return f, store, timers
}

// drawnLinks are the pairs of the visible lines, as "a-b".
func (f *mapFixture) drawnLinks() []string {
	var out []string
	for _, link := range f.tab.links.drawn {
		if link.line.Visible() {
			out = append(out, link.a.node.NodeID[8:]+"-"+link.b.node.NodeID[8:])
		}
	}
	slices.Sort(out)
	if got := len(f.tab.links.layer.Objects); got != len(f.tab.links.drawn) {
		f.t.Fatalf("%d lines in the layer, %d drawn", got, len(f.tab.links.drawn))
	}

	return out
}

func (f *mapFixture) expectLinks(want ...string) {
	f.t.Helper()
	if got := f.drawnLinks(); !slices.Equal(got, want) {
		f.t.Fatalf("drawn %v, want %v", got, want)
	}
}

func (f *mapFixture) linkLine(a, b string) *canvas.Line {
	f.t.Helper()
	for _, link := range f.tab.links.drawn {
		if link.a.node.NodeID == a && link.b.node.NodeID == b {
			return link.line
		}
	}
	f.t.Fatalf("no line %s-%s", a, b)

	return nil
}

func TestMapLinks_ModeDecidesWhatIsDrawn(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsOff)
	f.expectLinks()

	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Connections = config.MapConnectionsAll })
	f.expectLinks("1-2", "2-3")

	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Connections = config.MapConnectionsSelected })
	f.expectLinks()

	f.tab.selectNode(linkA)
	f.expectLinks("1-2")

	f.tab.selectNode(linkB)
	f.expectLinks("1-2", "2-3")

	f.tab.closePopup()
	f.expectLinks()
}

func TestMapLinks_ColorAndWidthTellTheSignal(t *testing.T) {
	f, store, _ := linksFixture(t, config.MapConnectionsAll)
	observeLink(store, linkA, linkC, -10)
	f.tab.readLinks()
	good, fair, poor := f.linkLine(linkA, linkB), f.linkLine(linkA, linkC), f.linkLine(linkB, linkC)
	if good.StrokeColor != mapLinkGood.color || fair.StrokeColor != mapLinkFair.color ||
		poor.StrokeColor != mapLinkPoor.color {
		t.Fatalf("colors %v %v %v", good.StrokeColor, fair.StrokeColor, poor.StrokeColor)
	}
	if !(good.StrokeWidth > fair.StrokeWidth && fair.StrokeWidth > poor.StrokeWidth) {
		t.Fatalf("widths %v %v %v", good.StrokeWidth, fair.StrokeWidth, poor.StrokeWidth)
	}

	// The weaker direction counts.
	observeLink(store, linkB, linkA, -20)
	f.tab.readLinks()
	if line := f.linkLine(linkA, linkB); line.StrokeColor != mapLinkPoor.color {
		t.Fatalf("color %v", line.StrokeColor)
	}

	unknown := domain.NewNodeLinkStore()
	observeLink(unknown, linkA, linkB)
	f.tab.setNodeLinks(unknown)
	if line := f.linkLine(linkA, linkB); line.StrokeColor != mapLinkUnknown.color {
		t.Fatalf("color %v", line.StrokeColor)
	}
}

// The widths are those of the legend, so the others step back instead.
func TestMapLinks_SelectedNodesLinesStandOutInAll(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsAll)

	f.tab.selectNode(linkC)

	selected, other := f.linkLine(linkB, linkC), f.linkLine(linkA, linkB)
	if selected.StrokeWidth != mapLinkPoor.width || selected.StrokeColor != mapLinkPoor.color {
		t.Fatalf("selected line %v %v", selected.StrokeWidth, selected.StrokeColor)
	}
	faded := mapLinkGood.color
	faded.A = mapLinkFadedAlpha
	if other.StrokeWidth != mapLinkGood.width || other.StrokeColor != faded {
		t.Fatalf("other line %v %v", other.StrokeWidth, other.StrokeColor)
	}

	// Nothing steps back for a node without lines.
	f.tab.setNodes([]domain.Node{
		testMapNode(linkA, testMapPlace), testMapNode(linkB, linkPlace(0.02, 0)),
		testMapNode(linkC, linkPlace(0.02, 0.01)), testMapNode("!00000004", linkPlace(0, 0.01)),
	})
	f.tab.selectNode("!00000004")
	if got := f.linkLine(linkA, linkB).StrokeColor; got != mapLinkGood.color {
		t.Fatalf("color %v", got)
	}
}

func TestMapLinks_HoveredNodeAfterADelay(t *testing.T) {
	f, _, timers := linksFixture(t, config.MapConnectionsSelected)

	f.tab.handleMarkerHoverChanged(linkA, true)
	timers.advance(mapLinkHoverDelay - time.Millisecond)
	f.expectLinks()
	timers.advance(time.Millisecond)
	f.expectLinks("1-2")

	f.tab.handleMarkerHoverChanged(linkA, false)
	f.expectLinks()

	// A pointer which only crosses a pin draws nothing.
	f.tab.handleMarkerHoverChanged(linkA, true)
	f.tab.handleMarkerHoverChanged(linkA, false)
	timers.advance(time.Second)
	f.expectLinks()
	if n := timers.running(); n != 0 {
		t.Fatalf("%d timers left", n)
	}

	// The selected node wins.
	f.tab.selectNode(linkC)
	f.tab.handleMarkerHoverChanged(linkA, true)
	timers.advance(time.Second)
	f.expectLinks("2-3")
}

func TestMapLinks_NoLineWithoutAPinOrALength(t *testing.T) {
	f, store, _ := linksFixture(t, config.MapConnectionsAll)
	// A node which the map doesn't have.
	observeLink(store, linkA, "!00000009", 5)
	f.tab.readLinks()
	f.expectLinks("1-2", "2-3")

	// A pin which is hidden by its age.
	old := testMapNode(linkC, linkPlace(0.02, 0.01))
	old.PositionUpdatedAt = f.clock.Add(-mapHideAge - time.Hour)
	nodes := []domain.Node{testMapNode(linkA, testMapPlace), testMapNode(linkB, linkPlace(0.02, 0)), old}
	f.tab.setNodes(nodes)
	f.expectLinks("1-2")

	// Two nodes at one place.
	f.tab.setNodes([]domain.Node{testMapNode(linkA, testMapPlace), testMapNode(linkB, testMapPlace)})
	f.expectLinks()

	f.tab.setNodes(nil)
	f.expectLinks()
}

func TestMapLinks_NodesWhichMoveApartGetALine(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsAll)
	f.tab.setNodes([]domain.Node{testMapNode(linkA, testMapPlace), testMapNode(linkB, testMapPlace)})
	f.expectLinks()
	if f.tab.links.legend.Visible() {
		t.Fatal("legend without a line")
	}

	f.tab.setNodes([]domain.Node{testMapNode(linkA, testMapPlace), testMapNode(linkB, linkPlace(0.02, 0))})

	f.expectLinks("1-2")
	if !f.tab.links.legend.Visible() {
		t.Fatal("expected the legend")
	}
}

// A new node there has the coordinate which a pin starts with.
func TestMapLinks_NewNodeAtTheZeroCoordinate(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsAll)
	other := testMapNode(linkB, mapwidgets.Coordinate{Latitude: 0.02})
	f.tab.setNodes([]domain.Node{other})
	if f.tab.links.legend.Visible() {
		t.Fatal("legend without a line")
	}

	f.tab.setNodes([]domain.Node{testMapNode(linkA, mapwidgets.Coordinate{}), other})

	// The line itself is out of view.
	if !f.tab.links.legend.Visible() {
		t.Fatal("expected a line")
	}
}

// dropPin has to forget the delayed hover too.
func TestMapLinks_HoverOfAPinWhichCameBack(t *testing.T) {
	f, _, timers := linksFixture(t, config.MapConnectionsSelected)
	nodes := []domain.Node{testMapNode(linkA, testMapPlace), testMapNode(linkB, linkPlace(0.02, 0))}
	f.tab.handleMarkerHoverChanged(linkA, true)
	timers.advance(time.Second)
	f.expectLinks("1-2")

	f.tab.setNodes(nodes[1:])
	f.expectLinks()
	f.tab.setNodes(nodes)
	f.tab.handleMarkerHoverChanged(linkA, true)
	timers.advance(time.Second)

	f.expectLinks("1-2")
}

func TestMapLinks_FollowTheMapAndKeepTheirObjects(t *testing.T) {
	f, store, _ := linksFixture(t, config.MapConnectionsAll)
	line := f.linkLine(linkA, linkB)
	before := line.Position1

	f.drag(fyne.NewPos(100, 100), fyne.Delta{DX: 30, DY: 20})
	f.settle()

	if got := line.Position1.Subtract(before); got != fyne.NewPos(30, 20) {
		t.Fatalf("moved by %v", got)
	}
	observeLink(store, linkA, linkC, 5)
	f.tab.readLinks()
	first := slices.Clone(f.tab.links.layer.Objects)
	f.tab.readLinks()
	if !slices.Equal(first, f.tab.links.layer.Objects) {
		t.Fatal("the lines were made anew")
	}
}

func TestMapLinks_ClippedToTheView(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsAll)
	f.tab.setNodes([]domain.Node{testMapNode(linkA, testMapPlace), testMapNode(linkB, linkPlace(5, 0))})

	line := f.linkLine(linkA, linkB)
	if !line.Visible() || max(line.Position1.X, line.Position2.X) > f.tab.Size().Width {
		t.Fatalf("line %v-%v", line.Position1, line.Position2)
	}
}

func TestMapLinks_DrawsTheNewestOnly(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsAll)
	var nodes []domain.Node
	store := domain.NewNodeLinkStore()
	for i := range mapLinkLimit + 20 {
		id := fmt.Sprintf("!%08x", i+100)
		nodes = append(nodes, testMapNode(id, linkPlace(0.00001*float64(i+1), 0.001)))
		observeLink(store, id, linkA, 1)
	}
	f.tab.setNodes(append(nodes, testMapNode(linkA, testMapPlace)))

	f.tab.setNodeLinks(store)

	if got := len(f.tab.links.drawn); got != mapLinkLimit {
		t.Fatalf("drawn %d", got)
	}
}

func TestMapLinks_AreBelowRingsAndPins(t *testing.T) {
	f, _, _ := linksFixture(t, config.MapConnectionsAll)
	objects := f.tab.nodeLayer.Objects
	lines := slices.Index(objects, fyne.CanvasObject(f.tab.links.layer))
	rings := slices.Index(objects, fyne.CanvasObject(f.tab.activity.under))
	circle := slices.Index(objects, fyne.CanvasObject(f.tab.pins[linkC].circle))
	pin := slices.Index(objects, fyne.CanvasObject(f.tab.pins[linkA].pin))
	if circle < 0 || lines < circle || rings < lines || pin < rings {
		t.Fatalf("circle %d, lines %d, rings %d, pin %d", circle, lines, rings, pin)
	}
}

func TestMapLinks_ArriveFromTheStore(t *testing.T) {
	f, store, _ := linksFixture(t, config.MapConnectionsAll)

	observeLink(store, linkA, linkC, 5)

	deadline := time.Now().Add(5 * time.Second)
	for len(f.tab.links.drawn) != 3 {
		if time.Now().After(deadline) {
			t.Fatalf("drawn %v", f.drawnLinks())
		}
		time.Sleep(time.Millisecond)
		f.runFrame()
	}
}

func TestMapLinks_Legend(t *testing.T) {
	f, _, timers := linksFixture(t, config.MapConnectionsSelected)
	legend := f.tab.links.legend
	expect := func(want bool, when string) {
		t.Helper()
		if legend.Visible() != want {
			t.Fatalf("legend visible %v %s", legend.Visible(), when)
		}
	}
	expect(false, "without a line")
	f.tab.handleMarkerHoverChanged(linkA, true)
	timers.advance(time.Second)
	expect(true, "with the hovered node's line")
	f.tab.handleMarkerHoverChanged(linkA, false)
	expect(false, "after the hover")
	f.tab.selectNode(linkA)
	expect(true, "with the selected node's line")
	if bottom := legend.Position().Y + legend.Size().Height; bottom > f.tab.scaleBar.Position().Y {
		t.Fatalf("the legend ends at %v, over the scale bar at %v", bottom, f.tab.scaleBar.Position().Y)
	}
	// A line out of view counts, or the legend would flicker while the map moves.
	f.drag(fyne.NewPos(100, 100), fyne.Delta{DX: 3000})
	f.settle()
	expect(true, "with the line out of view")
	f.tab.closePopup()
	expect(false, "without a selection")

	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Connections = config.MapConnectionsAll })
	expect(true, "with all lines")
	f.window.Resize(fyne.NewSize(mapLegendMinWidth-1, 600))
	expect(false, "in a narrow window")
	f.window.Resize(fyne.NewSize(800, mapLegendMinHeight-1))
	expect(false, "in a low window")
	f.window.Resize(fyne.NewSize(800, 600))
	expect(true, "in a large window again")
	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Connections = config.MapConnectionsOff })
	expect(false, "while switched off")
}

func TestMapLayers_ConnectionsAreMarkedAndExplained(t *testing.T) {
	f, _ := layersFixture(t, config.MapLayersConfig{})
	p := f.openMapLayers()

	marks := marksIn(p.content)
	if len(marks) != 1 || marks[0].feature.status != experimentalConnections.status {
		t.Fatalf("marks %v", marks)
	}
	var text string
	walkCanvasObjects(p.content, func(object fyne.CanvasObject) bool {
		if note, ok := object.(*themedText); ok {
			text += note.Text + " "
		}

		return false
	})
	for _, want := range []string{"Neighbor Info", "traceroutes"} {
		if !strings.Contains(text, want) {
			t.Fatalf("no %q in %q", want, text)
		}
	}
}

func TestMapLayers_EscapeOnTheMarkClosesThePanel(t *testing.T) {
	f, _ := layersFixture(t, config.Default().UI.MapLayers)
	p := f.openMapLayers()
	mark := marksIn(p.content)[0]
	f.window.Canvas().Focus(mark)

	mark.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})

	f.expectNoPanel()
}
