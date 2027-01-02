package ui

import (
	"fmt"
	"image/color"
	"math"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
)

const (
	mapRingRadius    float32 = 21
	mapRingWidth     float32 = 3
	mapRingHaloWidth float32 = 2

	mapBalloonWidth  float32 = 28
	mapBalloonHeight float32 = 27
	mapBalloonGap    float32 = 1

	// A line is cut into dashes, each of which Fyne draws on its own.
	mapDashLimit          = 40
	mapDashPeriod float32 = 14
	mapDashPart   float32 = 0.6
	mapDashWidth  float32 = 3
)

// The colors are fixed, as the tiles are always light. Orange is unlike all pins.
var (
	mapActivityColor = rgb(0xe8, 0x59, 0x0c)
	mapActivityHalo  = rgb(0xff, 0xff, 0xff)
)

func newMapRing() *mapRing {
	circle := func(stroke color.NRGBA, width float32) *canvas.Circle {
		c := canvas.NewCircle(color.Transparent)
		c.StrokeColor, c.StrokeWidth = stroke, width

		return c
	}

	return &mapRing{
		halo: circle(mapActivityHalo, mapRingWidth+2*mapRingHaloWidth),
		ring: circle(mapActivityColor, mapRingWidth),
	}
}

// placeMapRing centers the ring on the head of a pin.
func placeMapRing(ring *mapRing, pin fyne.Position, size fyne.Size) {
	center := pin.AddXY(size.Width/2, size.Width/2)
	for _, part := range []struct {
		circle *canvas.Circle
		radius float32
	}{{ring.halo, mapRingRadius + mapRingHaloWidth}, {ring.ring, mapRingRadius}} {
		part.circle.Resize(fyne.NewSize(2*part.radius, 2*part.radius))
		part.circle.Move(center.SubtractXY(part.radius, part.radius))
	}
}

// fadeMapRing gives the ring the opacity of a step of a pulse.
func fadeMapRing(ring *mapRing, step int) {
	ring.step = step
	alpha := clampColorByte(255 * float64(headerPulseSteps-step) / float64(headerPulseSteps))
	halo, stroke := mapActivityHalo, mapActivityColor
	halo.A, stroke.A = alpha, alpha
	ring.halo.StrokeColor, ring.ring.StrokeColor = halo, stroke
	ring.halo.Refresh()
	ring.ring.Refresh()
}

// mapBalloonSVG is a bubble with an envelope, with its tail at the bottom.
const mapBalloonSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="28" height="27" viewBox="0 0 28 27">` +
	`<path d="M7 1h14a6 6 0 0 1 6 6v8a6 6 0 0 1-6 6h-3l-4 5-4-5H7a6 6 0 0 1-6-6V7a6 6 0 0 1 6-6z" ` +
	`fill="%[1]s" stroke="%[2]s" stroke-width="1.5" stroke-linejoin="round"/>` +
	`<path d="M7 6.5h14v9H7z M7 6.5l7 5.5 7-5.5" fill="none" stroke="%[2]s" stroke-width="1.6" ` +
	`stroke-linecap="round" stroke-linejoin="round"/></svg>`

func newMapBalloonImage(th fyne.Theme, variant fyne.ThemeVariant) *canvas.Image {
	hexColor := func(name fyne.ThemeColorName) string {
		c := toNRGBA(th.Color(name, variant))

		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	fill, line := hexColor(theme.ColorNameBackground), hexColor(theme.ColorNameForeground)
	// Fyne caches rendered SVGs by name, so it carries the colors.
	image := canvas.NewImageFromResource(fyne.NewStaticResource(
		"map_balloon_"+fill[1:]+"_"+line[1:]+".svg", fmt.Appendf(nil, mapBalloonSVG, fill, line)))
	image.Resize(fyne.NewSize(mapBalloonWidth, mapBalloonHeight))

	return image
}

// placeMapBalloon puts the tail just above a pin.
func placeMapBalloon(image *canvas.Image, pin fyne.Position, size fyne.Size) {
	image.Move(pin.AddXY((size.Width-mapBalloonWidth)/2, -mapBalloonHeight-mapBalloonGap))
}

func newMapDashLines() []*canvas.Line {
	lines := make([]*canvas.Line, mapDashLimit)
	for i := range lines {
		lines[i] = canvas.NewLine(mapActivityColor)
		lines[i].StrokeWidth = mapDashWidth
		lines[i].Hide()
	}

	return lines
}

// placeMapDashes sets the ends of the lines, which Fyne moves only as a whole.
func placeMapDashes(lines []*canvas.Line, dashes [][2]fyne.Position) {
	for i, line := range lines {
		if i < len(dashes) {
			line.Position1, line.Position2 = dashes[i][0], dashes[i][1]
		}
		setShown(line, i < len(dashes))
	}
}

// mapDashes cuts the part of a line which is in the view into at most
// mapDashLimit dashes. The software painter rasterizes a line's whole bounding
// box, so nothing reaches outside.
func mapDashes(from, to fyne.Position, view fyne.Size) [][2]fyne.Position {
	from, to, ok := clipSegment(from, to, view)
	if !ok {
		return nil
	}
	dx, dy := to.X-from.X, to.Y-from.Y
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length <= 0 {
		return nil
	}
	period := max(mapDashPeriod, length/mapDashLimit)
	count := min(int(math.Ceil(float64(length/period))), mapDashLimit)
	at := func(distance float32) fyne.Position {
		return from.AddXY(dx*distance/length, dy*distance/length)
	}
	dashes := make([][2]fyne.Position, count)
	for i := range dashes {
		start := float32(i) * period
		dashes[i] = [2]fyne.Position{at(start), at(min(start+period*mapDashPart, length))}
	}

	return dashes
}

// clipSegment is the Liang-Barsky clipping of a segment to the view.
func clipSegment(from, to fyne.Position, view fyne.Size) (fyne.Position, fyne.Position, bool) {
	dx, dy := float64(to.X-from.X), float64(to.Y-from.Y)
	enter, leave := 0.0, 1.0
	for _, edge := range [4]struct{ step, room float64 }{
		{-dx, float64(from.X)},
		{dx, float64(view.Width - from.X)},
		{-dy, float64(from.Y)},
		{dy, float64(view.Height - from.Y)},
	} {
		switch {
		case edge.step == 0:
			if edge.room < 0 {
				return from, to, false
			}
		case edge.step < 0:
			enter = max(enter, edge.room/edge.step)
		default:
			leave = min(leave, edge.room/edge.step)
		}
	}
	if enter >= leave {
		return from, to, false
	}
	at := func(part float64) fyne.Position {
		return from.AddXY(float32(dx*part), float32(dy*part))
	}

	return at(enter), at(leave), true
}
