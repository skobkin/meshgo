package ui

import (
	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// The button of a waypoint's line. A waypoint which is gone has no place on the
// map anymore, which the button says.
const (
	chatWaypointShowText = "Show on map"
	chatWaypointGoneText = "Waypoint is gone"
	chatWaypointMenuText = "Show waypoint on map"
	chatWaypointMenuGone = "Show waypoint on map (gone)"
)

// chatWaypointButton is the place of the button and of what is in it.
type chatWaypointButton struct {
	Box, Icon chatMessageGeometryBox
	Text      chatMessageGeometryText
}

// chatWaypointButtonFor lays out the button at the origin, not wider than room.
func chatWaypointButtonFor(data chatMessageData, s chatMessageGeometrySizes, room float32) chatWaypointButton {
	var b chatWaypointButton
	if data.WaypointID == 0 {
		return b
	}
	label := chatWaypointShowText
	if data.WaypointGone {
		label = chatWaypointGoneText
	}
	pad, gap := 8*s.scale, 4*s.scale
	height := s.metaLine + 8*s.scale
	text, width := chatMessageGeometryFit(label, room-2*pad-s.glyphW-gap, s.meta, fyne.TextStyle{})
	b.Box = chatMessageGeometryBox{W: min(2*pad+s.glyphW+gap+width, room), H: height}
	b.Icon = chatMessageGeometryBox{pad, (height - s.glyphW) / 2, s.glyphW, s.glyphW}
	b.Text = chatMessageGeometryText{Text: text, Box: chatMessageGeometryBox{pad + s.glyphW + gap, (height - s.metaLine) / 2, width, s.metaLine}}

	return b
}

func (b *chatWaypointButton) moveTo(x, y float32) {
	for _, box := range []*chatMessageGeometryBox{&b.Icon, &b.Text.Box} {
		box.X += x - b.Box.X
		box.Y += y - b.Box.Y
	}
	b.Box.X, b.Box.Y = x, y
}

// drawWaypointButton draws the button of a waypoint's line.
func (r *chatMessageRow) drawWaypointButton(
	th fyne.Theme,
	s chatMessageGeometrySizes,
	add func(fyne.CanvasObject, chatMessageGeometryBox),
) {
	b := r.geometry.Waypoint
	ink, border := widgets.WindowColorAccent, widgets.ChatColorChipBorder
	if r.data.WaypointGone {
		ink = widgets.WindowColorDisabled
	}
	r.waypointFace.FillColor = nodeThemeColor(th, widgets.ChatColorChip)
	r.waypointFace.CornerRadius = 6 * s.scale
	r.waypointFace.StrokeColor, r.waypointFace.StrokeWidth = nodeThemeColor(th, border), 1
	if r.state.HoverArea == chatRowWaypoint && !r.data.WaypointGone {
		r.waypointFace.StrokeColor = nodeThemeColor(th, widgets.WindowColorAccent)
	}
	add(r.waypointFace, b.Box)
	add(r.waypointIcon.set(resources.GlyphPin, ink), b.Icon)
	r.waypointText.Text, r.waypointText.TextSize = b.Text.Text, s.meta
	r.waypointText.Color = nodeThemeColor(th, ink)
	add(r.waypointText, b.Text.Box)
}
