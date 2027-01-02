package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

// rightClick is a secondary click at a place of the map, on whatever lies on
// top there and takes one.
func (f *mapFixture) rightClick(position fyne.Position) {
	f.t.Helper()
	driver := fyne.CurrentApp().Driver()
	at := driver.AbsolutePositionForObject(f.tab).Add(position)
	var top fyne.SecondaryTappable
	var origin fyne.Position
	for _, object := range fynetest.LaidOutObjects(f.tab) {
		target, ok := object.(fyne.SecondaryTappable)
		if !ok || !object.Visible() {
			continue
		}
		from, size := driver.AbsolutePositionForObject(object), object.Size()
		if at.X >= from.X && at.Y >= from.Y && at.X < from.X+size.Width && at.Y < from.Y+size.Height {
			top, origin = target, from
		}
	}
	if top == nil {
		f.t.Fatal("nothing takes a right click there")
	}
	top.TappedSecondary(&fyne.PointEvent{Position: at.Subtract(origin), AbsolutePosition: at})
}

func TestMapWaypoints_RightClickTakesItsPlace(t *testing.T) {
	f := newWaypointDialogFixture(t)
	at := fyne.NewPos(120, 450)

	f.rightClick(at)
	menu, ok := f.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		t.Fatalf("no menu, top is %T", f.window.Canvas().Overlays().Top())
	}
	place := f.tab.motion.View().Unproject(float64(at.X), float64(at.Y), f.tab.Size(), f.tab.tileSize)
	// The first position of a node centres the map, also under an open menu.
	f.tab.motion.SetView(mapwidgets.NewViewport(mapwidgets.Coordinate{Latitude: -33, Longitude: 151}, 9))
	f.tab.render()
	menu.frame.content.(*popupMenu).rows[0].choose()

	texts := map[string]bool{}
	for _, object := range fynetest.LaidOutObjects(f.window.Canvas().Overlays().Top()) {
		if entry, ok := object.(*widget.Entry); ok {
			texts[entry.Text] = true
		}
	}
	if !texts[waypointCoordinateText(place.Latitude)] || !texts[waypointCoordinateText(place.Longitude)] {
		t.Fatalf("place %v, fields %v", place, texts)
	}
}

func TestMapWaypoints_RightClickOnControlsAndBadges(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	box := f.tab.controls.box

	f.rightClick(box.Position().AddXY(box.Size().Width/2, box.Size().Height/2))
	if f.window.Canvas().Overlays().Top() != nil {
		t.Fatal("a menu over the buttons")
	}

	badge := f.badge(7)
	f.rightClick(badge.Position().AddXY(badge.Size().Width/2, badge.Size().Height/2))
	if f.window.Canvas().Overlays().Top() != nil || f.tab.popup == nil {
		t.Fatal("a right click on a badge doesn't act as a click on it")
	}
}

func TestMapWaypoints_NoteTimeCountsWhileTheMapShows(t *testing.T) {
	running := 0
	previous := startMapAgeTimer
	startMapAgeTimer = func(wait time.Duration, _ func()) func() {
		if wait != mapWaypointNoteTime {
			return func() {}
		}
		running++

		return func() { running-- }
	}
	t.Cleanup(func() { startMapAgeTimer = previous })
	f := newWaypointDialogFixture(t)

	f.tab.Hide()
	f.tab.showWaypointNote("note")
	if running != 0 {
		t.Fatal("counts while hidden")
	}
	f.tab.Show()
	if running != 1 {
		t.Fatalf("%d timers while shown", running)
	}
	f.tab.Hide()
	if running != 0 || !f.tab.wp.note.Visible() {
		t.Fatal("the note doesn't wait for the map")
	}
}
