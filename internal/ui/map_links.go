package ui

import (
	"image/color"
	"slices"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	// mapLinkLimit is how many connections "All" draws, the newest ones.
	mapLinkLimit = 500
	// mapLinkHoverDelay keeps lines from flickering while the pointer crosses
	// the map.
	mapLinkHoverDelay = 200 * time.Millisecond
	// mapLinkFadedAlpha is of the other lines, so that the selected node's stand
	// out among all. A wider line would read as a better signal.
	mapLinkFadedAlpha uint8 = 0x90
)

type mapLinkStyle struct {
	color color.NRGBA
	width float32
}

// The colors are fixed, as the tiles are always light, and keep off the orange of
// packet activity. The widths tell the classes apart without the colors.
var (
	mapLinkGood    = mapLinkStyle{rgb(0x15, 0x52, 0xc4), 4}
	mapLinkFair    = mapLinkStyle{rgb(0x9a, 0x72, 0x00), 2.75}
	mapLinkPoor    = mapLinkStyle{rgb(0xb3, 0x12, 0x3b), 1.75}
	mapLinkUnknown = mapLinkStyle{rgb(0x2d, 0x33, 0x3b), 1.5}
)

func mapLinkStyleFor(snr *float64) mapLinkStyle {
	switch {
	case snr == nil:
		return mapLinkUnknown
	case float32(*snr) >= domain.SNRGood:
		return mapLinkGood
	case float32(*snr) >= domain.SNRFair:
		return mapLinkFair
	default:
		return mapLinkPoor
	}
}

// mapLink is a drawn connection between two pins.
type mapLink struct {
	a, b *mapNode
	line *canvas.Line
}

// mapLinks is the layer of the connections between nodes. It belongs to the UI
// thread.
type mapLinks struct {
	// layer is among the node objects, above the precision circles.
	layer  *fyne.Container
	legend *mapLinkLegend

	store *domain.NodeLinkStore
	// pairs are the store's, the one heard last first.
	pairs []domain.NodeLinkPair
	drawn []mapLink
	// lines are kept for reuse.
	lines []*canvas.Line

	// hover is the hovered node once it was hovered for long enough.
	hover     string
	hoverStop func()
	// stale tells that pins have come, gone, moved or changed their visibility.
	stale bool

	// after runs done on the UI thread, unless stop is called first. Tests
	// replace it.
	after         func(wait time.Duration, done func()) (stop func())
	stopListening func()
}

func newMapLinks() *mapLinks {
	legend := newMapLinkLegend()
	legend.Hide()

	return &mapLinks{
		layer:  container.NewWithoutLayout(),
		legend: legend,
		after: func(wait time.Duration, done func()) func() {
			timer := time.AfterFunc(wait, func() { fyne.Do(done) })

			return func() { timer.Stop() }
		},
		stopListening: func() {},
	}
}

// setNodeLinks shows the connections of the store and follows its changes. It
// is the only reader of those, and store may be nil.
func (t *mapTabWidget) setNodeLinks(store *domain.NodeLinkStore) {
	t.links.stopListening()
	t.links.store = store
	t.links.stopListening = func() {}
	if store != nil {
		t.links.stopListening = listenNodeLinkChanges(store.Changes(), t.runOnUI, t.readLinks)
	}
	t.readLinks()
}

// listenNodeLinkChanges calls onChange on the UI thread after the links have
// changed, at most once until it has run.
func listenNodeLinkChanges(changes <-chan struct{}, schedule func(func()), onChange func()) (stop func()) {
	done := make(chan struct{})
	var pending, stopped atomic.Bool
	go func() {
		for {
			select {
			case <-done:
				return
			case <-changes:
			}
			if !pending.CompareAndSwap(false, true) {
				continue
			}
			schedule(func() {
				pending.Store(false)
				if !stopped.Load() {
					onChange()
				}
			})
		}
	}()

	return func() {
		if stopped.CompareAndSwap(false, true) {
			close(done)
		}
	}
}

// readLinks takes the connections as they are now.
func (t *mapTabWidget) readLinks() {
	t.links.pairs = nil
	if t.links.store != nil {
		t.links.pairs = t.links.store.Snapshot(time.Now())
	}
	t.relink()
}

// syncLinks draws anew after a change of the pins.
func (t *mapTabWidget) syncLinks() {
	if t.links.stale {
		t.relink()
	}
}

// linkHover follows the hovered pin, after a delay.
func (t *mapTabWidget) linkHover() {
	links := t.links
	if links.hoverStop != nil {
		links.hoverStop()
		links.hoverStop = nil
	}
	hovered := ""
	if t.hovered.kind == mapItemNode {
		hovered = t.hovered.id
	}
	if hovered == links.hover {
		return
	}
	if links.hover != "" {
		links.hover = ""
		t.relink()
	}
	if hovered == "" {
		return
	}
	links.hoverStop = links.after(mapLinkHoverDelay, func() {
		links.hoverStop = nil
		if t.hovered == nodeSelection(hovered) {
			links.hover = hovered
			t.relink()
		}
	})
}

// stopLinkHover drops the lines of the hovered node, and the timer of one
// which was about to get them.
func (t *mapTabWidget) stopLinkHover() {
	if t.links.hoverStop != nil {
		t.links.hoverStop()
		t.links.hoverStop = nil
	}
	if t.links.hover != "" {
		t.links.hover = ""
		t.relink()
	}
}

// relink picks the connections to draw and gives each a line.
func (t *mapTabWidget) relink() {
	links := t.links
	links.stale = false
	links.drawn = links.drawn[:0]

	mode := t.layers.Connections
	selected := ""
	if t.selected.kind == mapItemNode {
		selected = t.selected.id
	}
	// The one node whose connections are shown, if not all are.
	only := selected
	if only == "" && t.hovered == nodeSelection(links.hover) {
		only = links.hover
	}
	var marked []mapLink
	styles := make(map[*canvas.Line]mapLinkStyle)
	used := 0
	for _, pair := range links.pairs {
		if mode == config.MapConnectionsOff || used == mapLinkLimit {
			break
		}
		a, b := t.pins[pair.A], t.pins[pair.B]
		if a == nil || b == nil || a.hidden || b.hidden || (a.x == b.x && a.y == b.y) {
			continue
		}
		if mode != config.MapConnectionsAll && (only == "" || (pair.A != only && pair.B != only)) {
			continue
		}
		if used == len(links.lines) {
			links.lines = append(links.lines, canvas.NewLine(color.Transparent))
		}
		link := mapLink{a: a, b: b, line: links.lines[used]}
		used++
		styles[link.line] = mapLinkStyleFor(pair.WeakerSNR())
		if selected != "" && (pair.A == selected || pair.B == selected) {
			marked = append(marked, link)
		} else {
			links.drawn = append(links.drawn, link)
		}
	}
	if mode == config.MapConnectionsAll && len(marked) > 0 {
		for _, link := range links.drawn {
			style := styles[link.line]
			style.color.A = mapLinkFadedAlpha
			styles[link.line] = style
		}
	}
	// The newest come on top, and the selected node's above all others.
	slices.Reverse(links.drawn)
	slices.Reverse(marked)
	links.drawn = append(links.drawn, marked...)

	objects := make([]fyne.CanvasObject, len(links.drawn))
	for i, link := range links.drawn {
		style := styles[link.line]
		if link.line.StrokeColor != style.color || link.line.StrokeWidth != style.width {
			link.line.StrokeColor, link.line.StrokeWidth = style.color, style.width
			link.line.Refresh()
		}
		objects[i] = link.line
	}
	links.layer.Objects = objects

	size := t.Size()
	t.placeLinks(t.motion.View(), size)
	t.placeLinkLegend(size)
	canvas.Refresh(t.repaint)
}

// placeLinks moves the lines with their pins. Like render, it refreshes nothing.
func (t *mapTabWidget) placeLinks(view mapwidgets.Viewport, size fyne.Size) {
	for _, link := range t.links.drawn {
		ax, ay := view.ProjectWorld(link.a.x, link.a.y, size, t.tileSize)
		bx, by := view.ProjectWorld(link.b.x, link.b.y, size, t.tileSize)
		from, to, ok := clipSegment(fyne.NewPos(float32(ax), float32(ay)), fyne.NewPos(float32(bx), float32(by)), size)
		// A pin which was moved onto the other one leaves nothing to draw.
		ok = ok && from != to
		if ok {
			link.line.Position1, link.line.Position2 = from, to
		}
		setShown(link.line, ok)
	}
}
