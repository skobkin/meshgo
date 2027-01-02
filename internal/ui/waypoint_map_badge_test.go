package ui

import (
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
)

func TestMapWaypoints_NewerBadgeAndSelectedBadgeOnTop(t *testing.T) {
	old, young := testWaypoint(2, "Old"), testWaypoint(1, "New")
	young.UpdatedAt = time.Unix(100, 0)
	f, _ := waypointFixture(t, young, old)
	above := func(a, b uint32) bool {
		objects := f.tab.wp.box.Objects

		return slices.Index(objects, fyne.CanvasObject(f.badge(a))) > slices.Index(objects, fyne.CanvasObject(f.badge(b)))
	}
	if !above(1, 2) {
		t.Fatal("the newer badge is underneath")
	}
	f.badge(2).Tapped(nil)
	if !above(2, 1) {
		t.Fatal("the selected badge is underneath")
	}
}

func TestMapWaypoints_ShownCardTakesRoomBesideTheBadge(t *testing.T) {
	w := testWaypoint(7, "Camp")
	w.Description = "a\nb\nc\nd\ne"
	f, _ := waypointFixture(t, w)
	f.window.Resize(fyne.NewSize(400, 360))
	f.settle()

	f.tab.showWaypoint(7)
	f.settle()

	size, badge := f.tab.Size(), f.badge(7)
	middle := fyne.NewPos(size.Width/2, size.Height/2)
	// The badge lies on the place, so its middle is there.
	pin := middle.SubtractXY(badge.Size().Width/2, badge.Size().Height/2)
	card := f.tab.popup.wantedSize(size)
	if _, fits := mapPopupPlace(pin, badge.Size(), card, size, f.tab.itemLabelRoom(f.tab.selected)); fits {
		t.Fatal("the card fits without a move, so nothing is tested")
	}
	want := middle.Add(mapPopupRoom(pin, badge.Size(), card, size).Subtract(pin))
	got := badge.Position().AddXY(badge.Size().Width/2, badge.Size().Height/2)
	if distance(got, want) > 1 {
		t.Fatalf("badge at %v, want %v", got, want)
	}
}

func TestMapWaypoints_CardCleansTheDescription(t *testing.T) {
	w := testWaypoint(7, "\u200b")
	w.Description = "a\u202eb\r\n\tc\x00"
	f, _ := waypointFixture(t, w)

	f.badge(7).Tapped(nil)

	if got := f.waypointCard().model; got.description != "a b\nc" || got.name != "Waypoint" {
		t.Fatalf("card %q, %q", got.name, got.description)
	}
}
