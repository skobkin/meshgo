package ui

import (
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapDefaultZoom             = 11
	mapViewportPersistDebounce = 500 * time.Millisecond
	// mapEdgeGap keeps the buttons and the scale bar off the edges.
	mapEdgeGap float32 = 10
)

var mapLogger = slog.With("component", "ui.map")

// mapTileTransport is nil for the default one. Tests replace it, to stay offline.
var mapTileTransport http.RoundTripper

// mapTileUserAgent names the app and where to find it, as OSM's tile policy asks.
func mapTileUserAgent() string {
	return fmt.Sprintf("%s/%s (+%s)", meshapp.Name, meshapp.BuildVersion(), meshapp.SourceURL)
}

// mapTabWidget is the Map tab. All its state belongs to the UI thread.
type mapTabWidget struct {
	widget.BaseWidget

	motion *mapwidgets.Motion
	store  *mapwidgets.TileStore
	source *mapTileSource
	tiles  *mapwidgets.TileLayer
	input  *mapInput

	// now, frames and runOnUI are replaced by tests.
	now     func() time.Time
	frames  func(step func()) (stop func())
	runOnUI func(func())

	// stopFrames is nil while no frames run.
	stopFrames   func()
	tilesPending atomic.Bool
	animated     bool
	press        mapPress
	lastPress    mapClick
	ageing       mapAgeing
	// pinPixels is the canvas scale which the pins were rendered for.
	pinPixels int

	nodes       []domain.Node
	localNodeID func() string
	pins        map[string]*mapNode
	// selected has its marker marked and is the item of the popup; hovered is
	// under the pointer.
	selected, hovered mapSelection
	// onNodeSelected is told of a click on a pin.
	onNodeSelected func(nodeID string)
	// onPinMenu is told of a right click on a pin, at a place on the canvas.
	onPinMenu func(nodeID string, position fyne.Position)

	wp mapWaypointLayer
	// popup is the card of the selected item, nil while closed.
	popup   *mapPopup
	actions mapNodeActions
	// window is the canvas of the app's window, nil until setNodeActions.
	window fyne.Canvas
	// readNodes is nil in a tab without a store.
	readNodes func() []domain.Node

	// layers are the switches of the Layers panel.
	layers     config.MapLayersConfig
	saveLayers func(config.MapLayersConfig)
	// closeLayers is nil while the panel is closed, and layersSize is the tab's
	// size at its opening.
	closeLayers func()
	layersSize  fyne.Size

	activity *mapActivity
	links    *mapLinks

	autoCentered      bool
	userMoved         bool
	viewDirty         bool
	saveTimer         *time.Timer
	onViewportChanged func(zoom int, latitude, longitude float64)

	markerVariant                   fyne.ThemeVariant
	showPrecisionCircles            bool
	showPrecisionCirclesOnlyOnHover bool

	background     *canvas.Rectangle
	nodeLayer      *fyne.Container
	nodeClip       *container.Clip
	repaint        *canvas.Rectangle
	popupLayer     *fyne.Container
	tooltipLayer   *fyne.Container
	tooltipManager *widgets.HoverTooltipManager

	controls    *mapControls
	scaleBar    *mapScaleBar
	attribution *mapAttribution
	progress    *mapProgressBar
	unavailable *mapChip
	emptyNote   *mapChip
	// tilesFailed keeps the note up while the failed tiles are retried.
	tilesFailed bool

	// tileSize is what the pins were placed with.
	tileSize float64
}

func newMapTab(
	store *domain.NodeStore,
	messageBus bus.MessageBus,
	localNodeID func() string,
	paths meshapp.Paths,
	initialViewport config.MapViewportConfig,
	initialDisplay config.MapDisplayConfig,
	initialVariant fyne.ThemeVariant,
	onViewportChanged func(zoom int, latitude, longitude float64),
) fyne.CanvasObject {
	if store == nil {
		mapLogger.Warn("map tab is unavailable: node store is nil")
		placeholder := widget.NewLabel("Map is unavailable")
		placeholder.Wrapping = fyne.TextWrapWord

		return container.NewCenter(placeholder)
	}

	mapLogger.Info(
		"initializing map tab",
		"tile_cache_dir", paths.MapTilesDir,
		"initial_viewport_set", initialViewport.Set,
		"initial_theme", initialVariant,
	)
	view := mapwidgets.Viewport{CenterX: 0.5, CenterY: 0.5}
	if initialViewport.Set {
		view = savedMapViewport(initialViewport)
	}

	tab := newMapTabWidget(view, paths.MapTilesDir, localNodeID)
	// A saved viewport counts as centred, or every start would replace it.
	tab.autoCentered = initialViewport.Set
	tab.onViewportChanged = onViewportChanged
	tab.applyThemeVariant(initialVariant)
	tab.applyMapDisplayConfig(initialDisplay)
	tab.readNodes = store.SnapshotSorted
	tab.activity.stopListening = listenMapEvents(messageBus, scheduleOnUI, tab.showEvents)
	// The tab lives as long as the app, so the listener is never stopped.
	listenNodeStoreChanges(messageBus, func() {
		tab.showNodes(store.SnapshotSorted())
	})
	tab.showNodes(store.SnapshotSorted())
	tab.startAgeing()

	return tab
}

// savedMapViewport reads the saved position. Old configs have tile offsets
// instead of coordinates, and zero offsets mean the same as zero coordinates.
func savedMapViewport(saved config.MapViewportConfig) mapwidgets.Viewport {
	if saved.X != 0 || saved.Y != 0 {
		return mapwidgets.ViewportFromLegacy(saved.Zoom, saved.X, saved.Y)
	}

	return mapwidgets.NewViewport(
		mapwidgets.Coordinate{Latitude: saved.Latitude, Longitude: saved.Longitude},
		float64(saved.Zoom),
	)
}

func newMapTabWidget(view mapwidgets.Viewport, tileCacheDir string, localNodeID func() string) *mapTabWidget {
	tooltipLayer := container.NewWithoutLayout()
	repaint := canvas.NewRectangle(color.Transparent)
	nodeLayer := container.NewWithoutLayout(repaint)
	t := &mapTabWidget{
		motion:         mapwidgets.NewMotion(view),
		now:            time.Now,
		frames:         animateMapFrames,
		runOnUI:        fyne.Do,
		animated:       true,
		layers:         config.Default().UI.MapLayers,
		localNodeID:    localNodeID,
		pins:           make(map[string]*mapNode),
		wp:             newMapWaypointLayer(),
		markerVariant:  theme.VariantDark,
		background:     canvas.NewRectangle(color.Transparent),
		nodeLayer:      nodeLayer,
		nodeClip:       container.NewClip(nodeLayer),
		repaint:        repaint,
		popupLayer:     container.NewWithoutLayout(),
		tooltipLayer:   tooltipLayer,
		tooltipManager: widgets.NewHoverTooltipManager(tooltipLayer),
		scaleBar:       newMapScaleBar(),
		attribution:    newMapAttribution(),
		progress:       newMapProgressBar(),
		unavailable:    newMapChip("Map tiles are unavailable"),
		emptyNote:      newMapChip("No node positions yet"),
	}
	t.store = mapwidgets.NewTileStore(mapwidgets.TileStoreOptions{
		CacheDir:  tileCacheDir,
		UserAgent: mapTileUserAgent(),
		Transport: mapTileTransport,
		OnChange:  t.tilesChangedInBackground,
	})
	t.source = &mapTileSource{store: t.store, shown: func() bool { return t.Visible() }}
	t.tiles = mapwidgets.NewTileLayer(t.source)
	t.input = newMapInput(t)
	t.controls = newMapControls(t)
	t.progress.Hide()
	t.unavailable.Hide()
	t.onNodeSelected = t.nodeSelected
	t.onPinMenu = func(nodeID string, position fyne.Position) {
		if t.actions.Menu != nil {
			t.actions.Menu(nodeID, position)
		}
	}
	t.activity = newMapActivity()
	t.links = newMapLinks()
	t.ExtendBaseWidget(t)

	return t
}

// showNodes takes the nodes as they are now.
func (t *mapTabWidget) showNodes(nodes []domain.Node) {
	t.setNodes(nodes)
	t.refreshPopup()
}

// setNodeActions is how the popup and the pins' menu reach the rest of the app.
func (t *mapTabWidget) setNodeActions(actions mapNodeActions) {
	t.actions = actions
	t.window = actions.Canvas
	t.refreshPopup()
}

// close stops the tile store, the frames and the timers.
func (t *mapTabWidget) close() {
	t.hideLayers()
	t.closePopup()
	t.stopAgeing()
	t.stopWaypointNote()
	t.activity.stopListening()
	t.links.stopListening()
	t.stopLinkHover()
	t.clearActivity()
	t.stopRunningFrames()
	t.store.Close()
}

// resetTiles forgets the loaded tiles, after the cache was cleared.
func (t *mapTabWidget) resetTiles() {
	t.store.Reset()
	t.tilesFailed = false
	t.tiles.TilesChanged()
	t.updateTileStatus()
}

// Show starts the loading of tiles and the ageing of pins again.
func (t *mapTabWidget) Show() {
	t.BaseWidget.Show()
	t.source.resume()
	// The pins have aged meanwhile.
	t.setNodes(t.nodes)
	t.startAgeing()
	t.render()
	t.startWaypointNote()
}

// Hide closes the popup and the panel, and stops the loading of tiles, any movement and the
// timer.
func (t *mapTabWidget) Hide() {
	t.BaseWidget.Hide()
	t.hideLayers()
	t.closePopup()
	t.stopAgeing()
	t.stopWaypointNote()
	t.source.suspend()
	t.halt()
	t.clearActivity()
	t.stopLinkHover()
}

func (t *mapTabWidget) applyThemeVariant(variant fyne.ThemeVariant) {
	// The same notice tells that the animation setting changed.
	t.syncAnimations()
	if t.markerVariant == variant {
		return
	}
	mapLogger.Debug("applying map theme", "from", t.markerVariant, "to", variant)
	t.markerVariant = variant
	t.styleLabels()
	t.Refresh()
}

func (t *mapTabWidget) applyMapDisplayConfig(cfg config.MapDisplayConfig) {
	t.showPrecisionCircles = cfg.ShowPrecisionCircles
	t.showPrecisionCirclesOnlyOnHover = cfg.ShowPrecisionCircles && cfg.ShowPrecisionCirclesOnlyOnHover
	t.render()
}

// scheduleViewportSave saves the view once it has rested for a moment.
func (t *mapTabWidget) scheduleViewportSave() {
	if t.onViewportChanged == nil {
		return
	}
	t.cancelViewportSave()

	view := t.motion.View()
	zoom, center := view.TileLevel(), view.Center()
	save := t.onViewportChanged
	t.saveTimer = time.AfterFunc(mapViewportPersistDebounce, func() {
		mapLogger.Info("persisting map viewport", "zoom", zoom, "lat", center.Latitude, "lon", center.Longitude)
		save(zoom, center.Latitude, center.Longitude)
	})
}

func (t *mapTabWidget) cancelViewportSave() {
	if t.saveTimer != nil {
		t.saveTimer.Stop()
		t.saveTimer = nil
	}
}

func (t *mapTabWidget) CreateRenderer() fyne.WidgetRenderer {
	r := &mapTabRenderer{tab: t}
	r.objects = []fyne.CanvasObject{
		t.background,
		t.tiles,
		// Everything above takes input first; the rest below goes to the map.
		t.input,
		t.nodeClip,
		t.wp.clip,
		t.activity.overClip,
		t.emptyNote,
		t.progress,
		t.unavailable,
		t.wp.note,
		t.scaleBar,
		t.links.legend,
		t.attribution,
		t.controls.box,
		t.popupLayer,
		t.tooltipLayer,
	}
	r.refreshBackground()

	return r
}

type mapTabRenderer struct {
	tab     *mapTabWidget
	objects []fyne.CanvasObject
}

func (r *mapTabRenderer) Layout(size fyne.Size) {
	t := r.tab
	for _, object := range []fyne.CanvasObject{
		t.background, t.tiles, t.input,
		t.nodeClip, t.wp.clip, t.activity.overClip, t.popupLayer, t.tooltipLayer,
	} {
		object.Move(fyne.NewPos(0, 0))
		object.Resize(size)
	}
	pad := theme.Padding()

	controls := t.controls.box.MinSize()
	t.controls.box.Resize(controls)
	t.controls.box.Move(fyne.NewPos(size.Width-controls.Width-mapEdgeGap, mapEdgeGap))

	scale := t.scaleBar.MinSize()
	t.scaleBar.Resize(scale)
	t.scaleBar.Move(fyne.NewPos(mapEdgeGap, size.Height-scale.Height-mapEdgeGap))

	attribution := t.attribution.MinSize()
	t.attribution.Resize(attribution)
	t.attribution.Move(fyne.NewPos(size.Width-attribution.Width, size.Height-attribution.Height))

	t.progress.Move(fyne.NewPos(0, 0))
	t.progress.Resize(fyne.NewSize(size.Width, mapProgressHeight))

	note := t.unavailable.MinSize()
	t.unavailable.Resize(note)
	t.unavailable.Move(fyne.NewPos((size.Width-note.Width)/2, mapProgressHeight+pad))

	empty := t.emptyNote.MinSize()
	t.emptyNote.Resize(empty)
	t.emptyNote.Move(fyne.NewPos((size.Width-empty.Width)/2, (size.Height-empty.Height)/2))

	// The panel stays where it was opened, and its button moves with the edge.
	if size != t.layersSize {
		t.hideLayers()
	}
	t.fitMotion(size)
	t.placeLinkLegend(size)
	t.render()
}

// MinSize also notices a change of the display scale: Fyne calls it before a
// repaint, and there is no other notice.
func (r *mapTabRenderer) MinSize() fyne.Size {
	t := r.tab
	t.rescalePins()
	if t.tileSize != 0 && t.tiles.TileSize() != t.tileSize {
		t.fitMotion(t.Size())
		t.render()
	}

	return fyne.NewSize(180, 120)
}

func (r *mapTabRenderer) Refresh() {
	r.refreshBackground()
	for _, object := range r.objects {
		object.Refresh()
	}
	r.Layout(r.tab.Size())
}

func (r *mapTabRenderer) refreshBackground() {
	r.tab.background.FillColor = nodeThemeColor(r.tab.Theme(), widgets.ChatColorBackground)
}

func (r *mapTabRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *mapTabRenderer) Destroy() {}

// mapTileSource asks the store for tiles only while the tab is shown.
type mapTileSource struct {
	store  *mapwidgets.TileStore
	shown  func() bool
	wanted []mapwidgets.TileKey
}

func (s *mapTileSource) SetWanted(keys []mapwidgets.TileKey) {
	s.wanted = keys
	if s.shown() {
		s.store.SetWanted(keys)
	}
}

func (s *mapTileSource) Image(key mapwidgets.TileKey) *image.RGBA {
	return s.store.Image(key)
}

func (s *mapTileSource) suspend() {
	s.store.SetWanted(nil)
}

func (s *mapTileSource) resume() {
	s.store.SetWanted(s.wanted)
}
