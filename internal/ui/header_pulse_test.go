package ui

import (
	"image"
	"image/color"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/software"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type pulseTestClock struct{ at time.Time }

func newPulseTestClock() *pulseTestClock {
	return &pulseTestClock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *pulseTestClock) now() time.Time { return c.at }

func (c *pulseTestClock) pass(d time.Duration) { c.at = c.at.Add(d) }

func TestHeaderPulseClockStep(t *testing.T) {
	clock := newPulseTestClock()
	pulse := headerPulseClock{now: clock.now}
	start := clock.at
	pulse.start(start)

	for _, tc := range []struct {
		after   time.Duration
		step    int
		running bool
	}{
		{0, 0, true},
		{39 * time.Millisecond, 0, true},
		{40 * time.Millisecond, 0, true},
		{80 * time.Millisecond, 1, true},
		{200 * time.Millisecond, 4, true},
		{359 * time.Millisecond, 7, true},
		{360 * time.Millisecond, 8, false},
		{time.Second, 8, false},
	} {
		clock.at = start.Add(tc.after)
		if step, running := pulse.step(); step != tc.step || running != tc.running {
			t.Errorf("after %v: expected step %d, running %t, got %d, %t", tc.after, tc.step, tc.running, step, running)
		}
	}
}

func TestHeaderPulseClockAccepts(t *testing.T) {
	clock := newPulseTestClock()
	start := clock.at
	pulse := headerPulseClock{now: clock.now, since: start}

	for _, tc := range []struct {
		name string
		// at is the time of the event, handled that of its handling.
		at, handled time.Duration
		want        bool
	}{
		{"of an earlier state", -time.Millisecond, 0, false},
		{"as the state began", 0, 0, true},
		{"old, but not too old", 0, 200 * time.Millisecond, true},
		{"too old", 0, 201 * time.Millisecond, false},
	} {
		clock.at = start.Add(tc.handled)
		if got := pulse.accepts(start.Add(tc.at)); got != tc.want {
			t.Errorf("%s: expected %t", tc.name, tc.want)
		}
	}

	// A late start counts from when it was, also for a later event.
	late := headerPulseClock{now: clock.now}
	clock.at = start.Add(190 * time.Millisecond)
	late.start(start)
	for after, want := range map[time.Duration]bool{500 * time.Millisecond: false, 690 * time.Millisecond: true} {
		clock.at = start.Add(after)
		if got := late.accepts(clock.at); got != want {
			t.Errorf("%v after a late event: expected %t", after, want)
		}
	}

	clock.at = start
	pulse.start(start)
	for after, want := range map[time.Duration]bool{499 * time.Millisecond: false, 500 * time.Millisecond: true} {
		clock.at = start.Add(after)
		if got := pulse.accepts(clock.at); got != want {
			t.Errorf("%v after a start: expected %t", after, want)
		}
	}
}

// startsOf feeds the events to a clock and tells which of them started a pulse.
func startsOf(events []time.Duration) []time.Duration {
	clock := newPulseTestClock()
	start := clock.at
	pulse := headerPulseClock{now: clock.now}
	var starts []time.Duration
	for _, after := range events {
		clock.at = start.Add(after)
		if pulse.accepts(clock.at) {
			pulse.start(clock.at)
			starts = append(starts, after)
		}
	}

	return starts
}

func TestHeaderPulseClockUnderAStream(t *testing.T) {
	var stream []time.Duration
	for at := time.Duration(0); at < 1600*time.Millisecond; at += 50 * time.Millisecond {
		stream = append(stream, at)
	}
	want := []time.Duration{0, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond}
	if got := startsOf(stream); !slices.Equal(got, want) {
		t.Fatalf("expected starts at %v, got %v", want, got)
	}

	// A burst within the spacing neither prolongs the pulse nor is played later.
	clock := newPulseTestClock()
	pulse := headerPulseClock{now: clock.now}
	pulse.start(clock.at)
	for range 10 {
		clock.pass(30 * time.Millisecond)
		if pulse.accepts(clock.at) {
			t.Fatalf("expected the burst dropped")
		}
	}
	clock.pass(60 * time.Millisecond)
	if _, running := pulse.step(); running {
		t.Fatalf("expected the first pulse over after %v", headerPulseLength)
	}
}

func TestHeaderPulseColors(t *testing.T) {
	from, to := color.NRGBA{R: 200, G: 100, A: 255}, color.NRGBA{R: 40, G: 180, B: 80, A: 255}
	if mixColor(from, to, 0) != from || mixColor(from, to, headerPulseSteps) != to {
		t.Fatalf("expected the ends of the way to be the colors themselves")
	}
	if got := mixColor(from, to, 4); got != (color.NRGBA{R: 120, G: 140, B: 40, A: 255}) {
		t.Fatalf("unexpected middle %v", got)
	}

	source := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	source.SetNRGBA(1, 0, color.NRGBA{R: 9, G: 9, B: 9, A: 1})
	source.SetNRGBA(2, 0, color.NRGBA{R: 9, G: 9, B: 9, A: 255})
	out := recolorImage(source, to)
	for x, want := range []color.NRGBA{{}, {R: 40, G: 180, B: 80, A: 1}, to} {
		if got := out.NRGBAAt(x, 0); got != want {
			t.Errorf("pixel %d: expected %v, got %v", x, want, got)
		}
	}

	for glyph, icon := range headerPulseIcons {
		for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
			for _, name := range []resources.UIIcon{icon.idle, icon.active} {
				content := resources.UIIconResource(name, variant).Content()
				fills := svgFillColor.FindAllStringSubmatch(string(content), -1)
				if _, ok := svgFill(resources.UIIconResource(name, variant)); !ok {
					t.Errorf("%s: %s: no color", glyph, name)
				}
				for _, fill := range fills {
					if fill[1] != fills[0][1] {
						t.Errorf("%s: more than one color", name)
					}
				}
			}
		}
	}
}

// pulseHeader is a header in a window whose animations are only ticked by the
// test, with a fake clock.
type pulseHeader struct {
	*windowHeader
	window fyne.Window
	clock  *pulseTestClock
	spy    *animationSpy
}

func newPulseHeader(t *testing.T, variant fyne.ThemeVariant) pulseHeader {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	spy := useAnimationSpy(t)
	app := fyne.CurrentApp()
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1})
	window := app.NewWindow("")
	window.SetPadded(false)
	layer := container.NewWithoutLayout()
	h := newWindowHeader(window, widgets.NewHoverTooltipManager(layer), (&headerCalls{}).actions())
	window.SetContent(container.NewStack(h, layer))
	// No idle timer may fire during another test.
	t.Cleanup(func() { h.tooltips.Hide(nil) })
	window.Resize(fyne.NewSize(998, headerHeight))
	t.Cleanup(h.stop)
	clock := newPulseTestClock()
	for i := range h.pulses {
		h.pulses[i].clock.now = clock.now
	}
	h.SetActivityBlink(config.ActivityBlinkConfig{Connection: true, MQTT: true})

	return pulseHeader{windowHeader: h, window: window, clock: clock, spy: spy}
}

func (h pulseHeader) send(kind busmsg.ActivityKind) {
	h.Pulse(busmsg.PacketActivity{Kind: kind, At: h.clock.at})
}

func (h pulseHeader) pulsing() (node, cloud bool) {
	return h.pulses[headerPulseNode].animation != nil, h.pulses[headerPulseCloud].animation != nil
}

// tick lets the time pass and draws a frame.
func (h pulseHeader) tick(d time.Duration) {
	h.clock.pass(d)
	for animation := range h.spy.running {
		animation.Tick(float32(d) / float32(time.Second))
	}
}

// restsOn tells that the image shows this static icon, or nothing.
func restsOn(image *canvas.Image, icon resources.UIIcon, variant fyne.ThemeVariant) bool {
	if icon == "" {
		return image.Resource == nil && image.Image == nil
	}

	return image.Resource == resources.UIIconResource(icon, variant)
}

func headerSyncProxyState(received int) windowHeaderState {
	return describeWindowHeader(windowHeaderInput{
		Conn:     headerConn(busmsg.ConnectionStateConnected, "demo_0001"),
		Download: busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: received, NodesTotal: 100},
		Proxy:    headerProxyStatus(busmsg.MQTTProxyConnected),
	})
}

func TestHeaderPulsesOnlyHealthyStates(t *testing.T) {
	h := newPulseHeader(t, theme.VariantDark)
	limited := headerProxyStatus(busmsg.MQTTProxyConnected)
	limited.Refused = 1
	kinds := []busmsg.ActivityKind{busmsg.ActivityNodeDownload, busmsg.ActivityNodeData, busmsg.ActivityBrokerData}

	states := append(allHeaderStates(),
		headerProxyState(limited),
		headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnecting)),
		headerProxyState(headerProxyStatus(busmsg.MQTTProxyRetrying)),
		headerProxyState(headerProxyStatus(busmsg.MQTTProxyFailed)),
		headerSyncProxyState(1),
	)
	for _, state := range states {
		for _, kind := range kinds {
			h.SetState(windowHeaderState{})
			h.SetState(state)
			h.clock.pass(time.Second)
			h.send(kind)
			node, cloud := h.pulsing()
			wantNode := kind == busmsg.ActivityNodeDownload && state.syncing ||
				kind == busmsg.ActivityNodeData && state.glyph == resources.UIIconConnected
			wantCloud := kind == busmsg.ActivityBrokerData && state.cloud == resources.UIIconMQTTProxyConnected
			if node != wantNode || cloud != wantCloud {
				t.Errorf("%q, cloud %q, kind %d: expected node %t, cloud %t, got %t, %t",
					state.text, state.cloud, kind, wantNode, wantCloud, node, cloud)
			}
			h.endPulses()
		}
	}
}

func TestHeaderPulseIgnoredEventsKeepTheSpacingFree(t *testing.T) {
	h := newPulseHeader(t, theme.VariantDark)
	h.SetState(headerNodesState(1, 100))

	// Mesh traffic during a sync, then the download's own.
	h.send(busmsg.ActivityNodeData)
	h.clock.pass(10 * time.Millisecond)
	h.send(busmsg.ActivityNodeDownload)
	if node, _ := h.pulsing(); !node {
		t.Fatalf("expected a pulse for the download")
	}

	// An event from before the sync was done doesn't count either.
	h.tick(time.Second)
	old := h.clock.at
	h.clock.pass(10 * time.Millisecond)
	h.SetState(headerReadyState("Demo Node"))
	h.Pulse(busmsg.PacketActivity{Kind: busmsg.ActivityNodeData, At: old})
	if node, _ := h.pulsing(); node {
		t.Fatalf("expected no pulse for an event of the sync")
	}
	h.send(busmsg.ActivityNodeData)
	if node, _ := h.pulsing(); !node {
		t.Fatalf("expected a pulse for data of the ready node")
	}

	// Nor an event which waited for the UI too long.
	h.tick(time.Second)
	late := h.clock.at
	h.clock.pass(headerPulseStale + time.Millisecond)
	h.Pulse(busmsg.PacketActivity{Kind: busmsg.ActivityNodeData, At: late})
	if node, _ := h.pulsing(); node {
		t.Fatalf("expected no late flash")
	}

	// Blinking switched on doesn't show what happened before.
	h.SetActivityBlink(config.ActivityBlinkConfig{})
	before := h.clock.at
	h.clock.pass(10 * time.Millisecond)
	h.SetActivityBlink(config.ActivityBlinkConfig{Connection: true})
	h.Pulse(busmsg.PacketActivity{Kind: busmsg.ActivityNodeData, At: before})
	if node, _ := h.pulsing(); node {
		t.Fatalf("expected no pulse for an event from before blinking was on")
	}
}

func TestHeaderPulseRunsItsColorsAndEnds(t *testing.T) {
	for variant, name := range map[fyne.ThemeVariant]string{theme.VariantDark: "dark", theme.VariantLight: "light"} {
		t.Run(name, func(t *testing.T) {
			h := newPulseHeader(t, variant)
			for _, tc := range []struct {
				state windowHeaderState
				image *canvas.Image
				pulse *headerPulse
				kind  busmsg.ActivityKind
				icon  headerPulseIcon
			}{
				{
					headerNodesState(1, 100), h.glyph, &h.pulses[headerPulseNode],
					busmsg.ActivityNodeDownload, headerPulseIcons[resources.UIIconConnecting],
				},
				{
					headerReadyState("Demo Node"), h.glyph, &h.pulses[headerPulseNode],
					busmsg.ActivityNodeData, headerPulseIcons[resources.UIIconConnected],
				},
				{
					headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)), h.cloud, &h.pulses[headerPulseCloud],
					busmsg.ActivityBrokerData, headerPulseIcons[resources.UIIconMQTTProxyConnected],
				},
			} {
				h.SetState(tc.state)
				if !restsOn(tc.image, tc.icon.idle, variant) {
					t.Fatalf("%s: expected to rest on the idle icon", tc.icon.idle)
				}
				rest := tc.image.Image.(*image.NRGBA)

				h.clock.pass(time.Second)
				h.send(tc.kind)
				pictures := h.pictures[tc.icon.idle]
				if pictures == nil || tc.image.Resource != nil || tc.image.Image != pictures.steps[0] {
					t.Fatalf("%s: expected the active picture at once", tc.icon.idle)
				}
				active, _ := svgFill(resources.UIIconResource(tc.icon.active, variant))
				idle, _ := svgFill(resources.UIIconResource(tc.icon.idle, variant))
				checkPulsePictures(t, rest, pictures, active, idle)

				for step, at := range []int{40, 80, 120, 160, 200, 240, 280, 320} {
					h.tick(time.Duration(at)*time.Millisecond - h.clock.at.Sub(tc.pulse.clock.started))
					if tc.image.Image != pictures.steps[step] {
						t.Fatalf("%s: unexpected picture at %d ms", tc.icon.idle, at)
					}
				}
				animation := tc.pulse.animation
				h.tick(40 * time.Millisecond)
				if len(h.spy.running) != 0 || !restsOn(tc.image, tc.icon.idle, variant) ||
					tc.image.Image == pictures.steps[0] {
					t.Fatalf("%s: expected to rest after %v", tc.icon.idle, headerPulseLength)
				}
				// A tick which comes late does nothing.
				animation.Tick(0.5)
				if !restsOn(tc.image, tc.icon.idle, variant) {
					t.Fatalf("%s: expected a late tick ignored", tc.icon.idle)
				}

				// The pictures are made only once.
				h.clock.pass(time.Second)
				h.send(tc.kind)
				if h.pictures[tc.icon.idle] != pictures {
					t.Fatalf("%s: expected the pictures kept", tc.icon.idle)
				}
				// Nor does a late tick of the earlier pulse end this one.
				animation.Tick(1)
				if tc.pulse.animation == nil {
					t.Fatalf("%s: expected the new pulse to go on", tc.icon.idle)
				}
				h.endPulses()
			}
		})
	}
}

// checkPulsePictures also measures that the idle icon, as Fyne draws it, looks
// like the last picture, so that the change to rest isn't seen.
func checkPulsePictures(t *testing.T, rest *image.NRGBA, pictures *headerPulsePictures, active, idle color.NRGBA) {
	t.Helper()
	covered := 0
	for step, picture := range pictures.steps {
		got := picture.(*image.NRGBA)
		if got.Bounds() != rest.Bounds() {
			t.Fatalf("step %d: size %v instead of %v", step, got.Bounds(), rest.Bounds())
		}
		want := mixColor(active, idle, step)
		for y := range rest.Bounds().Dy() {
			for x := range rest.Bounds().Dx() {
				pixel, base := got.NRGBAAt(x, y), rest.NRGBAAt(x, y)
				if pixel.A != base.A {
					t.Fatalf("step %d: alpha %d instead of %d at %d,%d", step, pixel.A, base.A, x, y)
				}
				if pixel.A == 0 {
					continue
				}
				covered++
				if pixel.R != want.R || pixel.G != want.G || pixel.B != want.B {
					t.Fatalf("step %d: color %v instead of %v", step, pixel, want)
				}
				if step != headerPulseSteps {
					continue
				}
				// Compared as they are blended: premultiplied.
				r1, g1, b1, _ := pixel.RGBA()
				r2, g2, b2, _ := base.RGBA()
				for _, diff := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
					if diff < -2 || diff > 2 {
						t.Fatalf("the rendered icon differs from the last picture: %v, %v", base, pixel)
					}
				}
			}
		}
	}
	if covered == 0 {
		t.Fatal("empty pictures")
	}
}

func TestHeaderPulsePicturesFollowSizeAndTheme(t *testing.T) {
	h := newPulseHeader(t, theme.VariantDark)
	h.SetState(headerReadyState("Demo Node"))
	idle := resources.UIIconNodeConnectedIdle
	pulse := func() *headerPulsePictures {
		h.clock.pass(time.Second)
		h.send(busmsg.ActivityNodeData)
		defer h.endPulses()
		if node, _ := h.pulsing(); !node {
			t.Fatal("expected a pulse")
		}
		if got := h.glyph.Image.Bounds().Size(); got != h.pictures[idle].size {
			t.Fatalf("expected the picture at %v, got %v", h.pictures[idle].size, got)
		}

		return h.pictures[idle]
	}

	plain := pulse()
	for _, scale := range []float32{1.5, 2} {
		h.window.Canvas().(software.WindowlessCanvas).SetScale(scale)
		want := image.Pt(int(headerIconSize*scale), int(headerIconSize*scale))
		if got := pulse().size; got != want {
			t.Fatalf("scale %v: expected %v, got %v", scale, want, got)
		}
	}
	h.window.Canvas().(software.WindowlessCanvas).SetScale(1)

	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1.5})
	h.ApplyTheme()
	if got := pulse().size; got.X <= plain.size.X {
		t.Fatalf("expected bigger pictures, got %v", got)
	}
}

func TestHeaderPulseEnds(t *testing.T) {
	on := config.ActivityBlinkConfig{Connection: true, MQTT: true}
	ready := headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected))
	limited := headerProxyStatus(busmsg.MQTTProxyConnected)
	limited.Skipped = 1
	darkTheme := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1}
	lightTheme := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1}

	const (
		nodeIdle  = resources.UIIconNodeConnectedIdle
		cloudIdle = resources.UIIconMQTTProxyConnectedIdle
	)
	for _, tc := range []struct {
		name string
		do   func(h pulseHeader)
		// node and cloud tell which pulses still run; the glyphs are the resting
		// ones of the other icons.
		node, cloud bool
		glyph       resources.UIIcon
		cloudGlyph  resources.UIIcon
		variant     fyne.ThemeVariant
	}{
		{
			name: "node setting off", cloud: true, glyph: resources.UIIconConnected,
			do: func(h pulseHeader) { h.SetActivityBlink(config.ActivityBlinkConfig{MQTT: true}) },
		},
		{
			name: "MQTT setting off", node: true, cloudGlyph: resources.UIIconMQTTProxyConnected,
			do: func(h pulseHeader) { h.SetActivityBlink(config.ActivityBlinkConfig{Connection: true}) },
		},
		{
			name: "both off", glyph: resources.UIIconConnected, cloudGlyph: resources.UIIconMQTTProxyConnected,
			do: func(h pulseHeader) { h.SetActivityBlink(config.ActivityBlinkConfig{}) },
		},
		{
			name: "settings saved unchanged", node: true, cloud: true,
			do: func(h pulseHeader) { h.SetActivityBlink(on) },
		},
		{
			name: "disconnect", glyph: resources.UIIconDisconnected,
			do: func(h pulseHeader) { h.SetState(headerPausedState(busmsg.ConnectionPauseManual)) },
		},
		{
			name: "back to sync", cloud: true, glyph: resources.UIIconNodeSyncingIdle,
			do: func(h pulseHeader) { h.SetState(headerSyncProxyState(1)) },
		},
		{
			name: "limited broker", node: true, cloudGlyph: resources.UIIconMQTTProxyLimited,
			do: func(h pulseHeader) { h.SetState(headerProxyState(limited)) },
		},
		{
			name: "cloud hidden", node: true,
			do: func(h pulseHeader) { h.SetState(headerReadyState("Demo Node")) },
		},
		{
			name: "header hidden", glyph: nodeIdle, cloudGlyph: cloudIdle,
			do: func(h pulseHeader) { h.Hide() },
		},
		{
			name: "shutdown", glyph: nodeIdle, cloudGlyph: cloudIdle,
			do: func(h pulseHeader) { h.stop() },
		},
		{
			name: "theme change", glyph: nodeIdle, cloudGlyph: cloudIdle, variant: theme.VariantLight,
			do: func(h pulseHeader) {
				fyne.CurrentApp().Settings().SetTheme(lightTheme)
				h.ApplyTheme()
			},
		},
		{
			name: "animations turned off", glyph: resources.UIIconConnected,
			cloudGlyph: resources.UIIconMQTTProxyConnected,
			do: func(h pulseHeader) {
				previous := fyne.CurrentApp()
				fyne.SetCurrentApp(stillApp{previous})
				h.Refresh()
				h.clock.pass(time.Second)
				h.send(busmsg.ActivityNodeData)
				h.send(busmsg.ActivityBrokerData)
				fyne.SetCurrentApp(previous)
			},
		},
		{
			name: "another name and node", node: true, cloud: true,
			do: func(h pulseHeader) {
				state := ready
				state.nodeName, state.target = "Demo Node 2", "demo_0002"
				h.SetState(state)
			},
		},
		{
			name: "a narrower window and a notice", node: true, cloud: true,
			do: func(h pulseHeader) {
				h.window.Resize(fyne.NewSize(400, headerHeight))
				state := ready
				state.notices, state.unread = 1, 1
				h.SetState(state)
			},
		},
		{
			name: "hover", node: true, cloud: true,
			do: func(h pulseHeader) {
				h.statusArea.MouseIn(nil)
				h.cloudArea.MouseIn(nil)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newPulseHeader(t, theme.VariantDark)
			fyne.CurrentApp().Settings().SetTheme(darkTheme)
			h.actions.Notices = testNotices()
			h.SetState(ready)
			h.clock.pass(time.Second)
			h.send(busmsg.ActivityNodeData)
			h.send(busmsg.ActivityBrokerData)
			if node, cloud := h.pulsing(); !node || !cloud || len(h.spy.running) != 2 {
				t.Fatalf("expected two pulses, got %t, %t", node, cloud)
			}

			tc.do(h)

			node, cloud := h.pulsing()
			if node != tc.node || cloud != tc.cloud {
				t.Fatalf("expected node %t, cloud %t, got %t, %t", tc.node, tc.cloud, node, cloud)
			}
			variant := tc.variant
			if tc.name != "theme change" {
				variant = theme.VariantDark
			}
			if !node && !restsOn(h.glyph, tc.glyph, variant) {
				t.Fatalf("expected the node to rest on %q, got %v", tc.glyph, h.glyph.Resource)
			}
			if !cloud && !restsOn(h.cloud, tc.cloudGlyph, variant) {
				t.Fatalf("expected the cloud to rest on %q, got %v", tc.cloudGlyph, h.cloud.Resource)
			}
			running := 0
			for _, on := range []bool{node, cloud} {
				if on {
					running++
				}
			}
			if len(h.spy.running) != running {
				t.Fatalf("expected %d animations, got %d", running, len(h.spy.running))
			}
		})
	}
}

// A pulse changes one picture and nothing of the layout.
func TestHeaderPulseLeavesTheLayoutAlone(t *testing.T) {
	h := newPulseHeader(t, theme.VariantDark)
	h.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))
	moved := fyne.NewPos(-10, -10)
	h.transportText.Move(moved)

	h.clock.pass(time.Second)
	h.send(busmsg.ActivityNodeData)
	h.send(busmsg.ActivityBrokerData)
	for range 10 {
		h.tick(40 * time.Millisecond)
	}
	if h.transportText.Position() != moved {
		t.Fatalf("expected no layout during a pulse")
	}
	if len(h.spy.running) != 0 {
		t.Fatalf("expected no animation at rest")
	}
}

// Each icon has its own pulse.
func TestHeaderPulsesAreIndependent(t *testing.T) {
	h := newPulseHeader(t, theme.VariantDark)
	h.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))
	h.clock.pass(time.Second)
	h.send(busmsg.ActivityNodeData)
	h.tick(200 * time.Millisecond)
	h.send(busmsg.ActivityBrokerData)
	if node, cloud := h.pulsing(); !node || !cloud {
		t.Fatalf("expected the pulses to overlap, got %t, %t", node, cloud)
	}
	h.tick(200 * time.Millisecond)
	if node, cloud := h.pulsing(); node || !cloud {
		t.Fatalf("expected only the cloud to go on, got %t, %t", node, cloud)
	}
	h.tick(200 * time.Millisecond)
	if node, cloud := h.pulsing(); node || cloud {
		t.Fatalf("expected both at rest, got %t, %t", node, cloud)
	}
}

func TestHeaderPulseSettings(t *testing.T) {
	ready := headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected))
	for _, cfg := range []config.ActivityBlinkConfig{
		{}, {Connection: true}, {MQTT: true}, {Connection: true, MQTT: true},
	} {
		h := newPulseHeader(t, theme.VariantDark)
		h.SetActivityBlink(cfg)
		h.SetState(ready)
		glyph, cloud := resources.UIIconConnected, resources.UIIconMQTTProxyConnected
		if cfg.Connection {
			glyph = resources.UIIconNodeConnectedIdle
		}
		if cfg.MQTT {
			cloud = resources.UIIconMQTTProxyConnectedIdle
		}
		if !restsOn(h.glyph, glyph, theme.VariantDark) || !restsOn(h.cloud, cloud, theme.VariantDark) {
			t.Fatalf("%+v: expected %s and %s at rest", cfg, glyph, cloud)
		}
		h.clock.pass(time.Second)
		h.send(busmsg.ActivityNodeData)
		h.send(busmsg.ActivityBrokerData)
		if node, mqtt := h.pulsing(); node != cfg.Connection || mqtt != cfg.MQTT {
			t.Fatalf("%+v: got node %t, cloud %t", cfg, node, mqtt)
		}
	}
}

// eventually waits for what another goroutine does.
func eventually(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met before timeout")
		}
	}
}

func TestListenActivityMergesAFlood(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	scheduled := make(chan func(), 100)
	var got []busmsg.PacketActivity
	stop := listenActivity(messageBus, func(call func()) { scheduled <- call },
		func(activity busmsg.PacketActivity) { got = append(got, activity) })

	start := time.Now()
	// The UI is blocked: nothing scheduled runs. Publishing past the subscriber
	// buffer returns only after the listener has taken events off it.
	const events = 1000
	for i := range events {
		messageBus.Publish(bus.TopicPacketActivity, busmsg.PacketActivity{
			Kind: busmsg.ActivityKind(i % 2), At: start.Add(time.Duration(i)),
		})
	}
	// Of another kind: its call comes after all the others have been taken.
	messageBus.Publish(bus.TopicPacketActivity, busmsg.PacketActivity{Kind: busmsg.ActivityBrokerData, At: start})
	eventually(t, func() bool { return len(scheduled) >= 3 })
	if len(scheduled) != 3 {
		t.Fatalf("expected one pending call per kind, got %d", len(scheduled))
	}
	for range 3 {
		(<-scheduled)()
	}
	for _, activity := range got {
		want := start
		if activity.Kind != busmsg.ActivityBrokerData {
			want = start.Add(time.Duration(events - 2 + int(activity.Kind)))
		}
		if !activity.At.Equal(want) {
			t.Fatalf("kind %d: expected the latest event, got one %v before it", activity.Kind, want.Sub(activity.At))
		}
	}

	// Once it has run, the next event is scheduled again.
	messageBus.Publish(bus.TopicPacketActivity, busmsg.PacketActivity{Kind: busmsg.ActivityBrokerData, At: start})
	eventually(t, func() bool { return len(scheduled) == 1 })
	stop()
	got = nil
	(<-scheduled)()
	if len(got) != 0 {
		t.Fatalf("expected nothing after stop")
	}
}

// Nothing pulses once the header is out of sight or stopped.
func TestHeaderPulsesNotOutOfSight(t *testing.T) {
	for name, leave := range map[string]func(h pulseHeader){
		"header hidden": func(h pulseHeader) { h.Hide() },
		"stopped":       func(h pulseHeader) { h.stop() },
	} {
		t.Run(name, func(t *testing.T) {
			h := newPulseHeader(t, theme.VariantDark)
			h.SetState(headerReadyState("Demo Node"))
			leave(h)
			h.clock.pass(time.Second)
			h.send(busmsg.ActivityNodeData)
			if node, _ := h.pulsing(); node || len(h.spy.running) != 0 {
				t.Fatal("expected no pulse")
			}
		})
	}
}
