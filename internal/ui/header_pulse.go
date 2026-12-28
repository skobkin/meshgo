package ui

import (
	"encoding/hex"
	"image"
	"image/color"
	"regexp"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

// A pulse shows the active color at once, holds it, and fades to the idle one.
const (
	headerPulseHold   = 40 * time.Millisecond
	headerPulseFade   = 320 * time.Millisecond
	headerPulseLength = headerPulseHold + headerPulseFade
	// headerPulseSpacing is the least time between the starts of two pulses of
	// one icon.
	headerPulseSpacing = 500 * time.Millisecond
	// headerPulseStale is the age at which an event is too old to be shown.
	headerPulseStale = 200 * time.Millisecond
	headerPulseStep  = 40 * time.Millisecond
	// The colors are step 0, the active one, to step headerPulseSteps, the idle one.
	headerPulseSteps = int(headerPulseFade / headerPulseStep)
)

// headerPulseClock is the timing of the pulses of one icon.
type headerPulseClock struct {
	now func() time.Time
	// since is when the state of the icon began. Older events are not of it.
	since time.Time
	// last is the time of the event which started the last pulse, started when
	// that pulse began.
	last, started time.Time
}

// accepts tells whether an event of that time may start a pulse now. One which
// doesn't is dropped for good.
func (c *headerPulseClock) accepts(at time.Time) bool {
	return c.now().Sub(at) <= headerPulseStale && !at.Before(c.since) &&
		// Both clocks: an event handled late starts its pulse late.
		(c.last.IsZero() ||
			at.Sub(c.last) >= headerPulseSpacing && c.now().Sub(c.started) >= headerPulseSpacing)
}

func (c *headerPulseClock) start(at time.Time) { c.last, c.started = at, c.now() }

// step is the color of the running pulse, or false once it is over.
func (c *headerPulseClock) step() (int, bool) {
	elapsed := c.now().Sub(c.started)
	if elapsed >= headerPulseLength {
		return headerPulseSteps, false
	}

	return int(max(elapsed-headerPulseHold, 0) / headerPulseStep), true
}

// headerPulseIcon is how the icon of a glyph pulses.
type headerPulseIcon struct {
	kind         busmsg.ActivityKind
	idle, active resources.UIIcon
}

// Only these glyphs pulse: syncing, ready and a healthy MQTT proxy.
var headerPulseIcons = map[resources.UIIcon]headerPulseIcon{
	resources.UIIconConnecting: {
		busmsg.ActivityNodeDownload, resources.UIIconNodeSyncingIdle, resources.UIIconNodeSyncingActive,
	},
	resources.UIIconConnected: {
		busmsg.ActivityNodeData, resources.UIIconNodeConnectedIdle, resources.UIIconNodeConnectedActive,
	},
	resources.UIIconMQTTProxyConnected: {
		busmsg.ActivityBrokerData, resources.UIIconMQTTProxyConnectedIdle, resources.UIIconMQTTProxyConnectedActive,
	},
}

const (
	headerPulseNode = iota
	headerPulseCloud
	headerPulseSlots
)

// headerPulse is one of the two icons which can pulse.
type headerPulse struct {
	image *canvas.Image
	// glyph is what the icon stands for, blink the user's preference.
	glyph resources.UIIcon
	blink bool
	clock headerPulseClock
	// animation is nil while no pulse runs.
	animation *fyne.Animation
	step      int
}

// headerPulsePictures are the colors of one icon, drawn once.
type headerPulsePictures struct {
	// of is the idle icon which was recolored, size its size in pixels.
	of    fyne.Resource
	size  image.Point
	steps [headerPulseSteps + 1]image.Image
}

// SetActivityBlink takes the user's preference.
func (h *windowHeader) SetActivityBlink(cfg config.ActivityBlinkConfig) {
	for i, on := range [headerPulseSlots]bool{cfg.Connection, cfg.MQTT} {
		pulse := &h.pulses[i]
		if on && !pulse.blink {
			pulse.clock.since = pulse.clock.now()
		}
		pulse.blink = on
	}
	h.drawIcons()
}

// SetWindowVisible tells whether the window is shown. A header in a hidden
// window stays visible to Fyne and its animations go on, so it has to be told.
// Activity from before a showing is not shown.
func (h *windowHeader) SetWindowVisible(visible bool) {
	if visible != h.windowHidden {
		return
	}
	h.windowHidden = !visible
	if h.windowHidden {
		h.endPulses()

		return
	}
	for i := range h.pulses {
		h.pulses[i].clock.since = h.pulses[i].clock.now()
	}
}

// Pulse shows packet activity, if the icon which stands for it is in a state for
// that. Only then the event counts against the spacing of the pulses.
func (h *windowHeader) Pulse(activity busmsg.PacketActivity) {
	pulse := &h.pulses[headerPulseNode]
	if activity.Kind == busmsg.ActivityBrokerData {
		pulse = &h.pulses[headerPulseCloud]
	}
	icon, ok := headerPulseIcons[pulse.glyph]
	if !ok || icon.kind != activity.Kind || !pulse.blink || h.stopped || h.windowHidden || !h.Visible() ||
		!pulse.image.Visible() || !fyne.CurrentApp().Settings().ShowAnimations() || !pulse.clock.accepts(activity.At) {
		return
	}
	pictures := h.pulsePictures(pulse.image, icon)
	if pictures == nil {
		return
	}
	pulse.clock.start(activity.At)
	var animation *fyne.Animation
	animation = fyne.NewAnimation(headerPulseLength, func(done float32) {
		// A tick can come after the pulse was stopped.
		if pulse.animation != animation {
			return
		}
		step, running := pulse.clock.step()
		if !running || done >= 1 {
			h.endPulse(pulse)

			return
		}
		if step != pulse.step {
			showPulseStep(pulse, pictures, step)
		}
	})
	animation.Curve = fyne.AnimationLinear
	pulse.animation = animation
	showPulseStep(pulse, pictures, 0)
	animation.Start()
}

func showPulseStep(pulse *headerPulse, pictures *headerPulsePictures, step int) {
	pulse.step = step
	pulse.image.Resource, pulse.image.Image = nil, pictures.steps[step]
	pulse.image.Refresh()
}

// stopPulse ends the animation of an icon. drawIcons then has to draw it.
func stopPulse(pulse *headerPulse) {
	if pulse.animation == nil {
		return
	}
	pulse.animation.Stop()
	pulse.animation = nil
}

// endPulse puts an icon back to rest.
func (h *windowHeader) endPulse(pulse *headerPulse) {
	if pulse.animation == nil {
		return
	}
	stopPulse(pulse)
	h.drawIcons()
}

// endPulses puts both icons back to rest, for when the header goes out of sight.
func (h *windowHeader) endPulses() {
	for i := range h.pulses {
		h.endPulse(&h.pulses[i])
	}
}

// pulsePictures gives the colors of the icon which rests in this image, or nil
// if it has not been drawn yet. They are made again only for another theme
// variant or size.
func (h *windowHeader) pulsePictures(rest *canvas.Image, icon headerPulseIcon) *headerPulsePictures {
	size := rest.Size()
	c := fyne.CurrentApp().Driver().CanvasForObject(rest)
	if size.IsZero() || rest.Resource == nil || c == nil {
		return nil
	}
	width, height := c.PixelCoordinateForPosition(fyne.NewPos(size.Width, size.Height))
	pixels := image.Pt(width, height)
	if made := h.pictures[icon.idle]; made != nil && made.of == rest.Resource && made.size == pixels {
		return made
	}
	// The window may have got another scale since the icon was drawn.
	if rest.Image == nil || rest.Image.Bounds().Size() != pixels {
		rest.Refresh()
	}
	variant := theme.VariantLight
	if rest.Resource == resources.UIIconResource(icon.idle, theme.VariantDark) {
		variant = theme.VariantDark
	}
	active, activeOK := svgFill(resources.UIIconResource(icon.active, variant))
	idle, idleOK := svgFill(rest.Resource)
	if rest.Image == nil || !activeOK || !idleOK {
		appLogger.Warn("no pulse: the icon can't be recolored", "icon", icon.idle)

		return nil
	}
	made := &headerPulsePictures{of: rest.Resource, size: pixels}
	for step := range made.steps {
		made.steps[step] = recolorImage(rest.Image, mixColor(active, idle, step))
	}
	h.pictures[icon.idle] = made

	return made
}

var svgFillColor = regexp.MustCompile(`fill="#([0-9A-Fa-f]{6})"`)

// svgFill is the color of an icon which has only one.
func svgFill(resource fyne.Resource) (color.NRGBA, bool) {
	match := svgFillColor.FindSubmatch(resource.Content())
	if match == nil {
		return color.NRGBA{}, false
	}
	var rgb [3]byte
	_, err := hex.Decode(rgb[:], match[1])

	return color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 0xff}, err == nil
}

// mixColor is the color of a step on the way from one color to the other.
func mixColor(from, to color.NRGBA, step int) color.NRGBA {
	mix := func(a, b uint8) uint8 {
		const steps = headerPulseSteps

		return uint8((int(a)*(steps-step) + int(b)*step + steps/2) / steps) //nolint:gosec // Between two bytes.
	}

	return color.NRGBA{R: mix(from.R, to.R), G: mix(from.G, to.G), B: mix(from.B, to.B), A: 0xff}
}

// recolorImage paints a one-color picture anew and keeps its coverage. The
// result is not premultiplied, so the soft edges get no fringe of another color.
func recolorImage(source image.Image, to color.NRGBA) *image.NRGBA {
	bounds := source.Bounds()
	out := image.NewNRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			pixel, ok := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			if !ok || pixel.A == 0 {
				continue
			}
			out.SetNRGBA(x, y, color.NRGBA{R: to.R, G: to.G, B: to.B, A: pixel.A})
		}
	}

	return out
}
