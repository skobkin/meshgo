package ui

import (
	"maps"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"

	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapBalloonTime = 7 * time.Second
	mapGatewayTime = 3 * time.Second
	// mapStillRingTime is how long a ring which doesn't fade is shown.
	mapStillRingTime = time.Second
	// mapGatewayLimit bounds the gateway lines shown at once: each is up to
	// mapDashLimit objects.
	mapGatewayLimit = 8
)

// mapActivity is what the map shows of the packets which arrive: rings around
// pins, balloons of messages and lines from gateways. It belongs to the UI
// thread.
type mapActivity struct {
	// under is below the pins and their names, over above them.
	under, over         *fyne.Container
	underClip, overClip *container.Clip

	// The keys of rings and balloons are node IDs, of links gateway IDs.
	rings    map[string]*mapRing
	balloons map[string]*mapBalloon
	links    map[string]*mapGatewayLine
	// clocks space the rings of one node.
	clocks map[string]*headerPulseClock

	windowHidden bool
	// after runs done on the UI thread, unless stop is called first. Tests
	// replace it.
	after         func(wait time.Duration, done func()) (stop func())
	stopListening func()
}

type mapRing struct {
	halo, ring *canvas.Circle
	// stop is of the timer of a ring which doesn't fade, and nil for one which
	// the frames fade.
	stop func()
	step int
}

type mapBalloon struct {
	image *canvas.Image
	stop  func()
}

type mapGatewayLine struct {
	dashes []*canvas.Line
	stop   func()
}

func newMapActivity() *mapActivity {
	under, over := container.NewWithoutLayout(), container.NewWithoutLayout()

	return &mapActivity{
		under: under, over: over,
		underClip: container.NewClip(under), overClip: container.NewClip(over),
		rings:    make(map[string]*mapRing),
		balloons: make(map[string]*mapBalloon),
		links:    make(map[string]*mapGatewayLine),
		clocks:   make(map[string]*headerPulseClock),
		after: func(wait time.Duration, done func()) func() {
			timer := time.AfterFunc(wait, func() { fyne.Do(done) })

			return func() { timer.Stop() }
		},
		stopListening: func() {},
	}
}

// activityShown reports whether anyone could see an effect.
func (t *mapTabWidget) activityShown() bool {
	return t.layers.Activity && !t.activity.windowHidden && t.Visible()
}

// activityPin is the node's pin, if the node has a place which is shown.
func (t *mapTabWidget) activityPin(nodeID string) (*mapNode, bool) {
	node := t.pins[nodeID]

	return node, node != nil && !node.hidden && t.activityShown()
}

// showHeard puts a ring around the pin of a node whose packet has arrived.
func (t *mapTabWidget) showHeard(nodeID string, at time.Time) {
	node, ok := t.activityPin(nodeID)
	// A pin which is not visible is outside of the view.
	if !ok || !node.pin.Visible() {
		return
	}
	clock := t.activity.clocks[nodeID]
	if clock == nil {
		clock = &headerPulseClock{now: func() time.Time { return t.now() }}
		t.activity.clocks[nodeID] = clock
	}
	if !clock.accepts(at) {
		return
	}
	clock.start(at)
	t.removeRing(nodeID)
	ring := newMapRing()
	t.activity.rings[nodeID] = ring
	if fyne.CurrentApp().Settings().ShowAnimations() {
		t.startFrames()
	} else {
		ring.stop = t.activity.after(mapStillRingTime, func() {
			if t.activity.rings[nodeID] == ring {
				t.removeRing(nodeID)
				t.listActivityObjects()
			}
		})
	}
	t.showActivity()
}

// showMessage puts a balloon over the pin of a node which has sent a text.
func (t *mapTabWidget) showMessage(nodeID string) {
	node, ok := t.activityPin(nodeID)
	if !ok || !node.pin.Visible() {
		return
	}
	t.removeBalloon(nodeID)
	balloon := &mapBalloon{image: newMapBalloonImage(t.Theme(), t.markerVariant)}
	t.activity.balloons[nodeID] = balloon
	balloon.stop = t.activity.after(mapBalloonTime, func() {
		if t.activity.balloons[nodeID] == balloon {
			t.removeBalloon(nodeID)
			t.listActivityObjects()
		}
	})
	t.showActivity()
}

// showGateway draws a line from the gateway which has uplinked a packet to the
// own node.
func (t *mapTabWidget) showGateway(gatewayID string, at time.Time) {
	own := localNodeIDValue(t.localNodeID)
	if t.now().Sub(at) > headerPulseStale || gatewayID == own {
		return
	}
	if _, ok := t.activityPin(gatewayID); !ok {
		return
	}
	if _, ok := t.activityPin(own); !ok {
		return
	}
	if old := t.activity.links[gatewayID]; old != nil {
		old.stop()
		delete(t.activity.links, gatewayID)
	} else if len(t.activity.links) >= mapGatewayLimit {
		return
	}
	line := &mapGatewayLine{dashes: newMapDashLines()}
	t.activity.links[gatewayID] = line
	line.stop = t.activity.after(mapGatewayTime, func() {
		if t.activity.links[gatewayID] == line {
			delete(t.activity.links, gatewayID)
			t.listActivityObjects()
		}
	})
	t.showActivity()
}

func (t *mapTabWidget) removeRing(nodeID string) {
	if ring := t.activity.rings[nodeID]; ring != nil {
		if ring.stop != nil {
			ring.stop()
		}
		delete(t.activity.rings, nodeID)
	}
}

func (t *mapTabWidget) removeBalloon(nodeID string) {
	if balloon := t.activity.balloons[nodeID]; balloon != nil {
		balloon.stop()
		delete(t.activity.balloons, nodeID)
	}
}

// showActivity places what there is and puts it on the screen.
func (t *mapTabWidget) showActivity() {
	t.placeActivity(t.motion.View(), t.Size())
	t.listActivityObjects()
}

// listActivityObjects puts the objects of the effects into their layers.
func (t *mapTabWidget) listActivityObjects() {
	var under, over []fyne.CanvasObject
	for _, id := range slices.Sorted(maps.Keys(t.activity.links)) {
		for _, dash := range t.activity.links[id].dashes {
			under = append(under, dash)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(t.activity.rings)) {
		under = append(under, t.activity.rings[id].halo, t.activity.rings[id].ring)
	}
	for _, id := range slices.Sorted(maps.Keys(t.activity.balloons)) {
		over = append(over, t.activity.balloons[id].image)
	}
	t.activity.under.Objects, t.activity.over.Objects = under, over
	canvas.Refresh(t.repaint)
}

// placeActivity moves the effects with their pins. Like render, it refreshes
// nothing.
func (t *mapTabWidget) placeActivity(view mapwidgets.Viewport, size fyne.Size) {
	dropped := false
	for id, ring := range t.activity.rings {
		node := t.pins[id]
		if node == nil || node.hidden {
			t.removeRing(id)
			dropped = true

			continue
		}
		placeMapRing(ring, node.pin.Position(), node.pin.Size())
		setShown(ring.halo, node.pin.Visible())
		setShown(ring.ring, node.pin.Visible())
	}
	for id, balloon := range t.activity.balloons {
		node := t.pins[id]
		if node == nil || node.hidden {
			t.removeBalloon(id)
			dropped = true

			continue
		}
		placeMapBalloon(balloon.image, node.pin.Position(), node.pin.Size())
		setShown(balloon.image, node.pin.Visible())
	}
	own := t.pins[localNodeIDValue(t.localNodeID)]
	for id, line := range t.activity.links {
		gateway := t.pins[id]
		if gateway == nil || gateway.hidden || own == nil {
			line.stop()
			delete(t.activity.links, id)
			dropped = true

			continue
		}
		fromX, fromY := view.ProjectWorld(gateway.x, gateway.y, size, t.tileSize)
		toX, toY := view.ProjectWorld(own.x, own.y, size, t.tileSize)
		placeMapDashes(line.dashes, mapDashes(
			fyne.NewPos(float32(fromX), float32(fromY)), fyne.NewPos(float32(toX), float32(toY)), size))
	}
	if dropped {
		t.listActivityObjects()
	}
}

// fadeRings is the part of a frame which belongs to the rings.
func (t *mapTabWidget) fadeRings() {
	over := false
	for id, ring := range t.activity.rings {
		if ring.stop != nil {
			continue
		}
		step, running := t.activity.clocks[id].step()
		if !running {
			t.removeRing(id)
			over = true
		} else if step != ring.step {
			fadeMapRing(ring, step)
		}
	}
	if over {
		t.listActivityObjects()
	}
}

// ringsFading reports whether frames are needed for the rings.
func (t *mapTabWidget) ringsFading() bool {
	for _, ring := range t.activity.rings {
		if ring.stop == nil {
			return true
		}
	}

	return false
}

// clearActivity takes all effects away, with their timers and frames.
func (t *mapTabWidget) clearActivity() {
	for id := range t.activity.rings {
		t.removeRing(id)
	}
	for id := range t.activity.balloons {
		t.removeBalloon(id)
	}
	for id, line := range t.activity.links {
		line.stop()
		delete(t.activity.links, id)
	}
	clear(t.activity.clocks)
	t.listActivityObjects()
	if !t.motion.Active() && !t.tilesPending.Load() {
		t.stopRunningFrames()
	}
}

// setWindowVisible tells whether the window is shown, which the tab can't see.
func (t *mapTabWidget) setWindowVisible(visible bool) {
	t.activity.windowHidden = !visible
	if !visible {
		t.clearActivity()
	}
}
