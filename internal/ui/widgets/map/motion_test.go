package mapwidgets

import (
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
)

const (
	testFrame    = 16 * time.Millisecond
	testTileSize = float64(baseTileSize)
)

var testMapSize = fyne.NewSize(800, 600)

type motionClock struct {
	*Motion
	now time.Time
}

func newTestMotion(zoom float64) *motionClock {
	m := NewMotion(Viewport{CenterX: 0.5, CenterY: 0.4, Zoom: zoom})
	m.SetSize(testMapSize, testTileSize)

	return &motionClock{Motion: m, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

// run steps frame by frame for the duration, while there is anything to do.
func (c *motionClock) run(d time.Duration, each func()) {
	for end := c.now.Add(d); c.now.Before(end); {
		c.now = c.now.Add(testFrame)
		if c.Active() {
			c.Step(c.now)
		}
		if each != nil {
			each()
		}
	}
}

func (c *motionClock) settle(t *testing.T) {
	t.Helper()
	c.run(3*time.Second, nil)
	if c.Active() {
		t.Fatalf("still active: %+v", c.View())
	}
	if zoom := c.View().Zoom; zoom != math.Round(zoom) || int(zoom) != c.TargetView().TileLevel() {
		t.Fatalf("zoom %v, target level %d", zoom, c.TargetView().TileLevel())
	}
}

// offset is how many pixels the content moved from the first view to the second.
func offset(from, to Viewport) (x, y float64) {
	world := to.worldPixels(testTileSize)

	return (from.CenterX - to.CenterX) * world, (from.CenterY - to.CenterY) * world
}

func TestMotionDragIsExact(t *testing.T) {
	for _, animated := range []bool{true, false} {
		c := newTestMotion(12)
		c.SetAnimated(animated)
		start := c.View()
		c.Drag(3, -2, c.now)
		c.Drag(0.5, 7, c.now.Add(testFrame))
		x, y := offset(start, c.View())
		if math.Abs(x-3.5) > 1e-6 || math.Abs(y-5) > 1e-6 {
			t.Errorf("animated %v: moved %v, %v", animated, x, y)
		}
	}
}

func TestMotionZoomKeepsPointUnderCursor(t *testing.T) {
	const x, y = 650, 120
	for name, act := range map[string]func(c *motionClock){
		"notch":    func(c *motionClock) { c.Scroll(25, x, y, c.now) },
		"out":      func(c *motionClock) { c.Scroll(-37, x, y, c.now) },
		"touchpad": func(c *motionClock) { c.Scroll(7, x, y, c.now) },
		"button":   func(c *motionClock) { c.ZoomBy(3, x, y, c.now) },
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestMotion(18)
			c.SetView(Viewport{CenterX: 0.3, CenterY: 0.4, Zoom: 12})
			worldX, worldY := c.View().UnprojectWorld(x, y, testMapSize, testTileSize)
			check := func() {
				gotX, gotY := c.View().ProjectWorld(worldX, worldY, testMapSize, testTileSize)
				if math.Abs(gotX-x) > 0.01 || math.Abs(gotY-y) > 0.01 {
					t.Fatalf("point at %v, %v at zoom %v", gotX, gotY, c.View().Zoom)
				}
			}
			act(c)
			c.run(time.Second, check)
			c.settle(t)
			check()
		})
	}
}

func TestMotionCursorMovesBetweenEvents(t *testing.T) {
	c := newTestMotion(10)
	c.Scroll(25, 100, 100, c.now)
	c.run(48*time.Millisecond, nil)
	worldX, worldY := c.View().UnprojectWorld(700, 500, testMapSize, testTileSize)
	c.Scroll(25, 700, 500, c.now)
	c.run(time.Second, func() {
		x, y := c.View().ProjectWorld(worldX, worldY, testMapSize, testTileSize)
		if math.Abs(x-700) > 0.01 || math.Abs(y-500) > 0.01 {
			t.Fatalf("point at %v, %v", x, y)
		}
	})
}

func TestMotionSingleNotch(t *testing.T) {
	tests := []struct {
		name     string
		dy, want float64
	}{
		{"x11", 25, 13},
		{"wayland", 37, 13},
		{"fast", 25 * 125, 13},
		{"out", -25, 11},
		{"out wayland", -37, 11},
		{"huge", -1e30, 11},
	}
	for _, tt := range tests {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(12)
			c.SetAnimated(animated)
			c.Scroll(tt.dy, 400, 300, c.now)
			if animated {
				c.run(testFrame, nil)
				if c.View().Zoom == 12 {
					t.Errorf("%s: no movement in the first frame", tt.name)
				}
				c.run(250*time.Millisecond, nil)
			}
			if c.View().Zoom != tt.want || c.Active() {
				t.Errorf("%s, animated %v: zoom %v, active %v", tt.name, animated, c.View().Zoom, c.Active())
			}
		}
	}
}

func TestMotionSwipeSpeed(t *testing.T) {
	for name, dy := range map[string]float64{"x11": 25, "wayland": 3, "out": -25, "fast": 25 * 125} {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(dyZoom(dy))
			c.SetAnimated(animated)
			start, last := c.View().Zoom, c.View().Zoom
			for range 100 { // one second
				c.Scroll(dy, 400, 300, c.now)
				c.now = c.now.Add(10 * time.Millisecond)
				c.Step(c.now)
				zoom := c.View().Zoom
				if animated && math.Abs(zoom-last) > minZoomSpeed*0.01+zoomSnap {
					t.Fatalf("%s: jumped from %v to %v", name, last, zoom)
				}
				last = zoom
			}
			c.settle(t)
			levels := math.Abs(c.View().Zoom - start)
			if levels < 4 || levels > minZoomSpeed+denseZoomLead {
				t.Errorf("%s, animated %v: %v levels in a second", name, animated, levels)
			}
		}
	}
}

// dyZoom leaves room for a swipe in the direction of dy.
func dyZoom(dy float64) float64 {
	if dy < 0 {
		return 17
	}

	return 2
}

func TestMotionSmallValuesSettle(t *testing.T) {
	tests := []struct {
		name   string
		values []float64
		want   float64
	}{
		{"back to the start", []float64{5, 5}, 12},
		{"next level", []float64{5, 5, 5, 5}, 13},
		{"out", []float64{-6, -6, -6}, 11},
	}
	for _, tt := range tests {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(12)
			c.SetAnimated(animated)
			fractional := false
			for _, dy := range tt.values {
				c.Scroll(dy, 400, 300, c.now)
				c.run(48*time.Millisecond, nil)
				fractional = fractional || c.View().Zoom != math.Round(c.View().Zoom)
			}
			if fractional != animated {
				t.Errorf("%s, animated %v: fractional %v", tt.name, animated, fractional)
			}
			c.settle(t)
			if c.View().Zoom != tt.want {
				t.Errorf("%s, animated %v: zoom %v", tt.name, animated, c.View().Zoom)
			}
		}
	}
}

func TestMotionReversal(t *testing.T) {
	c := newTestMotion(12)
	c.Scroll(25, 400, 300, c.now)
	c.run(48*time.Millisecond, nil)
	c.Scroll(25, 400, 300, c.now)
	c.run(48*time.Millisecond, nil)
	shown := c.View().Zoom
	c.Scroll(-25, 400, 300, c.now)
	if want := int(math.Ceil(shown - 1)); c.TargetView().TileLevel() != want {
		t.Fatalf("shown %v: target %d, want %d", shown, c.TargetView().TileLevel(), want)
	}
	c.run(testFrame, nil)
	if c.View().Zoom >= shown {
		t.Errorf("still zooming in: %v after %v", c.View().Zoom, shown)
	}
	c.settle(t)

	// Within one window, what was collected is dropped.
	c = newTestMotion(12)
	c.Scroll(25, 400, 300, c.now)
	c.Scroll(-25, 400, 300, c.now)
	c.settle(t)
	if c.View().Zoom != 11 {
		t.Errorf("zoom %v", c.View().Zoom)
	}
}

func TestMotionEasingIsMonotonic(t *testing.T) {
	c := newTestMotion(10)
	c.ZoomBy(1, 400, 300, c.now)
	last := c.View().Zoom
	c.run(100*time.Millisecond, nil)
	c.ZoomBy(1, 400, 300, c.now)
	c.run(time.Second, func() {
		if zoom := c.View().Zoom; zoom < last || zoom > 12 {
			t.Fatalf("zoom %v after %v", zoom, last)
		} else {
			last = zoom
		}
	})
	c.settle(t)
}

func TestMotionZoomBy(t *testing.T) {
	tests := []struct {
		name    string
		start   float64
		presses []float64
		want    float64
	}{
		{"quick presses add up", 5, []float64{1, 1, 1, 1, 1}, 10},
		{"both ways", 5, []float64{1, 1, -1}, 6},
		{"top", 18, []float64{1, 1, 1}, 19},
		{"bottom", 1, []float64{-1, -1, -1}, 0},
		{"bad input", 5, []float64{math.NaN(), math.Inf(1), 0}, 5},
	}
	for _, tt := range tests {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(tt.start)
			c.SetAnimated(animated)
			for _, levels := range tt.presses {
				c.ZoomBy(levels, 400, 300, c.now)
				c.run(testFrame, nil)
			}
			c.settle(t)
			if c.View().Zoom != tt.want {
				t.Errorf("%s, animated %v: zoom %v", tt.name, animated, c.View().Zoom)
			}
		}
	}
}

func TestMotionScrollLimits(t *testing.T) {
	for _, tt := range []struct{ zoom, dy float64 }{{0, -25}, {19, 25}, {0, -3}, {19, 3}} {
		c := newTestMotion(tt.zoom)
		c.Scroll(tt.dy, 10, 10, c.now)
		c.run(time.Second, func() {
			if c.View().Zoom != tt.zoom {
				t.Fatalf("left the limit %v: %v", tt.zoom, c.View().Zoom)
			}
		})
		c.settle(t)
	}
}

// swipe drags to the right, one event per frame.
func (c *motionClock) swipe(step float64) {
	for range 10 {
		c.now = c.now.Add(testFrame)
		c.Drag(step, 0, c.now)
	}
}

func TestMotionGlide(t *testing.T) {
	tests := []struct {
		name     string
		step     float64
		rest     time.Duration
		animated bool
		glides   bool
	}{
		{"flick", 16, 0, true, true},
		{"very fast", 200, 0, true, true},
		{"rested", 16, 200 * time.Millisecond, true, false},
		{"slow", 1, 0, true, false},
		{"animations off", 16, 0, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestMotion(12)
			c.SetAnimated(tt.animated)
			c.swipe(tt.step)
			c.now = c.now.Add(tt.rest)
			released, start := c.now, c.View()
			c.DragEnd(c.now)
			if c.Active() != tt.glides {
				t.Fatalf("active %v", c.Active())
			}
			last, way := start, 0.0
			var ended time.Duration
			c.run(2*time.Second, func() {
				x, _ := offset(last, c.View())
				if x < 0 {
					t.Fatalf("went back by %v", x)
				}
				if x > 0 {
					ended = c.now.Sub(released)
				}
				last, way = c.View(), way+x
			})
			if !tt.glides {
				if way != 0 {
					t.Errorf("glided %v", way)
				}

				return
			}
			if ended < 300*time.Millisecond || ended > 650*time.Millisecond {
				t.Errorf("glide took %v", ended)
			}
			if way > glideMaxSpeed*glideEase.Seconds()+1 {
				t.Errorf("glided %v", way)
			}
		})
	}
}

func TestMotionPressEndsGlide(t *testing.T) {
	c := newTestMotion(12)
	c.swipe(20)
	c.DragEnd(c.now)
	c.run(48*time.Millisecond, nil)
	view := c.View()
	c.Press(10, 10)
	c.run(time.Second, nil)
	if c.View() != view || c.Active() {
		t.Errorf("moved after a press: %+v, %+v", view, c.View())
	}
}

func TestMotionPanByAddsUp(t *testing.T) {
	for _, animated := range []bool{true, false} {
		c := newTestMotion(12)
		c.SetAnimated(animated)
		start := c.View()
		c.PanBy(100, 0, c.now)
		c.run(32*time.Millisecond, nil)
		c.PanBy(100, -50, c.now)
		c.settle(t)
		x, y := offset(start, c.View())
		if math.Abs(x-200) > 1e-6 || math.Abs(y+50) > 1e-6 {
			t.Errorf("animated %v: moved %v, %v", animated, x, y)
		}
	}
}

func TestMotionMoveTo(t *testing.T) {
	// One screen width at zoom 12 is 800 pixels.
	screen := 800 / (testTileSize * math.Exp2(12))
	tests := []struct {
		name     string
		to       Viewport
		animated bool
	}{
		{"near", Viewport{CenterX: 0.5 + screen, CenterY: 0.4, Zoom: 12}, true},
		{"near and closer", Viewport{CenterX: 0.5 + screen/2, CenterY: 0.4, Zoom: 15}, true},
		{"far", Viewport{CenterX: 0.5 + 3*screen, CenterY: 0.4, Zoom: 12}, false},
		{"other zoom", Viewport{CenterX: 0.5, CenterY: 0.4, Zoom: 16}, false},
	}
	for _, tt := range tests {
		c := newTestMotion(12)
		c.MoveTo(tt.to, c.now)
		if c.Active() != tt.animated || c.TargetView().TileLevel() != int(tt.to.Zoom) {
			t.Errorf("%s: active %v, target %d", tt.name, c.Active(), c.TargetView().TileLevel())
		}
		last, start := c.View(), c.View()
		c.run(testFrame, nil)
		if tt.animated && (c.View().Zoom-start.Zoom > 0.05 || c.View().CenterX-start.CenterX > screen/20) {
			t.Errorf("%s: started with a jump to %+v", tt.name, c.View())
		}
		c.run(time.Second, func() {
			view := c.View()
			if view.CenterX < last.CenterX || view.CenterX > tt.to.CenterX || view.Zoom < last.Zoom {
				t.Fatalf("%s: %+v after %+v", tt.name, view, last)
			}
			last = view
		})
		if c.View() != tt.to {
			t.Errorf("%s: ended at %+v", tt.name, c.View())
		}
	}
}

func TestMotionStrangeTimeAndInput(t *testing.T) {
	c := newTestMotion(12)
	c.Scroll(5, math.NaN(), math.Inf(1), c.now)
	c.Step(c.now)
	c.Step(c.now)
	c.Step(c.now.Add(-time.Hour))
	c.settle(t)

	c.ZoomBy(2, 0, 0, c.now)
	c.Step(c.now.Add(time.Hour))
	if c.Active() || c.View().Zoom != 14 {
		t.Errorf("after a jump ahead: %+v", c.View())
	}

	nan := math.NaN()
	c.Press(nan, nan)
	c.SetSize(fyne.NewSize(0, 0), 0)
	c.Drag(nan, math.Inf(-1), c.now)
	c.Drag(1e300, 1e300, c.now.Add(-time.Second))
	c.DragEnd(c.now)
	c.PanBy(nan, nan, c.now)
	c.Scroll(nan, 0, 0, c.now)
	c.ZoomBy(1, nan, nan, c.now)
	c.MoveTo(Viewport{CenterX: nan, CenterY: nan, Zoom: nan}, c.now)
	c.settle(t)
	if view := c.View(); view != view.Clamped() {
		t.Errorf("bad view %+v", view)
	}

	c.SetView(Viewport{CenterX: 0.5, CenterY: 0.5, Zoom: 7.4})
	if c.View().Zoom != 7 || c.Active() {
		t.Errorf("SetView: %+v", c.View())
	}
}

// feed sends the events as Fyne's loop does: once per frame, everything which has
// arrived by then, followed by the animation.
func (c *motionClock) feed(at []time.Duration, dy []float64, each func()) {
	c.feedFrames(testFrame, at, dy, each)
}

func (c *motionClock) feedFrames(frame time.Duration, at []time.Duration, dy []float64, each func()) {
	start := c.now
	for i := 0; i < len(at); {
		c.now = c.now.Add(frame)
		for ; i < len(at) && at[i] <= c.now.Sub(start); i++ {
			c.Scroll(dy[i], 400, 300, c.now)
			if each != nil {
				each()
			}
		}
		if c.Active() {
			c.Step(c.now)
		}
	}
}

// stream is count events of dy with the gap between them.
func stream(count int, gap time.Duration, dy float64) (at []time.Duration, values []float64) {
	for i := range count {
		at = append(at, time.Duration(i)*gap)
		values = append(values, dy)
	}

	return at, values
}

func TestMotionScrollStreams(t *testing.T) {
	const ms = time.Millisecond
	tests := []struct {
		name      string
		count     int
		gap       time.Duration
		dy        float64
		low, high float64
	}{
		{"notches 30 ms", 5, 30 * ms, 25, 12, 12},
		{"notches 40 ms", 5, 40 * ms, 25, 12, 12},
		{"notches 50 ms", 5, 50 * ms, 25, 13, 13},
		{"notches 60 ms", 5, 60 * ms, 25, 13, 13},
		{"notches 80 ms", 5, 80 * ms, 25, 13, 13},
		{"notches 100 ms", 5, 100 * ms, 25, 13, 13},
		{"notches 150 ms", 5, 150 * ms, 25, 13, 13},
		{"x11 swipe 10 ms", 40, 10 * ms, 25, 11, 13},
		{"x11 swipe 12 ms", 34, 12 * ms, 25, 11, 13},
		{"x11 swipe 15 ms", 27, 15 * ms, 25, 11, 13},
	}
	for _, tt := range tests {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(8)
			c.SetAnimated(animated)
			at, dy := stream(tt.count, tt.gap, tt.dy)
			c.feed(at, dy, nil)
			c.settle(t)
			zoom := c.View().Zoom
			t.Logf("%s, animated %v: %v", tt.name, animated, zoom)
			if zoom < tt.low || zoom > tt.high {
				t.Errorf("%s, animated %v: zoom %v", tt.name, animated, zoom)
			}
		}
	}
}

func TestMotionIgnoresScrollNoise(t *testing.T) {
	for _, gap := range []time.Duration{10 * time.Millisecond, testFrame, 40 * time.Millisecond} {
		for _, sign := range []float64{1, -1} {
			for _, animated := range []bool{true, false} {
				c := newTestMotion(8)
				c.SetAnimated(animated)
				values := []float64{8, 8, 8, -1, 8, 8, -1, 8}
				at, _ := stream(len(values), gap, 0)
				for i := range values {
					values[i] *= sign
				}
				last := 8
				c.feed(at, values, func() {
					level := c.TargetView().TileLevel()
					if float64(level-last)*sign < 0 {
						t.Errorf("gap %v, sign %v, animated %v: level %d after %d", gap, sign, animated, level, last)
					}
					last = level
				})
				c.settle(t)
			}
		}
	}
}

func TestMotionSmallValuesTurnBack(t *testing.T) {
	c := newTestMotion(8)
	at, dy := stream(10, testFrame, 8)
	c.feed(at, dy, nil)
	before := c.View().Zoom
	at, dy = stream(10, testFrame, -3)
	c.feed(at, dy, nil)
	c.settle(t)
	if c.View().Zoom >= before+1 {
		t.Errorf("zoom %v after turning back at %v", c.View().Zoom, before)
	}
}

func TestMotionPressDuringZoom(t *testing.T) {
	for _, drag := range []bool{false, true} {
		for delay := time.Duration(0); delay <= 320*time.Millisecond; delay += testFrame {
			for name, act := range map[string]func(c *motionClock){
				"notch":   func(c *motionClock) { c.Scroll(25, 100, 100, c.now) },
				"buttons": func(c *motionClock) { c.ZoomBy(-3, 400, 300, c.now) },
				"move": func(c *motionClock) {
					c.MoveTo(Viewport{CenterX: 0.5001, CenterY: 0.4, Zoom: 14}, c.now)
				},
			} {
				c := newTestMotion(12)
				act(c)
				level := c.TargetView().TileLevel()
				c.run(delay, nil)

				x, y := 620.0, 180.0
				worldX, worldY := c.View().UnprojectWorld(x, y, testMapSize, testTileSize)
				check := func() {
					gotX, gotY := c.View().ProjectWorld(worldX, worldY, testMapSize, testTileSize)
					if math.Abs(gotX-x) > 0.01 || math.Abs(gotY-y) > 0.01 {
						t.Fatalf("%s after %v, drag %v: slipped to %v, %v from %v, %v", name, delay, drag, gotX, gotY, x, y)
					}
				}
				c.Press(x, y)
				if drag {
					for range 10 {
						c.now = c.now.Add(testFrame)
						x, y = x+7, y-3
						c.Drag(7, -3, c.now)
						c.Step(c.now)
						check()
					}
					// A rest, so that there is no glide.
					c.run(160*time.Millisecond, check)
					c.DragEnd(c.now)
				}
				c.run(time.Second, check)
				c.settle(t)
				if c.View().Zoom != float64(level) {
					t.Errorf("%s after %v, drag %v: zoom %v, want %d", name, delay, drag, c.View().Zoom, level)
				}
			}
		}
	}
}

func TestMotionSwipeOnSlowFrames(t *testing.T) {
	for _, fps := range []int{60, 40, 30, 20} {
		for _, gap := range []time.Duration{10, 12, 15} {
			for _, animated := range []bool{true, false} {
				c := newTestMotion(8)
				c.SetAnimated(animated)
				at, dy := stream(int(400/gap), gap*time.Millisecond, 25)
				c.feedFrames(time.Second/time.Duration(fps), at, dy, nil)
				c.settle(t)
				if zoom := c.View().Zoom; zoom < 11 || zoom > 12 {
					t.Errorf("%d fps, gap %d ms, animated %v: zoom %v", fps, gap, animated, zoom)
				}
			}
		}
	}
}

func TestMotionNoiseNearHalfLevel(t *testing.T) {
	for _, sign := range []float64{1, -1} {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(8)
			c.SetAnimated(animated)
			values := []float64{13 * sign, -sign, sign, -sign}
			at, _ := stream(len(values), testFrame, 0)
			want := 8 + int(sign)
			c.feed(at, values, func() {
				if c.TargetView().TileLevel() != want {
					t.Errorf("sign %v, animated %v: level %d", sign, animated, c.TargetView().TileLevel())
				}
			})
			c.settle(t)
		}
	}
}

func TestMotionNotchBackWithoutAnimations(t *testing.T) {
	for _, gap := range []time.Duration{50 * time.Millisecond, 80 * time.Millisecond, 140 * time.Millisecond} {
		c := newTestMotion(8)
		c.SetAnimated(false)
		at, dy := stream(6, gap, 25)
		dy[5] = -25
		c.feed(at, dy, nil)
		c.settle(t)
		if c.View().Zoom != 12 {
			t.Errorf("gap %v: zoom %v", gap, c.View().Zoom)
		}
	}
}

func TestMotionNotchesAfterBatch(t *testing.T) {
	const ms = time.Millisecond
	// notches adds wheel notches 80 ms apart, the first one after the pause.
	notches := func(at []time.Duration, dy []float64, pause time.Duration, count int) ([]time.Duration, []float64) {
		next := at[len(at)-1] + pause
		for i := range count {
			at = append(at, next+time.Duration(i)*80*ms)
			dy = append(dy, 25)
		}

		return at, dy
	}
	for _, animated := range []bool{true, false} {
		for _, pause := range []time.Duration{60 * ms, 75 * ms, 90 * ms} {
			c := newTestMotion(2)
			c.SetAnimated(animated)
			at, dy := stream(34, 12*ms, 25)
			c.feed(at, dy, nil)
			swiped := c.TargetView().TileLevel()
			// Times count from the frame which delivered the end of the swipe.
			at, dy = notches([]time.Duration{0}, nil, pause, 6)
			at = at[1:]
			c.feed(at, dy, nil)
			c.settle(t)
			if got := int(c.View().Zoom) - swiped; got != 6 {
				t.Errorf("animated %v, pause %v: %d levels after a swipe", animated, pause, got)
			}
		}

		c := newTestMotion(2)
		c.SetAnimated(animated)
		at, dy := notches([]time.Duration{0, 0}, []float64{25, 25}, 80*ms, 8)
		c.feed(at, dy, nil)
		c.settle(t)
		// One level for the batch and one for each notch.
		if got := int(c.View().Zoom) - 2; got != 9 {
			t.Errorf("animated %v: %d levels after a batch", animated, got)
		}
	}
}

// drift is how many pixels of the second view lie between the two centres.
func drift(a, b Viewport) float64 {
	x, y := offset(a, b)

	return math.Hypot(x, y)
}

func TestMotionTargetView(t *testing.T) {
	// The corner of the world, with the pointer beyond it.
	corner := Viewport{CenterX: 0.999, CenterY: 0.001, Zoom: 8}
	middle := Viewport{CenterX: 0.5, CenterY: 0.4, Zoom: 8}
	at := func(v Viewport, zoom float64) Viewport {
		v.Zoom = zoom

		return v
	}
	scroll := func(dy, x, y float64) func(c *motionClock) {
		return func(c *motionClock) { c.Scroll(dy, x, y, c.now) }
	}
	zoomBy := func(levels, x, y float64) func(c *motionClock) {
		return func(c *motionClock) { c.ZoomBy(levels, x, y, c.now) }
	}
	tests := []struct {
		name  string
		start Viewport
		act   func(c *motionClock)
	}{
		{"notch", middle, scroll(25, 650, 120)},
		{"small value up", middle, scroll(20, 650, 120)},
		{"small value back", middle, scroll(8, 650, 120)},
		{"buttons", middle, zoomBy(-3, 100, 500)},
		{"in at the corner", corner, zoomBy(3, 790, 10)},
		{"out at the corner", corner, zoomBy(-3, 790, 10)},
		{"out inside the edge", corner, zoomBy(-3, 10, 590)},
		{"out to zoom 0", at(corner, 2), zoomBy(-5, 790, 590)},
		{"in to zoom 19", at(corner, 17), zoomBy(5, 10, 10)},
		{"notch at zoom 0", at(middle, 0), scroll(-25, 10, 10)},
		{"notch at zoom 19", at(middle, 19), scroll(25, 10, 10)},
		{"move", middle, func(c *motionClock) {
			c.MoveTo(Viewport{CenterX: 0.502, CenterY: 0.401, Zoom: 10}, c.now)
		}},
		{"pan", middle, func(c *motionClock) { c.PanBy(200, -90, c.now) }},
		{"pan over the edge", corner, func(c *motionClock) { c.PanBy(-2000, 2000, c.now) }},
		{"pan and zoom", middle, func(c *motionClock) {
			c.PanBy(200, -90, c.now)
			c.ZoomBy(2, 100, 100, c.now)
		}},
		{"zoom, then pan", middle, func(c *motionClock) {
			c.ZoomBy(2, 100, 100, c.now)
			c.run(48*time.Millisecond, nil)
			c.PanBy(200, -90, c.now)
		}},
		{"press during a zoom", middle, func(c *motionClock) {
			c.ZoomBy(2, 100, 100, c.now)
			c.run(48*time.Millisecond, nil)
			c.Press(700, 500)
		}},
		{"release without a glide", middle, func(c *motionClock) {
			c.ZoomBy(2, 100, 100, c.now)
			c.Press(700, 500)
			c.Drag(30, 20, c.now)
			c.DragEnd(c.now)
		}},
	}
	for _, tt := range tests {
		for _, animated := range []bool{true, false} {
			c := newTestMotion(8)
			c.SetView(tt.start)
			c.SetAnimated(animated)
			tt.act(c)
			seen := []Viewport{c.TargetView()}
			c.run(time.Second, func() { seen = append(seen, c.TargetView()) })
			c.settle(t)
			end, worst := c.View(), 0.0
			for _, view := range seen {
				if view.Zoom != end.Zoom {
					t.Fatalf("%s, animated %v: target zoom %v, ended at %v", tt.name, animated, view.Zoom, end.Zoom)
				}
				worst = max(worst, drift(view, end))
			}
			if worst > 0.01 {
				t.Errorf("%s, animated %v: off by %v px", tt.name, animated, worst)
			}
		}
	}
}

func TestMotionTargetViewWhileDragging(t *testing.T) {
	c := newTestMotion(12)
	c.ZoomBy(1, 400, 300, c.now)
	c.run(48*time.Millisecond, nil)
	c.Press(600, 200)
	c.Drag(10, 4, c.now)
	target := c.TargetView()
	c.run(time.Second, nil)
	if c.View().Zoom != target.Zoom || drift(target, c.View()) > 0.01 {
		t.Errorf("target %+v, ended at %+v", target, c.View())
	}
	if c.TargetView() != c.View() {
		t.Errorf("target %+v of a still map %+v", c.TargetView(), c.View())
	}
}

func TestMotionSliding(t *testing.T) {
	c := newTestMotion(12)
	c.Scroll(25, 100, 100, c.now)
	if !c.Active() || c.Sliding() {
		t.Fatal("a zoom is not a slide")
	}
	c.PanBy(50, 0, c.now)
	if !c.Sliding() {
		t.Fatal("a pan is a slide")
	}
	c.Press(0, 0)
	if c.Sliding() {
		t.Fatal("a press left the pan")
	}
}
