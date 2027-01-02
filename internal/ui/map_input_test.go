package ui

import (
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/skobkin/meshgo/internal/domain"
)

func oneNodeFixture(t *testing.T) *mapFixture {
	t.Helper()

	return newMapFixture(t, mapFixtureOptions{nodes: []domain.Node{testMapNode("!00000001", testMapPlace)}})
}

func assertPosition(t *testing.T, got, want fyne.Position) {
	t.Helper()
	if math.Abs(float64(got.X-want.X)) > 0.1 || math.Abs(float64(got.Y-want.Y)) > 0.1 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMapInput_DragMovesTheMapByTheSameDistance(t *testing.T) {
	f := oneNodeFixture(t)
	before := f.pinTip()

	f.drag(fyne.NewPos(100, 100), fyne.NewDelta(3, 0), fyne.NewDelta(30, -20))

	assertPosition(t, f.pinTip(), before.AddXY(33, -20))
}

func TestMapInput_ShortDragOnAPinIsAClick(t *testing.T) {
	f := oneNodeFixture(t)
	var selected []string
	f.tab.onNodeSelected = func(id string) { selected = append(selected, id) }
	pin := f.tab.pins["!00000001"].pin
	before := f.pinTip()
	view := f.tab.motion.View()

	pin.MouseDown(primaryAt(fyne.NewPos(10, 10)))
	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(3, 0)})
	f.tab.input.MouseUp(primaryAt(fyne.Position{}))
	f.tab.input.DragEnd()

	if len(selected) != 1 || selected[0] != "!00000001" || f.tab.selected != nodeSelection("!00000001") {
		t.Fatalf("selected %v", selected)
	}
	if f.tab.motion.View() != view {
		t.Fatal("a click moved the map")
	}

	// Fyne calls no drag for a smaller move, only the tap.
	pin.MouseDown(primaryAt(fyne.NewPos(10, 10)))
	pin.MouseUp(primaryAt(fyne.NewPos(10, 10)))
	pin.Tapped(nil)
	if len(selected) != 2 {
		t.Fatalf("selected %v", selected)
	}

	// A longer drag from a pin moves the map by all of it.
	pin.MouseDown(primaryAt(fyne.NewPos(10, 10)))
	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(3, 0)})
	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(7, 0)})
	f.tab.input.MouseUp(primaryAt(fyne.Position{}))
	f.clock = f.clock.Add(mapViewportPersistDebounce)
	f.tab.input.DragEnd()
	if len(selected) != 2 {
		t.Fatalf("a drag selected a node: %v", selected)
	}
	assertPosition(t, f.pinTip(), before.AddXY(10, 0))
}

func TestMapInput_DragFromAControlDoesNotMoveTheMap(t *testing.T) {
	f := oneNodeFixture(t)
	view := f.tab.motion.View()

	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(50, 50)})
	f.tab.input.DragEnd()

	if f.tab.motion.View() != view {
		t.Fatal("the map moved")
	}
}

func TestMapInput_ShortDragOnAControlIsAClick(t *testing.T) {
	f := oneNodeFixture(t)
	zoom := f.tab.motion.View().Zoom
	zoomIn := f.tab.controls.zoomIn
	drag := func(leave bool) {
		zoomIn.MouseDown(primaryAt(fyne.NewPos(5, 5)))
		f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(3, 0)})
		if leave {
			zoomIn.MouseOut()
		}
		f.tab.input.MouseUp(primaryAt(fyne.Position{}))
		f.tab.input.DragEnd()
		f.settle()
	}

	drag(false)
	if got := f.tab.motion.View().Zoom; got != zoom+1 || zoomIn.pressed {
		t.Fatalf("zoom %v, want %v, pressed %v", got, zoom+1, zoomIn.pressed)
	}
	drag(true)
	if got := f.tab.motion.View().Zoom; got != zoom+1 {
		t.Fatalf("a release beside the button zoomed to %v", got)
	}
}

func TestMapInput_DoubleClickZoomsAtThePointer(t *testing.T) {
	f := oneNodeFixture(t)
	at := f.pinTip().AddXY(120, 60)
	zoom := f.tab.motion.View().Zoom
	place := f.tab.motion.View().Unproject(float64(at.X), float64(at.Y), f.tab.Size(), f.tab.tileSize)

	f.tab.input.MouseDown(primaryAt(at))
	f.tab.input.MouseUp(primaryAt(at))
	f.clock = f.clock.Add(mapDoubleClickTime / 2)
	f.tab.input.MouseDown(primaryAt(at))
	f.tab.input.MouseUp(primaryAt(at))
	f.settle()

	view := f.tab.motion.View()
	if view.Zoom != zoom+1 {
		t.Fatalf("zoom %v, want %v", view.Zoom, zoom+1)
	}
	x, y := view.Project(place, f.tab.Size(), f.tab.tileSize)
	assertPosition(t, fyne.NewPos(float32(x), float32(y)), at)

	// A third click is the first of the next pair.
	f.tab.input.MouseDown(primaryAt(at))
	f.settle()
	if got := f.tab.motion.View().Zoom; got != zoom+1 {
		t.Fatalf("a third click zoomed to %v", got)
	}
}

func TestMapInput_Keys(t *testing.T) {
	f := oneNodeFixture(t)
	start := f.pinTip()
	zoom := f.tab.motion.View().Zoom

	for _, tc := range []struct {
		key    fyne.KeyName
		dx, dy float32
	}{
		{fyne.KeyLeft, mapKeyPanStep, 0},
		{fyne.KeyRight, -mapKeyPanStep, 0},
		{fyne.KeyUp, 0, mapKeyPanStep},
		{fyne.KeyDown, 0, -mapKeyPanStep},
	} {
		before := f.pinTip()
		f.key(tc.key)
		f.settle()
		assertPosition(t, f.pinTip(), before.AddXY(tc.dx, tc.dy))
	}

	f.tab.input.TypedRune('+')
	f.settle()
	if got := f.tab.motion.View().Zoom; got != zoom+1 {
		t.Fatalf("plus: zoom %v", got)
	}
	f.tab.input.TypedRune('-')
	f.settle()
	if got := f.tab.motion.View().Zoom; got != zoom {
		t.Fatalf("minus: zoom %v", got)
	}

	f.key(fyne.KeyLeft)
	f.settle()
	f.key(fyne.KeyHome)
	f.settle()
	assertPosition(t, f.pinTip(), start)
}

func TestMapInput_WheelNotchGivesOneLevel(t *testing.T) {
	f := oneNodeFixture(t)
	zoom := f.tab.motion.View().Zoom
	at := f.pinTip().AddXY(-150, 80)

	f.scroll(at, 25)
	f.settle()
	if got := f.tab.motion.View().Zoom; got != zoom+1 {
		t.Fatalf("zoom %v, want %v", got, zoom+1)
	}
	f.scroll(at, -25)
	f.settle()
	if got := f.tab.motion.View().Zoom; got != zoom {
		t.Fatalf("zoom %v, want %v", got, zoom)
	}
}

func TestMapInput_PressTakesTheFocus(t *testing.T) {
	f := oneNodeFixture(t)
	canvas := f.window.Canvas()
	if canvas.Focused() != nil {
		t.Fatal("the map took the focus by itself")
	}

	f.tab.input.MouseDown(primaryAt(fyne.NewPos(100, 100)))
	if canvas.Focused() != fyne.Focusable(f.tab.input) {
		t.Fatalf("focused %T", canvas.Focused())
	}

	canvas.Unfocus()
	f.tab.pins["!00000001"].pin.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	if canvas.Focused() != fyne.Focusable(f.tab.input) {
		t.Fatalf("after a press on a pin, focused %T", canvas.Focused())
	}
}

func TestMapInput_PressStopsAGlide(t *testing.T) {
	f := oneNodeFixture(t)
	input := f.tab.input
	input.MouseDown(primaryAt(fyne.NewPos(100, 100)))
	for range 5 {
		f.clock = f.clock.Add(16_000_000)
		input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(20, 0)})
	}
	input.MouseUp(primaryAt(fyne.Position{}))
	input.DragEnd()
	f.runFrame()
	if !f.tab.motion.Active() || f.frame == nil {
		t.Fatal("expected a glide")
	}

	f.tab.pins["!00000001"].pin.MouseDown(primaryAt(fyne.Position{}))
	if f.tab.motion.Active() {
		t.Fatal("the glide goes on")
	}
}

// A drag which gets no release must not keep Motion dragging: a touchpad scroll
// would then never settle on a whole level.
func TestMapInput_PressDuringADragEndsIt(t *testing.T) {
	secondary := func() *desktop.MouseEvent {
		event := primaryAt(fyne.NewPos(100, 100))
		event.Button = desktop.MouseButtonSecondary

		return event
	}
	for name, interrupt := range map[string]func(f *mapFixture){
		"lost release and a click": func(f *mapFixture) {
			f.tab.input.MouseDown(primaryAt(fyne.NewPos(300, 300)))
			f.tab.input.MouseUp(primaryAt(fyne.NewPos(300, 300)))
		},
		// Fyne ends the drag when any button is released.
		"second button": func(f *mapFixture) {
			f.tab.input.MouseDown(secondary())
			f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(5, 0)})
			f.tab.input.MouseUp(secondary())
			f.tab.input.DragEnd()
		},
		"second button without movement": func(f *mapFixture) {
			f.tab.input.MouseDown(secondary())
			f.tab.input.MouseUp(secondary())
			f.tab.input.DragEnd()
			// The first button is still down, and Fyne starts its drag again.
			f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(5, 0)})
			f.tab.input.MouseUp(primaryAt(fyne.NewPos(100, 100)))
			f.tab.input.DragEnd()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := oneNodeFixture(t)
			f.tab.input.MouseDown(primaryAt(fyne.NewPos(100, 100)))
			f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(20, 0)})

			f.clock = f.clock.Add(time.Second)
			interrupt(f)

			if f.tab.press != (mapPress{}) {
				t.Fatalf("stuck press %+v", f.tab.press)
			}
			// Less than a level, as from a touchpad.
			f.clock = f.clock.Add(time.Second)
			f.scroll(fyne.NewPos(400, 300), 10)
			f.settle()
			if zoom := f.tab.motion.View().Zoom; zoom != math.Round(zoom) {
				t.Fatalf("zoom stays at %v", zoom)
			}
			f.expectSaved()
		})
	}
}
