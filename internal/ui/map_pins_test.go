package ui

import (
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/software"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

var testMapNow = time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

// agedMapNode is a node which was heard, with its position, that long ago.
func agedMapNode(id string, age time.Duration) domain.Node {
	node := testMapNode(id, testMapPlace)
	node.LastHeardAt = testMapNow.Add(-age)

	return node
}

func newPinFixture(t *testing.T, options mapFixtureOptions, nodes ...domain.Node) *mapFixture {
	t.Helper()
	f := newMapFixture(t, options)
	f.clock = testMapNow
	f.tab.setNodes(nodes)

	return f
}

func pinIconName(role string, colors mapPinColors) string {
	name := resources.MapMarkerIcon(resources.MapMarkerShapeForRole(role), colors.fill, colors.border).Name()

	return name
}

func TestMapPinColorsFor(t *testing.T) {
	for _, tc := range []struct {
		name  string
		heard time.Time
		own   bool
		want  mapPinColors
	}{
		{"just now", testMapNow, false, mapPinFresh},
		{"future", testMapNow.Add(time.Hour), false, mapPinFresh},
		{"under two hours", testMapNow.Add(-2*time.Hour + time.Second), false, mapPinFresh},
		{"two hours", testMapNow.Add(-2 * time.Hour), false, mapPinStale},
		{"a week", testMapNow.Add(-7 * 24 * time.Hour), false, mapPinStale},
		{"over a week", testMapNow.Add(-7*24*time.Hour - time.Second), false, mapPinOld},
		{"unknown", time.Time{}, false, mapPinOld},
		{"own", time.Time{}, true, mapPinOwn},
	} {
		if got := mapPinColorsFor(tc.heard, testMapNow, tc.own); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestMapTab_PinsShowRoleAndAge(t *testing.T) {
	router := agedMapNode("!router", time.Minute)
	router.Role = "ROUTER"
	f := newPinFixture(t, mapFixtureOptions{}, router, agedMapNode("!stale", 3*time.Hour))

	for id, want := range map[string]string{
		"!router": pinIconName("ROUTER", mapPinFresh),
		"!stale":  pinIconName("", mapPinStale),
	} {
		if got := f.tab.pins[id].pin.Icon.Resource.Name(); got != want {
			t.Errorf("%s: got %s, want %s", id, got, want)
		}
	}
}

// The artwork's tip is at (15, 36) of 30 by 42, and it has to be on the place.
func TestMapTab_PinTipIsAtThePlaceInEveryState(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!00000001", time.Minute))
	pin := f.tab.pins["!00000001"].pin
	tip := f.pinTip()
	check := func(state string, width float32) {
		t.Helper()
		icon := pin.Icon
		artworkTip := pin.Position().Add(icon.Position()).
			AddXY(icon.Size().Width*15/30, icon.Size().Height*36/42)
		assertPosition(t, artworkTip, tip)
		if got := pin.Size().Width; got < width-0.01 || got > width+0.01 {
			t.Errorf("%s: width %v, want %v", state, got, width)
		}
	}

	check("resting", mapwidgets.MapMarkerWidth)
	pin.MouseIn(nil)
	check("hovered", mapwidgets.MapMarkerWidth*mapwidgets.MapMarkerHoverScale)
	pin.MouseOut()
	f.tab.setSelection(nodeSelection("!00000001"))
	check("selected", mapwidgets.MapMarkerWidth*mapwidgets.MapMarkerSelectedScale)
}

func TestMapTab_HoverAndSelectionReuseTheImages(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!00000001", time.Minute))
	pin := f.tab.pins["!00000001"].pin
	resting := pin.Icon
	pin.MouseIn(nil)
	hovered := pin.Icon
	pin.MouseOut()
	if pin.Icon != resting || hovered == resting || hovered.Resource.Name() == resting.Resource.Name() {
		t.Fatal("expected one image for each state")
	}
	pin.MouseIn(nil)
	if pin.Icon != hovered {
		t.Fatal("the hovered image was made again")
	}
}

func TestMapTab_PinsAgeWithoutPackets(t *testing.T) {
	var tick func()
	var stopped int
	previous := startMapAgeTimer
	startMapAgeTimer = func(wait time.Duration, done func()) func() {
		if wait != time.Minute {
			t.Errorf("wait %v", wait)
		}
		tick = done

		return func() { stopped++ }
	}
	t.Cleanup(func() { startMapAgeTimer = previous })
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!young", time.Hour), agedMapNode("!other", 3*time.Hour))
	young, other := f.tab.pins["!young"].pin, f.tab.pins["!other"].pin
	otherImage := other.Icon

	f.clock = f.clock.Add(2 * time.Hour)
	tick()

	if got := young.Icon.Resource.Name(); got != pinIconName("", mapPinStale) {
		t.Fatalf("got %s", got)
	}
	if other.Icon != otherImage {
		t.Fatal("a pin with the same look was changed")
	}

	stale := tick
	f.tab.Hide()
	if stopped != 1 {
		t.Fatalf("stopped %d times", stopped)
	}
	tick = nil
	stale()
	if tick != nil {
		t.Fatal("a stopped timer started again")
	}

	f.clock = f.clock.Add(8 * 24 * time.Hour)
	f.tab.Show()
	if tick == nil || young.Icon.Resource.Name() != pinIconName("", mapPinOld) {
		t.Fatal("expected aged pins and a timer after showing")
	}
	f.tab.close()
	if stopped != 2 {
		t.Fatalf("stopped %d times", stopped)
	}
}

func TestMapTab_OwnNodeIsFollowed(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!a", time.Minute), agedMapNode("!b", 30*24*time.Hour))
	localID := ""
	f.tab.localNodeID = func() string { return localID }
	if f.tab.pins["!b"].pin.Visible() {
		t.Fatal("expected the old node to be hidden")
	}

	localID = "!b"
	f.tab.setNodes(f.tab.nodes)

	own := f.tab.pins["!b"]
	if !own.pin.Visible() || own.pin.Icon.Resource.Name() != pinIconName("", mapPinOwn) {
		t.Fatal("expected the own node's pin")
	}
	if got := f.tab.nodeLayer.Objects; got[len(got)-1] != fyne.CanvasObject(own.pin) {
		t.Fatal("expected the own pin on top")
	}

	localID = "!a"
	f.tab.setNodes(f.tab.nodes)
	if own.pin.Visible() {
		t.Fatal("expected the old node to be hidden again")
	}
}

func TestMapTab_DrawingOrder(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{},
		agedMapNode("!new", time.Minute), agedMapNode("!older", time.Hour),
		agedMapNode("!own", 3*time.Hour), agedMapNode("!selected", 5*time.Hour))
	f.tab.localNodeID = func() string { return "!own" }
	f.tab.setNodes(f.tab.nodes)
	f.tab.setSelection(nodeSelection("!selected"))
	order := func() []string {
		var ids []string
		for _, object := range f.tab.nodeLayer.Objects {
			for id, node := range f.tab.pins {
				if object == fyne.CanvasObject(node.pin) {
					ids = append(ids, id)
				}
			}
		}

		return ids
	}

	if got, want := order(), []string{"!older", "!new", "!own", "!selected"}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	f.tab.pins["!older"].pin.MouseIn(nil)
	if got, want := order(), []string{"!new", "!older", "!own", "!selected"}; !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
	// All circles stay below all pins.
	circles := f.tab.nodeLayer.Objects[1 : 1+len(f.tab.pins)]
	for _, node := range f.tab.pins {
		if !slices.Contains(circles, fyne.CanvasObject(node.circle)) {
			t.Fatal("a circle is above a pin")
		}
	}
}

func TestMapTab_Selection(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!a", time.Minute), agedMapNode("!old", 30*24*time.Hour))
	var told []string
	f.tab.onNodeSelected = func(id string) { told = append(told, id) }

	if _, _, ok := f.tab.itemRect(nodeSelection("!old")); ok {
		t.Fatal("a hidden node is not on the map")
	}
	if _, _, ok := f.tab.itemRect(nodeSelection("!unknown")); ok {
		t.Fatal("an unknown node is not on the map")
	}

	f.tab.setSelection(nodeSelection("!old"))
	position, size, ok := f.tab.itemRect(nodeSelection("!old"))
	pin := f.tab.pins["!old"].pin
	if !ok || !pin.Visible() || position != pin.Position() || size != pin.Size() ||
		size.Height <= mapwidgets.MapMarkerHeight {
		t.Fatalf("rect %v %v %t", position, size, ok)
	}
	f.tab.setSelection(nodeSelection(""))
	if pin.Visible() || pin.Size().Height != mapwidgets.MapMarkerHeight || f.tab.selected != (mapSelection{}) {
		t.Fatal("expected the old pin to be hidden again")
	}
	if len(told) != 0 {
		t.Fatalf("told %v", told)
	}

	f.tab.pins["!a"].pin.Tapped(nil)
	f.tab.setNodes([]domain.Node{agedMapNode("!old", time.Minute)})
	if f.tab.selected != (mapSelection{}) || !slices.Equal(told, []string{"!a", ""}) {
		t.Fatalf("selected %q, told %q", f.tab.selected.id, told)
	}
}

func TestMapTab_RightClickAsksForTheMenu(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!a", time.Minute))
	var id string
	var at fyne.Position
	f.tab.onPinMenu = func(nodeID string, position fyne.Position) { id, at = nodeID, position }

	f.tab.pins["!a"].pin.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(12, 34)})

	if id != "!a" || at != fyne.NewPos(12, 34) {
		t.Fatalf("menu of %q at %v", id, at)
	}
	if len(f.tab.tooltipLayer.Objects) != 0 {
		t.Fatal("expected no tooltip")
	}
}

func TestMapTab_ShortNames(t *testing.T) {
	named := func(id, name string) domain.Node {
		node := agedMapNode(id, time.Minute)
		node.ShortName = name

		return node
	}
	f := newPinFixture(t, mapFixtureOptions{},
		named("!a", "AAAA"), named("!own", "OWN"), named("!blank", "  "))
	f.tab.localNodeID = func() string { return "!own" }
	f.tab.setNodes(f.tab.nodes)
	shown := func(id string) bool {
		label := f.tab.pins[id].label

		return label != nil && label.text.Visible() && label.face.Visible()
	}
	zoomTo := func(level float64) {
		f.tab.zoomByAtCenter(level - f.tab.motion.View().Zoom)
		f.settle()
	}

	zoomTo(12)
	if shown("!a") || !shown("!own") || shown("!blank") {
		t.Fatal("zoom 12: expected the own name only")
	}
	f.tab.setSelection(nodeSelection("!a"))
	if !shown("!a") {
		t.Fatal("expected the selected name")
	}
	f.tab.setSelection(nodeSelection(""))
	zoomTo(13)
	if !shown("!a") || shown("!blank") {
		t.Fatal("zoom 13: expected the names")
	}
	label := f.tab.pins["!a"].label
	pin := f.tab.pins["!a"].pin
	if below := pin.Position().Y + pin.Size().Height; label.face.Position().Y < below {
		t.Fatalf("name at %v, tip at %v", label.face.Position().Y, below)
	}
	text := label.text
	f.tab.setNodes([]domain.Node{named("!a", "BB"), named("!own", "OWN")})
	if f.tab.pins["!a"].label.text != text || text.Text != "BB" {
		t.Fatal("expected the same text object with the new name")
	}

	// Out of the view there is nothing to draw.
	f.tab.panBy(5000, 0)
	f.settle()
	if shown("!a") {
		t.Fatal("expected no name outside the view")
	}
}

func TestMapTab_NameColorsFollowTheTheme(t *testing.T) {
	node := agedMapNode("!a", time.Minute)
	node.ShortName = "AAAA"
	f := newPinFixture(t, mapFixtureOptions{}, node)
	// The test theme looks the same in both variants.
	fynetest.ApplyTheme(t, theme.DefaultTheme())
	label := f.tab.pins["!a"].label
	dark := toNRGBA(label.face.FillColor)

	f.tab.applyThemeVariant(theme.VariantLight)

	if toNRGBA(label.face.FillColor) == dark || f.tab.pins["!a"].label != label {
		t.Fatal("expected the same label in new colors")
	}
}

func TestMapTab_SelectedNodeHasItsCircle(t *testing.T) {
	bits := uint32(15)
	node := agedMapNode("!a", time.Minute)
	node.PositionPrecisionBits = &bits
	f := newPinFixture(t, mapFixtureOptions{display: config.MapDisplayConfig{
		ShowPrecisionCircles: true, ShowPrecisionCirclesOnlyOnHover: true,
	}}, node)
	circle := f.tab.pins["!a"].circle

	f.tab.setSelection(nodeSelection("!a"))
	if !circle.Visible() {
		t.Fatal("expected the selected node's circle")
	}
	f.tab.applyMapDisplayConfig(config.MapDisplayConfig{})
	if circle.Visible() {
		t.Fatal("expected no circle when disabled")
	}
}

func TestMapTab_OldPositionsAreHidden(t *testing.T) {
	north := mapwidgets.Coordinate{Latitude: 52.52, Longitude: 13.405}
	old := agedMapNode("!old", 15*24*time.Hour)
	old.Latitude, old.Longitude = &north.Latitude, &north.Longitude
	unknown := testMapNode("!unknown", testMapPlace)

	f := newMapFixture(t, mapFixtureOptions{})
	f.clock = testMapNow
	f.tab.setNodes([]domain.Node{old, unknown, agedMapNode("!recent", 13*24*time.Hour)})

	if f.tab.pins["!old"].pin.Visible() || !f.tab.pins["!unknown"].pin.Visible() ||
		!f.tab.pins["!recent"].pin.Visible() || f.tab.emptyNote.Visible() {
		t.Fatal("expected only the old node to be hidden")
	}
	if got, want := f.tab.motion.View(), mapwidgets.NewViewport(testMapPlace, mapDefaultZoom); got != want {
		t.Fatalf("view %+v, want %+v", got, want)
	}

	f.tab.setNodes([]domain.Node{old})
	if !f.tab.emptyNote.Visible() || f.tab.emptyNote.text != mapNoRecentPositionsText {
		t.Fatalf("note %q", f.tab.emptyNote.text)
	}
	// With nothing else to show, centering goes to the hidden ones.
	f.tab.recenter()
	f.settle()
	if got := f.tab.motion.View().Center(); got.Latitude < 52 {
		t.Fatalf("center %+v", got)
	}

	f.tab.setNodes([]domain.Node{{NodeID: "!nowhere"}})
	if !f.tab.emptyNote.Visible() || f.tab.emptyNote.text != mapNoPositionsText {
		t.Fatalf("note %q", f.tab.emptyNote.text)
	}
}

// The test driver always finds a canvas, unlike the real ones.
type mapNoCanvasApp struct{ fyne.App }

func (a mapNoCanvasApp) Driver() fyne.Driver { return mapNoCanvasDriver{a.App.Driver()} }

type mapNoCanvasDriver struct{ fyne.Driver }

func (mapNoCanvasDriver) CanvasForObject(fyne.CanvasObject) fyne.Canvas { return nil }

// Some drivers only repaint after a change of the display scale, and Fyne asks
// for the tab's smallest size before that.
func TestMapTab_PinsAreRenderedAgainForANewScale(t *testing.T) {
	f := newPinFixture(t, mapFixtureOptions{}, agedMapNode("!a", time.Minute))
	testCanvas, ok := f.window.Canvas().(software.WindowlessCanvas)
	if !ok {
		t.Fatalf("test canvas has no scale: %T", f.window.Canvas())
	}
	renderer := fynetest.WidgetRenderer(f.tab)
	pin := f.tab.pins["!a"].pin
	testCanvas.SetScale(1)
	renderer.MinSize()
	before := pin.Icon.Image
	width := before.Bounds().Dx()
	renderer.MinSize()
	if pin.Icon.Image != before {
		t.Fatal("rendered again without a new scale")
	}

	testCanvas.SetScale(3)
	renderer.MinSize()
	if got := pin.Icon.Image.Bounds().Dx(); got < 2*width {
		t.Fatalf("%d pixels wide, %d before", got, width)
	}

	previous := fyne.CurrentApp()
	fyne.SetCurrentApp(mapNoCanvasApp{previous})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })
	renderer.MinSize()
	if f.tab.pinPixels != 0 {
		t.Fatal("expected the scale to be forgotten without a canvas")
	}
}
