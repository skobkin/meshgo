package ui

import (
	"image/color"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type headerCalls struct {
	opened  []string
	onClose func()
	retries int

	disconnects int
}

func (c *headerCalls) actions() windowHeaderActions {
	return windowHeaderActions{
		OpenLocalNode: func(nodeID string, onClose func()) {
			c.opened, c.onClose = append(c.opened, nodeID), onClose
		},
		Retry:      func() { c.retries++ },
		Disconnect: func() { c.disconnects++ },
	}
}

// newHeaderWindow shows a header above an entry, in the dark theme.
func newHeaderWindow(t *testing.T) (*windowHeader, *widget.Entry, fyne.Window, *headerCalls) {
	t.Helper()
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})

	entry := widget.NewEntry()
	window := fynetest.NewTempWindow(t, entry)
	window.SetPadded(false)
	calls := &headerCalls{}
	layer := container.NewWithoutLayout()
	header := newWindowHeader(window, widgets.NewHoverTooltipManager(layer), calls.actions())
	window.SetContent(container.NewStack(
		container.NewVBox(header, entry),
		layer,
	))
	window.Resize(fyne.NewSize(998, 200))
	t.Cleanup(header.stop)
	// No idle timer may fire during another test.
	t.Cleanup(func() { header.tooltips.Hide(nil) })

	return header, entry, window, calls
}

func headerConn(state busmsg.ConnectionState, target string) busmsg.ConnectionStatus {
	return busmsg.ConnectionStatus{State: state, TransportName: "bluetooth", Target: target}
}

func headerReadyState(name string) windowHeaderState {
	return describeWindowHeader(windowHeaderInput{
		Conn:      headerConn(busmsg.ConnectionStateConnected, "demo_0001"),
		Download:  busmsg.DownloadStatus{ChannelsReady: true},
		LocalNode: headerLocalSnapshot(name),
	})
}

func headerNodesState(received, total int) windowHeaderState {
	return describeWindowHeader(windowHeaderInput{
		Conn: headerConn(busmsg.ConnectionStateConnected, "demo_0001"),
		Download: busmsg.DownloadStatus{
			Stage: busmsg.DownloadStageNodes, NodesReceived: received, NodesTotal: total,
		},
		LocalNode: headerLocalSnapshot("Demo Node"),
	})
}

func headerPausedState(pause busmsg.ConnectionPause) windowHeaderState {
	conn := headerConn(busmsg.ConnectionStateDisconnected, "demo_0001")
	conn.Paused = pause

	return describeWindowHeader(windowHeaderInput{Conn: conn, CanRetry: true})
}

// headerOfferState is a reconnecting status which offers to connect again.
func headerOfferState(conn busmsg.ConnectionStatus) windowHeaderState {
	conn.OfferRetry = true

	return describeWindowHeader(windowHeaderInput{Conn: conn, FailedBefore: true, CanRetry: true})
}

// headerProxyState is a ready node with an MQTT proxy.
func headerProxyState(status busmsg.MQTTProxyStatus) windowHeaderState {
	return describeWindowHeader(windowHeaderInput{
		Conn:      headerConn(busmsg.ConnectionStateConnected, "demo_0001"),
		Download:  busmsg.DownloadStatus{ChannelsReady: true},
		LocalNode: headerLocalSnapshot("Demo Node"),
		Proxy:     status,
	})
}

func headerProxyStatus(state busmsg.MQTTProxyState) busmsg.MQTTProxyStatus {
	return busmsg.MQTTProxyStatus{
		State: state, Broker: "broker.example.invalid:8883", TLS: busmsg.MQTTProxyTLSOn, Root: "msh/demo",
	}
}

func allHeaderStates() []windowHeaderState {
	long := strings.Repeat("Очень длинное имя 🛰️ ", 20)
	failing := headerConn(busmsg.ConnectionStateReconnecting, long)
	failing.Err = long

	return []windowHeaderState{
		{},
		headerOfferState(failing),
		describeWindowHeader(windowHeaderInput{Conn: headerConn(busmsg.ConnectionStateConnecting, "")}),
		describeWindowHeader(windowHeaderInput{Conn: headerConn(busmsg.ConnectionStateConnecting, long)}),
		describeWindowHeader(windowHeaderInput{Conn: failing}),
		headerNodesState(45, 120), headerNodesState(45, 0), headerReadyState("Demo Node"), headerReadyState(long),
		headerPausedState(busmsg.ConnectionPauseCanceled), headerPausedState(busmsg.ConnectionPauseFailed),
		headerPausedState(busmsg.ConnectionPauseManual),
		describeWindowHeader(windowHeaderInput{Conn: failing, FailedBefore: true}),
		headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)),
	}
}

func TestWindowHeaderKeepsItsSize(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	t.Cleanup(header.stop)
	want := fyne.NewSize(headerMinWidth, headerHeight)
	for _, width := range []float32{headerMinWidth, 480, 726, 998} {
		header.Resize(fyne.NewSize(width, headerHeight))
		for _, state := range allHeaderStates() {
			header.SetState(state)
			if got := header.MinSize(); got != want {
				t.Fatalf("width %v, %q: expected minimum %v, got %v", width, state.text, want, got)
			}
			if header.State() != state {
				t.Fatalf("expected the state to be kept")
			}
		}
	}
}

func TestWindowHeaderScalesWithTextSize(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(tracerouteTestTheme{
		Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1.5,
	})

	header := newWindowHeader(nil, nil, windowHeaderActions{})
	if got := header.MinSize(); got.Height != 1.5*headerHeight || got.Width != 1.5*headerMinWidth {
		t.Fatalf("expected a scaled minimum, got %v", got)
	}
}

func TestWindowHeaderProgressStaysWhileCounting(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	for _, width := range []float32{480, 726, 998} {
		header.Resize(fyne.NewSize(width, headerHeight))
		header.SetState(headerNodesState(1, 1000))
		text, bar := header.stageText.Position(), header.track.Position()
		target := header.targetText.Size()
		for _, received := range []int{45, 999, 1000} {
			header.SetState(headerNodesState(received, 1000))
			if header.stageText.Position() != text || header.track.Position() != bar ||
				header.targetText.Size() != target {
				t.Fatalf("width %v: the progress moved at %d", width, received)
			}
		}
	}
}

// drawnThemedText is what a themed text paints.
func drawnThemedText(t *themedText) string {
	return fynetest.WidgetRenderer(t).Objects()[0].(*canvas.Text).Text
}

// Widths as 125% and 150% scaling give them must not cut a text which fits.
func TestWindowHeaderDrawsWholeTextAtAnyWidth(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	reconnecting := headerConn(busmsg.ConnectionStateReconnecting, "demo_0001")
	reconnecting.Err = "Connection timed out"
	states := []windowHeaderState{
		describeWindowHeader(windowHeaderInput{
			Conn:     headerConn(busmsg.ConnectionStateConnected, "demo_0001"),
			Download: busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry},
		}),
		describeWindowHeader(windowHeaderInput{Conn: headerConn(busmsg.ConnectionStateConnected, "demo_0001")}),
		headerNodesState(45, 120),
		headerReadyState("Demo Node"),
		describeWindowHeader(windowHeaderInput{Conn: reconnecting, FailedBefore: true}),
		headerOfferState(reconnecting),
		headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)),
	}
	// A long target and name take all the room which the stage doesn't reserve.
	long := strings.Repeat("usb-Очень-длинный-Ω-", 6)
	for _, state := range states[:len(states):len(states)] {
		state.target = long
		if state.nodeID != "" {
			state.nodeName = long
		}
		states = append(states, state)
	}
	for _, textScale := range []float32{1, 1.1, 1.25, 1.5} {
		app.Settings().SetTheme(tracerouteTestTheme{
			Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: textScale,
		})
		header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
		for _, state := range states {
			header.SetState(state)
			for width := float32(headerMinWidth) * textScale; width < 1600; width += 1.7 {
				header.Resize(fyne.NewSize(width, headerHeight*textScale))
				texts := []*themedText{header.stageText}
				if width >= 998*textScale && state.target != long {
					texts = append(texts, header.targetText, header.nameText)
				}
				for _, text := range texts {
					if text.Visible() && drawnThemedText(text) != text.Text {
						t.Fatalf("scale %v, width %v: %q drawn as %q", textScale, width, text.Text, drawnThemedText(text))
					}
				}
			}
		}
	}
}

// Everything the header draws at the references' width, in real states.
func TestWindowHeaderDrawsItsState(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1}
	app.Settings().SetTheme(th)

	type drawn struct {
		text  string
		color fyne.ThemeColorName
	}
	const (
		good   = widgets.WindowColorGood
		warn   = widgets.WindowColorWarn
		bad    = widgets.WindowColorBad
		muted  = widgets.WindowColorMuted
		plain  = widgets.WindowColorText
		accent = widgets.WindowColorAccent
	)
	link := func(more ...drawn) []drawn {
		return append([]drawn{{"BLE", plain}, {"·", muted}, {"demo_0001", plain}}, more...)
	}
	node := []drawn{{"Local", muted}, {"Demo Node", plain}, {"!abcd0001", muted}}
	again := drawn{"Connect", accent}
	reconnecting := headerConn(busmsg.ConnectionStateReconnecting, "demo_0001")
	reconnecting.Err = "Connection timed out"
	unstored := headerReadyState("Demo Node")
	unstored.nodeName, unstored.canOpen = unstored.nodeID, false

	tests := []struct {
		name   string
		state  windowHeaderState
		glyphs []resources.UIIcon
		texts  []drawn
		bar    bool
		node   bool
		retry  bool
	}{
		{
			name: "ready", state: headerReadyState("Demo Node"), glyphs: []resources.UIIcon{resources.UIIconConnected},
			texts: link(node...), node: true,
		},
		{
			name:   "ready with a proxy",
			state:  headerProxyState(headerProxyStatus(busmsg.MQTTProxyRetrying)),
			glyphs: []resources.UIIcon{resources.UIIconConnected, resources.UIIconMQTTProxyRetrying},
			texts:  link(node...), node: true,
		},
		{
			name: "loading", state: headerNodesState(45, 120), glyphs: []resources.UIIcon{resources.UIIconConnecting},
			texts: link(append([]drawn{{"Syncing · 45 / 120 nodes", warn}}, node...)...),
			bar:   true, node: true,
		},
		{
			name: "first attempt",
			state: describeWindowHeader(windowHeaderInput{
				Conn: headerConn(busmsg.ConnectionStateConnecting, "demo_0001"),
			}),
			glyphs: []resources.UIIcon{resources.UIIconNodeConnecting},
			texts:  link(drawn{"Connecting…", accent}),
		},
		{
			name:   "error",
			state:  describeWindowHeader(windowHeaderInput{Conn: reconnecting, FailedBefore: true}),
			glyphs: []resources.UIIcon{resources.UIIconNodeReconnecting},
			texts:  link(drawn{"Reconnecting…", warn}, drawn{"Connection timed out", muted}),
		},
		{
			name: "error with a retry", state: headerOfferState(reconnecting),
			glyphs: []resources.UIIcon{resources.UIIconNodeReconnecting},
			texts:  link(drawn{"Reconnecting…", warn}, drawn{"Connection timed out", muted}, again), retry: true,
		},
		{
			name: "failed", state: headerPausedState(busmsg.ConnectionPauseFailed),
			glyphs: []resources.UIIcon{resources.UIIconDisconnected},
			texts:  link(drawn{"Connection failed", bad}, again), retry: true,
		},
		{
			name: "canceled", state: headerPausedState(busmsg.ConnectionPauseCanceled),
			glyphs: []resources.UIIcon{resources.UIIconPaused}, texts: link(drawn{"Paused", muted}, again), retry: true,
		},
		{
			name: "disconnected",
			state: describeWindowHeader(windowHeaderInput{
				Conn: headerConn(busmsg.ConnectionStateDisconnected, "demo_0001"), CanRetry: true,
			}),
			glyphs: []resources.UIIcon{resources.UIIconDisconnected}, texts: link(drawn{"Disconnected", bad}),
		},
		{
			name: "not configured", state: describeWindowHeader(windowHeaderInput{
				Conn: headerConn(busmsg.ConnectionStateConnecting, ""),
			}),
			glyphs: []resources.UIIcon{resources.UIIconNotConfigured},
			texts:  []drawn{{"BLE", plain}, {"Not configured", muted}},
		},
		{
			name: "node without action", state: unstored, glyphs: []resources.UIIcon{resources.UIIconConnected},
			texts: link(drawn{"Local", muted}, drawn{"!abcd0001", plain}),
		},
	}

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	t.Cleanup(header.stop)
	header.Resize(fyne.NewSize(998, headerHeight))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header.SetState(tt.state)

			var texts []drawn
			var group, right []fyne.CanvasObject
			var areas []*headerArea
			var glyphs []string
			chevron, bar, divider := 0, false, false
			for _, object := range fynetest.WidgetRenderer(header).Objects() {
				if !object.Visible() {
					continue
				}
				switch object := object.(type) {
				case *themedText:
					painted := fynetest.WidgetRenderer(object).Objects()[0].(*canvas.Text)
					var name fyne.ThemeColorName
					for _, candidate := range []fyne.ThemeColorName{good, warn, bad, muted, plain, accent} {
						if want, _ := widgets.WindowColor(th, candidate); toNRGBA(want) == toNRGBA(painted.Color) {
							name = candidate
						}
					}
					texts = append(texts, drawn{painted.Text, name})
					switch object {
					case header.wordText, header.nameText, header.idText:
						right = append(right, object)
					case header.transportText, header.dotText, header.targetText:
						group = append(group, object)
					}
				case *canvas.Image:
					// The bell is the other image, and there are no notices.
					glyphs = append(glyphs, object.Resource.Name())
					if object == header.glyph {
						group = append(group, object)
					}
				case *canvas.Line:
					chevron, right = chevron+1, append(right, object)
				case *canvas.Rectangle:
					switch object {
					case header.track:
						bar = true
					case header.split:
						divider = true
					}
				case *headerArea:
					areas = append(areas, object)
				}
			}

			if !slices.Equal(texts, tt.texts) {
				t.Fatalf("expected texts %v, got %v", tt.texts, texts)
			}
			var wantGlyphs []string
			for _, icon := range tt.glyphs {
				wantGlyphs = append(wantGlyphs, resources.UIIconResource(icon, theme.VariantDark).Name())
			}
			if !slices.Equal(glyphs, wantGlyphs) {
				t.Fatalf("expected the glyphs %v, got %v", wantGlyphs, glyphs)
			}
			cloud := len(tt.glyphs) > 1
			if divider != cloud {
				t.Fatalf("expected a divider only with the cloud")
			}
			if bar != tt.bar || (chevron == 2) != tt.node {
				t.Fatalf("expected bar %v and chevron %v, got %v and %d lines", tt.bar, tt.node, bar, chevron)
			}
			wantAreas := []*headerArea{header.statusArea}
			if cloud {
				wantAreas = append(wantAreas, header.cloudArea)
			}
			if tt.node {
				wantAreas = append(wantAreas, header.nodeArea)
			}
			if tt.retry {
				wantAreas = append(wantAreas, header.retryArea)
			}
			if !slices.Equal(areas, wantAreas) {
				t.Fatalf("unexpected areas %v", areas)
			}

			inside := func(area *headerArea, objects []fyne.CanvasObject) {
				t.Helper()
				from, to := area.Position().X, area.Position().X+area.Size().Width
				for _, object := range objects {
					x, width := object.Position().X, object.Size().Width
					if line, ok := object.(*canvas.Line); ok {
						x = min(line.Position1.X, line.Position2.X)
						width = max(line.Position1.X, line.Position2.X) - x
					}
					if x < from || x+width > to {
						t.Fatalf("%T at %v+%v is outside of the area from %v to %v", object, x, width, from, to)
					}
				}
			}
			inside(header.statusArea, group)
			if tt.node {
				inside(header.nodeArea, right)
			}
			if cloud {
				inside(header.cloudArea, []fyne.CanvasObject{header.cloud})
				if end := header.statusArea.Position().X + header.statusArea.Size().Width; end > header.split.Position().X {
					t.Fatalf("the node area ends at %v, past the divider at %v", end, header.split.Position().X)
				}
				// Equal icon boxes on one line.
				if header.cloud.Size() != header.glyph.Size() || header.cloud.Position().Y != header.glyph.Position().Y {
					t.Fatalf("the icons differ: %v at %v and %v at %v", header.glyph.Size(), header.glyph.Position(),
						header.cloud.Size(), header.cloud.Position())
				}
				gap := header.split.Position().X - header.targetText.Position().X - header.targetText.Size().Width
				after := header.cloud.Position().X - header.split.Position().X - 1
				if d := gap - headerSplitLead; d < -0.01 || d > 0.01 || after != headerCloudGap {
					t.Fatalf("expected gaps of 14 and 10, got %v and %v", gap, after)
				}
			}
			if tt.retry && (header.retryArea.Position() != header.retryText.Position() ||
				header.retryArea.Size() != header.retryText.Size()) {
				t.Fatalf("expected the button's text on its face")
			}
		})
	}
}

func TestWindowHeaderAreaFaces(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1}
	app.Settings().SetTheme(th)
	own := func(name fyne.ThemeColorName) color.Color {
		c, _ := widgets.WindowColor(th, name)

		return c
	}

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	header.Resize(fyne.NewSize(998, headerHeight))
	header.SetState(headerPausedState(busmsg.ConnectionPauseFailed))
	check := func(step string, area *headerArea, fill, stroke color.Color, width float32) {
		t.Helper()
		face := fynetest.WidgetRenderer(area).Objects()[0].(*canvas.Rectangle)
		if toNRGBA(face.FillColor) != toNRGBA(fill) || face.StrokeWidth != width ||
			(width > 0 && toNRGBA(face.StrokeColor) != toNRGBA(stroke)) {
			t.Fatalf("%s: unexpected fill %v and stroke %v of %v", step, face.FillColor, face.StrokeColor, face.StrokeWidth)
		}
	}
	hover := th.Color(theme.ColorNameHover, theme.VariantDark)
	for _, area := range []*headerArea{header.statusArea, header.nodeArea} {
		check("idle", area, color.Transparent, nil, 0)
		area.MouseIn(&desktop.MouseEvent{})
		check("hovered", area, hover, nil, 0)
		area.MouseOut()
		area.FocusGained()
		check("focused", area, color.Transparent, own(widgets.WindowColorFocusBorder), 2)
		area.FocusLost()
		check("left", area, color.Transparent, nil, 0)
	}
	face := own(widgets.WindowColorButton)
	check("button", header.retryArea, face, own(widgets.WindowColorButtonBorder), 1)
	header.retryArea.MouseIn(&desktop.MouseEvent{})
	check("hovered button", header.retryArea, face, own(widgets.WindowColorAccent), 1)
	header.retryArea.FocusGained()
	check("focused button", header.retryArea, face, own(widgets.WindowColorFocusBorder), 2)
}

func TestWindowHeaderShowsDeterminateBar(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, windowHeaderActions{})
	header.Resize(fyne.NewSize(998, headerHeight))
	header.SetState(headerNodesState(30, 120))
	if !header.track.Visible() || !header.fill.Visible() {
		t.Fatalf("expected a determinate bar")
	}
	if header.track.Size() != fyne.NewSize(progressBarWidth, progressBarHeight) || header.fill.Size().Width != progressBarWidth/4 {
		t.Fatalf("expected a quarter of the bar filled, got %v of %v", header.fill.Size(), header.track.Size())
	}
	if header.stageText.Text != "Syncing · 30 / 120 nodes" {
		t.Fatalf("unexpected stage %q", header.stageText.Text)
	}

	header.SetState(headerReadyState("Demo Node"))
	if header.track.Visible() || header.fill.Visible() || header.stageText.Visible() {
		t.Fatalf("expected no progress when ready")
	}
}

func TestWindowHeaderShowsNodeAsTextWithoutAction(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, (&headerCalls{}).actions())
	header.Resize(fyne.NewSize(998, headerHeight))
	state := headerReadyState("Demo Node")
	state.nodeName, state.canOpen = state.nodeID, false
	header.SetState(state)

	if header.nodeArea.Visible() || header.chevron[0].Visible() {
		t.Fatalf("expected no action")
	}
	if !header.nameText.Visible() || header.nameText.Text != "!abcd0001" || header.idText.Visible() {
		t.Fatalf("expected the ID once, got %q and %v", header.nameText.Text, header.idText.Visible())
	}
}

func TestWindowHeaderThemeChange(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})

	header := newWindowHeader(nil, nil, windowHeaderActions{})
	header.Resize(fyne.NewSize(998, headerHeight))
	header.SetState(headerNodesState(30, 120))
	dark, darkGlyph := toNRGBA(header.background.FillColor), header.glyph.Resource

	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1})
	header.ApplyTheme()
	if toNRGBA(header.background.FillColor) == dark || header.glyph.Resource == darkGlyph {
		t.Fatalf("expected light colors and glyph")
	}
	want, _ := widgets.WindowColor(header.Theme(), widgets.WindowColorWarn)
	if toNRGBA(header.fill.FillColor) != toNRGBA(want) {
		t.Fatalf("expected an amber bar, got %v", header.fill.FillColor)
	}
}

func TestWindowHeaderAccessibilityLabels(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, windowHeaderActions{})
	header.SetState(headerReadyState("Demo Node"))
	for area, want := range map[*headerArea]string{
		header.statusArea: "Connection status: Connected, Transport: Bluetooth LE",
		header.nodeArea:   "Open local node Demo Node !abcd0001",
		header.retryArea:  "Connect",
	} {
		var accessible fyne.Accessible = area
		if !strings.HasPrefix(accessible.AccessibilityLabel(), want) ||
			accessible.AccessibilityRole() != fyne.AccessibleRoleButton {
			t.Fatalf("expected a button labelled %q, got %q", want, accessible.AccessibilityLabel())
		}
	}
}

// pressHeaderKey and repeatHeaderKey send a key to the focused widget as the
// desktop driver does: KeyDown only comes with the press.
func pressHeaderKey(c fyne.Canvas, name fyne.KeyName) {
	event := &fyne.KeyEvent{Name: name}
	if keyable, ok := c.Focused().(desktop.Keyable); ok {
		keyable.KeyDown(event)
	}
	repeatHeaderKey(c, name)
}

func repeatHeaderKey(c fyne.Canvas, name fyne.KeyName) {
	if focused := c.Focused(); focused != nil {
		focused.TypedKey(&fyne.KeyEvent{Name: name})
	}
}

// headerKeyDown is the start of a press on the focused widget.
func headerKeyDown(c fyne.Canvas, event *fyne.KeyEvent) {
	if keyable, ok := c.Focused().(desktop.Keyable); ok {
		keyable.KeyDown(event)
	}
}

func releaseHeaderKey(c fyne.Canvas, name fyne.KeyName) {
	if keyable, ok := c.Focused().(desktop.Keyable); ok {
		keyable.KeyUp(&fyne.KeyEvent{Name: name})
	}
}

var headerActivationKeys = []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace}

func TestWindowHeaderStatusOpensDetailsOnly(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, calls := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	overlays := window.Canvas().Overlays()

	activations := []func(){func() { fynetest.Tap(header.statusArea) }}
	for _, key := range headerActivationKeys {
		activations = append(activations, func() {
			window.Canvas().Focus(header.statusArea)
			pressHeaderKey(window.Canvas(), key)
		})
	}
	for i, activate := range activations {
		activate()
		if overlays.Top() == nil {
			t.Fatalf("activation %d: expected the details", i)
		}
		window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
		if overlays.Top() != nil {
			t.Fatalf("activation %d: expected Escape to close the details", i)
		}
	}
	if len(calls.opened) != 0 || calls.retries != 0 {
		t.Fatalf("expected no action, got %v and %d retries", calls.opened, calls.retries)
	}

	// The cross is the first button, then Disconnect, Copy and Close.
	fynetest.Tap(header.statusArea)
	window.Canvas().FocusNext()
	window.Canvas().FocusNext()
	window.Canvas().FocusNext()
	pressHeaderKey(window.Canvas(), fyne.KeySpace)
	want := "Status: Connected\nTransport: Bluetooth LE\nDevice: demo_0001\n" +
		"Local node: Demo Node · !abcd0001\nChannels: Ready"
	if got := fyne.CurrentApp().Clipboard().Content(); got != want {
		t.Fatalf("expected the rows copied, got %q", got)
	}
	window.Canvas().Unfocus()
	window.Canvas().FocusNext()
	window.Canvas().FocusNext()
	window.Canvas().FocusNext()
	window.Canvas().FocusNext()
	pressHeaderKey(window.Canvas(), fyne.KeySpace)
	if overlays.Top() != nil || overviewEscapes[window.Canvas()] != nil {
		t.Fatalf("expected the details closed and the Escape handler removed")
	}
}

func TestWindowHeaderEscapeClosesDetailsFromButtons(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	for buttons := 1; buttons <= 3; buttons++ {
		fynetest.Tap(header.statusArea)
		for range buttons {
			window.Canvas().FocusNext()
		}
		if window.Canvas().Focused() == nil {
			t.Fatalf("expected a focused button")
		}
		pressHeaderKey(window.Canvas(), fyne.KeyEscape)
		if window.Canvas().Overlays().Top() != nil {
			t.Fatalf("button %d: expected Escape to close the details", buttons)
		}
	}
}

func TestWindowHeaderDetailsRestoreFocus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, entry, window, _ := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	canvas := window.Canvas()

	canvas.Focus(entry)
	header.statusArea.MouseDown(&desktop.MouseEvent{})
	canvas.Unfocus()
	fynetest.Tap(header.statusArea)
	pressHeaderKey(canvas, fyne.KeyEscape)
	if canvas.Overlays().Top() != nil {
		canvas.OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
	}
	if canvas.Focused() != entry {
		t.Fatalf("expected the entry to have the focus again, got %T", canvas.Focused())
	}
}

func TestWindowHeaderIgnoresKeyRepeats(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, entry, window, calls := newHeaderWindow(t)
	canvas := window.Canvas()
	header.SetState(headerPausedState(busmsg.ConnectionPauseFailed))

	canvas.Focus(header.retryArea)
	pressHeaderKey(canvas, fyne.KeyReturn)
	for range 3 {
		repeatHeaderKey(canvas, fyne.KeyReturn)
	}
	if calls.retries != 1 {
		t.Fatalf("expected one retry while the key is held, got %d", calls.retries)
	}
	// The button goes away and the focus moves while the key is still held.
	header.SetState(headerReadyState("Demo Node"))
	repeatHeaderKey(canvas, fyne.KeyReturn)
	if canvas.Overlays().Top() != nil {
		t.Fatalf("expected a repeat not to open the details")
	}

	// A press which another widget got, followed by repeats on an area.
	canvas.Focus(entry)
	pressHeaderKey(canvas, fyne.KeyReturn)
	canvas.Focus(header.nodeArea)
	repeatHeaderKey(canvas, fyne.KeyReturn)
	if len(calls.opened) != 0 {
		t.Fatalf("expected no opening by a repeat, got %v", calls.opened)
	}

	// A released key doesn't stay armed, also without a TypedKey.
	headerKeyDown(canvas, &fyne.KeyEvent{Name: fyne.KeyReturn})
	releaseHeaderKey(canvas, fyne.KeyReturn)
	repeatHeaderKey(canvas, fyne.KeyReturn)
	headerKeyDown(canvas, &fyne.KeyEvent{Name: fyne.KeyReturn})
	canvas.Focus(entry)
	canvas.Focus(header.nodeArea)
	repeatHeaderKey(canvas, fyne.KeyReturn)
	if len(calls.opened) != 0 {
		t.Fatalf("expected no opening, got %v", calls.opened)
	}
	pressHeaderKey(canvas, fyne.KeyReturn)
	if len(calls.opened) != 1 {
		t.Fatalf("expected a new press to open the node, got %v", calls.opened)
	}
}

func TestWindowHeaderTooltip(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerNodesState(1, 120))
	shown := func() string { return headerTooltip(window) }

	header.statusArea.MouseIn(&desktop.MouseEvent{})
	if got := shown(); got != header.State().fullText() {
		t.Fatalf("expected the full text in the tooltip, got %q", got)
	}
	header.SetState(headerNodesState(2, 120))
	if got := shown(); !strings.Contains(got, "2 / 120") {
		t.Fatalf("expected the tooltip to follow the state, got %q", got)
	}
	header.statusArea.MouseOut()
	if got := shown(); got != "" {
		t.Fatalf("expected no tooltip, got %q", got)
	}
}

// Fyne doesn't report that the pointer has left the window over the header.
func TestWindowHeaderTooltipExpires(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerNodesState(1, 120))
	header.statusArea.MouseIn(&desktop.MouseEvent{})
	header.tooltips.Expire()
	header.SetState(headerNodesState(2, 120))
	if got := headerTooltip(window); got != "" {
		t.Fatalf("expected a change not to bring the tooltip back, got %q", got)
	}
	header.statusArea.MouseMoved(&desktop.MouseEvent{})
	if got := headerTooltip(window); !strings.Contains(got, "2 / 120") {
		t.Fatalf("expected the pointer to bring the tooltip back, got %q", got)
	}
}

func TestWindowHeaderTooltipFollowsPointer(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerNodesState(1, 120))
	area := header.statusArea
	left, bottom := area.Position().X, header.Size().Height
	assertAt := func(pointerX float32) fyne.CanvasObject {
		t.Helper()
		bubble := headerBubble(t, window)
		low := theme.Padding()
		high := window.Canvas().Size().Width - bubble.Size().Width - theme.Padding()
		if got, want := bubble.Position().X, max(min(left+pointerX, high), low); got != want {
			t.Fatalf("pointer at %v: tooltip x = %v, want %v", pointerX, got, want)
		}
		if got, want := bubble.Position().Y, area.Position().Y+area.Size().Height+theme.Padding(); got != want {
			t.Fatalf("tooltip y = %v, want %v", got, want)
		}
		if bubble.Position().Y < bottom {
			t.Fatalf("expected the tooltip below the header, got y = %v", bubble.Position().Y)
		}

		return bubble
	}

	area.MouseIn(headerPointer(300))
	bubble := assertAt(300)
	for _, x := range []float32{310, 0, area.Size().Width, 200} {
		area.MouseMoved(headerPointer(x))
		if assertAt(x) != bubble {
			t.Fatal("expected a move not to rebuild the tooltip")
		}
	}

	width := bubble.Size().Width
	for i, x := range []float32{200, area.Size().Width} {
		area.MouseMoved(headerPointer(x))
		header.SetState([]windowHeaderState{headerReadyState("Node"), headerNodesState(2, 120)}[i])
		if got := assertAt(x); i == 0 && got.Size().Width == width {
			t.Fatal("expected the new text to have another width")
		}
	}

	header.tooltips.Expire()
	area.MouseMoved(headerPointer(400))
	assertAt(400)

	// An event without a position keeps the last one.
	area.MouseMoved(nil)
	assertAt(400)
	area.MouseOut()
	area.MouseIn(nil)
	assertAt(400)

	// A tiling shortcut can shrink the window under an open tooltip.
	window.Resize(fyne.NewSize(600, 200))
	area.MouseMoved(headerPointer(area.Size().Width))
	assertAt(area.Size().Width)
}

func headerPointer(x float32) *desktop.MouseEvent {
	return &desktop.MouseEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(x, 10)}}
}

// headerBubble is the tooltip in the layer of a newHeaderWindow.
func headerBubble(t *testing.T, window fyne.Window) fyne.CanvasObject {
	t.Helper()
	layer := window.Content().(*fyne.Container).Objects[1].(*fyne.Container)
	if len(layer.Objects) != 1 {
		t.Fatal("expected an open tooltip")
	}

	return layer.Objects[0]
}

// Another owner's tooltip, as of a focused sidebar button, stays where it is.
func TestWindowHeaderStateChangeKeepsOtherTooltip(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	for name, expired := range map[string]bool{"before idle time": false, "after idle time": true} {
		t.Run(name, func(t *testing.T) {
			header, entry, window, _ := newHeaderWindow(t)
			header.SetState(headerNodesState(1, 120))
			header.statusArea.MouseIn(&desktop.MouseEvent{})
			if expired {
				header.tooltips.Expire()
			}
			header.tooltips.ShowBeside(entry, widget.NewLabel("other"))

			at := headerBubble(t, window).Position()

			// A move brings an expired header tooltip back, over any other.
			if !expired {
				header.statusArea.MouseMoved(headerPointer(500))
			}
			header.SetState(headerNodesState(2, 120))

			if got := headerTooltip(window); got != "other" {
				t.Fatalf("expected the other tooltip to stay, got %q", got)
			}
			if got := headerBubble(t, window).Position(); got != at {
				t.Fatalf("expected the other tooltip not to move, got %v, want %v", got, at)
			}
		})
	}
}

// The idle time is written out here, so that changing it needs a look.
const tooltipIdle = 5 * time.Second

func TestWindowHeaderTooltipIdleTime(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerNodesState(1, 120))
	synctest.Test(t, func(t *testing.T) {
		defer header.tooltips.Hide(nil) // stops the timer inside the bubble
		assertTip := func(want string) {
			t.Helper()
			synctest.Wait()
			if got := headerTooltip(window); (want == "") != (got == "") || !strings.Contains(got, want) {
				t.Fatalf("tooltip %q, want %q", got, want)
			}
		}

		header.statusArea.MouseIn(&desktop.MouseEvent{})
		time.Sleep(tooltipIdle - time.Second)
		header.SetState(headerNodesState(2, 120))
		assertTip("2 / 120")
		time.Sleep(time.Second) // a state change doesn't extend the time
		assertTip("")

		header.statusArea.MouseMoved(&desktop.MouseEvent{})
		time.Sleep(tooltipIdle - time.Second)
		header.statusArea.MouseMoved(&desktop.MouseEvent{})
		time.Sleep(tooltipIdle - time.Second)
		assertTip("2 / 120")
		time.Sleep(time.Second)
		assertTip("")
	})
}

// headerTooltip is the text in the tooltip layer of a newHeaderWindow.
func headerTooltip(window fyne.Window) string {
	var texts []string
	for _, object := range fynetest.LaidOutObjects(window.Content().(*fyne.Container).Objects[1]) {
		if label, ok := object.(*widget.Label); ok {
			texts = append(texts, label.Text)
		}
	}

	return strings.Join(texts, "|")
}

func TestWindowHeaderKeepsTooltipAwayFromDialog(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerNodesState(1, 120))
	header.statusArea.MouseIn(&desktop.MouseEvent{})
	fynetest.Tap(header.statusArea)
	if got := headerTooltip(window); got != "" {
		t.Fatalf("expected the tooltip closed with the dialog open, got %q", got)
	}
	header.SetState(headerNodesState(2, 120))
	if got := headerTooltip(window); got != "" {
		t.Fatalf("expected no tooltip behind the dialog, got %q", got)
	}
}

func TestWindowHeaderOpensLocalNode(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, entry, window, calls := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	canvas := window.Canvas()

	// A click: the driver calls MouseDown, drops the focus and then taps.
	canvas.Focus(entry)
	header.nodeArea.MouseDown(&desktop.MouseEvent{})
	canvas.Unfocus()
	fynetest.Tap(header.nodeArea)
	if canvas.Focused() != nil {
		t.Fatalf("expected no focus behind the overview")
	}
	calls.onClose()
	if canvas.Focused() != entry {
		t.Fatalf("expected the entry to have the focus again, got %T", canvas.Focused())
	}

	for _, key := range headerActivationKeys {
		canvas.Focus(header.nodeArea)
		pressHeaderKey(canvas, key)
		canvas.Unfocus()
		calls.onClose()
		if canvas.Focused() != header.nodeArea {
			t.Fatalf("%s: expected the area to have the focus again", key)
		}
	}
	if !slices.Equal(calls.opened, []string{"!abcd0001", "!abcd0001", "!abcd0001", "!abcd0001"}) {
		t.Fatalf("unexpected openings %v", calls.opened)
	}
	if canvas.Overlays().Top() != nil || calls.retries != 0 {
		t.Fatalf("expected the node action only")
	}

	// The ID is the one of the moment.
	state := header.State()
	state.nodeID = "!0badcafe"
	header.SetState(state)
	fynetest.Tap(header.nodeArea)
	if got := calls.opened[len(calls.opened)-1]; got != "!0badcafe" {
		t.Fatalf("expected the current ID, got %q", got)
	}
}

func TestWindowHeaderRetriesOncePerActivation(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, calls := newHeaderWindow(t)
	for range 3 {
		header.SetState(headerPausedState(busmsg.ConnectionPauseFailed))
		header.SetState(headerPausedState(busmsg.ConnectionPauseCanceled))
		header.SetState(headerPausedState(busmsg.ConnectionPauseCanceled))
	}

	fynetest.Tap(header.retryArea)
	if calls.retries != 1 {
		t.Fatalf("expected one retry for a click, got %d", calls.retries)
	}
	window.Canvas().Focus(header.retryArea)
	for i, key := range headerActivationKeys {
		pressHeaderKey(window.Canvas(), key)
		header.retryArea.TypedRune(' ')
		if calls.retries != i+2 {
			t.Fatalf("%s: expected one retry, got %d", key, calls.retries-i-1)
		}
	}
	if window.Canvas().Overlays().Top() != nil || len(calls.opened) != 0 {
		t.Fatalf("expected retries only")
	}
}

func TestWindowHeaderLeavesNoFocusOnHiddenArea(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, calls := newHeaderWindow(t)
	canvas := window.Canvas()

	header.SetState(headerPausedState(busmsg.ConnectionPauseCanceled))
	canvas.Focus(header.retryArea)
	header.SetState(headerReadyState("Demo Node"))
	if canvas.Focused() != header.statusArea {
		t.Fatalf("expected the focus to leave the retry button, got %T", canvas.Focused())
	}

	// The node goes away while its overview is open.
	canvas.Focus(header.nodeArea)
	pressHeaderKey(canvas, fyne.KeyReturn)
	overlay := widget.NewModalPopUp(widget.NewLabel("overview"), canvas)
	overlay.Show()
	header.SetState(headerPausedState(busmsg.ConnectionPauseCanceled))
	pressHeaderKey(canvas, fyne.KeyReturn)
	overlay.Hide()
	calls.onClose()
	if canvas.Focused() != header.statusArea || len(calls.opened) != 1 {
		t.Fatalf("expected the status focused and one opening, got %T and %v", canvas.Focused(), calls.opened)
	}
}

func TestWindowHeaderFocusOrder(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, entry, window, _ := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	canvas := window.Canvas()
	for i, want := range []fyne.Focusable{header.statusArea, header.nodeArea, entry, header.statusArea} {
		canvas.FocusNext()
		if canvas.Focused() != want {
			t.Fatalf("step %d: unexpected focus %T", i, canvas.Focused())
		}
	}
}

// runningAnimation is the only running one.
func runningAnimation(t *testing.T, spy *animationSpy) *fyne.Animation {
	t.Helper()
	if len(spy.running) != 1 {
		t.Fatalf("expected one animation, got %d", len(spy.running))
	}
	for animation := range spy.running {
		return animation
	}

	return nil
}

func newAnimatedHeader(t *testing.T) (*windowHeader, windowHeaderState) {
	t.Helper()
	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})
	header := newWindowHeader(nil, nil, windowHeaderActions{})

	return header, describeWindowHeader(windowHeaderInput{Conn: headerConn(busmsg.ConnectionStateConnected, "node")})
}

// chunkAt is the offset of the moving chunk in the track.
func chunkAt(t *testing.T, header *windowHeader) float32 {
	t.Helper()
	if !header.track.Visible() || !header.fill.Visible() {
		t.Fatalf("expected a chunk on the track")
	}
	x := header.fill.Position().X - header.track.Position().X
	if x < 0 || x+header.fill.Size().Width > header.track.Size().Width+0.01 {
		t.Fatalf("expected the chunk inside the track, got %v", x)
	}

	return x
}

func TestWindowHeaderAnimationLifeCycle(t *testing.T) {
	spy := useAnimationSpy(t)
	header, loading := newAnimatedHeader(t)
	header.SetState(loading)
	if len(spy.running) != 0 {
		t.Fatalf("expected no animation before the header has a size")
	}
	header.Resize(fyne.NewSize(998, headerHeight))

	leave := map[string]windowHeaderState{
		"ready":      headerReadyState("Demo Node"),
		"node count": headerNodesState(1, 2),
		"paused":     headerPausedState(busmsg.ConnectionPauseFailed),
	}
	for name, next := range leave {
		header.SetState(loading)
		animation := runningAnimation(t, spy)
		started := spy.started
		header.SetState(headerNodesState(5, 0))
		header.SetState(loading)
		if runningAnimation(t, spy) != animation || spy.started != started {
			t.Fatalf("%s: expected the animation kept while the mode is unchanged", name)
		}
		header.SetState(next)
		header.Refresh()
		if len(spy.running) != 0 {
			t.Fatalf("%s: expected the animation gone", name)
		}
	}

	header.SetState(loading)
	animation := runningAnimation(t, spy)
	animation.Tick(0)
	start := chunkAt(t, header)
	animation.Tick(1)
	end := chunkAt(t, header)
	if start != 0 || end <= start {
		t.Fatalf("expected the chunk to cross the track, got %v to %v", start, end)
	}

	light := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1}
	fyne.CurrentApp().Settings().SetTheme(light)
	header.ApplyTheme()
	if runningAnimation(t, spy) != animation || chunkAt(t, header) != end {
		t.Fatalf("expected the animation to go on through a theme change")
	}
	warn, _ := widgets.WindowColor(light, widgets.WindowColorWarn)
	track, _ := widgets.WindowColor(light, widgets.WindowColorProgressTrack)
	if toNRGBA(header.fill.FillColor) != toNRGBA(warn) || toNRGBA(header.track.FillColor) != toNRGBA(track) {
		t.Fatalf("expected the light colors, got %v on %v", header.fill.FillColor, header.track.FillColor)
	}

	header.Resize(fyne.NewSize(headerMinWidth, headerHeight))
	header.SetState(headerNodesState(1, 0))
	if header.track.Visible() || header.fill.Visible() || len(spy.running) != 0 {
		t.Fatalf("expected no bar and no animation in a narrow header")
	}
	header.Resize(fyne.NewSize(998, headerHeight))
	runningAnimation(t, spy)

	header.Hide()
	if len(spy.running) != 0 {
		t.Fatalf("expected no animation in a hidden header")
	}
	header.SetState(loading)
	if len(spy.running) != 0 {
		t.Fatalf("expected no animation to start in a hidden header")
	}
	header.Show()
	runningAnimation(t, spy)
}

func TestWindowHeaderStopEndsAnimation(t *testing.T) {
	spy := useAnimationSpy(t)
	header, loading := newAnimatedHeader(t)
	header.Resize(fyne.NewSize(998, headerHeight))
	header.SetState(loading)
	runningAnimation(t, spy)

	// The app loop may have ended already.
	fyne.CurrentApp().Quit()
	header.stop()
	header.stop()
	header.SetState(headerReadyState("Demo Node"))
	header.SetState(loading)
	header.ApplyTheme()
	header.Resize(fyne.NewSize(900, headerHeight))
	header.Hide()
	header.Show()
	if len(spy.running) != 0 {
		t.Fatalf("expected no animation after stop, got %d", len(spy.running))
	}
}

type stillSettings struct{ fyne.Settings }

func (stillSettings) ShowAnimations() bool { return false }

type stillApp struct{ fyne.App }

func (a stillApp) Settings() fyne.Settings { return stillSettings{a.App.Settings()} }

func TestWindowHeaderWithoutAnimations(t *testing.T) {
	spy := useAnimationSpy(t)
	previous := fyne.CurrentApp()
	fyne.SetCurrentApp(stillApp{previous})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })

	header, loading := newAnimatedHeader(t)
	header.Resize(fyne.NewSize(998, headerHeight))
	header.SetState(loading)
	if len(spy.running) != 0 || spy.started != 0 {
		t.Fatalf("expected no animation")
	}
	middle := (header.track.Size().Width - header.fill.Size().Width) / 2
	if got := chunkAt(t, header); got != middle {
		t.Fatalf("expected a still chunk in the middle, got %v instead of %v", got, middle)
	}
}

type animationSpy struct {
	fyne.Driver
	running map[*fyne.Animation]bool
	started int
	stopped int
}

func (s *animationSpy) StartAnimation(animation *fyne.Animation) {
	s.started++
	s.running[animation] = true
}

func (s *animationSpy) StopAnimation(animation *fyne.Animation) {
	s.stopped++
	delete(s.running, animation)
}

type animationSpyApp struct {
	fyne.App
	driver *animationSpy
}

func (a animationSpyApp) Driver() fyne.Driver {
	return a.driver
}

func useAnimationSpy(t *testing.T) *animationSpy {
	t.Helper()
	previous := fyne.CurrentApp()
	base := fynetest.NewApp()
	spy := &animationSpy{Driver: base.Driver(), running: map[*fyne.Animation]bool{}}
	fyne.SetCurrentApp(animationSpyApp{App: base, driver: spy})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })

	return spy
}

func TestWindowHeaderShowsErrorInRegularWeight(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	header := newWindowHeader(nil, nil, windowHeaderActions{})
	reconnecting := headerConn(busmsg.ConnectionStateReconnecting, "demo_0001")
	reconnecting.Err = "Connection timed out"
	header.SetState(headerNodesState(1, 2))
	header.SetState(describeWindowHeader(windowHeaderInput{Conn: reconnecting, FailedBefore: true}))
	if header.detailText.Style.Bold || header.detailText.Text != "Connection timed out" {
		t.Fatalf("expected the error not to be bold")
	}
}

func TestWindowHeaderBarGrowsWithTextSize(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1.5})

	header := newWindowHeader(nil, nil, windowHeaderActions{})
	header.Resize(fyne.NewSize(1600, 1.5*headerHeight))
	header.SetState(headerNodesState(30, 120))
	if got := header.track.Size().Height; got != 1.5*progressBarHeight {
		t.Fatalf("expected a bar of %v, got %v", 1.5*progressBarHeight, got)
	}
}

func TestWindowHeaderCountedBarStartsAtTheLeft(t *testing.T) {
	spy := useAnimationSpy(t)
	header, loading := newAnimatedHeader(t)
	header.Resize(fyne.NewSize(998, headerHeight))
	header.SetState(loading)
	runningAnimation(t, spy).Tick(1)
	header.SetState(headerNodesState(30, 120))
	if header.fill.Position() != header.track.Position() {
		t.Fatalf("expected the fill at %v, got %v", header.track.Position(), header.fill.Position())
	}
}

func TestWindowHeaderRestoresFocusFromAHiddenArea(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, calls := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	canvas := window.Canvas()

	canvas.Focus(header.nodeArea)
	pressHeaderKey(canvas, fyne.KeyReturn)
	// The dialog drops the focus behind it, and the node goes away meanwhile.
	canvas.Unfocus()
	header.SetState(headerPausedState(busmsg.ConnectionPauseCanceled))
	calls.onClose()
	if canvas.Focused() != header.statusArea {
		t.Fatalf("expected the status focused, got %T", canvas.Focused())
	}
}
