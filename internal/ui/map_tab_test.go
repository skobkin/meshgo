package ui

import (
	"math"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

func TestNewMapTabNilStoreShowsPlaceholder(t *testing.T) {
	tab := newMapTab(nil, nil, nil, meshapp.Paths{}, config.MapViewportConfig{}, config.MapDisplayConfig{}, theme.VariantDark, nil)
	_ = fynetest.NewTempWindow(t, tab)

	if !hasLabelText(tab, "Map is unavailable") {
		t.Fatalf("expected map unavailable placeholder")
	}
}

func TestMapTileUserAgentNamesTheRepository(t *testing.T) {
	want := "meshgo/" + meshapp.BuildVersion() + " (+https://git.skobk.in/skobkin/meshgo)"
	if got := mapTileUserAgent(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSavedMapViewport(t *testing.T) {
	for _, tc := range []struct {
		name     string
		saved    config.MapViewportConfig
		lat, lon float64
	}{
		{"coordinates", config.MapViewportConfig{Set: true, Zoom: 6, Latitude: 51.5, Longitude: -0.125}, 51.5, -0.125},
		// One tile of 64 is 5.625 degrees of longitude from the middle.
		{"old offsets", config.MapViewportConfig{Set: true, Zoom: 6, X: 5, Y: -3}, 16.636191878, 28.125},
		{"old offsets in the middle", config.MapViewportConfig{Set: true, Zoom: 6}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := savedMapViewport(tc.saved)
			center := view.Center()
			if view.Zoom != 6 || math.Abs(center.Latitude-tc.lat) > 1e-6 || math.Abs(center.Longitude-tc.lon) > 1e-6 {
				t.Fatalf("got zoom %v at %+v", view.Zoom, center)
			}
		})
	}
}

func TestMapTab_SavedViewportWinsOverLateNodes(t *testing.T) {
	saved := config.MapViewportConfig{Set: true, Zoom: 6, Latitude: 51.5, Longitude: -0.125}
	f := newMapFixture(t, mapFixtureOptions{viewport: saved})

	f.tab.setNodes([]domain.Node{testMapNode("!00000001", testMapPlace)})

	if f.tab.motion.View() != savedMapViewport(saved) {
		t.Fatalf("view %+v", f.tab.motion.View())
	}
	f.expectNotSaved()
}

func TestMapTab_FirstViewIsAtTheLocalNode(t *testing.T) {
	f := newMapFixture(t, mapFixtureOptions{})
	f.tab.localNodeID = func() string { return "!local" }
	other := mapwidgets.Coordinate{Latitude: 52.52, Longitude: 13.405}

	f.tab.setNodes([]domain.Node{testMapNode("!other", other), testMapNode("!local", testMapPlace)})

	if got, want := f.tab.motion.View(), mapwidgets.NewViewport(testMapPlace, mapDefaultZoom); got != want {
		t.Fatalf("view %+v, want %+v", got, want)
	}
	f.expectNotSaved()
}

func TestMapTab_AutoCenteringReplacesAViewSavedBefore(t *testing.T) {
	for _, moved := range []bool{true, false} {
		f := newMapFixture(t, mapFixtureOptions{})
		if moved {
			f.tab.zoomByAtCenter(1)
			f.settle()
			f.expectSaved()
		}

		f.tab.setNodes([]domain.Node{testMapNode("!00000001", testMapPlace)})

		if !moved {
			f.expectNotSaved()

			continue
		}
		got := f.expectSaved()
		if got.zoom != 1 || math.Abs(got.lat-testMapPlace.Latitude) > 1e-6 || math.Abs(got.lon-testMapPlace.Longitude) > 1e-6 {
			t.Fatalf("saved %+v", got)
		}
	}
}

func TestMapTab_CenterButtonSavesOnlyACentredView(t *testing.T) {
	f := newMapFixture(t, mapFixtureOptions{})
	f.tab.controls.recentre.Tapped(&fyne.PointEvent{})
	f.expectNotSaved()

	f = oneNodeFixture(t)
	f.tab.controls.recentre.Tapped(&fyne.PointEvent{})
	f.settle()
	f.expectSaved()
}

func TestMapTab_SavesAfterTheMovementOnly(t *testing.T) {
	f := oneNodeFixture(t)

	// A click moves nothing.
	f.tab.input.MouseDown(primaryAt(fyne.NewPos(100, 100)))
	f.tab.input.MouseUp(primaryAt(fyne.NewPos(100, 100)))
	f.expectNotSaved()

	f.clock = f.clock.Add(time.Second)
	f.tab.input.MouseDown(primaryAt(fyne.NewPos(100, 100)))
	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(40, 0)})
	f.expectNotSaved()
	f.clock = f.clock.Add(time.Second)
	f.tab.input.DragEnd()

	got := f.expectSaved()
	center := f.tab.motion.View().Center()
	if got != (savedPlace{mapDefaultZoom, center.Latitude, center.Longitude}) {
		t.Fatalf("saved %+v, shown %+v", got, center)
	}
}

func TestMapTab_ControlButtonsZoom(t *testing.T) {
	f := oneNodeFixture(t)
	f.tab.controls.zoomIn.Tapped(&fyne.PointEvent{})
	f.tab.controls.zoomIn.Tapped(&fyne.PointEvent{})
	f.tab.controls.zoomOut.Tapped(&fyne.PointEvent{})
	f.settle()

	if got := f.tab.motion.View().Zoom; got != mapDefaultZoom+1 {
		t.Fatalf("zoom %v", got)
	}
}

func TestMapTab_IdleMapRunsNoFrames(t *testing.T) {
	f := newMapFixture(t, mapFixtureOptions{
		transport: dotTiles(testMapPlace, nil),
		nodes:     []domain.Node{testMapNode("!00000001", testMapPlace)},
	})
	f.load()
	if f.frame != nil {
		t.Fatal("frames run on an idle map")
	}

	f.key(fyne.KeyLeft)
	if f.frame == nil {
		t.Fatal("expected frames during a movement")
	}
	f.load()
}

func TestMapTab_WorksWithFailingAndSilentTiles(t *testing.T) {
	for name, tc := range map[string]struct {
		failing bool
	}{"failing": {true}, "never answering": {false}} {
		t.Run(name, func(t *testing.T) {
			transport := hangingTiles()
			if tc.failing {
				transport = failingTiles()
			}
			f := newMapFixture(t, mapFixtureOptions{transport: transport, nodes: []domain.Node{testMapNode("!00000001", testMapPlace)}})
			if tc.failing {
				waitForCondition(t, func() bool {
					f.runFrame()

					return f.tab.unavailable.Visible()
				})
				if f.tab.progress.Visible() {
					t.Fatal("expected no progress next to the note")
				}
			} else if !f.tab.progress.Visible() || f.tab.unavailable.Visible() {
				t.Fatal("expected only the progress bar")
			}

			before := f.pinTip()
			f.drag(fyne.NewPos(100, 100), fyne.NewDelta(25, 15))
			assertPosition(t, f.pinTip(), before.AddXY(25, 15))
			if !f.tab.pins["!00000001"].pin.Visible() || !f.tab.controls.zoomIn.Visible() {
				t.Fatal("expected pins and controls")
			}
		})
	}
}

// refreshCounter tells whether a container above it was refreshed.
type refreshCounter struct {
	widget.BaseWidget

	count int
}

func (c *refreshCounter) Refresh() { c.count++ }

func (c *refreshCounter) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewWithoutLayout())
}

func TestMapTab_DragRefreshesNoContainer(t *testing.T) {
	f := newMapFixture(t, mapFixtureOptions{
		transport: dotTiles(testMapPlace, nil),
		nodes:     []domain.Node{testMapNode("!00000001", testMapPlace)},
		display:   config.MapDisplayConfig{ShowPrecisionCircles: true},
	})
	f.load()
	counter := &refreshCounter{}
	counter.ExtendBaseWidget(counter)
	f.tab.nodeLayer.Objects = append(f.tab.nodeLayer.Objects, counter)
	f.tab.tooltipManager.Hide(nil)
	f.tab.nodeClip.Refresh()
	if counter.count == 0 {
		t.Fatal("the counter doesn't see a refresh")
	}
	counter.count = 0
	tiles := mapTileImages(f.tab)
	if len(tiles) == 0 {
		t.Fatal("no tiles")
	}
	sizes := make(map[*canvas.Image]fyne.Size, len(tiles))
	for _, tile := range tiles {
		sizes[tile] = tile.Size()
	}

	f.drag(fyne.NewPos(100, 100), fyne.NewDelta(7, 3), fyne.NewDelta(9, 4))
	f.settle()

	if counter.count != 0 {
		t.Fatalf("a drag refreshed a container %d times", counter.count)
	}
	for _, tile := range mapTileImages(f.tab) {
		if size, ok := sizes[tile]; ok && tile.Size() != size {
			t.Fatalf("a drag resized a tile from %v to %v", size, tile.Size())
		}
	}
}

func mapTileImages(tab *mapTabWidget) []*canvas.Image {
	var images []*canvas.Image
	for _, object := range fynetest.LaidOutObjects(tab.tiles) {
		if image, ok := object.(*canvas.Image); ok {
			images = append(images, image)
		}
	}

	return images
}

func TestMapTab_HiddenTabAsksForNoTiles(t *testing.T) {
	f := newMapFixture(t, mapFixtureOptions{transport: hangingTiles()})
	_, _, shown := f.tab.store.Progress()
	if shown == 0 {
		t.Fatal("expected wanted tiles")
	}

	f.tab.Hide()
	f.window.Resize(fyne.NewSize(900, 700))
	f.tab.setNodes([]domain.Node{testMapNode("!00000001", testMapPlace)})
	if _, _, total := f.tab.store.Progress(); total != 0 {
		t.Fatalf("a hidden tab wants %d tiles", total)
	}

	f.tab.Show()
	if _, _, total := f.tab.store.Progress(); total == 0 {
		t.Fatal("expected wanted tiles after showing")
	}
	assertPosition(t, f.pinTip(), fyne.NewPos(450, 350))
}

func TestMapTab_HidingEndsAMovement(t *testing.T) {
	f := oneNodeFixture(t)
	f.tab.zoomByAtCenter(1)

	f.tab.Hide()

	if f.tab.motion.Active() || f.tab.motion.View().Zoom != mapDefaultZoom+1 {
		t.Fatalf("view %+v", f.tab.motion.View())
	}
	f.runFrame()
	if f.frame != nil {
		t.Fatal("frames go on")
	}
	f.expectSaved()
}

func TestMapTab_ResetTilesLoadsThemAgain(t *testing.T) {
	var requests atomic.Int32
	f := newMapFixture(t, mapFixtureOptions{
		transport: dotTiles(testMapPlace, &requests),
		nodes:     []domain.Node{testMapNode("!00000001", testMapPlace)},
	})
	f.load()
	before := requests.Load()
	shown := len(mapTileImages(f.tab))

	f.tab.resetTiles()
	f.load()

	if int(requests.Load()-before) < shown || len(mapTileImages(f.tab)) != shown {
		t.Fatalf("requests %d then %d, tiles %d", before, requests.Load(), len(mapTileImages(f.tab)))
	}
}

type mapStillSettings struct{ fyne.Settings }

func (mapStillSettings) ShowAnimations() bool { return false }

type mapStillApp struct{ fyne.App }

func (a mapStillApp) Settings() fyne.Settings { return mapStillSettings{a.App.Settings()} }

func TestMapTab_AnimationsTurnedOffAtRuntime(t *testing.T) {
	f := oneNodeFixture(t)
	f.tab.zoomByAtCenter(1)
	previous := fyne.CurrentApp()
	fyne.SetCurrentApp(mapStillApp{previous})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })

	// The settings listener ends the running zoom.
	f.tab.applyThemeVariant(theme.VariantDark)
	if got := f.tab.motion.View().Zoom; got != mapDefaultZoom+1 {
		t.Fatalf("zoom %v", got)
	}
	f.tab.zoomByAtCenter(1)
	if f.tab.motion.Active() || f.tab.motion.View().Zoom != mapDefaultZoom+2 {
		t.Fatalf("expected a jump, view %+v", f.tab.motion.View())
	}
}

func TestMapTab_ThemeChangeSwapsThePinArtwork(t *testing.T) {
	f := oneNodeFixture(t)
	pin := f.tab.pins["!00000001"].pin

	f.tab.applyThemeVariant(theme.VariantLight)

	if got, want := pin.Icon.Resource.Name(), mapMarkerResource(theme.VariantLight).Name(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if f.tab.pins["!00000001"].pin != pin {
		t.Fatal("the pin was replaced")
	}
}

func TestMapTab_PinsAreKeptAndFollowTheNodes(t *testing.T) {
	f := oneNodeFixture(t)
	pin := f.tab.pins["!00000001"].pin
	tip := f.pinTip()

	moved := testMapNode("!00000001", mapwidgets.Coordinate{Latitude: testMapPlace.Latitude, Longitude: testMapPlace.Longitude + 0.01})
	f.tab.setNodes([]domain.Node{moved, {NodeID: "!no-position"}})

	if f.tab.pins["!00000001"].pin != pin || f.pinTip().X <= tip.X {
		t.Fatal("expected the same pin, moved east")
	}
	if len(f.tab.pins) != 1 || f.tab.emptyNote.Visible() {
		t.Fatal("expected one pin")
	}

	f.tab.setNodes([]domain.Node{{NodeID: "!no-position"}})

	if len(f.tab.pins) != 0 || !f.tab.emptyNote.Visible() || len(f.tab.nodeLayer.Objects) != 1 {
		t.Fatalf("pins %d, objects %d", len(f.tab.pins), len(f.tab.nodeLayer.Objects))
	}
}

func TestMapTab_PrecisionCircles(t *testing.T) {
	bits := uint32(15)
	node := testMapNode("!00000001", testMapPlace)
	node.PositionPrecisionBits = &bits
	f := newMapFixture(t, mapFixtureOptions{nodes: []domain.Node{node}})
	circle, pin := f.tab.pins["!00000001"].circle, f.tab.pins["!00000001"].pin

	if circle.Visible() {
		t.Fatal("expected no circle when disabled")
	}
	f.tab.applyMapDisplayConfig(config.MapDisplayConfig{ShowPrecisionCircles: true})
	radius, _ := precisionBitsToRadiusMeters(bits)
	want := 2 * radius / f.tab.motion.View().MetersPerPixel(testMapPlace.Latitude, 256)
	if !circle.Visible() || math.Abs(float64(circle.Size().Width)-want) > 0.01 {
		t.Fatalf("circle %t %v, want %v", circle.Visible(), circle.Size(), want)
	}
	assertPosition(t, circle.Position().AddXY(circle.Size().Width/2, circle.Size().Height/2), f.pinTip())

	f.tab.applyMapDisplayConfig(config.MapDisplayConfig{ShowPrecisionCircles: true, ShowPrecisionCirclesOnlyOnHover: true})
	if circle.Visible() {
		t.Fatal("expected no circle before hover")
	}
	tip := f.pinTip()
	pin.MouseIn(nil)
	if !circle.Visible() {
		t.Fatal("expected a circle on hover")
	}
	assertPosition(t, f.pinTip(), tip)
	pin.MouseOut()
	if circle.Visible() {
		t.Fatal("expected no circle after hover")
	}
}

func TestMapScaleLength(t *testing.T) {
	for _, tc := range []struct {
		metersPerPixel float64
		want           float64
		text           string
	}{
		{0.3, 20, "20 m"},
		{4.9, 200, "200 m"},
		{5, 500, "500 m"},
		{23, 2000, "2 km"},
		{156000, 10_000_000, "10000 km"},
	} {
		got := mapScaleLength(tc.metersPerPixel)
		if got != tc.want || mapScaleText(got) != tc.text {
			t.Errorf("%v m per pixel: got %v %q", tc.metersPerPixel, got, mapScaleText(got))
		}
	}
}

func TestMapTab_FirstPositionWaitsForTheMovementToEnd(t *testing.T) {
	nodes := []domain.Node{testMapNode("!00000001", testMapPlace)}
	want := func(f *mapFixture, zoom float64) {
		t.Helper()
		if got := f.tab.motion.View(); got != mapwidgets.NewViewport(testMapPlace, zoom) {
			t.Fatalf("view %+v", got)
		}
	}

	f := newMapFixture(t, mapFixtureOptions{})
	f.tab.input.MouseDown(primaryAt(fyne.NewPos(100, 100)))
	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(30, 0)})
	dragged := f.tab.motion.View()
	f.tab.setNodes(nodes)
	if f.tab.motion.View() != dragged {
		t.Fatal("the map was taken during a drag")
	}
	f.clock = f.clock.Add(time.Second)
	f.tab.input.DragEnd()
	want(f, mapDefaultZoom)
	f.expectSaved()

	f = newMapFixture(t, mapFixtureOptions{})
	f.tab.zoomByAtCenter(1)
	f.tab.setNodes(nodes)
	if !f.tab.motion.Active() || f.tab.autoCentered {
		t.Fatal("the animation was cut off")
	}
	f.settle()
	want(f, 1)
}
