package ui

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"image/color"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	xwidget "fyne.io/x/fyne/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapDefaultZoom              = 11
	mapMarkerOutsidePad         = float32(20)
	mapScrollZoomStep           = float32(15)
	mapZoomFocusDeadZoneRatio   = float32(0.18)
	mapZoomFocusBoostRatio      = float32(0.65)
	mapDragPanThreshold         = float32(96)
	mapViewportPersistDebounce  = 500 * time.Millisecond
	mapTileSourceOSM            = "https://tile.openstreetmap.org/%d/%d/%d.png"
	mapWarmupParallelism        = 8
	mapWarmupRequestTimeout     = 8 * time.Second
	mapLoadingProgressWidth     = float32(360)
	mapLoadingProgressHeight    = float32(18)
	mapTileRefreshDebounce      = 120 * time.Millisecond
	mapViewLoadingDebounce      = 90 * time.Millisecond
	mapEarthCircumferenceMeters = 40075016.68557849
	mapMinCirclePixelRadius     = 1.0
	mapMaxCirclePixelRadius     = 5000.0
)

var mapLogger = slog.With("component", "ui.map")
var errMapTileFound = errors.New("map tile found")

func newMapTab(
	store *domain.NodeStore,
	messageBus bus.MessageBus,
	localNodeID func() string,
	paths meshapp.Paths,
	initialViewport config.MapViewportConfig,
	initialDisplay config.MapDisplayConfig,
	initialVariant fyne.ThemeVariant,
	onViewportChanged func(zoom, x, y int),
) fyne.CanvasObject {
	if store == nil {
		mapLogger.Warn("map tab is unavailable: node store is nil")
		placeholder := widget.NewLabel("Map is unavailable")
		placeholder.Wrapping = fyne.TextWrapWord

		return container.NewCenter(placeholder)
	}

	mapClient := mapwidgets.NewMapTileHTTPClient(paths.MapTilesDir, mapwidgets.DefaultMapTileCacheSizeBytes)
	baseMap := xwidget.NewMapWithOptions(
		xwidget.WithOsmTiles(),
		xwidget.WithZoomButtons(false),
		xwidget.WithScrollButtons(false),
		xwidget.WithHTTPClient(mapClient),
	)

	tab := newMapTabWidget(baseMap, localNodeID)
	tab.enableDeferredTileWarmup(mapClient, mapTileSourceOSM, paths.MapTilesDir)
	mapwidgets.SetMapTileClientAsyncCachedCallback(mapClient, tab.scheduleAsyncMapRefresh)
	mapLogger.Info(
		"initializing map tab",
		"tile_cache_dir", paths.MapTilesDir,
		"initial_viewport_set", initialViewport.Set,
		"initial_theme", initialVariant,
	)
	tab.applyThemeVariant(initialVariant)
	tab.applyMapDisplayConfig(initialDisplay)
	tab.onViewportChanged = onViewportChanged
	if initialViewport.Set {
		mapLogger.Debug(
			"applying initial map viewport",
			"zoom", initialViewport.Zoom,
			"x", initialViewport.X,
			"y", initialViewport.Y,
		)
		tab.panToViewport(mapViewportState{
			Zoom: initialViewport.Zoom,
			X:    initialViewport.X,
			Y:    initialViewport.Y,
		})
		tab.autoCentered = true
	}
	// The tab lives as long as the app, so the listener is never stopped.
	listenNodeStoreChanges(messageBus, func() {
		snapshot := store.SnapshotSorted()
		mapLogger.Debug("applying node store changes to map", "node_count", len(snapshot))
		tab.setNodes(snapshot, false)
	})
	tab.setNodes(store.SnapshotSorted(), true)

	return tab
}

type mapTabWidget struct {
	widget.BaseWidget

	mapWidget      *xwidget.Map
	mapClient      *http.Client
	tileSource     string
	viewState      mapViewportState
	nodes          []domain.Node
	localNodeID    func() string
	autoCentered   bool
	lastCanvasSize fyne.Size
	tooltipManager *widgets.HoverTooltipManager

	scrollAccumulator float32
	dragAccumulatorX  float32
	dragAccumulatorY  float32

	onViewportChanged  func(zoom, x, y int)
	viewportPersistSeq uint64

	interactionLayer *mapwidgets.MapInteractionLayer
	circleLayer      *fyne.Container
	markerLayer      *fyne.Container
	tooltipLayer     *fyne.Container
	emptyLabel       *widget.Label
	emptyLayer       *fyne.Container
	controlPanel     *fyne.Container
	loadingLabel     *widget.Label
	loadingProgress  *widget.ProgressBar
	retryButton      *widget.Button
	loadingLayer     *fyne.Container
	viewLoadingBar   *widget.ProgressBar
	viewLoadingLayer *fyne.Container

	markerVariant fyne.ThemeVariant
	hoveredNodeID string

	showPrecisionCircles            bool
	showPrecisionCirclesOnlyOnHover bool

	loadingEnabled   bool
	warmupDone       bool
	warmupInFlight   atomic.Bool
	firstShownAt     time.Time
	firstFrameLogged bool
	asyncRefreshSeq  uint64
	viewLoadingSeq   uint64
	tileCacheDir     string
	benchmarkCache   string
	benchmarkTiles   int
	benchmarkOK      int
	benchmarkFailed  int
	benchmarkWarmup  time.Duration
	prefetchURLsFn   func(context.Context, *http.Client, []string, func(done, total int)) (okCount, failedCount int)
}

type mapProgressPlacement int

const (
	mapProgressPlacementCenter mapProgressPlacement = iota
	mapProgressPlacementTop
)

type mapProgressIndicator struct {
	layer  *fyne.Container
	label  *widget.Label
	bar    *widget.ProgressBar
	action *widget.Button
}

func newMapProgressIndicator(placement mapProgressPlacement, labelText, actionText string) *mapProgressIndicator {
	bar := widget.NewProgressBar()
	bar.Min = 0
	bar.Max = 1
	barWrap := container.NewGridWrap(
		fyne.NewSize(mapLoadingProgressWidth, mapLoadingProgressHeight),
		bar,
	)

	parts := make([]fyne.CanvasObject, 0, 3)
	var label *widget.Label
	if labelText != "" {
		label = widget.NewLabel(labelText)
		label.Alignment = fyne.TextAlignCenter
		label.Wrapping = fyne.TextWrapWord
		parts = append(parts, label)
	}
	parts = append(parts, barWrap)

	var action *widget.Button
	if actionText != "" {
		action = widget.NewButton(actionText, nil)
		action.Hide()
		parts = append(parts, action)
	}

	content := container.NewVBox(parts...)
	var layer *fyne.Container
	switch placement {
	case mapProgressPlacementTop:
		layer = container.NewBorder(
			container.NewPadded(container.NewCenter(content)),
			nil,
			nil,
			nil,
			nil,
		)
	default:
		layer = container.NewCenter(container.NewPadded(content))
	}
	layer.Hide()

	return &mapProgressIndicator{
		layer:  layer,
		label:  label,
		bar:    bar,
		action: action,
	}
}

func newMapTabWidget(mapWidget *xwidget.Map, localNodeID func() string) *mapTabWidget {
	circleLayer := container.NewWithoutLayout()
	markerLayer := container.NewWithoutLayout()
	tooltipLayer := container.NewWithoutLayout()
	emptyLabel := widget.NewLabel("No node positions yet")
	emptyLayer := container.NewCenter(emptyLabel)
	startupProgress := newMapProgressIndicator(mapProgressPlacementCenter, "Loading map tiles...", "Retry")
	viewProgress := newMapProgressIndicator(mapProgressPlacementTop, "", "")

	tab := &mapTabWidget{
		mapWidget:        mapWidget,
		localNodeID:      localNodeID,
		tooltipManager:   widgets.NewHoverTooltipManager(tooltipLayer),
		circleLayer:      circleLayer,
		markerLayer:      markerLayer,
		tooltipLayer:     tooltipLayer,
		emptyLabel:       emptyLabel,
		emptyLayer:       emptyLayer,
		loadingLabel:     startupProgress.label,
		loadingProgress:  startupProgress.bar,
		retryButton:      startupProgress.action,
		loadingLayer:     startupProgress.layer,
		viewLoadingBar:   viewProgress.bar,
		viewLoadingLayer: viewProgress.layer,
		markerVariant:    theme.VariantDark,
		prefetchURLsFn:   prefetchMapTileURLs,
	}
	if tab.retryButton != nil {
		tab.retryButton.OnTapped = tab.OnShow
	}
	tab.interactionLayer = mapwidgets.NewMapInteractionLayer(tab.handleMapScroll, tab.handleMapDrag)
	tab.controlPanel = tab.newControlPanel()
	tab.ExtendBaseWidget(tab)

	return tab
}

func (t *mapTabWidget) newControlPanel() *fyne.Container {
	zoomIn := widget.NewButtonWithIcon("", theme.ZoomInIcon(), func() {
		t.viewState.ZoomIn()
		t.applyViewState()
		t.renderMarkers()
		t.scheduleViewportPersist()
	})
	zoomOut := widget.NewButtonWithIcon("", theme.ZoomOutIcon(), func() {
		t.viewState.ZoomOut()
		t.applyViewState()
		t.renderMarkers()
		t.scheduleViewportPersist()
	})
	panNorth := widget.NewButtonWithIcon("", theme.MoveUpIcon(), func() {
		t.viewState.PanNorth()
		t.applyViewState()
		t.renderMarkers()
		t.scheduleViewportPersist()
	})
	panSouth := widget.NewButtonWithIcon("", theme.MoveDownIcon(), func() {
		t.viewState.PanSouth()
		t.applyViewState()
		t.renderMarkers()
		t.scheduleViewportPersist()
	})
	panWest := widget.NewButtonWithIcon("", theme.NavigateBackIcon(), func() {
		t.viewState.PanWest()
		t.applyViewState()
		t.renderMarkers()
		t.scheduleViewportPersist()
	})
	panEast := widget.NewButtonWithIcon("", theme.NavigateNextIcon(), func() {
		t.viewState.PanEast()
		t.applyViewState()
		t.renderMarkers()
		t.scheduleViewportPersist()
	})
	recenter := widget.NewButton("Center", func() {
		// Without positions there is nothing to save: a saved viewport would keep
		// the next start from centring the map.
		if !t.centerToPreferred(t.viewState.Zoom) {
			return
		}
		t.renderMarkers()
		t.scheduleViewportPersist()
	})

	panGrid := container.NewGridWithColumns(3,
		layout.NewSpacer(),
		panNorth,
		layout.NewSpacer(),
		panWest,
		layout.NewSpacer(),
		panEast,
		layout.NewSpacer(),
		panSouth,
		layout.NewSpacer(),
	)

	return container.NewVBox(
		zoomIn,
		zoomOut,
		panGrid,
		recenter,
	)
}

func (t *mapTabWidget) enableDeferredTileWarmup(mapClient *http.Client, tileSource, tileCacheDir string) {
	if t == nil {
		return
	}
	t.loadingEnabled = true
	t.mapClient = mapClient
	t.tileSource = tileSource
	t.tileCacheDir = tileCacheDir
	t.warmupDone = false
	t.firstFrameLogged = false
	t.showLoadingState("Loading map tiles...", 0, false)
}

func (t *mapTabWidget) OnShow() {
	if t == nil || !t.loadingEnabled {
		return
	}
	mapLogger.Info("map tab opened", "warmup_done", t.warmupDone)
	if t.warmupDone {
		return
	}
	if !t.warmupInFlight.CompareAndSwap(false, true) {
		return
	}
	if t.firstShownAt.IsZero() {
		t.firstShownAt = time.Now()
		cacheState, err := mapTileCacheState(t.tileCacheDir)
		if err != nil {
			mapLogger.Warn("detecting map cache state failed", "cache_dir", t.tileCacheDir, "error", err)
		}
		t.benchmarkCache = cacheState
		mapLogger.Info(
			"map open benchmark started",
			"benchmark", "map_open",
			"cache_state", t.benchmarkCache,
		)
	}

	t.showLoadingState("Loading map tiles...", 0, false)
	state, size, tileSize := t.warmupSnapshot()
	urls := visibleMapTileURLs(t.tileSource, state, size, tileSize)
	mapLogger.Info(
		"starting map tile warmup",
		"tile_count", len(urls),
		"zoom", state.Zoom,
		"x", state.X,
		"y", state.Y,
		"canvas_width", int(size.Width),
		"canvas_height", int(size.Height),
		"tile_size", tileSize,
	)

	go t.runTileWarmup(urls, state, size, tileSize)
}

func (t *mapTabWidget) warmupSnapshot() (mapViewportState, fyne.Size, float64) {
	size := t.Size()
	if size.Width <= 0 || size.Height <= 0 {
		size = t.lastCanvasSize
	}
	if size.Width <= 0 || size.Height <= 0 {
		size = fyne.NewSize(1000, 700)
	}

	return t.viewState, size, mapTileLogicalSizeForObject(t.mapWidget)
}

func (t *mapTabWidget) runTileWarmup(urls []string, state mapViewportState, size fyne.Size, tileSize float64) {
	startedAt := time.Now()
	progress := func(done, total int) {
		if total <= 0 {
			return
		}
		value := float64(done) / float64(total)
		fyne.Do(func() {
			if t.loadingProgress != nil {
				t.loadingProgress.SetValue(value)
			}
		})
	}

	var okCount, failedCount int
	if len(urls) > 0 && t.prefetchURLsFn != nil && t.mapClient != nil {
		okCount, failedCount = t.prefetchURLsFn(context.Background(), t.mapClient, urls, progress)
	}
	elapsed := time.Since(startedAt)

	fyne.Do(func() {
		t.warmupInFlight.Store(false)
		t.benchmarkTiles = len(urls)
		t.benchmarkOK = okCount
		t.benchmarkFailed = failedCount
		t.benchmarkWarmup = elapsed

		if len(urls) == 0 {
			t.warmupDone = true
			t.showMapState()
			t.mapWidget.Refresh()
			mapLogger.Info(
				"completed map tile warmup",
				"tile_count", len(urls),
				"ok_count", okCount,
				"failed_count", failedCount,
				"duration", elapsed,
				"zoom", state.Zoom,
				"x", state.X,
				"y", state.Y,
				"canvas_width", int(size.Width),
				"canvas_height", int(size.Height),
				"tile_size", tileSize,
			)

			return
		}

		if okCount == 0 && failedCount > 0 {
			t.showLoadingState("Map tiles are taking longer than expected.", 0, true)
			mapLogger.Warn(
				"map tile warmup did not fetch any visible tiles",
				"tile_count", len(urls),
				"ok_count", okCount,
				"failed_count", failedCount,
				"duration", elapsed,
				"zoom", state.Zoom,
				"x", state.X,
				"y", state.Y,
				"canvas_width", int(size.Width),
				"canvas_height", int(size.Height),
				"tile_size", tileSize,
			)
			if !t.firstShownAt.IsZero() {
				mapLogger.Warn(
					"map open benchmark incomplete",
					"benchmark", "map_open",
					"cache_state", t.benchmarkCache,
					"result", "no_visible_tiles",
					"elapsed", time.Since(t.firstShownAt),
					"warmup_tile_count", t.benchmarkTiles,
					"warmup_ok", t.benchmarkOK,
					"warmup_failed", t.benchmarkFailed,
				)
			}

			return
		}

		t.warmupDone = true
		t.showMapState()
		t.mapWidget.Refresh()
		t.renderMarkers()
		mapLogger.Info(
			"completed map tile warmup",
			"tile_count", len(urls),
			"ok_count", okCount,
			"failed_count", failedCount,
			"duration", elapsed,
			"zoom", state.Zoom,
			"x", state.X,
			"y", state.Y,
			"canvas_width", int(size.Width),
			"canvas_height", int(size.Height),
			"tile_size", tileSize,
		)
	})
}

func (t *mapTabWidget) showLoadingState(text string, progress float64, allowRetry bool) {
	if t == nil {
		return
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	if t.loadingLabel != nil {
		t.loadingLabel.SetText(text)
	}
	if t.loadingProgress != nil {
		t.loadingProgress.SetValue(progress)
	}
	if t.retryButton != nil {
		if allowRetry {
			t.retryButton.Show()
		} else {
			t.retryButton.Hide()
		}
	}
	if t.mapWidget != nil {
		t.mapWidget.Hide()
	}
	if t.interactionLayer != nil {
		t.interactionLayer.Hide()
	}
	if t.markerLayer != nil {
		t.markerLayer.Hide()
	}
	if t.circleLayer != nil {
		t.circleLayer.Hide()
	}
	if t.emptyLayer != nil {
		t.emptyLayer.Hide()
	}
	if t.controlPanel != nil {
		t.controlPanel.Hide()
	}
	if t.tooltipLayer != nil {
		t.tooltipLayer.Hide()
	}
	if t.viewLoadingLayer != nil {
		t.viewLoadingLayer.Hide()
	}
	if t.loadingLayer != nil {
		t.loadingLayer.Show()
	}
	t.Refresh()
}

func (t *mapTabWidget) showMapState() {
	if t == nil {
		return
	}
	if t.loadingLayer != nil {
		t.loadingLayer.Hide()
	}
	if t.mapWidget != nil {
		t.mapWidget.Show()
	}
	if t.interactionLayer != nil {
		t.interactionLayer.Show()
	}
	if t.markerLayer != nil {
		t.markerLayer.Show()
	}
	if t.circleLayer != nil {
		t.circleLayer.Show()
	}
	if t.emptyLayer != nil {
		t.emptyLayer.Show()
	}
	if t.controlPanel != nil {
		t.controlPanel.Show()
	}
	if t.tooltipLayer != nil {
		t.tooltipLayer.Show()
	}
	t.Refresh()
	t.scheduleViewLoadingProgressRefresh()
}

// scheduleAsyncMapRefresh is called from tile fetch goroutines,
// so UI state must only be read inside fyne.Do.
func (t *mapTabWidget) scheduleAsyncMapRefresh() {
	if t == nil {
		return
	}
	seq := atomic.AddUint64(&t.asyncRefreshSeq, 1)
	go func(localSeq uint64) {
		time.Sleep(mapTileRefreshDebounce)
		if atomic.LoadUint64(&t.asyncRefreshSeq) != localSeq {
			return
		}
		fyne.Do(func() {
			if t == nil || !t.warmupDone || t.mapWidget == nil || !t.mapWidget.Visible() {
				return
			}
			t.mapWidget.Refresh()
			t.scheduleViewLoadingProgressRefresh()
		})
	}(seq)
}

func (t *mapTabWidget) scheduleViewLoadingProgressRefresh() {
	if t == nil || !t.warmupDone {
		return
	}
	seq := atomic.AddUint64(&t.viewLoadingSeq, 1)
	go func(localSeq uint64) {
		time.Sleep(mapViewLoadingDebounce)
		if atomic.LoadUint64(&t.viewLoadingSeq) != localSeq {
			return
		}
		fyne.Do(func() {
			if t == nil || !t.warmupDone {
				return
			}
			t.refreshViewLoadingProgress()
		})
	}(seq)
}

func (t *mapTabWidget) refreshViewLoadingProgress() {
	if t == nil || !t.warmupDone || t.mapClient == nil || t.viewLoadingLayer == nil || t.viewLoadingBar == nil {
		return
	}
	if t.loadingLayer != nil && t.loadingLayer.Visible() {
		t.viewLoadingLayer.Hide()

		return
	}

	state, size, tileSize := t.warmupSnapshot()
	urls := visibleMapTileURLs(t.tileSource, state, size, tileSize)
	progress, ok := mapwidgets.MapTileClientLoadProgress(t.mapClient, urls)
	if !ok || progress.Total <= 0 || progress.Cached >= progress.Total || progress.InFlight <= 0 {
		t.viewLoadingLayer.Hide()

		return
	}
	value := float64(progress.Cached) / float64(progress.Total)
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	t.viewLoadingBar.SetValue(value)
	t.viewLoadingLayer.Show()
}

// drawnMapNode holds the node values that the markers and circles are drawn from.
type drawnMapNode struct {
	coordinate    mapCoordinate
	tooltip       string
	precisionBits uint32
}

func drawnMapNodes(nodes []domain.Node) map[string]drawnMapNode {
	drawn := make(map[string]drawnMapNode, len(nodes))
	for _, node := range nodes {
		coord, ok := nodeCoordinate(node)
		if !ok {
			continue
		}
		entry := drawnMapNode{coordinate: coord, tooltip: mapMarkerTooltip(node)}
		if node.PositionPrecisionBits != nil {
			entry.precisionBits = *node.PositionPrecisionBits
		}
		drawn[node.NodeID] = entry
	}

	return drawn
}

func (t *mapTabWidget) setNodes(nodes []domain.Node, initial bool) {
	redraw := initial || !maps.Equal(drawnMapNodes(t.nodes), drawnMapNodes(nodes))
	t.nodes = append([]domain.Node(nil), nodes...)
	mapLogger.Debug("updating map nodes", "initial", initial, "node_count", len(t.nodes))
	// A saved viewport counts as centred, or every start would replace it.
	if !t.autoCentered {
		zoom := t.viewState.Zoom
		if zoom == 0 {
			zoom = mapDefaultZoom
		}
		if t.centerToPreferred(zoom) {
			mapLogger.Info("auto-centered map viewport", "zoom", t.viewState.Zoom, "x", t.viewState.X, "y", t.viewState.Y)
			t.autoCentered = true
			redraw = true
			// Moving the map before there were positions has saved a viewport
			// which this one replaces, or the next start would bring it back.
			if atomic.LoadUint64(&t.viewportPersistSeq) > 0 {
				t.scheduleViewportPersist()
			}
		} else {
			mapLogger.Debug("skipped auto-centering: no suitable node coordinates")
		}
	}
	// Most node updates change nothing on the map, and redrawing replaces the
	// markers, which closes an open tooltip and hides a hovered precision circle.
	if redraw {
		t.renderMarkers()
	}
}

func mapMarkerResource(variant fyne.ThemeVariant) fyne.Resource {
	res := resources.UIIconResource(resources.UIIconMapNodeMarker, variant)
	if res != nil {
		return res
	}

	return resources.UIIconResource(resources.UIIconMapNodeMarker, theme.VariantDark)
}

func (t *mapTabWidget) applyThemeVariant(variant fyne.ThemeVariant) {
	if t == nil || t.markerVariant == variant {
		return
	}
	mapLogger.Debug("applying map marker theme", "from", t.markerVariant, "to", variant)
	t.markerVariant = variant
	t.renderMarkers()
}

func (t *mapTabWidget) applyMapDisplayConfig(cfg config.MapDisplayConfig) {
	if t == nil {
		return
	}

	nextShow := cfg.ShowPrecisionCircles
	nextOnlyOnHover := cfg.ShowPrecisionCirclesOnlyOnHover
	if !nextShow {
		nextOnlyOnHover = false
	}
	if t.showPrecisionCircles == nextShow &&
		t.showPrecisionCirclesOnlyOnHover == nextOnlyOnHover {
		return
	}

	t.showPrecisionCircles = nextShow
	t.showPrecisionCirclesOnlyOnHover = nextOnlyOnHover
	if !t.showPrecisionCirclesOnlyOnHover {
		t.hoveredNodeID = ""
	}
	t.renderCircles()
}

func (t *mapTabWidget) centerToPreferred(zoom int) bool {
	localID := ""
	if t.localNodeID != nil {
		localID = t.localNodeID()
	}
	center, ok := chooseMapCenter(t.nodes, localID)
	if !ok {
		mapLogger.Debug("map center was not resolved", "node_count", len(t.nodes), "local_node_id", localID)

		return false
	}

	mapLogger.Debug("map center resolved", "lat", center.Latitude, "lng", center.Longitude, "zoom", zoom)
	target := centerCoordinateToViewport(center, zoom)
	t.panToViewport(target)

	return true
}

func (t *mapTabWidget) panToViewport(target mapViewportState) {
	mapLogger.Debug(
		"panning map to viewport",
		"from_zoom", t.viewState.Zoom,
		"from_x", t.viewState.X,
		"from_y", t.viewState.Y,
		"to_zoom", target.Zoom,
		"to_x", target.X,
		"to_y", target.Y,
	)
	target.Zoom = max(0, min(mapMaxZoom, target.Zoom))
	t.viewState = target
	t.applyViewState()
}

// applyViewState puts the map widget exactly at viewState. The widget keeps its own
// position with an offset we can't read, so moving both step by step lets them drift apart.
func (t *mapTabWidget) applyViewState() {
	center := viewportCenterCoordinate(t.viewState)
	t.mapWidget.Zoom(t.viewState.Zoom)
	t.mapWidget.PanToLatLon(center.Latitude, center.Longitude)
}

func (t *mapTabWidget) renderMarkers() {
	if t.tooltipManager != nil {
		t.tooltipManager.Hide(nil)
	}
	t.hoveredNodeID = ""
	t.markerLayer.Objects = nil

	positionedNodes := 0
	visibleMarkers := 0
	size := t.markerLayer.Size()
	tileSize := mapTileLogicalSizeForObject(t.mapWidget)
	for _, node := range t.nodes {
		coord, ok := nodeCoordinate(node)
		if !ok {
			continue
		}
		positionedNodes++

		pos, ok := projectCoordinateToScreenWithTileSize(coord, t.viewState, size, tileSize)
		if !ok {
			continue
		}
		if !isMarkerVisible(pos, size) {
			continue
		}
		visibleMarkers++

		marker := mapwidgets.NewMapMarkerWidget(mapMarkerResource(t.markerVariant), mapMarkerTooltip(node), t.tooltipManager)
		nodeID := node.NodeID
		marker.SetHoverChangeHandler(func(hovered bool) {
			t.handleMarkerHoverChanged(nodeID, hovered)
		})
		markerSize := marker.MinSize()
		marker.Resize(markerSize)
		marker.Move(fyne.NewPos(
			pos.X-markerSize.Width/2,
			pos.Y-markerSize.Height,
		))
		t.markerLayer.Add(marker)
	}

	if positionedNodes == 0 {
		t.emptyLabel.Show()
	} else {
		t.emptyLabel.Hide()
	}
	t.markerLayer.Refresh()
	t.renderCircles()
	t.emptyLayer.Refresh()
	mapLogger.Debug(
		"rendered map markers",
		"total_nodes", len(t.nodes),
		"positioned_nodes", positionedNodes,
		"visible_markers", visibleMarkers,
		"zoom", t.viewState.Zoom,
		"x", t.viewState.X,
		"y", t.viewState.Y,
	)
	t.scheduleViewLoadingProgressRefresh()
}

func (t *mapTabWidget) handleMarkerHoverChanged(nodeID string, hovered bool) {
	if t == nil || !t.showPrecisionCirclesOnlyOnHover {
		return
	}

	if hovered {
		if t.hoveredNodeID == nodeID {
			return
		}
		t.hoveredNodeID = nodeID
		t.renderCircles()

		return
	}
	if t.hoveredNodeID != nodeID {
		return
	}

	t.hoveredNodeID = ""
	t.renderCircles()
}

func (t *mapTabWidget) renderCircles() {
	if t == nil || t.circleLayer == nil {
		return
	}
	if !t.showPrecisionCircles {
		t.circleLayer.Objects = nil
		t.circleLayer.Refresh()

		return
	}
	if t.showPrecisionCirclesOnlyOnHover && t.hoveredNodeID == "" {
		t.circleLayer.Objects = nil
		t.circleLayer.Refresh()

		return
	}

	size := t.circleLayer.Size()
	if size.Width <= 0 || size.Height <= 0 {
		size = t.markerLayer.Size()
	}
	tileSize := mapTileLogicalSizeForObject(t.mapWidget)
	circles := make([]fyne.CanvasObject, 0, len(t.nodes))
	for _, node := range t.nodes {
		if t.showPrecisionCirclesOnlyOnHover && node.NodeID != t.hoveredNodeID {
			continue
		}

		coord, ok := nodeCoordinate(node)
		if !ok || node.PositionPrecisionBits == nil {
			continue
		}
		radiusMeters, ok := precisionBitsToRadiusMeters(*node.PositionPrecisionBits)
		if !ok {
			continue
		}
		radiusPx, ok := radiusMetersToPixelsAtZoom(coord.Latitude, t.viewState.Zoom, tileSize, radiusMeters)
		if !ok || radiusPx < mapMinCirclePixelRadius {
			continue
		}
		if radiusPx > mapMaxCirclePixelRadius {
			radiusPx = mapMaxCirclePixelRadius
		}

		pos, ok := projectCoordinateToScreenWithTileSize(coord, t.viewState, size, tileSize)
		if !ok {
			continue
		}

		baseColor := mapCircleColorForNode(node.NodeID)
		fill := baseColor
		fill.A = 48
		stroke := baseColor
		stroke.A = 90
		circle := canvas.NewCircle(fill)
		circle.StrokeColor = stroke
		circle.StrokeWidth = 1.5
		diameter := float32(radiusPx * 2)
		circle.Resize(fyne.NewSize(diameter, diameter))
		circle.Move(fyne.NewPos(
			pos.X-float32(radiusPx),
			pos.Y-float32(radiusPx),
		))
		circles = append(circles, circle)
	}

	t.circleLayer.Objects = circles
	t.circleLayer.Refresh()
}

func precisionBitsToRadiusMeters(bits uint32) (float64, bool) {
	if bits == 0 || bits > 31 {
		return 0, false
	}

	return 23905787.925008 * math.Pow(0.5, float64(bits)), true
}

func radiusMetersToPixelsAtZoom(latitude float64, zoom int, tileSize float64, radiusMeters float64) (float64, bool) {
	if radiusMeters <= 0 {
		return 0, false
	}
	if zoom < 0 {
		zoom = 0
	}
	if zoom > 19 {
		zoom = 19
	}
	if tileSize <= 0 {
		tileSize = float64(mapTileSize)
	}

	lat := max(-mapMaxLatitudeMerc, min(mapMaxLatitudeMerc, latitude))
	metersPerPixel := math.Cos(lat*math.Pi/180) * mapEarthCircumferenceMeters / (tileSize * math.Pow(2, float64(zoom)))
	if metersPerPixel <= 0 || math.IsNaN(metersPerPixel) || math.IsInf(metersPerPixel, 0) {
		return 0, false
	}

	return radiusMeters / metersPerPixel, true
}

func mapCircleColorForNode(nodeID string) color.NRGBA {
	hasher := fnv.New32a()
	_, _ = hasher.Write([]byte(nodeID))
	hue := float64(hasher.Sum32() % 360)

	return hsvToNRGBA(hue, 0.68, 0.92)
}

func hsvToNRGBA(h, s, v float64) color.NRGBA {
	if s <= 0 {
		gray := clampColorByte(v * 255)

		return color.NRGBA{R: gray, G: gray, B: gray, A: 255}
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}

	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}

	return color.NRGBA{
		R: clampColorByte((r + m) * 255),
		G: clampColorByte((g + m) * 255),
		B: clampColorByte((b + m) * 255),
		A: 255,
	}
}

func clampColorByte(value float64) uint8 {
	if math.IsNaN(value) || value <= 0 {
		return 0
	}
	if value >= 255 {
		return 255
	}

	// #nosec G115 -- value is clamped to [0,255] before converting to uint8.
	return uint8(math.Round(value))
}

func isMarkerVisible(pos fyne.Position, size fyne.Size) bool {
	if size.Width <= 0 || size.Height <= 0 {
		return false
	}
	if pos.X < -mapMarkerOutsidePad || pos.Y < -mapMarkerOutsidePad {
		return false
	}
	if pos.X > size.Width+mapMarkerOutsidePad || pos.Y > size.Height+mapMarkerOutsidePad {
		return false
	}

	return true
}

func mapMarkerTooltip(node domain.Node) string {
	name := nodeDisplayName(node)
	if name == "" {
		name = node.NodeID
	}
	if name == node.NodeID {
		return name
	}

	return fmt.Sprintf("%s (%s)", name, node.NodeID)
}

func (t *mapTabWidget) CreateRenderer() fyne.WidgetRenderer {
	objects := []fyne.CanvasObject{
		t.mapWidget,
		t.interactionLayer,
		t.circleLayer,
		t.markerLayer,
		t.emptyLayer,
		t.controlPanel,
		t.loadingLayer,
		t.viewLoadingLayer,
		t.tooltipLayer,
	}

	return &mapTabRenderer{
		tab:     t,
		objects: objects,
	}
}

type mapTabRenderer struct {
	tab     *mapTabWidget
	objects []fyne.CanvasObject
}

func (r *mapTabRenderer) Layout(size fyne.Size) {
	for _, obj := range []fyne.CanvasObject{
		r.tab.mapWidget,
		r.tab.interactionLayer,
		r.tab.circleLayer,
		r.tab.markerLayer,
		r.tab.emptyLayer,
		r.tab.loadingLayer,
		r.tab.viewLoadingLayer,
		r.tab.tooltipLayer,
	} {
		obj.Move(fyne.NewPos(0, 0))
		obj.Resize(size)
	}

	panelSize := r.tab.controlPanel.MinSize()
	padding := theme.Padding()
	r.tab.controlPanel.Resize(panelSize)
	r.tab.controlPanel.Move(fyne.NewPos(
		max(0, size.Width-panelSize.Width-padding),
		padding,
	))

	if r.tab.lastCanvasSize != size {
		r.tab.lastCanvasSize = size
		r.tab.renderMarkers()
	}
	if r.tab.loadingEnabled && r.tab.warmupDone && !r.tab.firstFrameLogged && size.Width > 0 && size.Height > 0 {
		r.tab.firstFrameLogged = true
		elapsed := time.Duration(0)
		if !r.tab.firstShownAt.IsZero() {
			elapsed = time.Since(r.tab.firstShownAt)
		}
		mapLogger.Info(
			"rendered first visible map frame",
			"elapsed_since_tab_open", elapsed,
			"canvas_width", int(size.Width),
			"canvas_height", int(size.Height),
		)
		mapLogger.Info(
			"map open benchmark",
			"benchmark", "map_open",
			"cache_state", r.tab.benchmarkCache,
			"elapsed_to_first_frame", elapsed,
			"warmup_duration", r.tab.benchmarkWarmup,
			"warmup_tile_count", r.tab.benchmarkTiles,
			"warmup_ok", r.tab.benchmarkOK,
			"warmup_failed", r.tab.benchmarkFailed,
		)
	}
}

func (r *mapTabRenderer) MinSize() fyne.Size {
	return fyne.NewSize(180, 120)
}

func (r *mapTabRenderer) Refresh() {
	for _, obj := range r.objects {
		obj.Refresh()
	}
	r.Layout(r.tab.Size())
}

func (r *mapTabRenderer) Destroy() {}

func (r *mapTabRenderer) Objects() []fyne.CanvasObject {
	return r.objects
}

func (t *mapTabWidget) handleMapScroll(event *fyne.ScrollEvent) {
	if t == nil || event == nil {
		return
	}
	if t.isOverControlPanel(event.Position) {
		t.scrollAccumulator = 0

		return
	}

	delta := event.Scrolled
	primary := delta.DY
	if math.Abs(float64(delta.DX)) > math.Abs(float64(primary)) {
		primary = delta.DX
	}
	if primary == 0 {
		return
	}
	t.scrollAccumulator += primary

	changed := false
	for t.scrollAccumulator >= mapScrollZoomStep {
		t.viewState.ZoomIn()
		t.applyDirectionalZoomPan(true, event.Position)
		t.scrollAccumulator -= mapScrollZoomStep
		changed = true
	}
	for t.scrollAccumulator <= -mapScrollZoomStep {
		t.viewState.ZoomOut()
		t.scrollAccumulator += mapScrollZoomStep
		changed = true
	}
	if changed {
		if t.tooltipManager != nil {
			t.tooltipManager.Hide(nil)
		}
		t.applyViewState()
		mapLogger.Debug("map viewport changed by scroll", "zoom", t.viewState.Zoom, "x", t.viewState.X, "y", t.viewState.Y)
		t.renderMarkers()
		t.scheduleViewportPersist()
	}
}

func (t *mapTabWidget) applyDirectionalZoomPan(zoomIn bool, cursor fyne.Position) {
	if t == nil {
		return
	}

	size := t.Size()
	if size.Width <= 0 || size.Height <= 0 {
		size = t.lastCanvasSize
	}
	if size.Width <= 0 || size.Height <= 0 {
		return
	}

	halfWidth := size.Width / 2
	halfHeight := size.Height / 2
	if halfWidth <= 0 || halfHeight <= 0 {
		return
	}

	dxNorm := (cursor.X - halfWidth) / halfWidth
	dyNorm := (cursor.Y - halfHeight) / halfHeight
	dxNorm = max(-1, min(1, dxNorm))
	dyNorm = max(-1, min(1, dyNorm))

	xSteps := mapZoomFocusPanSteps(dxNorm)
	ySteps := mapZoomFocusPanSteps(dyNorm)
	if !zoomIn {
		xSteps = -xSteps
		ySteps = -ySteps
	}

	xCount := xSteps
	if xCount < 0 {
		xCount = -xCount
	}
	for i := 0; i < xCount; i++ {
		if xSteps > 0 {
			t.viewState.PanEast()
		} else {
			t.viewState.PanWest()
		}
	}
	yCount := ySteps
	if yCount < 0 {
		yCount = -yCount
	}
	for i := 0; i < yCount; i++ {
		if ySteps > 0 {
			t.viewState.PanSouth()
		} else {
			t.viewState.PanNorth()
		}
	}
}

func mapZoomFocusPanSteps(norm float32) int {
	absNorm := float32(math.Abs(float64(norm)))
	if absNorm < mapZoomFocusDeadZoneRatio {
		return 0
	}

	steps := 1
	if absNorm >= mapZoomFocusBoostRatio {
		steps = 2
	}
	if norm < 0 {
		return -steps
	}

	return steps
}

func visibleMapTileURLs(tileSource string, view mapViewportState, canvasSize fyne.Size, tileSize float64) []string {
	if tileSource == "" {
		return nil
	}
	if view.Zoom < 0 {
		view.Zoom = 0
	}
	if view.Zoom > 19 {
		view.Zoom = 19
	}
	if tileSize <= 0 {
		tileSize = float64(mapTileSize)
	}
	w := float64(canvasSize.Width)
	h := float64(canvasSize.Height)
	if w <= 0 {
		w = 1000
	}
	if h <= 0 {
		h = 700
	}

	midTileX := (w - tileSize*2) / 2
	midTileY := (h - tileSize*2) / 2
	if view.Zoom == 0 {
		midTileX += tileSize / 2
		midTileY += tileSize / 2
	}

	count := 1 << view.Zoom
	mx := view.X + int(float32(count)/2-0.5)
	my := view.Y + int(float32(count)/2-0.5)
	firstTileX := mx - int(math.Ceil(midTileX/tileSize))
	firstTileY := my - int(math.Ceil(midTileY/tileSize))

	tiles := make([]string, 0, 32)
	for x := firstTileX; float64(x-firstTileX)*tileSize <= w+tileSize; x++ {
		for y := firstTileY; float64(y-firstTileY)*tileSize <= h+tileSize; y++ {
			if x < 0 || y < 0 || x >= count || y >= count {
				continue
			}
			tiles = append(tiles, fmt.Sprintf(tileSource, view.Zoom, x, y))
		}
	}

	return tiles
}

func prefetchMapTileURLs(
	ctx context.Context,
	client *http.Client,
	urls []string,
	onProgress func(done, total int),
) (okCount, failedCount int) {
	if len(urls) == 0 {
		return 0, 0
	}
	if client == nil {
		return 0, len(urls)
	}

	workers := mapWarmupParallelism
	if workers > len(urls) {
		workers = len(urls)
	}

	jobs := make(chan string)
	results := make(chan error, len(urls))
	var wg sync.WaitGroup
	worker := func() {
		defer wg.Done()
		for rawURL := range jobs {
			results <- prefetchMapTileURL(ctx, client, rawURL)
		}
	}
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker()
	}

	go func() {
		defer close(jobs)
		for _, rawURL := range urls {
			jobs <- rawURL
		}
	}()

	done := 0
	total := len(urls)
	for i := 0; i < total; i++ {
		err := <-results
		done++
		if err != nil {
			failedCount++
		} else {
			okCount++
		}
		if onProgress != nil {
			onProgress(done, total)
		}
	}
	wg.Wait()

	return okCount, failedCount
}

func prefetchMapTileURL(parent context.Context, client *http.Client, rawURL string) error {
	reqCtx, cancel := context.WithTimeout(parent, mapWarmupRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", "meshgo map warmup")
	req.Header.Set(mapwidgets.MapTileFetchModeHeader, mapwidgets.MapTileFetchModeSync)
	// #nosec G704 -- warmup fetches map tiles from the configured tile source URL by design.
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request tile: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	return nil
}

func mapTileCacheState(cacheDir string) (string, error) {
	if cacheDir == "" {
		return "disabled", nil
	}
	warm, err := mapTileCacheHasTiles(cacheDir)
	if err != nil {
		return "unknown", err
	}
	if warm {
		return "warm", nil
	}

	return "cold", nil
}

func mapTileCacheHasTiles(cacheDir string) (bool, error) {
	err := filepath.WalkDir(cacheDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}

			return walkErr
		}
		if d == nil || d.IsDir() {
			return nil
		}
		if filepath.Ext(path) == ".tile" {
			return errMapTileFound
		}

		return nil
	})
	if err == nil {
		return false, nil
	}
	if errors.Is(err, errMapTileFound) {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}

	return false, err
}

func (t *mapTabWidget) handleMapDrag(position fyne.Position, delta fyne.Delta) {
	if t == nil {
		return
	}
	if t.isOverControlPanel(position) {
		t.dragAccumulatorX = 0
		t.dragAccumulatorY = 0

		return
	}
	if delta.DX == 0 && delta.DY == 0 {
		return
	}

	t.dragAccumulatorX += delta.DX
	t.dragAccumulatorY += delta.DY

	changed := false
	for t.dragAccumulatorX >= mapDragPanThreshold {
		// Dragging map right should move viewport west.
		t.viewState.PanWest()
		t.dragAccumulatorX -= mapDragPanThreshold
		changed = true
	}
	for t.dragAccumulatorX <= -mapDragPanThreshold {
		// Dragging map left should move viewport east.
		t.viewState.PanEast()
		t.dragAccumulatorX += mapDragPanThreshold
		changed = true
	}
	for t.dragAccumulatorY >= mapDragPanThreshold {
		// Dragging map down should move viewport north.
		t.viewState.PanNorth()
		t.dragAccumulatorY -= mapDragPanThreshold
		changed = true
	}
	for t.dragAccumulatorY <= -mapDragPanThreshold {
		// Dragging map up should move viewport south.
		t.viewState.PanSouth()
		t.dragAccumulatorY += mapDragPanThreshold
		changed = true
	}
	if changed {
		if t.tooltipManager != nil {
			t.tooltipManager.Hide(nil)
		}
		t.applyViewState()
		mapLogger.Debug("map viewport changed by drag", "zoom", t.viewState.Zoom, "x", t.viewState.X, "y", t.viewState.Y)
		t.renderMarkers()
		t.scheduleViewportPersist()
	}
}

func (t *mapTabWidget) isOverControlPanel(pos fyne.Position) bool {
	if t == nil || t.controlPanel == nil || !t.controlPanel.Visible() {
		return false
	}
	panelPos := t.controlPanel.Position()
	panelSize := t.controlPanel.Size()
	if panelSize.Width <= 0 || panelSize.Height <= 0 {
		return false
	}

	return pos.X >= panelPos.X &&
		pos.X <= panelPos.X+panelSize.Width &&
		pos.Y >= panelPos.Y &&
		pos.Y <= panelPos.Y+panelSize.Height
}

func (t *mapTabWidget) scheduleViewportPersist() {
	if t == nil || t.onViewportChanged == nil {
		return
	}

	state := t.viewState
	seq := atomic.AddUint64(&t.viewportPersistSeq, 1)
	mapLogger.Debug("scheduled map viewport persistence", "seq", seq, "zoom", state.Zoom, "x", state.X, "y", state.Y)
	go func(localSeq uint64, localState mapViewportState) {
		time.Sleep(mapViewportPersistDebounce)
		if atomic.LoadUint64(&t.viewportPersistSeq) != localSeq {
			mapLogger.Debug("skipping stale map viewport persistence", "seq", localSeq)

			return
		}
		mapLogger.Info("persisting map viewport", "zoom", localState.Zoom, "x", localState.X, "y", localState.Y)
		t.onViewportChanged(localState.Zoom, localState.X, localState.Y)
	}(seq, state)
}
