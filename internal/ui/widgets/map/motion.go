package mapwidgets

import (
	"math"
	"time"

	"fyne.io/fyne/v2"
)

// The numbers below are to be tuned on real hardware.
const (
	// scrollUnitsPerLevel is what Fyne reports for one wheel notch on X11.
	scrollUnitsPerLevel = 25
	// scrollWindow collects events which may give one level together at most.
	scrollWindow = 40 * time.Millisecond
	// denseScrollGap tells a touchpad's stream from wheel notches: events which
	// follow each other sooner belong to one window.
	denseScrollGap = 25 * time.Millisecond
	// Fyne polls input once per frame, so on a slow machine the gap between two
	// polls looks like the one between notches. Events closer than batchedGap
	// came in one poll, which marks the stream as dense for streamPause, a little
	// longer than a frame at 20 per second.
	batchedGap  = 5 * time.Millisecond
	streamPause = 60 * time.Millisecond
	// How far, in levels, scrolling may run ahead of the shown zoom. The dense
	// limit stops a touchpad swipe from racing through the levels.
	notchZoomLead = 3
	denseZoomLead = 1
	// scrollTurnLevels is how much scrolling the other way means a turn. Less is
	// the noise of a touchpad.
	scrollTurnLevels = 0.15
	// paceFrame is the step in which the zoom is followed without animations.
	paceFrame = 16 * time.Millisecond
	// scrollSettleDelay is the pause after which a fractional zoom becomes whole.
	scrollSettleDelay = 150 * time.Millisecond
	// zoomEase is the time constant of the zoom's ease-out: one level takes about 200 ms.
	zoomEase = 35 * time.Millisecond
	// The zoom's speed limit in levels per second: the larger of minZoomSpeed and
	// zoomCatchUp times the levels left, so that wheel notches don't pile up.
	minZoomSpeed = 8
	zoomCatchUp  = 4
	// zoomSnap is a difference in levels which nobody can see.
	zoomSnap = 0.005

	// glideSampleWindow is how much of the drag tells the speed of the release.
	glideSampleWindow = 100 * time.Millisecond
	// glideMinSpan is the shortest time which gives a believable speed.
	glideMinSpan = 8 * time.Millisecond
	// glideRestLimit is the pause before the release which means "stay here".
	glideRestLimit = 60 * time.Millisecond
	// glideEase is the time constant of the glide, which then lasts 400 to 600 ms.
	glideEase = 130 * time.Millisecond
	// Speeds in pixels per second: below the first there is no glide, the second
	// is the limit, at the third the glide ends.
	glideMinSpeed  = 150
	glideMaxSpeed  = 3000
	glideStopSpeed = 30

	// panEase is the time constant of a step with the arrow keys.
	panEase = 45 * time.Millisecond
	// panSnapPixels is what is left of a step when it is done at once.
	panSnapPixels = 0.5
	// moveDuration is how long a move to another place takes.
	moveDuration = 350 * time.Millisecond
	// maxMoveScreens and maxMoveLevels are the longest animated move. A longer
	// one would only show tiles which aren't loaded.
	maxMoveScreens = 2
	maxMoveLevels  = 3

	// maxDragStep keeps the speed finite whatever the caller passes.
	maxDragStep = 1e7
)

type dragSample struct {
	at   time.Time
	x, y float64
}

// Motion holds the view of a map and moves it. It has no clock of its own: the
// caller passes the time and calls Step once per frame while Active is true.
type Motion struct {
	view     Viewport
	size     fyne.Size
	tileSize float64
	animated bool
	// stepped is the time up to which the animations have advanced.
	stepped time.Time

	// target is the zoom level which view.Zoom is on its way to. It is
	// fractional only during a touchpad scroll.
	target float64
	// anchorX, anchorY stay in place while zooming, unless atCenter is set.
	anchorX, anchorY float64
	atCenter         bool

	lastScroll time.Time
	// lastBatch is when scroll events last arrived several in one poll.
	lastBatch   time.Time
	windowStart time.Time
	// windowLevels is what the current window has given.
	windowLevels float64
	// direction is the way of the scroll, against is what came the other way since.
	direction, against float64
	// pace is the zoom which an animation would show at the time paced. Without
	// animations it takes the place of view.Zoom in the limits of scrolling.
	pace  float64
	paced time.Time

	dragging bool
	samples  []dragSample

	gliding        bool
	speedX, speedY float64
	// panX, panY is the rest of a step in world units, which a zoom on the way
	// doesn't change.
	panX, panY       float64
	moving           bool
	moveFrom, moveTo Viewport
	movedFor         time.Duration
}

// NewMotion is an animated Motion which shows the view.
func NewMotion(view Viewport) *Motion {
	m := &Motion{animated: true, tileSize: baseTileSize}
	m.SetView(view)

	return m
}

// SetSize tells how large the map is on screen.
func (m *Motion) SetSize(size fyne.Size, tileSize float64) {
	m.size, m.tileSize = size, tileSize
}

// SetAnimated turns animations off, or on again.
func (m *Motion) SetAnimated(animated bool) {
	m.animated = animated
	m.finish()
}

// View is what the map shows now.
func (m *Motion) View() Viewport {
	return m.view
}

// Active tells whether Step still has work to do.
func (m *Motion) Active() bool {
	if m.moving || m.gliding || m.panX != 0 || m.panY != 0 {
		return true
	}
	// Without animations the target may keep its fraction, so that small scroll
	// steps add up, while the view stays on a whole level.
	if !m.animated {
		return m.view.Zoom != math.Round(m.target)
	}

	// A fractional zoom still waits for the scrolling to end.
	return m.view.Zoom != m.target || !m.dragging && m.target != math.Round(m.target)
}

// Sliding tells whether the map is gliding after a drag, or still on its way
// after an arrow key.
func (m *Motion) Sliding() bool {
	return m.gliding || m.panX != 0 || m.panY != 0
}

// TargetView is the view at which the motion ends, as far as it is known: where
// a glide or a drag will leave the map isn't. It tells which tiles to load.
func (m *Motion) TargetView() Viewport {
	if m.moving {
		return m.moveTo
	}

	view := m.view
	if level := math.Round(m.target); view.Zoom != level {
		view = m.zoomed(view, level)
	}

	return m.panned(view, 1)
}

// SetView jumps to the view, at its nearest whole level.
func (m *Motion) SetView(view Viewport) {
	m.halt()
	view = view.Clamped()
	view.Zoom = math.Round(view.Zoom)
	m.view, m.target = view, view.Zoom
}

// Press is a mouse button going down at x, y. It ends a glide, a move or a pan.
// A zoom goes on, around the pointer from here.
func (m *Motion) Press(x, y float64) {
	m.endMove()
	m.gliding = false
	m.panX, m.panY = 0, 0
	m.anchorX, m.anchorY, m.atCenter = x, y, false
	m.finish()
}

// Drag moves the map with the pointer, by exactly this distance. Call Press
// first, so that a running zoom keeps the grabbed point under the pointer.
func (m *Motion) Drag(dx, dy float64, now time.Time) {
	m.wake(now)
	if !m.dragging {
		m.dragging = true
		m.samples = m.samples[:0]
		m.target = math.Round(m.target)
	}
	m.endMove()
	m.gliding = false
	m.panX, m.panY = 0, 0

	dx = clamp(finiteOr(dx, 0), -maxDragStep, maxDragStep)
	dy = clamp(finiteOr(dy, 0), -maxDragStep, maxDragStep)
	m.view = m.view.PanBy(dx, dy, m.tileSize)
	// The anchor of a running zoom goes with the pointer.
	if m.atCenter {
		width, height := viewSize(m.size)
		m.anchorX, m.anchorY, m.atCenter = width/2, height/2, false
	}
	m.anchorX += dx
	m.anchorY += dy

	sample := dragSample{at: now, x: dx, y: dy}
	if n := len(m.samples); n > 0 {
		if now.Before(m.samples[n-1].at) {
			m.samples = m.samples[:0]
		} else {
			// Samples hold the way covered since the drag began.
			sample.x += m.samples[n-1].x
			sample.y += m.samples[n-1].y
		}
	}
	m.samples = append(m.samples, sample)
	for now.Sub(m.samples[0].at) > glideSampleWindow {
		m.samples = m.samples[1:]
	}
}

// DragEnd releases the map, which glides on if the pointer was still moving.
func (m *Motion) DragEnd(now time.Time) {
	if !m.dragging {
		return
	}
	m.wake(now)
	m.dragging = false
	m.speedX, m.speedY = m.releaseSpeed(now)
	m.gliding = m.animated && (m.speedX != 0 || m.speedY != 0)
	m.samples = m.samples[:0]
	m.target = math.Round(m.target)
	m.finish()
}

// Scroll zooms around x, y by what a wheel or a touchpad reports. Positive dy
// zooms in.
func (m *Motion) Scroll(dy, x, y float64, now time.Time) {
	dy = finiteOr(dy, 0)
	if dy == 0 {
		return
	}
	m.wake(now)
	m.endMove()
	m.gliding = false
	shown := m.shownZoom(now)
	idle := m.scrollIdle(now)
	// Without animations no Step ends the previous scroll.
	if idle && !m.dragging {
		m.target = math.Round(m.target)
	}
	if idle {
		m.direction, m.against = 0, 0
	}
	gap := now.Sub(m.lastScroll)
	if gap >= 0 && gap < batchedGap {
		m.lastBatch = now
	}
	sinceBatch := now.Sub(m.lastBatch)
	dense := gap >= 0 && gap < denseScrollGap || sinceBatch >= 0 && sinceBatch < streamPause
	m.lastScroll = now
	m.anchorX, m.anchorY, m.atCenter = x, y, false

	levels := clamp(dy/scrollUnitsPerLevel, -1, 1)
	turned := false
	if m.direction*levels < 0 || (m.target-shown)*levels < 0 {
		m.against += math.Abs(levels)
		if m.against < scrollTurnLevels {
			return
		}
		turned = true
		// Without animations, the user sees only the view to turn back from.
		if !m.animated {
			shown, m.pace = m.view.Zoom, m.view.Zoom
		}
	}
	m.direction, m.against = math.Copysign(1, levels), 0

	lead := float64(denseZoomLead)
	if age := now.Sub(m.windowStart); turned || !dense || age < 0 || age >= scrollWindow {
		m.windowStart, m.windowLevels = now, 0
	}
	if !dense {
		lead = notchZoomLead
	}
	used := clamp(m.windowLevels+levels, -1, 1) - m.windowLevels
	m.windowLevels += used
	if used == 0 {
		return
	}

	next := m.target + used
	switch {
	case turned && (m.target-shown)*used < 0:
		// Forget what is still ahead. A full notch must end on a whole level.
		next = shown + used
		switch used {
		case 1:
			next = math.Floor(next)
		case -1:
			next = math.Ceil(next)
		}
	case used > 0:
		next = min(next, max(m.target, math.Round(shown)+lead))
	default:
		next = max(next, min(m.target, math.Round(shown)-lead))
	}
	m.target = clamp(next, 0, MaxZoom)
	m.finish()
}

// ZoomBy zooms by whole levels around x, y, for buttons, keys and double click.
func (m *Motion) ZoomBy(levels, x, y float64, now time.Time) {
	levels = finiteOr(levels, 0)
	if levels == 0 {
		return
	}
	m.wake(now)
	m.endMove()
	m.gliding = false
	m.target = clamp(math.Round(m.target+levels), 0, MaxZoom)
	m.anchorX, m.anchorY, m.atCenter = x, y, false
	m.finish()
}

// MoveTo goes to the view, animated if it is near.
func (m *Motion) MoveTo(view Viewport, now time.Time) {
	view = view.Clamped()
	view.Zoom = math.Round(view.Zoom)

	// Measured at the wider of the two views, where both places are closest.
	world := Viewport{Zoom: min(m.view.Zoom, view.Zoom)}.worldPixels(m.tileSize)
	width, height := viewSize(m.size)
	far := math.Abs(view.CenterX-m.view.CenterX)*world > maxMoveScreens*width ||
		math.Abs(view.CenterY-m.view.CenterY)*world > maxMoveScreens*height ||
		math.Abs(view.Zoom-m.view.Zoom) > maxMoveLevels
	if far {
		m.SetView(view)

		return
	}

	m.wake(now)
	m.halt()
	m.moving, m.movedFor = true, 0
	m.moveFrom, m.moveTo = m.view, view
	m.target = view.Zoom
	m.finish()
}

// PanBy moves the map by so many pixels, animated. Calls add up.
func (m *Motion) PanBy(dx, dy float64, now time.Time) {
	m.wake(now)
	m.endMove()
	m.gliding = false
	world := m.view.worldPixels(m.tileSize)
	m.panX += clamp(finiteOr(dx, 0), -maxDragStep, maxDragStep) / world
	m.panY += clamp(finiteOr(dy, 0), -maxDragStep, maxDragStep) / world
	m.finish()
}

// Step advances the animations to the given time.
func (m *Motion) Step(now time.Time) {
	if !m.animated {
		m.finish()

		return
	}
	dt := max(0, now.Sub(m.stepped))
	m.stepped = now

	if !m.dragging && m.scrollIdle(now) {
		m.target = math.Round(m.target)
	}

	switch {
	case m.moving:
		m.stepMove(dt)
	case m.view.Zoom != m.target:
		m.zoomTo(zoomStep(m.view.Zoom, m.target, dt))
	}

	if m.panX != 0 || m.panY != 0 {
		part := eased(dt, panEase)
		if math.Hypot(m.panX, m.panY)*m.view.worldPixels(m.tileSize)*(1-part) < panSnapPixels {
			part = 1
		}
		m.view = m.panned(m.view, part)
		m.panX -= m.panX * part
		m.panY -= m.panY * part
	}

	if m.gliding {
		part := eased(dt, glideEase)
		way := part * glideEase.Seconds()
		m.view = m.view.PanBy(m.speedX*way, m.speedY*way, m.tileSize)
		m.speedX -= m.speedX * part
		m.speedY -= m.speedY * part
		m.gliding = math.Hypot(m.speedX, m.speedY) >= glideStopSpeed
	}
}

func (m *Motion) stepMove(dt time.Duration) {
	// No more than the rest, so that a huge dt can't overflow.
	m.movedFor += min(dt, moveDuration-m.movedFor)
	if m.movedFor >= moveDuration {
		m.view, m.moving = m.moveTo, false

		return
	}

	from, to := m.moveFrom, m.moveTo
	levels := to.Zoom - from.Zoom
	// Smoothstep: the move starts and ends softly.
	t := m.movedFor.Seconds() / moveDuration.Seconds()
	moved := t * t * (3 - 2*t)
	zoom := from.Zoom + levels*moved
	// While zooming, the centre follows the scale, so that the places go straight
	// across the screen.
	part := moved
	if levels != 0 {
		part = (1 - math.Exp2(from.Zoom-zoom)) / (1 - math.Exp2(-levels))
	}
	m.view = Viewport{
		CenterX: from.CenterX + (to.CenterX-from.CenterX)*part,
		CenterY: from.CenterY + (to.CenterY-from.CenterY)*part,
		Zoom:    zoom,
	}.Clamped()
}

// halt ends every motion where it is.
func (m *Motion) halt() {
	m.dragging, m.gliding, m.moving = false, false, false
	m.panX, m.panY = 0, 0
	m.samples = m.samples[:0]
	m.windowLevels, m.direction, m.against = 0, 0, 0
	m.lastScroll, m.windowStart, m.paced = time.Time{}, time.Time{}, time.Time{}
	m.lastBatch = time.Time{}
}

// endMove gives up a move, but still zooms to its level.
func (m *Motion) endMove() {
	if m.moving {
		m.moving = false
		m.atCenter = true
	}
}

// wake starts the clock of the animations if none is running.
func (m *Motion) wake(now time.Time) {
	if !m.Active() {
		m.stepped = now
	}
}

// finish does everything at once when animations are off.
func (m *Motion) finish() {
	if m.animated {
		return
	}
	if m.moving {
		m.view, m.moving = m.moveTo, false
	}
	m.gliding = false
	m.view = m.panned(m.view, 1)
	m.panX, m.panY = 0, 0
	if level := math.Round(m.target); m.view.Zoom != level {
		m.zoomTo(level)
	}
}

// shownZoom is what an animation shows now, also when animations are off, so
// that scrolling ends at the same level either way.
func (m *Motion) shownZoom(now time.Time) float64 {
	since := now.Sub(m.paced)
	switch {
	case m.animated, since < 0, since > time.Second:
		m.pace = m.view.Zoom
	default:
		for passed := time.Duration(0); passed < since; passed += paceFrame {
			target := m.target
			if !m.dragging && m.scrollIdle(m.paced.Add(passed)) {
				target = math.Round(target)
			}
			m.pace = zoomStep(m.pace, target, min(paceFrame, since-passed))
		}
	}
	m.paced = now

	return m.pace
}

// zoomStep is the zoom one frame of dt closer to the target.
func zoomStep(zoom, target float64, dt time.Duration) float64 {
	left := target - zoom
	limit := max(minZoomSpeed, zoomCatchUp*math.Abs(left)) * dt.Seconds()
	next := zoom + clamp(left*eased(dt, zoomEase), -limit, limit)
	if math.Abs(target-next) < zoomSnap {
		return target
	}

	return next
}

func (m *Motion) zoomTo(zoom float64) {
	m.view = m.zoomed(m.view, zoom)
}

// zoomed is the view at the zoom, around the anchor.
func (m *Motion) zoomed(view Viewport, zoom float64) Viewport {
	x, y := m.anchorX, m.anchorY
	if m.atCenter {
		width, height := viewSize(m.size)
		x, y = width/2, height/2
	}

	return view.ZoomAround(x, y, m.size, m.tileSize, zoom)
}

// panned is the view after this part of the rest of a step.
func (m *Motion) panned(view Viewport, part float64) Viewport {
	world := view.worldPixels(m.tileSize)

	return view.PanBy(m.panX*world*part, m.panY*world*part, m.tileSize)
}

func (m *Motion) scrollIdle(now time.Time) bool {
	pause := now.Sub(m.lastScroll)

	// A clock which went back must not hold the zoom for good.
	return pause < 0 || pause >= scrollSettleDelay
}

// releaseSpeed is the speed of the glide, zero if there is none.
func (m *Motion) releaseSpeed(now time.Time) (x, y float64) {
	if len(m.samples) < 2 {
		return 0, 0
	}
	first, last := m.samples[0], m.samples[len(m.samples)-1]
	span, rest := last.at.Sub(first.at), now.Sub(last.at)
	if span < glideMinSpan || rest < 0 || rest > glideRestLimit {
		return 0, 0
	}

	x = (last.x - first.x) / span.Seconds()
	y = (last.y - first.y) / span.Seconds()
	speed := math.Hypot(x, y)
	if speed < glideMinSpeed {
		return 0, 0
	}
	limit := min(1, glideMaxSpeed/speed)

	return x * limit, y * limit
}

// eased is the part of the remaining way which an ease-out covers in dt.
func eased(dt, constant time.Duration) float64 {
	return -math.Expm1(-dt.Seconds() / constant.Seconds())
}
