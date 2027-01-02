package ui

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapAddWaypointText = "Add waypoint here"
	// mapWaypointZoom is the farthest which showing a waypoint leaves the map at.
	mapWaypointZoom = 14
	// mapWaypointNoteTime is how long a note stays while the map is shown.
	mapWaypointNoteTime = 12 * time.Second
)

var _ fyne.SecondaryTappable = (*mapInput)(nil)

// TappedSecondary offers what can be done at the place of a right click.
func (i *mapInput) TappedSecondary(event *fyne.PointEvent) {
	i.tab.showMapMenu(event.Position, event.AbsolutePosition)
}

func (t *mapTabWidget) showMapMenu(position, absolute fyne.Position) {
	if t.wp.ui == nil || t.Size().IsZero() {
		return
	}
	// The buttons don't take a right click, which is not meant for the map.
	box := t.controls.box
	if position.X >= box.Position().X && position.Y >= box.Position().Y &&
		position.X < box.Position().X+box.Size().Width && position.Y < box.Position().Y+box.Size().Height {
		return
	}
	// Taken now, as the map can move under the open menu.
	place := t.placeAt(position)
	item := fyne.NewMenuItem(mapAddWaypointText, func() { t.addWaypoint(place) })
	showPopupMenu(t.canvas(), fyne.NewMenu("", item), chatAnchor{Position: absolute}, nil)
}

// placeAt is what the map shows at a position of the tab.
func (t *mapTabWidget) placeAt(position fyne.Position) mapwidgets.Coordinate {
	return t.motion.View().Unproject(float64(position.X), float64(position.Y), t.Size(), t.tileSize)
}

// addWaypoint opens the dialog for a new waypoint at a place.
func (t *mapTabWidget) addWaypoint(place mapwidgets.Coordinate) {
	if t.wp.ui == nil {
		return
	}
	// Or the new one would not show.
	if !t.layers.Waypoints {
		t.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = true })
	}
	showWaypointDialog(t.wp.ui, 0, place.Latitude, place.Longitude)
}

// addWaypointAtCenter is for those without a right mouse button.
func (t *mapTabWidget) addWaypointAtCenter() {
	size := t.Size()
	if size.IsZero() {
		return
	}
	t.addWaypoint(t.placeAt(fyne.NewPos(size.Width/2, size.Height/2)))
}

// showWaypoint centres the map on a waypoint and opens its card. The tab may not
// have been shown or laid out yet.
func (t *mapTabWidget) showWaypoint(id uint32) {
	if t.wp.source == nil {
		return
	}
	waypoint, ok := t.wp.source.Get(id)
	if !ok {
		t.showWaypointNote("The waypoint is gone")

		return
	}
	// The user asked to see it, so the layer is switched on, and that is said.
	if !t.layers.Waypoints {
		t.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = true })
		t.showWaypointNote("The Waypoints layer was switched on")
	}
	// The list may be behind the service.
	t.reloadWaypoints()
	t.showItem(waypointSelection(id),
		mapwidgets.Coordinate{Latitude: waypoint.Latitude, Longitude: waypoint.Longitude}, mapWaypointZoom)
}

// showWaypointNotice notes on the map what has become of a sent change.
func (t *mapTabWidget) showWaypointNotice(notice meshapp.WaypointNotice) {
	what := "edit"
	if notice.Deletion {
		what = "deletion"
	}
	name := "\"" + truncateRunes(waypointName(notice.Waypoint), mapWaypointLabelRunes) + "\": "
	text := name + "the " + what + " was refused"
	if notice.Unconfirmed {
		text = name + "the " + what + " may not have reached others"
	} else if reason := compactWhitespace(notice.Reason); reason != "" {
		text += " (" + reason + ")"
	}
	t.showWaypointNote(text)
}

func (t *mapTabWidget) showWaypointNote(text string) {
	t.stopWaypointNote()
	size := t.Size()
	t.wp.note.setText(truncateText(text, max(0, size.Width-4*mapEdgeGap), theme.TextSize(), fyne.TextStyle{}), size)
	t.wp.note.Show()
	t.render()
	t.startWaypointNote()
}

// startWaypointNote counts the note's time once the map can be seen.
func (t *mapTabWidget) startWaypointNote() {
	if !t.wp.note.Visible() || !t.Visible() || t.wp.noteStop != nil {
		return
	}
	t.wp.noteStop = startMapAgeTimer(mapWaypointNoteTime, func() {
		t.wp.noteStop = nil
		t.wp.note.Hide()
	})
}

func (t *mapTabWidget) stopWaypointNote() {
	if t.wp.noteStop != nil {
		t.wp.noteStop()
		t.wp.noteStop = nil
	}
}

// placeWaypointNote keeps the note under the place of the tile note.
func (t *mapTabWidget) placeWaypointNote(size fyne.Size) {
	if !t.wp.note.Visible() {
		return
	}
	note := t.wp.note.MinSize()
	t.wp.note.Resize(note)
	top := mapProgressHeight + theme.Padding()
	if t.unavailable.Visible() {
		top += t.unavailable.MinSize().Height + theme.Padding()
	}
	t.wp.note.Move(fyne.NewPos((size.Width-note.Width)/2, top))
}
