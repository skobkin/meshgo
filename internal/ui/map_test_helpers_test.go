package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

// No test of the package may reach a real tile server.
func init() {
	mapTileTransport = hangingTiles()
	// And none may leave a timer behind.
	startMapAgeTimer = func(time.Duration, func()) func() { return func() {} }
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

// hangingTiles never answers.
func hangingTiles() http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()

		return nil, req.Context().Err()
	})
}

func failingTiles() http.RoundTripper {
	return roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("no network")
	})
}

// dotTiles serves white tiles with a red dot at the place, and counts them.
func dotTiles(place mapwidgets.Coordinate, requests *atomic.Int32) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var zoom, x, y int
		if _, err := fmt.Sscanf(req.URL.Path, "/%d/%d/%d.png", &zoom, &x, &y); err != nil {
			return nil, fmt.Errorf("parse tile path %q: %w", req.URL.Path, err)
		}
		if requests != nil {
			requests.Add(1)
		}
		const size = 256
		tile := image.NewRGBA(image.Rect(0, 0, size, size))
		draw.Draw(tile, tile.Bounds(), image.White, image.Point{}, draw.Src)
		worldX, worldY := mapwidgets.WorldPoint(place)
		count := float64(int(1) << zoom)
		dotX := int(math.Round((worldX*count - float64(x)) * size))
		dotY := int(math.Round((worldY*count - float64(y)) * size))
		dot := image.Rect(dotX-4, dotY-4, dotX+4, dotY+4)
		draw.Draw(tile, dot, image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)

		var body bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := encoder.Encode(&body, tile); err != nil {
			return nil, fmt.Errorf("encode tile: %w", err)
		}

		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(&body), Request: req}, nil
	})
}

// mapFixture is a map tab with a clock and frames which the test drives.
type mapFixture struct {
	t      *testing.T
	tab    *mapTabWidget
	window fyne.Window
	clock  time.Time
	// frame is nil while no frames run.
	frame func()
	saved chan savedPlace

	mu     sync.Mutex
	queued []func()
}

type savedPlace struct {
	zoom     int
	lat, lon float64
}

type mapFixtureOptions struct {
	transport http.RoundTripper
	viewport  config.MapViewportConfig
	display   config.MapDisplayConfig
	nodes     []domain.Node
	cacheDir  string
}

var testMapPlace = mapwidgets.Coordinate{Latitude: 37.7749, Longitude: -122.4194}

func testMapNode(id string, place mapwidgets.Coordinate) domain.Node {
	return domain.Node{NodeID: id, Latitude: &place.Latitude, Longitude: &place.Longitude}
}

func newMapFixture(t *testing.T, options mapFixtureOptions) *mapFixture {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	previous := mapTileTransport
	if options.transport != nil {
		mapTileTransport = options.transport
	}
	t.Cleanup(func() { mapTileTransport = previous })

	store := domain.NewNodeStore()
	for _, node := range options.nodes {
		store.Upsert(node)
	}
	f := &mapFixture{t: t, clock: time.Unix(1_000_000, 0), saved: make(chan savedPlace, 8)}
	object := newMapTab(
		store, nil, nil,
		meshapp.Paths{MapTilesDir: options.cacheDir},
		options.viewport, options.display, theme.VariantDark,
		func(zoom int, lat, lon float64) { f.saved <- savedPlace{zoom, lat, lon} },
	)
	tab, ok := object.(*mapTabWidget)
	if !ok {
		t.Fatalf("expected map tab widget, got %T", object)
	}
	f.tab = tab
	tab.now = func() time.Time { return f.clock }
	tab.frames = func(step func()) func() {
		f.frame = step

		return func() { f.frame = nil }
	}
	// The test driver would run these on the store's workers.
	tab.runOnUI = func(fn func()) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.queued = append(f.queued, fn)
	}
	t.Cleanup(tab.close)

	f.window = fynetest.NewTempWindow(t, tab)
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(800, 600))

	return f
}

// runFrame does what Fyne does between two repaints.
func (f *mapFixture) runFrame() {
	f.mu.Lock()
	queued := f.queued
	f.queued = nil
	f.mu.Unlock()
	for _, fn := range queued {
		fn()
	}
	f.clock = f.clock.Add(16 * time.Millisecond)
	if f.frame != nil {
		f.frame()
	}
}

// settle runs frames until nothing moves.
func (f *mapFixture) settle() {
	f.t.Helper()
	for range 1000 {
		f.runFrame()
		if !f.tab.motion.Active() {
			return
		}
	}
	f.t.Fatal("the map keeps moving")
}

// load runs frames until all visible tiles are there and no frames run.
func (f *mapFixture) load() {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		f.settle()
		loaded, _, total := f.tab.store.Progress()
		if total > 0 && loaded == total && f.frame == nil {
			// The store counts a tile a moment before it reports it, so the
			// report of the last ones may still be on its way.
			f.tab.tilesChangedInBackground()
			f.settle()

			return
		}
		time.Sleep(time.Millisecond)
	}
	loaded, failed, total := f.tab.store.Progress()
	f.t.Fatalf("tiles didn't load: %d loaded, %d failed of %d", loaded, failed, total)
}

// pinTip is where the node's pin points at.
func (f *mapFixture) pinTip() fyne.Position {
	f.t.Helper()
	const nodeID = "!00000001"
	node := f.tab.pins[nodeID]
	if node == nil {
		f.t.Fatalf("no pin of %s", nodeID)
	}

	return node.pin.Position().AddXY(node.pin.Size().Width/2, node.pin.Size().Height)
}

func primaryAt(pos fyne.Position) *desktop.MouseEvent {
	event := &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
	event.Position = pos

	return event
}

// drag presses at from and moves in the given steps, as Fyne calls the widgets.
func (f *mapFixture) drag(from fyne.Position, deltas ...fyne.Delta) {
	input := f.tab.input
	input.MouseDown(primaryAt(from))
	for _, delta := range deltas {
		f.clock = f.clock.Add(16 * time.Millisecond)
		input.Dragged(&fyne.DragEvent{Dragged: delta})
	}
	input.MouseUp(primaryAt(from))
	// The pointer rests before the release, so there is no glide.
	f.clock = f.clock.Add(200 * time.Millisecond)
	input.DragEnd()
}

func (f *mapFixture) scroll(pos fyne.Position, dy float32) {
	event := &fyne.ScrollEvent{Scrolled: fyne.Delta{DY: dy}}
	event.Position = pos
	f.tab.input.Scrolled(event)
}

func (f *mapFixture) key(name fyne.KeyName) {
	f.tab.input.TypedKey(&fyne.KeyEvent{Name: name})
}

func (f *mapFixture) expectSaved() savedPlace {
	f.t.Helper()
	select {
	case place := <-f.saved:
		return place
	case <-time.After(5 * time.Second):
		f.t.Fatal("the view was not saved")

		return savedPlace{}
	}
}

func (f *mapFixture) expectNotSaved() {
	f.t.Helper()
	select {
	case place := <-f.saved:
		f.t.Fatalf("unexpected save of %+v", place)
	case <-time.After(mapViewportPersistDebounce + 100*time.Millisecond):
	}
}
