package ui

import (
	"io"
	"log/slog"
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	activityOwn    = "!00000001"
	activitySender = "!00000002"
)

// activityTimers stands in for the timers of the effects.
type activityTimers struct {
	f       *mapFixture
	pending []*activityTimer
}

type activityTimer struct {
	at   time.Time
	done func()
}

func (a *activityTimers) after(wait time.Duration, done func()) func() {
	timer := &activityTimer{at: a.f.clock.Add(wait), done: done}
	a.pending = append(a.pending, timer)

	return func() { timer.done = nil }
}

// running counts the timers which are neither stopped nor done.
func (a *activityTimers) running() int {
	n := 0
	for _, timer := range a.pending {
		if timer.done != nil {
			n++
		}
	}

	return n
}

func (a *activityTimers) advance(d time.Duration) {
	a.f.clock = a.f.clock.Add(d)
	for _, timer := range a.pending {
		if done := timer.done; done != nil && !timer.at.After(a.f.clock) {
			timer.done = nil
			done()
		}
	}
}

func activityFixture(t *testing.T) (*mapFixture, *activityTimers) {
	t.Helper()
	east := mapwidgets.Coordinate{Latitude: testMapPlace.Latitude, Longitude: testMapPlace.Longitude + 0.02}
	f := newMapFixture(t, mapFixtureOptions{
		viewport: config.MapViewportConfig{
			Set: true, Zoom: 14, Latitude: testMapPlace.Latitude, Longitude: testMapPlace.Longitude,
		},
		nodes: []domain.Node{testMapNode(activityOwn, testMapPlace), testMapNode(activitySender, east)},
	})
	timers := &activityTimers{f: f}
	f.tab.activity.after = timers.after
	f.tab.localNodeID = func() string { return activityOwn }

	return f, timers
}

func activityObjects(f *mapFixture) int {
	return len(f.tab.activity.under.Objects) + len(f.tab.activity.over.Objects)
}

// expectIdle checks that nothing of an effect is left.
func expectIdle(t *testing.T, f *mapFixture, timers *activityTimers) {
	t.Helper()
	f.settle()
	if n := activityObjects(f); n != 0 {
		t.Errorf("%d objects left", n)
	}
	if n := timers.running(); n != 0 {
		t.Errorf("%d timers left", n)
	}
	if f.frame != nil {
		t.Error("frames still run")
	}
}

func TestMapActivity_RingFadesAndStopsTheFrames(t *testing.T) {
	f, timers := activityFixture(t)
	f.settle()
	f.tab.showHeard(activitySender, f.clock)

	ring := f.tab.activity.rings[activitySender]
	if ring == nil || f.frame == nil || activityObjects(f) != 2 {
		t.Fatalf("expected a ring with frames, %d objects", activityObjects(f))
	}
	node := f.tab.pins[activitySender]
	center := ring.ring.Position().AddXY(ring.ring.Size().Width/2, ring.ring.Size().Height/2)
	if want := node.pin.Position().AddXY(node.pin.Size().Width/2, node.pin.Size().Width/2); center != want {
		t.Fatalf("ring at %v, want %v", center, want)
	}
	first := ring.ring.StrokeColor
	for range 12 {
		f.runFrame()
	}
	if ring.ring.StrokeColor == first {
		t.Fatal("the ring doesn't fade")
	}
	for range 20 {
		f.runFrame()
	}
	expectIdle(t, f, timers)
}

func TestMapActivity_RingKeepsTheSpacing(t *testing.T) {
	f, _ := activityFixture(t)
	f.tab.showHeard(activitySender, f.clock)
	first := f.tab.activity.rings[activitySender]

	f.clock = f.clock.Add(headerPulseSpacing - time.Millisecond)
	f.tab.showHeard(activitySender, f.clock)
	if f.tab.activity.rings[activitySender] != first {
		t.Fatal("restarted within the spacing")
	}
	f.settle()
	for range 40 {
		f.runFrame()
	}
	f.tab.showHeard(activitySender, f.clock.Add(-headerPulseStale-time.Millisecond))
	if activityObjects(f) != 0 {
		t.Fatal("a stale packet is shown")
	}
	f.tab.showHeard(activitySender, f.clock)
	if activityObjects(f) != 2 {
		t.Fatal("expected the next ring")
	}
}

func TestMapActivity_NothingForWhatCannotBeSeen(t *testing.T) {
	tests := map[string]func(f *mapFixture) string{
		"node without a place": func(*mapFixture) string { return "!00000009" },
		"pin hidden by age": func(f *mapFixture) string {
			node := testMapNode(activitySender, testMapPlace)
			at := f.clock.Add(-mapHideAge - time.Hour)
			node.PositionUpdatedAt, node.LastHeardAt = at, at
			f.tab.setNodes([]domain.Node{testMapNode(activityOwn, testMapPlace), node})

			return activitySender
		},
		"pin outside the view": func(f *mapFixture) string {
			f.tab.setNodes([]domain.Node{testMapNode(activitySender, mapwidgets.Coordinate{Latitude: 10, Longitude: 10})})

			return activitySender
		},
		"layer off": func(f *mapFixture) string {
			f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Activity = false })

			return activitySender
		},
		"tab hidden": func(f *mapFixture) string {
			f.tab.Hide()

			return activitySender
		},
		"window hidden": func(f *mapFixture) string {
			f.tab.setWindowVisible(false)

			return activitySender
		},
	}
	for name, prepare := range tests {
		t.Run(name, func(t *testing.T) {
			f, timers := activityFixture(t)
			id := prepare(f)
			f.settle()
			f.tab.showHeard(id, f.clock)
			f.tab.showMessage(id)
			if activityObjects(f) != 0 || timers.running() != 0 || f.frame != nil {
				t.Fatalf("objects %d, timers %d, frames %t", activityObjects(f), timers.running(), f.frame != nil)
			}
		})
	}
}

func TestMapActivity_StopsWhenOutOfSight(t *testing.T) {
	tests := map[string]func(f *mapFixture){
		"tab hidden":    func(f *mapFixture) { f.tab.Hide() },
		"window hidden": func(f *mapFixture) { f.tab.setWindowVisible(false) },
		"closed":        func(f *mapFixture) { f.tab.close() },
		"layer off": func(f *mapFixture) {
			f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Activity = false })
		},
	}
	for name, leave := range tests {
		t.Run(name, func(t *testing.T) {
			f, timers := activityFixture(t)
			f.settle()
			f.tab.showHeard(activitySender, f.clock)
			f.tab.showMessage(activitySender)
			f.tab.showGateway(activitySender, f.clock)
			if timers.running() != 2 || f.frame == nil {
				t.Fatalf("timers %d, frames %t", timers.running(), f.frame != nil)
			}

			leave(f)

			if activityObjects(f) != 0 || timers.running() != 0 {
				t.Fatalf("objects %d, timers %d", activityObjects(f), timers.running())
			}
			if f.frame != nil {
				t.Fatal("frames still run")
			}
		})
	}
}

func TestMapActivity_StillRingWithoutAnimations(t *testing.T) {
	f, timers := activityFixture(t)
	previous := fyne.CurrentApp()
	fyne.SetCurrentApp(mapStillApp{previous})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })
	f.tab.applyThemeVariant(theme.VariantDark)
	f.settle()

	f.tab.showHeard(activitySender, f.clock)

	if activityObjects(f) != 2 || f.frame != nil || timers.running() != 1 {
		t.Fatalf("objects %d, frames %t, timers %d", activityObjects(f), f.frame != nil, timers.running())
	}
	timers.advance(mapStillRingTime)
	expectIdle(t, f, timers)
}

func TestMapActivity_BalloonStaysAboveThePin(t *testing.T) {
	f, timers := activityFixture(t)
	f.settle()
	f.tab.showMessage(activitySender)
	balloon := f.tab.activity.balloons[activitySender]
	if balloon == nil || f.frame != nil {
		t.Fatal("expected a balloon without frames")
	}
	aboveThePin := func() {
		t.Helper()
		node := f.tab.pins[activitySender]
		image := f.tab.activity.balloons[activitySender].image
		bottom := image.Position().Y + image.Size().Height
		middle := image.Position().X + image.Size().Width/2
		if bottom > node.pin.Position().Y ||
			math.Abs(float64(middle-node.pin.Position().X-node.pin.Size().Width/2)) > 0.01 {
			t.Fatalf("balloon at %v, pin at %v", image.Position(), node.pin.Position())
		}
	}
	aboveThePin()
	before := balloon.image.Position()
	f.drag(fyne.NewPos(100, 500), fyne.Delta{DX: 40, DY: 20}, fyne.Delta{DX: 10})
	f.settle()
	aboveThePin()
	if balloon.image.Position() == before {
		t.Fatal("the balloon didn't move")
	}

	// A further message starts the time again.
	timers.advance(mapBalloonTime - time.Second)
	f.tab.showMessage(activitySender)
	timers.advance(mapBalloonTime - time.Second)
	if activityObjects(f) != 1 {
		t.Fatal("the balloon is gone too early")
	}
	timers.advance(time.Second)
	expectIdle(t, f, timers)
}

func TestMapActivity_GatewayLine(t *testing.T) {
	f, timers := activityFixture(t)
	f.settle()
	f.tab.showGateway(activitySender, f.clock)

	line := f.tab.activity.links[activitySender]
	if line == nil || len(f.tab.activity.under.Objects) != mapDashLimit || f.frame != nil {
		t.Fatal("expected a line without frames")
	}
	shown := func() (first, last *canvas.Line) {
		for _, dash := range line.dashes {
			if dash.Visible() {
				if first == nil {
					first = dash
				}
				last = dash
			}
		}

		return first, last
	}
	first, last := shown()
	tip := func(id string) fyne.Position {
		pin := f.tab.pins[id].pin

		return pin.Position().AddXY(pin.Size().Width/2, pin.Size().Height)
	}
	if first == nil || distance(first.Position1, tip(activitySender)) > 1 ||
		distance(last.Position2, tip(activityOwn)) > float64(mapDashPeriod) {
		t.Fatalf("the line doesn't join the pins: %v, %v", first, last)
	}
	timers.advance(mapGatewayTime)
	expectIdle(t, f, timers)
}

func TestMapActivity_NoGatewayLine(t *testing.T) {
	for name, gateway := range map[string]string{
		"own node":        activityOwn,
		"unknown gateway": "!00000009",
	} {
		t.Run(name, func(t *testing.T) {
			f, timers := activityFixture(t)
			f.settle()
			f.tab.showGateway(gateway, f.clock)
			expectIdle(t, f, timers)
		})
	}
	t.Run("own node without a place", func(t *testing.T) {
		f, timers := activityFixture(t)
		f.tab.localNodeID = func() string { return "!00000009" }
		f.settle()
		f.tab.showGateway(activitySender, f.clock)
		expectIdle(t, f, timers)
	})
}

func TestMapActivity_EffectsEndWithTheirPin(t *testing.T) {
	sender := func(f *mapFixture, age time.Duration) domain.Node {
		node := testMapNode(activitySender, testMapPlace)
		at := f.clock.Add(-age)
		node.PositionUpdatedAt, node.LastHeardAt = at, at

		return node
	}
	tests := map[string]func(f *mapFixture) []domain.Node{
		"node which disappears": func(*mapFixture) []domain.Node { return nil },
		"pin hidden by age": func(f *mapFixture) []domain.Node {
			return []domain.Node{sender(f, mapHideAge+time.Hour)}
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f, timers := activityFixture(t)
			f.settle()
			f.tab.showHeard(activitySender, f.clock)
			f.tab.showMessage(activitySender)
			f.tab.showGateway(activitySender, f.clock)
			if timers.running() != 2 || f.frame == nil {
				t.Fatalf("timers %d, frames %t", timers.running(), f.frame != nil)
			}

			f.tab.setNodes(append(change(f), testMapNode(activityOwn, testMapPlace)))

			f.runFrame()
			expectIdle(t, f, timers)
		})
	}
}

func TestMapActivity_EventsFromTheBus(t *testing.T) {
	messageBus := bus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(messageBus.Close)
	calls := make(chan func(), 16)
	var got mapEvents
	stop := listenMapEvents(messageBus, func(fn func()) { calls <- fn }, func(e mapEvents) { got = e })
	t.Cleanup(stop)

	at := time.Unix(100, 0)
	for range 100 {
		messageBus.Publish(bus.TopicPacketHeard, busmsg.PacketHeard{From: 2, At: at})
	}
	messageBus.Publish(bus.TopicPacketHeard, busmsg.PacketHeard{From: 2, At: at.Add(time.Second)})
	messageBus.Publish(bus.TopicGatewayPacket, busmsg.GatewayPacket{Gateway: 3, From: 2, At: at})
	messageBus.Publish(bus.TopicTextMessage, domain.ChatMessage{
		Direction: domain.MessageDirectionOut, Body: "hi",
	})
	var call func()
	select {
	case call = <-calls:
	case <-time.After(5 * time.Second):
		t.Fatal("no call")
	}
	// The other topics have goroutines of their own.
	time.Sleep(100 * time.Millisecond)
	call()

	if len(calls) != 0 {
		t.Fatalf("%d more calls are pending", len(calls))
	}
	if len(got.heard) != 1 || got.heard["!00000002"] != at.Add(time.Second) ||
		got.gateways["!00000003"] != at || !got.messages[""] {
		t.Fatalf("got %+v", got)
	}
}

func TestMapMessageSender(t *testing.T) {
	in, out := domain.MessageDirectionIn, domain.MessageDirectionOut
	tests := map[string]struct {
		message domain.ChatMessage
		sender  string
		ok      bool
	}{
		"received":       {domain.ChatMessage{Direction: in, MetaJSON: `{"from":"!00000002"}`}, "!00000002", true},
		"own":            {domain.ChatMessage{Direction: out, MetaJSON: `{"from":"!00000001"}`}, "!00000001", true},
		"own, unnamed":   {domain.ChatMessage{Direction: out}, "", true},
		"without sender": {domain.ChatMessage{Direction: in}, "", false},
		"reaction":       {domain.ChatMessage{Direction: in, Emoji: 1, ReplyToDeviceMessageID: "5", MetaJSON: `{"from":"!00000002"}`}, "", false},
		"reply":          {domain.ChatMessage{Direction: in, ReplyToDeviceMessageID: "5", MetaJSON: `{"from":"!00000002"}`}, "!00000002", true},
		"kept by the node": {
			domain.ChatMessage{Direction: in, Delayed: true, MetaJSON: `{"from":"!00000002"}`}, "", false,
		},
		"waypoint's line": {domain.ChatMessage{Direction: in, MetaJSON: `{"from":"!00000002","waypoint_id":7}`}, "!00000002", false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			sender, ok := mapMessageSender(tt.message)
			if ok != tt.ok || ok && sender != tt.sender {
				t.Fatalf("got %q, %t", sender, ok)
			}
		})
	}
}

func TestMapDashes(t *testing.T) {
	view := fyne.NewSize(800, 600)
	tests := map[string]struct {
		from, to fyne.Position
		min, max int
	}{
		"short":              {fyne.NewPos(10, 10), fyne.NewPos(110, 10), 7, 8},
		"longer than dashes": {fyne.NewPos(0, 0), fyne.NewPos(800, 600), 40, 40},
		"far out both ways":  {fyne.NewPos(-1e6, 300), fyne.NewPos(1e6, 300), 40, 40},
		"outside":            {fyne.NewPos(-100, -10), fyne.NewPos(900, -10), 0, 0},
		"past a corner":      {fyne.NewPos(-100, 50), fyne.NewPos(50, -100), 0, 0},
		"one point":          {fyne.NewPos(10, 10), fyne.NewPos(10, 10), 0, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dashes := mapDashes(tt.from, tt.to, view)
			if len(dashes) < tt.min || len(dashes) > tt.max {
				t.Fatalf("%d dashes", len(dashes))
			}
			for _, dash := range dashes {
				for _, end := range dash {
					if end.X < -0.5 || end.Y < -0.5 || end.X > view.Width+0.5 || end.Y > view.Height+0.5 {
						t.Fatalf("%v is outside", end)
					}
				}
			}
		})
	}
}
