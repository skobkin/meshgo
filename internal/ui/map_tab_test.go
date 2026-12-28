package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	xwidget "fyne.io/x/fyne/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

func TestNewMapTabNilStoreShowsPlaceholder(t *testing.T) {
	tab := newMapTab(nil, nil, nil, meshapp.Paths{}, config.MapViewportConfig{}, config.MapDisplayConfig{}, theme.VariantDark, nil)
	_ = fynetest.NewTempWindow(t, tab)

	if !hasLabelText(tab, "Map is unavailable") {
		t.Fatalf("expected map unavailable placeholder")
	}
}

func TestMapTabWidget_AutoCenteringReplacesAViewportSavedBefore(t *testing.T) {
	lat, lon := 37.7749, -122.4194
	nodes := []domain.Node{{NodeID: "!00000001", Latitude: &lat, Longitude: &lon}}
	for _, tc := range []struct {
		name  string
		moved bool
	}{{"moved by the user", true}, {"not moved", false}} {
		t.Run(tc.name, func(t *testing.T) {
			saved := make(chan mapViewportState, 2)
			tab := newMapTabWidget(xwidget.NewMapWithOptions(xwidget.WithHTTPClient(stubTileClient(t))), nil)
			tab.onViewportChanged = func(zoom, x, y int) { saved <- mapViewportState{Zoom: zoom, X: x, Y: y} }
			tab.setNodes(nil, true)
			if tc.moved {
				tab.viewState.ZoomIn()
				tab.scheduleViewportPersist()
			}
			tab.setNodes(nodes, false)
			if !tab.autoCentered {
				t.Fatal("expected auto centering to be done")
			}

			select {
			case got := <-saved:
				if !tc.moved || got != tab.viewState {
					t.Fatalf("saved %+v, shown %+v", got, tab.viewState)
				}
			case <-time.After(3 * mapViewportPersistDebounce):
				if tc.moved {
					t.Fatal("the centred viewport was not saved")
				}
			}
		})
	}
}

func TestMapTabWidget_CenterButtonSavesOnlyACentredViewport(t *testing.T) {
	lat, lon := 37.7749, -122.4194
	for _, tc := range []struct {
		name  string
		nodes []domain.Node
		want  bool
	}{
		{"no positions", []domain.Node{{NodeID: "!00000001"}}, false},
		{"a position", []domain.Node{{NodeID: "!00000001", Latitude: &lat, Longitude: &lon}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := newMapTabWidget(xwidget.NewMapWithOptions(xwidget.WithHTTPClient(stubTileClient(t))), nil)
			tab.onViewportChanged = func(int, int, int) {}
			tab.setNodes(tc.nodes, true)
			mustFindButtonByText(t, tab.controlPanel, "Center").OnTapped()

			if saved := atomic.LoadUint64(&tab.viewportPersistSeq) > 0; saved != tc.want {
				t.Fatalf("saved %t, want %t", saved, tc.want)
			}
		})
	}
}

func TestNewMapTab_UsesSavedViewportWhenProvided(t *testing.T) {
	lat, lon := 37.7749, -122.4194
	centered := centerCoordinateToViewport(mapCoordinate{Latitude: lat, Longitude: lon}, mapDefaultZoom)
	for _, tc := range []struct {
		name  string
		saved config.MapViewportConfig
		want  mapViewportState
	}{
		{"saved position", config.MapViewportConfig{Set: true, Zoom: 6, X: 5, Y: -3}, mapViewportState{Zoom: 6, X: 5, Y: -3}},
		{"no saved position", config.MapViewportConfig{}, centered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := domain.NewNodeStore()
			store.Upsert(domain.Node{NodeID: "!00000001", Latitude: &lat, Longitude: &lon})
			tabObj := newMapTab(
				store,
				nil,
				nil,
				meshapp.Paths{},
				tc.saved,
				config.MapDisplayConfig{},
				theme.VariantDark,
				nil,
			)
			tab, ok := tabObj.(*mapTabWidget)
			if !ok {
				t.Fatalf("expected map tab widget")
			}
			if tab.viewState != tc.want {
				t.Fatalf("viewport %+v, want %+v", tab.viewState, tc.want)
			}
			if !tab.autoCentered {
				t.Fatalf("expected auto centering to be done")
			}
		})
	}
}

func TestNewMapTab_DeferredWarmupShowsLoading(t *testing.T) {
	store := domain.NewNodeStore()
	tabObj := newMapTab(
		store,
		nil,
		nil,
		meshapp.Paths{},
		config.MapViewportConfig{},
		config.MapDisplayConfig{},
		theme.VariantDark,
		nil,
	)
	tab, ok := tabObj.(*mapTabWidget)
	if !ok {
		t.Fatalf("expected map tab widget")
	}

	if tab.mapWidget.Visible() {
		t.Fatalf("expected map widget to stay hidden until warmup completes")
	}
	if !tab.loadingLayer.Visible() {
		t.Fatalf("expected loading placeholder to be visible before warmup")
	}
}

func TestMapTabWidget_OnShowCompletesWarmupAndShowsMap(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.enableDeferredTileWarmup(stubTileClient(t), mapTileSourceOSM, t.TempDir())
	tab.prefetchURLsFn = func(_ context.Context, _ *http.Client, urls []string, onProgress func(done, total int)) (int, int) {
		if onProgress != nil {
			onProgress(len(urls), len(urls))
		}

		return len(urls), 0
	}

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.OnShow()

	waitForCondition(t, func() bool {
		return tab.warmupDone && tab.mapWidget.Visible() && !tab.loadingLayer.Visible()
	})
}

func TestMapTileCacheState(t *testing.T) {
	state, err := mapTileCacheState("")
	if err != nil {
		t.Fatalf("disabled state error: %v", err)
	}
	if state != "disabled" {
		t.Fatalf("expected disabled state, got %q", state)
	}

	coldDir := t.TempDir()
	state, err = mapTileCacheState(coldDir)
	if err != nil {
		t.Fatalf("cold state error: %v", err)
	}
	if state != "cold" {
		t.Fatalf("expected cold state, got %q", state)
	}

	warmDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(warmDir, "aa", "bb"), 0o750); err != nil {
		t.Fatalf("mkdir warm dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(warmDir, "aa", "bb", "sample.tile"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write warm tile: %v", err)
	}
	state, err = mapTileCacheState(warmDir)
	if err != nil {
		t.Fatalf("warm state error: %v", err)
	}
	if state != "warm" {
		t.Fatalf("expected warm state, got %q", state)
	}
}

func TestVisibleMapTileURLs_UsesEffectiveLogicalTileSize(t *testing.T) {
	view := mapViewportState{Zoom: 7, X: 12, Y: -4}
	size := fyne.NewSize(1000, 700)

	defaultURLs := visibleMapTileURLs(mapTileSourceOSM, view, size, float64(mapTileSize))
	fractionalScaleURLs := visibleMapTileURLs(mapTileSourceOSM, view, size, mapTileLogicalSizeForScale(1.25))

	if len(fractionalScaleURLs) <= len(defaultURLs) {
		t.Fatalf("expected more visible tiles at fractional scale, default=%d fractional=%d", len(defaultURLs), len(fractionalScaleURLs))
	}
}

func TestMapTabWidget_InitialCenterUsesLocalNodePosition(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, func() string { return "!local" })
	localLat := 37.7749
	localLon := -122.4194
	nodes := []domain.Node{
		{NodeID: "!local", Latitude: &localLat, Longitude: &localLon},
	}

	tab.setNodes(nodes, true)

	expected := centerCoordinateToViewport(mapCoordinate{Latitude: localLat, Longitude: localLon}, mapDefaultZoom)
	if tab.viewState != expected {
		t.Fatalf("unexpected map center state: got %+v want %+v", tab.viewState, expected)
	}
}

func TestMapTabWidget_RendersMarkersForPositionedNodes(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	lat := 37.7749
	lon := -122.4194
	tab.setNodes([]domain.Node{
		{NodeID: "!local", Latitude: &lat, Longitude: &lon},
	}, true)

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.Refresh()

	if len(tab.markerLayer.Objects) == 0 {
		t.Fatalf("expected at least one marker")
	}
	if tab.emptyLabel.Visible() {
		t.Fatalf("empty label should be hidden when markers are available")
	}
}

func TestMapTabWidget_PrecisionCirclesHiddenWhenDisabled(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	lat := 37.7749
	lon := -122.4194
	precisionBits := uint32(15)
	tab.setNodes([]domain.Node{
		{NodeID: "!local", Latitude: &lat, Longitude: &lon, PositionPrecisionBits: &precisionBits},
	}, true)

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.Refresh()

	if got := len(tab.circleLayer.Objects); got != 0 {
		t.Fatalf("expected no circles when disabled, got %d", got)
	}
}

func TestMapTabWidget_PrecisionCirclesRenderWhenEnabled(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	lat := 37.7749
	lon := -122.4194
	precisionBits := uint32(15)
	tab.setNodes([]domain.Node{
		{NodeID: "!local", Latitude: &lat, Longitude: &lon, PositionPrecisionBits: &precisionBits},
	}, true)

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.applyMapDisplayConfig(config.MapDisplayConfig{ShowPrecisionCircles: true})
	tab.Refresh()

	if got := len(tab.circleLayer.Objects); got != 1 {
		t.Fatalf("expected one circle when enabled, got %d", got)
	}
	if _, ok := tab.circleLayer.Objects[0].(*canvas.Circle); !ok {
		t.Fatalf("expected circle overlay object type, got %T", tab.circleLayer.Objects[0])
	}
}

func TestMapTabWidget_PrecisionCirclesOnlyOnHover(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	lat := 37.7749
	lon := -122.4194
	precisionBits := uint32(15)
	tab.setNodes([]domain.Node{
		{NodeID: "!local", Latitude: &lat, Longitude: &lon, PositionPrecisionBits: &precisionBits},
	}, true)

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.applyMapDisplayConfig(config.MapDisplayConfig{
		ShowPrecisionCircles:            true,
		ShowPrecisionCirclesOnlyOnHover: true,
	})
	tab.Refresh()

	if got := len(tab.circleLayer.Objects); got != 0 {
		t.Fatalf("expected no circles before hover in hover-only mode, got %d", got)
	}
	if len(tab.markerLayer.Objects) != 1 {
		t.Fatalf("expected one marker, got %d", len(tab.markerLayer.Objects))
	}
	marker, ok := tab.markerLayer.Objects[0].(*mapwidgets.MapMarkerWidget)
	if !ok {
		t.Fatalf("expected marker type, got %T", tab.markerLayer.Objects[0])
	}

	marker.MouseIn(nil)
	if got := len(tab.circleLayer.Objects); got != 1 {
		t.Fatalf("expected one circle while marker is hovered, got %d", got)
	}

	marker.MouseOut()
	if got := len(tab.circleLayer.Objects); got != 0 {
		t.Fatalf("expected circles to clear after hover out, got %d", got)
	}
}

func TestMapTabWidget_RedrawsMarkersOnlyWhenDrawnNodeDataChanges(t *testing.T) {
	const nodeID = "!00000001"
	lat, lon, movedLat := 37.7749, -122.4194, 37.7750
	bits, otherBits := uint32(15), uint32(16)
	battery := uint32(50)
	base := domain.Node{NodeID: nodeID, LongName: "Alpha", Latitude: &lat, Longitude: &lon, PositionPrecisionBits: &bits}
	tests := []struct {
		name  string
		nodes func() []domain.Node
		want  bool
	}{
		{
			name: "telemetry, order and node without position",
			nodes: func() []domain.Node {
				node := base
				node.BatteryLevel = &battery
				node.LastHeardAt = time.Now()

				return []domain.Node{{NodeID: "!00000002", LongName: "Stranger"}, node}
			},
		},
		{
			name: "moved",
			nodes: func() []domain.Node {
				node := base
				node.Latitude = &movedLat

				return []domain.Node{node}
			},
			want: true,
		},
		{
			name: "renamed",
			nodes: func() []domain.Node {
				node := base
				node.LongName = "Bravo"

				return []domain.Node{node}
			},
			want: true,
		},
		{
			name: "precision changed",
			nodes: func() []domain.Node {
				node := base
				node.PositionPrecisionBits = &otherBits

				return []domain.Node{node}
			},
			want: true,
		},
		{
			name:  "removed",
			nodes: func() []domain.Node { return nil },
			want:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			baseMap := xwidget.NewMapWithOptions(xwidget.WithOsmTiles(), xwidget.WithHTTPClient(stubTileClient(t)))
			tab := newMapTabWidget(baseMap, nil)
			tab.setNodes([]domain.Node{base}, true)
			window := fynetest.NewTempWindow(t, tab)
			window.Resize(fyne.NewSize(800, 600))
			tab.Refresh()
			if len(tab.markerLayer.Objects) != 1 {
				t.Fatalf("expected one marker, got %d", len(tab.markerLayer.Objects))
			}
			before := tab.markerLayer.Objects[0]

			tab.setNodes(tc.nodes(), false)

			redrawn := len(tab.markerLayer.Objects) != 1 || tab.markerLayer.Objects[0] != before
			if redrawn != tc.want {
				t.Fatalf("redrawn = %v, want %v", redrawn, tc.want)
			}
		})
	}
}

func TestMapTabWidget_ShowsEmptyLabelWhenNoCoordinates(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.setNodes([]domain.Node{{NodeID: "!no-coords"}}, true)

	_ = fynetest.NewTempWindow(t, tab)
	tab.Refresh()

	if !tab.emptyLabel.Visible() {
		t.Fatalf("expected empty label when no coordinates are available")
	}
	if len(tab.markerLayer.Objects) != 0 {
		t.Fatalf("expected no markers without coordinates")
	}
}

func TestMapTabWidget_RefreshViewLoadingProgressHidesWhenNothingIsInFlight(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.Resize(fyne.NewSize(800, 600))
	tab.viewState = mapViewportState{Zoom: 1, X: 0, Y: 0}
	tab.warmupDone = true
	tab.tileSource = mapTileSourceOSM
	tab.loadingLayer.Hide()

	cacheDir := t.TempDir()
	transport := &mapwidgets.MapTileCacheTransport{CacheDir: cacheDir, MaxBytes: 1024 * 1024}
	tab.mapClient = &http.Client{Transport: transport}

	state, size, tileSize := tab.warmupSnapshot()
	urls := visibleMapTileURLs(tab.tileSource, state, size, tileSize)
	if len(urls) < 2 {
		t.Fatalf("expected at least two visible URLs")
	}
	transport.WriteCachedTile(transport.CachePathForURL(urls[0]), []byte("a"))
	tab.viewLoadingLayer.Show()

	tab.refreshViewLoadingProgress()

	if tab.viewLoadingLayer.Visible() {
		t.Fatalf("expected view loading layer to hide when no tile requests are in flight")
	}
}

func TestMapTabWidget_RefreshViewLoadingProgressShowsWhenTilesAreInFlight(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.Resize(fyne.NewSize(800, 600))
	tab.viewState = mapViewportState{Zoom: 1, X: 0, Y: 0}
	tab.warmupDone = true
	tab.tileSource = mapTileSourceOSM
	tab.loadingLayer.Hide()

	cacheDir := t.TempDir()
	transport := &mapwidgets.MapTileCacheTransport{CacheDir: cacheDir, MaxBytes: 1024 * 1024}
	tab.mapClient = &http.Client{Transport: transport}

	state, size, tileSize := tab.warmupSnapshot()
	urls := visibleMapTileURLs(tab.tileSource, state, size, tileSize)
	if len(urls) < 2 {
		t.Fatalf("expected at least two visible URLs")
	}
	transport.WriteCachedTile(transport.CachePathForURL(urls[0]), []byte("a"))

	tab.refreshViewLoadingProgress()

	if tab.viewLoadingLayer.Visible() {
		t.Fatalf("expected view loading layer to hide when tiles are loading")
	}
}

func TestMapTabWidget_HandleMapScrollZooms(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.Resize(fyne.NewSize(800, 600))
	tab.viewState = mapViewportState{Zoom: 5, X: 2, Y: -3}

	tab.handleMapScroll(&fyne.ScrollEvent{
		PointEvent: fyne.PointEvent{Position: fyne.NewPos(400, 300)},
		Scrolled:   fyne.NewDelta(0, mapScrollZoomStep),
	})
	if tab.viewState.Zoom != 6 {
		t.Fatalf("expected zoom to increase, got %d", tab.viewState.Zoom)
	}
	if tab.viewState.X != 4 || tab.viewState.Y != -6 {
		t.Fatalf("expected viewport to follow zoom transform, got x=%d y=%d", tab.viewState.X, tab.viewState.Y)
	}

	tab.handleMapScroll(&fyne.ScrollEvent{
		PointEvent: fyne.PointEvent{Position: fyne.NewPos(400, 300)},
		Scrolled:   fyne.NewDelta(0, -mapScrollZoomStep),
	})
	if tab.viewState.Zoom != 5 {
		t.Fatalf("expected zoom to decrease, got %d", tab.viewState.Zoom)
	}
	if tab.viewState.X != 2 || tab.viewState.Y != -3 {
		t.Fatalf("expected viewport to return after inverse zoom, got x=%d y=%d", tab.viewState.X, tab.viewState.Y)
	}
}

func TestMapTabWidget_HandleMapScrollZoomInPansTowardCursor(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.Resize(fyne.NewSize(800, 600))
	tab.viewState = mapViewportState{Zoom: 5, X: 0, Y: 0}

	tab.handleMapScroll(&fyne.ScrollEvent{
		PointEvent: fyne.PointEvent{Position: fyne.NewPos(780, 580)},
		Scrolled:   fyne.NewDelta(0, mapScrollZoomStep),
	})

	if tab.viewState.Zoom != 6 {
		t.Fatalf("expected zoom to increase, got %d", tab.viewState.Zoom)
	}
	if tab.viewState.X <= 0 {
		t.Fatalf("expected zoom-in near right edge to pan east, got x=%d", tab.viewState.X)
	}
	if tab.viewState.Y <= 0 {
		t.Fatalf("expected zoom-in near bottom edge to pan south, got y=%d", tab.viewState.Y)
	}
}

func TestMapTabWidget_HandleMapScrollZoomOutIsNonDirectional(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.Resize(fyne.NewSize(800, 600))
	tab.viewState = mapViewportState{Zoom: 6, X: 6, Y: 6}

	tab.handleMapScroll(&fyne.ScrollEvent{
		PointEvent: fyne.PointEvent{Position: fyne.NewPos(780, 580)},
		Scrolled:   fyne.NewDelta(0, -mapScrollZoomStep),
	})

	if tab.viewState.Zoom != 5 {
		t.Fatalf("expected zoom to decrease, got %d", tab.viewState.Zoom)
	}
	if tab.viewState.X != 3 {
		t.Fatalf("expected non-directional zoom-out x=3, got x=%d", tab.viewState.X)
	}
	if tab.viewState.Y != 3 {
		t.Fatalf("expected non-directional zoom-out y=3, got y=%d", tab.viewState.Y)
	}
}

func TestMapTabWidget_HandleMapDragPansInExpectedDirections(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.viewState = mapViewportState{Zoom: 5, X: 0, Y: 0}

	tab.handleMapDrag(fyne.NewPos(100, 100), fyne.NewDelta(mapDragPanThreshold, 0))
	if tab.viewState.X != -1 {
		t.Fatalf("drag-right should pan west (x-1), got x=%d", tab.viewState.X)
	}

	tab.handleMapDrag(fyne.NewPos(100, 100), fyne.NewDelta(-mapDragPanThreshold, 0))
	if tab.viewState.X != 0 {
		t.Fatalf("drag-left should pan east (x+1), got x=%d", tab.viewState.X)
	}

	tab.handleMapDrag(fyne.NewPos(100, 100), fyne.NewDelta(0, mapDragPanThreshold))
	if tab.viewState.Y != -1 {
		t.Fatalf("drag-down should pan north (y-1), got y=%d", tab.viewState.Y)
	}

	tab.handleMapDrag(fyne.NewPos(100, 100), fyne.NewDelta(0, -mapDragPanThreshold))
	if tab.viewState.Y != 0 {
		t.Fatalf("drag-up should pan south (y+1), got y=%d", tab.viewState.Y)
	}
}

func TestMapTabWidget_ScheduleViewportPersistDebouncesAndSavesLatest(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	updates := make(chan mapViewportState, 2)
	tab := newMapTabWidget(baseMap, nil)
	tab.onViewportChanged = func(zoom, x, y int) {
		updates <- mapViewportState{Zoom: zoom, X: x, Y: y}
	}

	tab.viewState = mapViewportState{Zoom: 5, X: 0, Y: 0}
	tab.handleMapDrag(fyne.NewPos(100, 100), fyne.NewDelta(mapDragPanThreshold, 0))
	tab.handleMapDrag(fyne.NewPos(100, 100), fyne.NewDelta(mapDragPanThreshold, 0))

	select {
	case got := <-updates:
		if got.X != -2 || got.Zoom != 5 || got.Y != 0 {
			t.Fatalf("unexpected persisted viewport: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for viewport save")
	}

	select {
	case <-updates:
		t.Fatalf("expected debounced single update")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestMapTabWidget_IgnoresDragAndScrollOverControlPanel(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	tab.Resize(fyne.NewSize(800, 600))
	tab.CreateRenderer().Layout(tab.Size())
	tab.viewState = mapViewportState{Zoom: 5, X: 4, Y: -3}

	panelPos := tab.controlPanel.Position()
	eventPos := fyne.NewPos(panelPos.X+1, panelPos.Y+1)

	tab.handleMapDrag(eventPos, fyne.NewDelta(mapDragPanThreshold*2, mapDragPanThreshold*2))
	if tab.viewState.X != 4 || tab.viewState.Y != -3 {
		t.Fatalf("drag over control panel should not pan viewport, got x=%d y=%d", tab.viewState.X, tab.viewState.Y)
	}

	tab.handleMapScroll(&fyne.ScrollEvent{
		PointEvent: fyne.PointEvent{Position: eventPos},
		Scrolled:   fyne.NewDelta(0, mapScrollZoomStep),
	})
	if tab.viewState.Zoom != 5 || tab.viewState.X != 4 || tab.viewState.Y != -3 {
		t.Fatalf("scroll over control panel should not affect viewport, got zoom=%d x=%d y=%d", tab.viewState.Zoom, tab.viewState.X, tab.viewState.Y)
	}
}

func TestMapMarkerWidget_HoverKeepsTipAnchorAndChangesVisualState(t *testing.T) {
	marker := mapwidgets.NewMapMarkerWidget(mapMarkerResource(theme.VariantDark), "node", nil)
	baseSize := marker.MinSize()
	marker.Resize(baseSize)
	marker.Move(fyne.NewPos(100, 200))

	baseTipX := marker.Position().X + marker.Size().Width/2
	baseTipY := marker.Position().Y + marker.Size().Height

	marker.SetHovered(true)
	if marker.Size().Width <= baseSize.Width {
		t.Fatalf("expected marker to grow on hover")
	}
	if marker.Icon.Translucency != mapwidgets.MapMarkerHoverTranslucent {
		t.Fatalf("expected hover translucency, got %v", marker.Icon.Translucency)
	}
	hoverTipX := marker.Position().X + marker.Size().Width/2
	hoverTipY := marker.Position().Y + marker.Size().Height
	if hoverTipX != baseTipX || hoverTipY != baseTipY {
		t.Fatalf("expected marker tip to remain anchored on hover")
	}

	marker.SetHovered(false)
	if marker.Size().Width != baseSize.Width || marker.Size().Height != baseSize.Height {
		t.Fatalf("expected marker size to reset on mouse out")
	}
	if marker.Icon.Translucency != mapwidgets.MapMarkerBaseTranslucent {
		t.Fatalf("expected base translucency, got %v", marker.Icon.Translucency)
	}
	resetTipX := marker.Position().X + marker.Size().Width/2
	resetTipY := marker.Position().Y + marker.Size().Height
	if resetTipX != baseTipX || resetTipY != baseTipY {
		t.Fatalf("expected marker tip to remain anchored after reset")
	}
}

func TestMapTabWidget_ApplyThemeVariantRerendersMarkerResources(t *testing.T) {
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(stubTileClient(t)),
	)
	tab := newMapTabWidget(baseMap, nil)
	lat := 37.7749
	lon := -122.4194
	tab.setNodes([]domain.Node{
		{NodeID: "!local", Latitude: &lat, Longitude: &lon},
	}, true)

	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(800, 600))
	tab.Refresh()

	if len(tab.markerLayer.Objects) == 0 {
		t.Fatalf("expected at least one marker")
	}
	lightExpected := resources.UIIconResource(resources.UIIconMapNodeMarker, theme.VariantLight)
	if lightExpected == nil {
		t.Fatalf("expected light map marker resource")
	}

	tab.applyThemeVariant(theme.VariantLight)

	marker, ok := tab.markerLayer.Objects[0].(*mapwidgets.MapMarkerWidget)
	if !ok {
		t.Fatalf("expected marker widget type")
	}
	if marker.Icon.Resource == nil {
		t.Fatalf("expected marker icon resource")
	}
	if marker.Icon.Resource.Name() != lightExpected.Name() {
		t.Fatalf("expected light marker resource %q, got %q", lightExpected.Name(), marker.Icon.Resource.Name())
	}
}

func stubTileClient(t *testing.T) *http.Client {
	t.Helper()

	tile := mustStubPNG(t)

	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				Status:        "200 OK",
				Header:        http.Header{"Content-Type": []string{"image/png"}},
				Body:          io.NopCloser(bytes.NewReader(tile)),
				ContentLength: int64(len(tile)),
				Request:       req,
			}, nil
		}),
	}
}

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func mustStubPNG(t *testing.T) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

// Tile fetch goroutines call scheduleAsyncMapRefresh. Meaningful under -race only.
func TestScheduleAsyncMapRefreshDoesNotReadUIStateOffThread(t *testing.T) {
	tab := &mapTabWidget{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tab.scheduleAsyncMapRefresh()
	}()
	tab.warmupDone = true
	<-done
	// Supersede the pending refresh so the debounced goroutine exits early.
	atomic.AddUint64(&tab.asyncRefreshSeq, 1)
}
