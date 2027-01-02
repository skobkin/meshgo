package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

// fakeWaypoints is a waypoint service which the test fills.
type fakeWaypoints struct {
	items   []domain.Waypoint
	changes chan struct{}

	saved   []domain.WaypointDraft
	saveErr error
	deleted []fakeWaypointDelete
	delErr  error
}

type fakeWaypointDelete struct {
	id          uint32
	forEveryone bool
}

func (f *fakeWaypoints) List() []domain.Waypoint { return slices.Clone(f.items) }

func (f *fakeWaypoints) Get(id uint32) (domain.Waypoint, bool) {
	for _, item := range f.items {
		if item.ID == id {
			return item, true
		}
	}

	return domain.Waypoint{}, false
}

func (f *fakeWaypoints) Changes() <-chan struct{} { return f.changes }

func (f *fakeWaypoints) Save(_ context.Context, draft domain.WaypointDraft) (domain.Waypoint, error) {
	f.saved = append(f.saved, draft)

	return domain.Waypoint{ID: draft.ID}, f.saveErr
}

func (f *fakeWaypoints) Delete(_ context.Context, id uint32, forEveryone bool) error {
	f.deleted = append(f.deleted, fakeWaypointDelete{id, forEveryone})

	return f.delErr
}

func testWaypoint(id uint32, name string) domain.Waypoint {
	return domain.Waypoint{
		ID: id, From: "!00000002", Name: name, Icon: 0x26FA, ChatKey: "channel:0",
		Latitude: testMapPlace.Latitude, Longitude: testMapPlace.Longitude,
	}
}

func waypointFixture(t *testing.T, items ...domain.Waypoint) (*mapFixture, *fakeWaypoints) {
	t.Helper()
	f := newMapFixture(t, mapFixtureOptions{
		viewport: config.MapViewportConfig{Set: true, Zoom: 14, Latitude: testMapPlace.Latitude, Longitude: testMapPlace.Longitude},
	})
	source := &fakeWaypoints{items: items}
	f.tab.setWaypoints(source, nil, func(key string) string { return "Test " + key })

	return f, source
}

func (f *mapFixture) badge(id uint32) *mapWaypointBadge {
	f.t.Helper()
	item := f.tab.wp.items[id]
	if item == nil {
		f.t.Fatalf("no badge of waypoint %d", id)
	}

	return item.badge
}

func (f *mapFixture) waypointCard() *mapWaypointCard {
	f.t.Helper()
	if f.tab.popup == nil {
		f.t.Fatal("no card")
	}

	return f.tab.popup.content.(*mapWaypointCard)
}

func TestMapWaypoints_BadgeAtThePlace(t *testing.T) {
	f, _ := waypointFixture(t, testWaypoint(7, "Camp"))

	badge := f.badge(7)
	center := badge.Position().AddXY(badge.Size().Width/2, badge.Size().Height/2)
	if distance(center, fyne.NewPos(400, 300)) > 1 || !badge.Visible() {
		t.Fatalf("badge at %v, visible %v", center, badge.Visible())
	}
	if f.tab.emptyNote.Visible() {
		t.Fatal("the note about missing positions covers the badge")
	}
}

func TestMapWaypoints_LayerSwitch(t *testing.T) {
	f, _ := waypointFixture(t, testWaypoint(7, "Camp"))
	f.badge(7).Tapped(nil)

	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = false })
	if len(f.tab.wp.items) != 0 || len(f.tab.wp.box.Objects) != 0 || f.tab.popup != nil || f.tab.selected != (mapSelection{}) {
		t.Fatal("the switched off layer left something behind")
	}
	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = true })
	f.badge(7)
}

func TestMapWaypoints_CardTellsAboutTheWaypoint(t *testing.T) {
	w := testWaypoint(7, "Camp\u202e\nsite")
	w.Description, w.LockedTo = strings.Repeat("long text ", 100), "!00000002"
	w.Expire = time.Date(2030, 5, 2, 15, 4, 0, 0, time.Local)
	f, _ := waypointFixture(t, w)

	f.badge(7).Tapped(nil)

	card := f.waypointCard()
	want := mapWaypointModel{
		icon: 0x26FA, name: "Camp site", author: "From !00000002",
		description: strings.TrimSpace(w.Description), channel: "Test channel:0",
		expires: "2 May 2030 · 15:04", lock: "Only !00000002 can change it",
	}
	if card.model != want {
		t.Fatalf("unexpected card: %+v", card.model)
	}
	if lines := len(card.description.Objects) - 1; lines != mapWaypointDescriptionLines {
		t.Fatalf("%d lines of description", lines)
	}
	f.badge(7).Tapped(nil)
	if f.tab.popup != nil {
		t.Fatal("a second click didn't close the card")
	}
}

func TestMapWaypoints_CardFollowsChangesAndCloses(t *testing.T) {
	f, source := waypointFixture(t, testWaypoint(7, "Camp"))
	f.badge(7).Tapped(nil)

	source.items[0].Name = "New camp"
	f.tab.reloadWaypoints()
	if got := f.waypointCard().model.name; got != "New camp" {
		t.Fatalf("name in the card: %q", got)
	}

	source.items = nil
	f.tab.reloadWaypoints()
	if f.tab.popup != nil || f.tab.selected != (mapSelection{}) || len(f.tab.wp.items) != 0 {
		t.Fatal("the card of a deleted waypoint stays")
	}
}

func TestMapWaypoints_ShortDragOnBadgeIsAClick(t *testing.T) {
	f, _ := waypointFixture(t, testWaypoint(7, "Camp"))
	badge := f.badge(7)
	view := f.tab.motion.View()

	badge.MouseDown(primaryAt(fyne.NewPos(15, 15)))
	f.tab.input.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DX: 3}})
	badge.MouseUp(primaryAt(fyne.NewPos(18, 15)))
	f.tab.input.DragEnd()

	if f.tab.popup == nil || f.tab.motion.View() != view {
		t.Fatal("the short drag didn't act as a click")
	}
}

func TestMapWaypoints_NameFromTheLabelZoomAndWhenSelected(t *testing.T) {
	f, _ := waypointFixture(t, testWaypoint(7, strings.Repeat("x", 40)))
	label := f.tab.wp.items[7].label
	if !label.face.Visible() {
		t.Fatal("no name at the label zoom")
	}
	if got := len([]rune(label.text.Text)); got != mapWaypointLabelRunes+1 {
		t.Fatalf("name of %d characters", got)
	}

	f.tab.motion.SetView(mapwidgets.NewViewport(testMapPlace, mapLabelZoom-1))
	f.tab.render()
	if label.face.Visible() {
		t.Fatal("the name shows when zoomed out")
	}
	f.badge(7).Tapped(nil)
	if !label.face.Visible() {
		t.Fatal("the selected waypoint has no name")
	}
}

func TestMapWaypoints_UnknownSymbolIsNotAnEmptyBadge(t *testing.T) {
	// A letter, nothing, and a code which is no character.
	for _, icon := range []uint32{'A', 0, 0xD800} {
		if waypointPicture(icon) != waypointPicture(0x1F4CD) {
			t.Fatalf("icon %#x doesn't fall back to the pin", icon)
		}
	}
	if waypointPicture(0x26FA) == waypointPicture(0x1F4CD) {
		t.Fatal("a known emoji is not shown")
	}
}
