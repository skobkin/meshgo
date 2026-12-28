package ui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/color"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

const (
	overviewTestRemote = "!00000002"
	overviewTestLocal  = "!00000001"
)

func overviewButtonNamed(root fyne.CanvasObject, text string) *widget.Button {
	var found *widget.Button
	walkRenderedObjects(root, func(object fyne.CanvasObject) {
		if button, ok := object.(*overviewButton); ok && button.Text == text {
			found = &button.Button
		}
	})

	return found
}

// overviewShownText is everything written on an object, wrapped texts joined.
func overviewShownText(root fyne.CanvasObject) string {
	return strings.Join(renderedTexts(root), "\n")
}

func overviewFind[T fyne.CanvasObject](root fyne.CanvasObject) []T {
	var found []T
	walkRenderedObjects(root, func(object fyne.CanvasObject) {
		if match, ok := object.(T); ok {
			found = append(found, match)
		}
	})

	return found
}

func overviewFullNode(id string) domain.Node {
	f := func(v float64) *float64 { return &v }
	u := func(v uint32) *uint32 { return &v }
	rssi, altitude, favorite, infra := -119, int32(52), true, true

	return domain.Node{
		NodeID: id, LongName: "Alex Solar", ShortName: "ASOL",
		BoardModel: "SEEED_SOLAR_NODE", Role: "ROUTER", FirmwareVersion: "2.7.14",
		PublicKey: []byte("0123456789abcdef0123456789abcdef"), LastHeardAt: time.Now().Add(-16 * time.Minute),
		UptimeSeconds: u(3661), RSSI: &rssi, SNR: f(-7.75), IsFavorite: &favorite, IsUnmessageable: &infra,
		BatteryLevel: u(94), Voltage: f(4.06), PowerVoltage: f(5.02), PowerCurrent: f(0.143),
		ChannelUtilization: f(1.82), AirUtilTx: f(0.35),
		Latitude: f(37.7749), Longitude: f(-122.4194), Altitude: &altitude, PositionPrecisionBits: u(32),
		Temperature: f(12.5), Humidity: f(52.3), Pressure: f(896.2), SoilTemperature: f(10.6), SoilMoisture: u(38),
		GasResistance: f(1.08), Lux: f(1852), UVLux: f(2.7), Radiation: f(10.4), AirQualityIndex: f(42.4),
	}
}

// overviewHarness shows an overview in a window, without any dialog.
type overviewHarness struct {
	t       *testing.T
	store   *domain.NodeStore
	view    *nodeOverview
	window  fyne.Window
	localID string
	target  string
	actions []NodeAction
	// acted are the nodes of the actions.
	acted []string
}

func newOverviewHarness(t *testing.T, host nodeOverviewHost, nodes ...domain.Node) *overviewHarness {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})
	h := &overviewHarness{t: t, store: domain.NewNodeStore(), localID: overviewTestLocal, target: overviewTestRemote}
	for _, node := range nodes {
		h.store.Upsert(node)
	}
	if len(nodes) > 0 {
		h.target = nodes[0].NodeID
	}
	content, stop := newNodeOverviewContent(nodeOverviewOptions{
		Host:        host,
		NodeStore:   h.store,
		NodeID:      func() string { return h.target },
		LocalNodeID: func() string { return h.localID },
		Allowed: func(id string, action NodeAction) bool {
			return nodeActionAllowed(action, nodeLocalityOf(id, h.localID))
		},
		Dispatch: func(id string, action NodeAction) {
			h.actions, h.acted = append(h.actions, action), append(h.acted, id)
		},
		PositionMapURL: func(node domain.Node) *url.URL {
			return &url.URL{Scheme: "https", Host: "example.com", Path: node.NodeID}
		},
	})
	t.Cleanup(stop)
	h.view = content.(*nodeOverview)
	h.window = fynetest.NewTempWindow(t, content)
	h.window.SetPadded(false)
	h.resize(760, 560)

	return h
}

func (h *overviewHarness) resize(width, height float32) {
	h.window.Resize(fyne.NewSize(width, height))
	h.view.Resize(fyne.NewSize(width, height))
}

func (h *overviewHarness) assertShows(texts ...string) {
	h.t.Helper()
	shown := renderedTexts(h.view)
	for _, text := range texts {
		if !slices.Contains(shown, text) {
			h.t.Errorf("%q is not shown in %q", text, shown)
		}
	}
}

func (h *overviewHarness) assertHides(texts ...string) {
	h.t.Helper()
	shown := renderedTexts(h.view)
	for _, text := range texts {
		if slices.Contains(shown, text) {
			h.t.Errorf("%q is shown", text)
		}
	}
}

func (h *overviewHarness) button(label string) *widget.Button {
	h.t.Helper()
	button := overviewButtonNamed(h.view, label)
	if button == nil {
		h.t.Fatalf("no %q button", label)
	}

	return button
}

// choose picks an item of the menu a button opens.
func (h *overviewHarness) choose(button, item string) {
	h.t.Helper()
	fynetest.Tap(h.button(button))
	nodeMenuTestTap(h.t, h.window, item)
}

func TestOverviewShowsAllGroups(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))

	h.assertShows("INFRA", "16 min", "1h 1m", "-119 dBm", "-7.75 dB",
		"Device", "SEEED SOLAR NODE", "ROUTER", "2.7.14",
		"Power", "94%", "4.06 V", "5.02 V", "0.143 A",
		"Radio usage", "1.82%", "0.35%",
		"Position", "37.774900", "-122.419400", "52 m", "Precise", "Open map",
		"Environment", "12.5 °C", "52.3%", "896.2 hPa", "10.6 °C", "38%", "1.08 MΩ", "1852.0 lx", "2.7 UVlx",
		"10.40 μR/h", "Dew point",
		"Air quality", "42.4")
	h.assertHides("Local", overviewSparseText, "Administration", "Traceroute log")
}

// Node color names are unknown to Fyne's widgets, which would draw them
// transparent.
func TestOverviewColoredValuesAreVisible(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))

	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		fyne.CurrentApp().Settings().SetTheme(
			tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1})
		h.view.Refresh()
		colors := map[string]color.NRGBA{}
		for _, text := range overviewFind[*canvas.Text](h.view) {
			colors[text.Text] = toNRGBA(text.Color)
		}
		for text, name := range map[string]fyne.ThemeColorName{"-119 dBm": nodeColorFair, "-7.75 dB": nodeColorFair} {
			want := toNRGBA(nodeThemeColor(h.view.Theme(), name))
			if got := colors[text]; got != want || got.A != 0xff {
				t.Errorf("variant %d: %q is drawn %v, want %v", variant, text, got, want)
			}
		}
	}
}

func TestOverviewSigning(t *testing.T) {
	signed := true
	h := newOverviewHarness(t, overviewHostDialog, domain.Node{NodeID: overviewTestRemote, ShortName: "AMV"})
	h.assertShows("Signing", "Not seen")

	h.store.Upsert(domain.Node{NodeID: overviewTestRemote, HasXeddsaSigned: &signed})
	h.view.render()
	h.assertShows("Signing", "Signed packets seen")
	h.assertHides("Not seen")
}

// The local node usually has no verdict about itself, so "Not seen" would
// mislead.
func TestOverviewSigningOfTheLocalNode(t *testing.T) {
	signed := true
	h := newOverviewHarness(t, overviewHostDialog, domain.Node{NodeID: overviewTestLocal, ShortName: "smp"})
	h.assertHides("Signing", "Not seen")

	// In place: the same view learns who is local, and then that it signed.
	h.localID = overviewTestRemote
	h.view.render()
	h.assertShows("Signing", "Not seen")
	h.localID = overviewTestLocal
	h.view.render()
	h.assertHides("Signing", "Not seen")
	h.store.Upsert(domain.Node{NodeID: overviewTestLocal, HasXeddsaSigned: &signed})
	h.view.render()
	h.assertShows("Signing", "Signed packets seen")
}

func TestOverviewSparseAndMissingValues(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, domain.Node{NodeID: overviewTestRemote, ShortName: "AMV"})

	h.assertShows("Last heard", "Uptime", "RSSI", "SNR", nodeMissingText, overviewSparseText)
	h.assertHides("Power", "Radio usage", "Position", "Environment", "Air quality", "Battery")
	if overviewButtonNamed(h.view, "Copy") != nil {
		t.Error("Copy is offered without a key")
	}
}

func TestOverviewZeroValuesAreShown(t *testing.T) {
	zero, level, rssi := 0.0, uint32(0), 0
	h := newOverviewHarness(t, overviewHostDialog, domain.Node{
		NodeID: overviewTestRemote, BatteryLevel: &level, RSSI: &rssi, SNR: &zero, AirUtilTx: &zero,
	})

	h.assertShows("0%", "0.00 dB", "0.00%")
	h.assertHides("0 dBm", overviewSparseText)
}

func TestOverviewLocalPowerSummary(t *testing.T) {
	level, voltage, snr := uint32(101), 4.13, 1.5
	node := domain.Node{NodeID: overviewTestLocal, ShortName: "smp", BatteryLevel: &level, Voltage: &voltage}
	h := newOverviewHarness(t, overviewHostDialog, node)

	h.assertShows("Local", "Battery", "External", "Voltage", "4.13 V")
	h.assertHides("RSSI", "SNR", "Power", overviewSparseText)
	if overviewButtonNamed(h.view, "Node settings") == nil {
		t.Error("no way to the settings")
	}
	for _, label := range []string{"Chat", "Traceroute", "Request"} {
		if overviewButtonNamed(h.view, label) != nil {
			t.Errorf("%s is offered for our own node", label)
		}
	}

	// A signal value brings back the signal, and power moves to its card.
	node.SNR = &snr
	h.store.Upsert(node)
	h.view.render()
	h.assertShows("RSSI", "SNR", "1.50 dB", "Power", "External", "4.13 V")
}

func TestOverviewRemoteWithoutSignalKeepsSignalCells(t *testing.T) {
	level := uint32(50)
	h := newOverviewHarness(t, overviewHostDialog, domain.Node{NodeID: overviewTestRemote, BatteryLevel: &level})

	h.assertShows("RSSI", "SNR", "Power", "50%")
}

func TestOverviewNoStaleValuesWhenGroupsComeAndGo(t *testing.T) {
	full := overviewFullNode(overviewTestRemote)
	h := newOverviewHarness(t, overviewHostDialog, full)
	bare := domain.Node{NodeID: "!00000003", LongName: "Other"}
	h.store.Upsert(bare)

	h.target = bare.NodeID
	h.view.render()
	h.assertShows("Other", overviewSparseText)
	h.assertHides("Alex Solar", "ASOL", "INFRA", "-119 dBm", "ROUTER", "Power", "94%", "Open map", "42.4", "Copy")

	h.target = full.NodeID
	h.view.render()
	h.assertShows("Alex Solar", "-119 dBm", "94%", "Open map", "42.4", "Copy")
	h.assertHides(overviewSparseText, "Other")
}

func TestOverviewUpdatesInPlace(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	h := newOverviewHarness(t, overviewHostDialog, node)
	h.view.scroll.ScrollToOffset(fyne.NewPos(0, 120))
	offset := h.view.scroll.Offset
	if offset.Y == 0 {
		t.Fatal("the body doesn't scroll")
	}
	body := slices.Clone(h.view.body.Objects)
	chat := h.button("Chat")
	h.window.Canvas().Focus(overviewFind[*overviewButton](h.view.footer)[0])
	focused := h.window.Canvas().Focused()

	rssi := -90
	node.RSSI, node.LongName = &rssi, "Renamed"
	h.store.Upsert(node)
	h.view.render()

	h.assertShows("Renamed", "-90 dBm")
	if !slices.Equal(body, h.view.body.Objects) || h.button("Chat") != chat {
		t.Error("the content was rebuilt")
	}
	if h.view.scroll.Offset != offset || h.window.Canvas().Focused() != focused {
		t.Errorf("scroll %v, want %v, or the focus moved", h.view.scroll.Offset, offset)
	}
}

func TestOverviewMissingRecord(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog)

	h.assertShows(overviewTestRemote, overviewUnavailableText)
	h.assertHides("Logs", "Chat", "Last heard")
	if !h.view.closeButton.Visible() {
		t.Error("no way to close")
	}

	h.store.Upsert(overviewFullNode(overviewTestRemote))
	h.view.render()
	h.assertShows("Alex Solar", "Logs", "Chat", "-119 dBm")
	h.assertHides(overviewUnavailableText)
}

func TestOverviewEmbeddedHost(t *testing.T) {
	h := newOverviewHarness(t, overviewHostEmbedded, overviewFullNode(overviewTestLocal))
	h.resize(1090, 700)

	h.assertShows("Logs")
	h.assertHides("Node settings", "Chat")
	if got := len(overviewFind[*overviewButton](h.view.header)); got != 2 {
		t.Errorf("%d header buttons, want Copy ID and Logs", got)
	}

	h.localID, h.target = "", ""
	h.view.render()
	h.assertShows(overviewNoLocalIDText)
	h.assertHides("Logs", "Alex Solar")
}

func TestOverviewLayoutModes(t *testing.T) {
	for name, test := range map[string]struct {
		host   nodeOverviewHost
		width  float32
		scale  float32
		narrow bool
	}{
		"dialog":         {overviewHostDialog, 760, 1, false},
		"small dialog":   {overviewHostDialog, 500, 1, true},
		"larger text":    {overviewHostDialog, 760, 1.4, true},
		"embedded":       {overviewHostEmbedded, 1090, 1, false},
		"wide embedded":  {overviewHostEmbedded, 1400, 1, false},
		"large embedded": {overviewHostEmbedded, 1400, 2, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newOverviewHarness(t, test.host, overviewFullNode(overviewTestRemote))
			fyne.CurrentApp().Settings().SetTheme(
				tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: test.scale})
			h.view.Refresh()
			h.resize(test.width, 700)

			if h.view.narrow != test.narrow {
				t.Errorf("narrow %t, want %t", h.view.narrow, test.narrow)
			}
			h.assertShows("-119 dBm", "42.4", "SEEED SOLAR NODE")
			content := h.view.scroll.Content
			if got := content.Size().Width; got != h.view.scroll.Size().Width {
				t.Errorf("content is %v wide in %v", got, h.view.scroll.Size().Width)
			}
			if got := content.Size().Height; got < content.MinSize().Height {
				t.Errorf("content is %v high, needs %v", got, content.MinSize().Height)
			}
			if got := h.view.body.Size().Width; got > overviewEmbeddedMaxWidth {
				t.Errorf("body is %v wide", got)
			}
			if h.view.MinSize() != fyne.NewSize(overviewDialogMinWidth, overviewDialogMinHeight) {
				t.Errorf("minimum size %v", h.view.MinSize())
			}
		})
	}
}

func TestOverviewLongNameWraps(t *testing.T) {
	long := "North ridge weather station · Experimental relay with a very long name which never ends"
	h := newOverviewHarness(t, overviewHostDialog, domain.Node{NodeID: overviewTestRemote, LongName: long})
	h.resize(500, 400)

	written := strings.ReplaceAll(overviewShownText(h.view.header), "\n", " ")
	for _, word := range strings.Fields(long) {
		if !strings.Contains(written, word) {
			t.Errorf("%q is cut from the title %q", word, written)
		}
	}
	if h.view.scroll.Position().Y <= overviewHeaderHeight {
		t.Errorf("the header didn't grow: body starts at %v", h.view.scroll.Position().Y)
	}
}

func TestOverviewEnumTooltip(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	enums := overviewFind[*overviewEnum](h.view)
	if len(enums) != 2 {
		t.Fatalf("%d enum values", len(enums))
	}
	board, role := enums[0], enums[1]
	if got := board.tooltip(); got != "SEEED_SOLAR_NODE" {
		t.Errorf("board tooltip %q", got)
	}
	if got := role.tooltip(); got != "" {
		t.Errorf("role tooltip %q for a name shown as it is", got)
	}

	board.MouseIn(nil)
	if len(h.view.tooltips.Objects) != 1 {
		t.Fatal("no tooltip")
	}
	board.MouseOut()
	if len(h.view.tooltips.Objects) != 0 {
		t.Error("the tooltip stayed")
	}
	board.MouseIn(nil)
	h.view.scroll.OnScrolled(fyne.NewPos(0, 1))
	if len(h.view.tooltips.Objects) != 0 {
		t.Error("the tooltip stayed while scrolling")
	}
}

func TestOverviewCopies(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	h := newOverviewHarness(t, overviewHostDialog, node)

	fynetest.Tap(&h.view.copyID.Button)
	if got := fyne.CurrentApp().Clipboard().Content(); got != node.NodeID {
		t.Errorf("copied ID %q", got)
	}
	fynetest.Tap(h.button("Copy"))
	if got := fyne.CurrentApp().Clipboard().Content(); got != base64.StdEncoding.EncodeToString(node.PublicKey) {
		t.Errorf("copied key %q", got)
	}
}

func TestOverviewOpenMapLink(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	links := overviewFind[*overviewLink](h.view)
	if len(links) != 1 || links[0].URL.Path != overviewTestRemote {
		t.Fatalf("map links %v", links)
	}

	h.view.opts.PositionMapURL = nil
	h.view.render()
	h.assertHides("Open map")
}

func TestOverviewMenusRunEachActionOnce(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	h.view.scroll.ScrollToOffset(fyne.NewPos(0, 80))
	h.view.Refresh()
	if len(h.actions) != 0 {
		t.Fatalf("showing sent %v", h.actions)
	}

	for _, test := range []struct {
		button, item string
		action       NodeAction
	}{
		{"Request", "User info", NodeActionRequestUserInfo},
		{"Request", "Device metrics", NodeActionRequestDeviceMetrics},
		{"Request", "Power", NodeActionRequestPower},
		{"Request", "Environment", NodeActionRequestEnvironment},
		{"Request", "Air quality", NodeActionRequestAirQuality},
		{"Logs", "Telemetry", NodeActionTelemetryLog},
		{"Logs", "Position", NodeActionPositionLog},
		{"Logs", "Identity", NodeActionIdentityLog},
	} {
		h.actions = nil
		h.choose(test.button, test.item)
		if !slices.Equal(h.actions, []NodeAction{test.action}) {
			t.Errorf("%s: %v", test.item, h.actions)
		}
	}
	for label, action := range map[string]NodeAction{"Traceroute": NodeActionTraceroute, "Chat": NodeActionDirectMessage} {
		h.actions = nil
		fynetest.Tap(h.button(label))
		if !slices.Equal(h.actions, []NodeAction{action}) {
			t.Errorf("%s: %v", label, h.actions)
		}
	}
}

// overviewOpenMenu returns the menu on top.
func overviewOpenMenu(t *testing.T, window fyne.Window) *chatPopup {
	t.Helper()
	top, ok := window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		t.Fatal("no menu")
	}
	if _, ok := top.frame.content.(*popupMenu); !ok {
		t.Fatal("no menu")
	}

	return top
}

// overviewAssertMenu opens the menu of a button and checks where it is: inside
// the canvas, and above or below its button.
func overviewAssertMenu(t *testing.T, window fyne.Window, button *overviewButton, above bool) {
	t.Helper()
	fynetest.Tap(&button.Button)
	menu := overviewOpenMenu(t, window)
	defer menu.close()
	size := window.Canvas().Size()
	at, extent := menu.frame.Position(), menu.frame.Size()
	if at.X < 0 || at.Y < 0 || at.X+extent.Width > size.Width || at.Y+extent.Height > size.Height {
		t.Errorf("%s at %v of size %v leaves %v", button.Text, at, extent, size)
	}
	buttonAt := fyne.CurrentApp().Driver().AbsolutePositionForObject(button)
	if buttonAt.Y <= 0 {
		t.Fatalf("%s button isn't in the canvas: %v", button.Text, buttonAt)
	}
	if above && at.Y+extent.Height > buttonAt.Y {
		t.Errorf("%s menu at %v of size %v isn't above its button at %v", button.Text, at, extent, buttonAt)
	}
	if !above && at.Y < buttonAt.Y+button.Size().Height {
		t.Errorf("%s menu at %v isn't below its button at %v", button.Text, at, buttonAt)
	}
}

func TestOverviewMenusStayInTheCanvas(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	for _, size := range []fyne.Size{fyne.NewSize(760, 560), fyne.NewSize(500, 320)} {
		h.resize(size.Width, size.Height)
		overviewAssertMenu(t, h.window, h.view.logsButton, true)
		overviewAssertMenu(t, h.window, h.view.requestButton, true)
	}

	page := newOverviewHarness(t, overviewHostEmbedded, overviewFullNode(overviewTestLocal))
	page.resize(900, 600)
	overviewAssertMenu(t, page.window, page.view.logsButton, false)
}

// overviewDisabledItems reads the open menu.
func overviewDisabledItems(t *testing.T, window fyne.Window) map[string]bool {
	t.Helper()
	disabled := map[string]bool{}
	for _, row := range overviewOpenMenu(t, window).frame.content.(*popupMenu).rows {
		disabled[row.Item.Label] = row.Item.Disabled
	}

	return disabled
}

func TestOverviewUnavailableMenuItemsAreDisabled(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	h.localID = ""
	h.view.render()
	fynetest.Tap(h.button("Request"))

	got := overviewDisabledItems(t, h.window)
	if len(got) != 5 || !got["User info"] || got["Power"] {
		t.Errorf("disabled items %v", got)
	}
}

func TestOverviewDialogAsksWhatIsAllowed(t *testing.T) {
	d := newOverviewDialog(t)
	d.dep.Data.LocalNodeID = func() string { return "" }
	view := d.open()
	fynetest.Tap(overviewButtonNamed(view, "Request"))

	if got := overviewDisabledItems(t, d.window); !got["User info"] || got["Power"] {
		t.Errorf("disabled items %v", got)
	}
}

func TestOverviewMenuActsOnTheNodeItWasOpenedFor(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	h.store.Upsert(overviewFullNode("!00000003"))
	fynetest.Tap(h.button("Request"))
	h.target = "!00000003"
	h.view.render()
	nodeMenuTestTap(t, h.window, "Power")

	if !slices.Equal(h.acted, []string{overviewTestRemote}) {
		t.Errorf("acted on %v", h.acted)
	}
}

func TestOverviewUnknownLocalIDDisablesUserInfo(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	h.localID = ""
	h.view.render()
	h.button("Chat")
	fynetest.Tap(h.button("Request"))
	nodeMenuTestTap(t, h.window, "User info")
	if len(h.actions) != 0 {
		t.Errorf("sent %v", h.actions)
	}
}

func TestOverviewMenuItemChecksAvailabilityWhenChosen(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	fynetest.Tap(h.button("Request"))
	// The app connected to that node with the menu open.
	h.localID = overviewTestRemote
	nodeMenuTestTap(t, h.window, "Power")
	if len(h.actions) != 0 {
		t.Errorf("sent %v", h.actions)
	}
}

func TestOverviewWithoutDispatchDisablesActions(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	h.view.opts.Dispatch = nil
	h.view.render()

	for _, label := range []string{"Logs", "Request", "Traceroute", "Chat"} {
		if !h.button(label).Disabled() {
			t.Errorf("%s is enabled", label)
		}
	}
}

// overviewRequestSpy records the requests which reach the service.
type overviewRequestSpy struct {
	NodeOverviewAction

	err      error
	requests chan radio.TelemetryRequestKind
}

func (s *overviewRequestSpy) RequestUserInfo(context.Context, string, app.LocalNodeSnapshot) error {
	return s.err
}

func (s *overviewRequestSpy) RequestTelemetry(_ context.Context, _, _ string, kind radio.TelemetryRequestKind) error {
	s.requests <- kind

	return s.err
}

// overviewDialog opens the real dialog over a window.
type overviewDialog struct {
	t      *testing.T
	window fyne.Window
	dep    RuntimeDependencies
	closed int
	// chatEscapes counts what reaches the handler under the dialog.
	chatEscapes int
}

func newOverviewDialog(t *testing.T) *overviewDialog {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	d := &overviewDialog{t: t, window: fynetest.NewTempWindow(t, widget.NewLabel(""))}
	d.window.Resize(fyne.NewSize(998, 726))
	store := domain.NewNodeStore()
	store.Upsert(overviewFullNode(overviewTestRemote))
	d.dep = RuntimeDependencies{Data: DataDependencies{
		NodeStore:   store,
		LocalNodeID: func() string { return overviewTestLocal },
	}}
	addCanvasEscapeHandler(d.window.Canvas(), func() { d.chatEscapes++ })

	return d
}

func (d *overviewDialog) open() *nodeOverview {
	d.t.Helper()
	showNodeOverviewModal(d.window, d.dep, overviewTestRemote, nodeNavigation{}, func() { d.closed++ })

	return d.top()
}

func (d *overviewDialog) top() *nodeOverview {
	d.t.Helper()
	overlay, ok := d.window.Canvas().Overlays().Top().(fyne.Widget)
	if ok {
		for _, object := range fynetest.TempWidgetRenderer(d.t, overlay).Objects() {
			if popup, isPopUp := object.(*widget.PopUp); isPopUp {
				if view, isOverview := popup.Content.(*nodeOverview); isOverview {
					return view
				}
			}
		}
	}
	d.t.Fatal("no overview on top")

	return nil
}

// escape sends the key the way the window does.
func (d *overviewDialog) escape() {
	c := d.window.Canvas()
	event := &fyne.KeyEvent{Name: fyne.KeyEscape}
	if focused := c.Focused(); focused != nil {
		focused.TypedKey(event)
	} else if handler := c.OnTypedKey(); handler != nil {
		handler(event)
	}
}

func (d *overviewDialog) assertOverlays(want int) {
	d.t.Helper()
	if got := len(d.window.Canvas().Overlays().List()); got != want {
		d.t.Fatalf("%d overlays, want %d", got, want)
	}
}

func TestOverviewDialogSize(t *testing.T) {
	d := newOverviewDialog(t)
	view := d.open()
	if got := view.Size(); got != fyne.NewSize(overviewDialogWidth, overviewDialogHeight) {
		t.Errorf("size %v", got)
	}
}

func TestOverviewDialogEscape(t *testing.T) {
	d := newOverviewDialog(t)
	d.open()

	d.escape()
	d.assertOverlays(0)
	if d.closed != 1 || d.chatEscapes != 0 {
		t.Errorf("closed %d times, the handler below ran %d times", d.closed, d.chatEscapes)
	}
	d.escape()
	if d.chatEscapes != 1 || d.closed != 1 {
		t.Errorf("the previous handler isn't back: %d, closed %d", d.chatEscapes, d.closed)
	}
}

func TestOverviewDialogEscapeOnFocusedControls(t *testing.T) {
	d := newOverviewDialog(t)
	count := 0
	for i := 0; ; i++ {
		view := d.open()
		var focusable []fyne.Focusable
		walkRenderedObjects(view, func(object fyne.CanvasObject) {
			if control, ok := object.(fyne.Focusable); ok {
				focusable = append(focusable, control)
			}
		})
		if i >= len(focusable) {
			d.escape()

			break
		}
		d.window.Canvas().Focus(focusable[i])
		d.escape()
		d.assertOverlays(0)
		count++
	}
	// Close, Copy ID, Copy, Open map and the four footer buttons.
	if count != 8 || d.closed != count+1 || d.chatEscapes != 0 {
		t.Errorf("%d controls, closed %d times, handler below %d", count, d.closed, d.chatEscapes)
	}
}

func TestOverviewDialogEscapeInMenuClosesTheMenu(t *testing.T) {
	d := newOverviewDialog(t)
	view := d.open()

	fynetest.Tap(overviewButtonNamed(view, "Request"))
	d.assertOverlays(2)
	d.escape()
	d.assertOverlays(1)
	if d.closed != 0 {
		t.Error("the dialog closed with the menu")
	}
	d.escape()
	d.assertOverlays(0)
}

func TestOverviewDialogsCloseOutOfOrder(t *testing.T) {
	d := newOverviewDialog(t)
	first := d.open()
	d.open()

	d.escape()
	d.assertOverlays(1)
	if d.top() != first {
		t.Fatal("closed the lower dialog")
	}
	d.open()
	// Closing the lower one takes the upper overlay along, so close that first.
	d.escape()
	d.escape()
	d.assertOverlays(0)
	d.escape()
	if d.chatEscapes != 1 || overviewEscapes[d.window.Canvas()] != nil {
		t.Errorf("handler below ran %d times, chain %v", d.chatEscapes, overviewEscapes[d.window.Canvas()])
	}

	// The lower dialog's own close, while another is over it.
	lower := d.open()
	d.open()
	lower.opts.OnClose()
	d.assertOverlays(0)
	d.escape()
	if d.chatEscapes != 2 || overviewEscapes[d.window.Canvas()] != nil {
		t.Error("an overview is still open for Escape")
	}
}

func TestOverviewDialogCleansUpOnce(t *testing.T) {
	d := newOverviewDialog(t)
	view := d.open()
	view.opts.OnClose()
	view.opts.OnClose()
	fynetest.Tap(&view.closeButton.Button)
	if d.closed != 1 {
		t.Errorf("cleaned up %d times", d.closed)
	}
}

func TestOverviewDialogShowsServiceErrors(t *testing.T) {
	d := newOverviewDialog(t)
	spy := &overviewRequestSpy{err: errors.New("connection lost"), requests: make(chan radio.TelemetryRequestKind, 1)}
	d.dep.Actions.NodeOverview = spy
	shown := make(chan error, 1)
	d.dep.UIHooks.ShowErrorDialog = func(err error, _ fyne.Window) { shown <- err }
	d.dep.UIHooks.CurrentWindow = func() fyne.Window { return d.window }
	view := d.open()

	fynetest.Tap(overviewButtonNamed(view, "Request"))
	nodeMenuTestTap(t, d.window, "Power")

	if err := receiveWithin(t, shown, "the error of the service"); !errors.Is(err, spy.err) {
		t.Errorf("shown error %v", err)
	}
	if got := receiveWithin(t, spy.requests, "the request"); got != radio.TelemetryRequestPower {
		t.Errorf("requested %v", got)
	}
}

func TestOverviewUptimeAndDewPoint(t *testing.T) {
	seconds := uint32(90061)
	if got := overviewUptime(&seconds); got != "1d 1h 1m" {
		t.Errorf("uptime %q", got)
	}
	if got := overviewUptime(nil); got != "unknown" {
		t.Errorf("no uptime %q", got)
	}
	humidity := 0.0
	if _, ok := calculateDewPointCelsius(&humidity, &humidity); ok {
		t.Error("a dew point without humidity")
	}
}

func TestOverviewPositionFields(t *testing.T) {
	now := time.Now()
	latitude := 1.5
	node := domain.Node{Latitude: &latitude, LastHeardAt: now.Add(-3 * time.Minute)}
	if got := overviewPositionFields(node, now); got != nil {
		t.Errorf("a position without longitude: %v", got)
	}
	node.Longitude = &latitude
	// When the node was heard says nothing about the age of its position.
	fields := overviewPositionFields(node, now)
	if len(fields) != 3 || fields[2].Value != nodeMissingText {
		t.Errorf("fields %v", fields)
	}
	node.PositionUpdatedAt = now.Add(-5 * time.Minute)
	if fields = overviewPositionFields(node, now); fields[2].Value != "5 min" {
		t.Errorf("fields %v", fields)
	}
}

func TestOverviewRecordDisappearsUnderAnOpenMenu(t *testing.T) {
	d := newOverviewDialog(t)
	spy := &overviewRequestSpy{requests: make(chan radio.TelemetryRequestKind, 1)}
	d.dep.Actions.NodeOverview = spy
	view := d.open()
	fynetest.Tap(overviewButtonNamed(view, "Request"))

	d.dep.Data.NodeStore.Reset()
	nodeMenuTestTap(t, d.window, "Power")
	view.render()

	if len(spy.requests) != 0 {
		t.Error("requested telemetry of a node which is gone")
	}
	shown := renderedTexts(view)
	if !slices.Contains(shown, overviewUnavailableText) || slices.Contains(shown, "-119 dBm") {
		t.Errorf("shown after the record is gone: %q", shown)
	}
	if view.footer.Visible() {
		t.Error("the footer still offers actions")
	}
}

// overviewOverflow lists what is drawn outside the given horizontal bounds.
func overviewOverflow(root fyne.CanvasObject, left, right float32) []string {
	var found []string
	var walk func(object fyne.CanvasObject, x float32)
	walk = func(object fyne.CanvasObject, x float32) {
		if object == nil || !object.Visible() {
			return
		}
		x += object.Position().X
		switch o := object.(type) {
		case *fyne.Container:
			for _, child := range o.Objects {
				walk(child, x)
			}
		case *canvas.Text:
			if need := max(o.MinSize().Width, 0); o.Text != "" && (x < left-0.5 || x+need > right+0.5) {
				found = append(found, fmt.Sprintf("text %q at %.0f-%.0f", o.Text, x, x+need))
			}
		case fyne.Widget:
			if x < left-0.5 || x+o.Size().Width > right+0.5 {
				switch o.(type) {
				case *overviewButton, *overviewLink, *nodeBattery, *nodeTag, *nodeShortBadge:
					found = append(found, fmt.Sprintf("%T at %.0f-%.0f", o, x, x+o.Size().Width))
				}
			}
			// The padding of a tight label reaches outside, its text doesn't.
			for _, child := range fynetest.WidgetRenderer(o).Objects() {
				walk(child, x)
			}
		}
	}
	walk(root, -root.Position().X)

	return found
}

func (h *overviewHarness) assertFits(context string) {
	h.t.Helper()
	view := h.view
	content, viewport := view.scroll.Content.Size().Width, view.scroll.Size().Width
	if content > viewport {
		h.t.Errorf("%s: content is %v wide in %v", context, content, viewport)
	}
	for _, part := range []fyne.CanvasObject{view.header, view.body, view.footer} {
		if part.Visible() && part.MinSize().Width > part.Size().Width+0.5 {
			h.t.Errorf("%s: %T part %v needs %v of %v (header %v)", context, part, part == view.header, part.MinSize().Width, part.Size().Width, []float32{view.badge.MinSize().Width, view.titleRow.MinSize().Width, view.idRow.MinSize().Width, view.trailing.MinSize().Width})
		}
	}
	for _, card := range overviewFind[*nodeCard](view.body) {
		if out := overviewOverflow(card, 0, card.Size().Width); len(out) > 0 {
			h.t.Errorf("%s: outside a card %v wide: %v", context, card.Size().Width, out)
		}
	}
	for _, part := range []fyne.CanvasObject{view.header, view.footer} {
		if part.Visible() {
			if out := overviewOverflow(part, 0, part.Size().Width); len(out) > 0 {
				h.t.Errorf("%s: outside the header or footer: %v", context, out)
			}
		}
	}
}

func TestOverviewNeverWiderThanTheViewport(t *testing.T) {
	long := overviewFullNode(overviewTestRemote)
	uptime := uint32(120*24*3600 + 22*3600 + 48*60)
	long.UptimeSeconds = &uptime
	long.LongName = "North ridge weather station · Experimental relay with a long name"
	local := long
	local.NodeID, local.RSSI, local.SNR = overviewTestLocal, nil, nil

	for _, host := range []nodeOverviewHost{overviewHostDialog, overviewHostEmbedded} {
		for _, node := range []domain.Node{long, local} {
			h := newOverviewHarness(t, host, node)
			for _, scale := range []float32{1, 1.25, 1.5, 2} {
				fyne.CurrentApp().Settings().SetTheme(
					tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: scale})
				h.view.Refresh()
				for width := float32(480); width <= 1400; width += 7 {
					h.resize(width, 700)
					context := fmt.Sprintf("host %d node %s scale %v width %v", host, node.NodeID, scale, width)
					h.assertFits(context)
					h.assertShows("Public key")
					// The wide layout has room for every value.
					for _, text := range renderedTexts(h.view) {
						if !h.view.narrow && strings.HasSuffix(text, textEllipsis) {
							t.Errorf("%s: %q is cut in %q", context, text, renderedTexts(h.view))
						}
					}
					if t.Failed() {
						return
					}
				}
			}
		}
	}
}

func TestOverviewEscapeUnderAChildDialogDoesNothing(t *testing.T) {
	d := newOverviewDialog(t)
	d.open()
	child := widget.NewModalPopUp(widget.NewLabel("log"), d.window.Canvas())
	child.Show()

	d.escape()

	d.assertOverlays(2)
	if d.closed != 0 || d.chatEscapes != 0 {
		t.Errorf("closed %d times, the handler below ran %d times", d.closed, d.chatEscapes)
	}
	child.Hide()
	d.escape()
	d.assertOverlays(0)
}

// overviewHistorySpy records which logs were asked for.
type overviewHistorySpy struct {
	NodeOverviewAction

	asked chan string
}

func (s overviewHistorySpy) ListTelemetryHistory(context.Context, string, int) ([]domain.NodeTelemetryHistoryEntry, error) {
	s.asked <- "Telemetry"

	return nil, nil
}

func (s overviewHistorySpy) ListPositionHistory(context.Context, string, int) ([]domain.NodePositionHistoryEntry, error) {
	s.asked <- "Position"

	return nil, nil
}

func (s overviewHistorySpy) ListIdentityHistory(context.Context, string, int) ([]domain.NodeIdentityHistoryEntry, error) {
	s.asked <- "Identity"

	return nil, nil
}

func TestOverviewSettingsPage(t *testing.T) {
	d := newOverviewDialog(t)
	d.dep.Data.LocalNodeID = func() string { return overviewTestRemote }
	d.dep.UIHooks.CurrentWindow = func() fyne.Window { return d.window }
	spy := overviewHistorySpy{asked: make(chan string, 8)}
	d.dep.Actions.NodeOverview = spy

	// Without a signal, our own node's summary shows its power.
	node := overviewFullNode(overviewTestRemote)
	node.RSSI, node.SNR = nil, nil
	d.dep.Data.NodeStore.Reset()
	d.dep.Data.NodeStore.Upsert(node)

	page, ok := newNodeOverviewSettingsPage(d.dep).(*nodeOverview)
	if !ok {
		t.Fatal("the page is no overview")
	}
	d.window.SetContent(page)

	shown := renderedTexts(page)
	if !slices.Contains(shown, "Alex Solar") || !slices.Contains(shown, "Logs") || slices.Contains(shown, "Node settings") {
		t.Errorf("shown %q", shown)
	}
	for _, text := range []string{"Local", "Battery", "Voltage"} {
		if !slices.Contains(shown, text) {
			t.Errorf("%q of our own node is missing in %q", text, shown)
		}
	}
	if page.footer.Visible() || slices.Contains(overviewFind[*overviewButton](page), page.closeButton) {
		t.Error("the page has a footer or a close button")
	}
	for _, log := range []string{"Telemetry", "Position", "Identity"} {
		fynetest.Tap(overviewButtonNamed(page, "Logs"))
		nodeMenuTestTap(t, d.window, log)
		if got := receiveWithin(t, spy.asked, "the history of "+log); got != log {
			t.Errorf("asked for %s, want %s", got, log)
		}
		d.window.Canvas().Overlays().Remove(d.window.Canvas().Overlays().Top())
	}
}

func TestOverviewUpdatesValuesInPlace(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	h := newOverviewHarness(t, overviewHostDialog, node)
	h.view.opts.PositionMapURL = func(n domain.Node) *url.URL {
		return &url.URL{Scheme: "https", Host: "example.com", Path: fmt.Sprintf("/%.3f", *n.Latitude)}
	}
	h.view.render()
	link := overviewFind[*overviewLink](h.view)[0]

	latitude := 41.5
	node.Latitude, node.PublicKey = &latitude, []byte("another key of another length, 48 bytes long....")
	h.store.Upsert(node)
	h.view.render()

	if link.URL.Path != "/41.500" || overviewFind[*overviewLink](h.view)[0] != link {
		t.Errorf("map link %v", link.URL)
	}
	want := base64.StdEncoding.EncodeToString(node.PublicKey)
	if got := strings.ReplaceAll(overviewShownText(h.view), "\n", ""); !strings.Contains(got, want) {
		t.Errorf("the new key isn't shown")
	}
	fynetest.Tap(h.button("Copy"))
	if got := fyne.CurrentApp().Clipboard().Content(); got != want {
		t.Errorf("copied %q", got)
	}
}

func TestOverviewBatteryIcons(t *testing.T) {
	level, voltage := uint32(12), 3.5
	for name, id := range map[string]string{"summary": overviewTestLocal, "power card": overviewTestRemote} {
		t.Run(name, func(t *testing.T) {
			node := domain.Node{NodeID: id, BatteryLevel: &level, Voltage: &voltage}
			h := newOverviewHarness(t, overviewHostDialog, node)
			colorOf := func(text string) color.NRGBA {
				for _, drawn := range overviewFind[*canvas.Text](h.view) {
					if drawn.Text == text {
						return toNRGBA(drawn.Color)
					}
				}
				t.Fatalf("%q is not shown", text)

				return color.NRGBA{}
			}
			icons := overviewFind[*nodeBattery](h.view)
			if len(icons) != 1 || icons[0].power != nodePower(&level) || icons[0].Size().Width == 0 {
				t.Fatalf("battery icons %v", icons)
			}
			if got, want := colorOf("12%"), toNRGBA(nodeThemeColor(h.view.Theme(), nodeColorBad)); got != want {
				t.Errorf("low battery is drawn %v, want %v", got, want)
			}

			charged := uint32(80)
			node.BatteryLevel = &charged
			h.store.Upsert(node)
			h.view.render()
			if icons[0].power.Percent != 80 {
				t.Errorf("icon shows %d%%", icons[0].power.Percent)
			}
			if got, want := colorOf("80%"), toNRGBA(h.view.Theme().Color(theme.ColorNameForeground, 0)); got != want {
				t.Errorf("charged battery is drawn %v, want %v", got, want)
			}

			external := uint32(101)
			node.BatteryLevel = &external
			h.store.Upsert(node)
			h.view.render()
			if got := overviewFind[*nodeBattery](h.view); len(got) != 0 {
				t.Errorf("an icon for external power")
			}
			node.BatteryLevel = nil
			h.store.Reset()
			h.store.Upsert(node)
			h.view.render()
			if got := overviewFind[*nodeBattery](h.view); len(got) != 0 {
				t.Errorf("an icon for unknown power")
			}
		})
	}
}

func TestOverviewKeepsCardsAndFocus(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	lux := node.Lux
	node.Lux = nil
	h := newOverviewHarness(t, overviewHostDialog, node)
	device := h.view.cards["device"].object
	for _, control := range []string{"copy", "map"} {
		focusable := func() fyne.Focusable {
			if control == "map" {
				return overviewFind[*overviewLink](h.view)[0]
			}
			for _, button := range overviewFind[*overviewButton](h.view.body) {
				return button
			}
			t.Fatal("no Copy")

			return nil
		}
		h.window.Canvas().Focus(focusable())

		// A new metric and the other layout both rebuild cards.
		node.Lux = lux
		h.store.Upsert(node)
		h.view.render()
		if h.view.cards["device"].object != device {
			t.Fatal("a new metric rebuilt the Device card")
		}
		if h.window.Canvas().Focused() != focusable() {
			t.Errorf("%s: the focus is on %T after a new metric", control, h.window.Canvas().Focused())
		}
		h.resize(500, 560)
		if h.view.cards["device"].object == device {
			t.Fatal("the narrow layout kept the Device card")
		}
		if h.window.Canvas().Focused() != focusable() {
			t.Errorf("%s: the focus is on %T after the layout changed", control, h.window.Canvas().Focused())
		}
		h.resize(760, 560)
		device = h.view.cards["device"].object
	}

	h.window.Canvas().Focus(h.view.chatButton)
	h.resize(500, 560)
	if h.window.Canvas().Focused() != h.view.chatButton {
		t.Errorf("the focus left the Chat button for %T", h.window.Canvas().Focused())
	}
}

func TestOverviewValues(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	rssi, snr, temperature, humidity := -112, -10.75, 20.4, 45.2
	node.RSSI, node.SNR, node.Temperature, node.Humidity = &rssi, &snr, &temperature, &humidity
	node.LastHeardAt = time.Now().Add(-time.Minute)
	node.PositionUpdatedAt = time.Now().Add(-14 * time.Minute)
	h := newOverviewHarness(t, overviewHostDialog, node)

	h.assertShows("14 min", "8.1 °C")
	colors := map[string]color.NRGBA{}
	for _, text := range overviewFind[*canvas.Text](h.view) {
		colors[text.Text] = toNRGBA(text.Color)
	}
	for text, name := range map[string]fyne.ThemeColorName{"-112 dBm": nodeColorGood, "-10.75 dB": nodeColorFair} {
		if got, want := colors[text], toNRGBA(nodeThemeColor(h.view.Theme(), name)); got != want {
			t.Errorf("%q is drawn %v, want %v", text, got, want)
		}
	}

	h.localID = node.NodeID
	h.view.render()
	if h.view.star.Visible() {
		t.Error("our own node is shown as a favorite")
	}
}

func TestOverviewScrollAndHeaderFollowUpdates(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	lux := node.Lux
	node.Lux, node.AirQualityIndex = nil, nil
	h := newOverviewHarness(t, overviewHostDialog, node)
	h.view.scroll.ScrollToOffset(fyne.NewPos(0, 150))
	offset := h.view.scroll.Offset

	node.Lux = lux
	index := 42.0
	node.AirQualityIndex = &index
	h.store.Upsert(node)
	h.view.render()
	if h.view.scroll.Offset != offset || offset.Y == 0 {
		t.Errorf("scroll %v, want %v", h.view.scroll.Offset, offset)
	}

	top := h.view.scroll.Position().Y
	node.LongName = strings.Repeat("A very long new name ", 8)
	h.store.Upsert(node)
	h.view.render()
	if h.view.scroll.Position().Y <= top {
		t.Errorf("the header didn't grow with its title: body at %v", h.view.scroll.Position().Y)
	}
	if got := h.view.title.Size().Height; got < h.view.title.MinSize().Height {
		t.Errorf("the title is %v high, needs %v", got, h.view.title.MinSize().Height)
	}
}

func TestOverviewModeFollowsTheTextSizeAlone(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	for _, test := range []struct {
		scale  float32
		narrow bool
	}{{1.4, true}, {1, false}} {
		fyne.CurrentApp().Settings().SetTheme(
			tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: test.scale})
		h.view.Refresh()
		if h.view.narrow != test.narrow {
			t.Errorf("scale %v: narrow %t", test.scale, h.view.narrow)
		}
	}
}

func TestOverviewNarrowFooterHasTwoRows(t *testing.T) {
	h := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	at := func(label string) fyne.Position {
		button := map[string]*overviewButton{
			"Logs": h.view.logsButton, "Request": h.view.requestButton,
			"Traceroute": h.view.traceButton, "Chat": h.view.chatButton,
		}[label]

		return fyne.CurrentApp().Driver().AbsolutePositionForObject(button)
	}

	// The buttons of the wide footer are 8 apart.
	gap := at("Request").X - at("Logs").X - h.view.logsMenu.Size().Width
	if gap != 8 || at("Chat").Y != at("Logs").Y {
		t.Errorf("gap %v, Logs at %v, Chat at %v", gap, at("Logs"), at("Chat"))
	}
	h.resize(500, 560)
	if at("Chat").Y <= at("Logs").Y || at("Traceroute").Y != at("Chat").Y {
		t.Errorf("Logs at %v, Traceroute at %v, Chat at %v", at("Logs"), at("Traceroute"), at("Chat"))
	}
}

func TestOverviewTooltipGoesWithItsCard(t *testing.T) {
	node := overviewFullNode(overviewTestRemote)
	h := newOverviewHarness(t, overviewHostDialog, node)
	overviewFind[*overviewEnum](h.view)[0].MouseIn(nil)

	// The store keeps known values, so start it over without the position.
	node.Latitude, node.Longitude = nil, nil
	h.store.Reset()
	h.store.Upsert(node)
	h.view.render()

	if len(h.view.tooltips.Objects) != 0 {
		t.Error("the tooltip stayed after a rebuild")
	}
}

func TestOverviewSizes(t *testing.T) {
	sparse := newOverviewHarness(t, overviewHostDialog, domain.Node{NodeID: overviewTestRemote})
	driver := fyne.CurrentApp().Driver()
	var note *themedText
	for _, text := range overviewFind[*themedText](sparse.view.body) {
		if text.Text == overviewSparseText {
			note = text
		}
	}
	device := sparse.view.cards["device"].object
	if note == nil {
		t.Fatal("no sparse note")
	}
	noteTop := driver.AbsolutePositionForObject(note).Y
	gap := noteTop - driver.AbsolutePositionForObject(device).Y - device.Size().Height
	if gap < 20 || gap > 23 {
		t.Errorf("the note is %v below the Device card", gap)
	}

	full := newOverviewHarness(t, overviewHostDialog, overviewFullNode(overviewTestRemote))
	want := full.view.Theme().Size(theme.SizeNameText) - 1
	var sizes []float32
	for _, text := range overviewFind[*canvas.Text](full.view.body) {
		if strings.HasPrefix(text.Text, "MDEy") {
			sizes = append(sizes, text.TextSize)
		}
	}
	if !slices.Equal(sizes, []float32{want}) {
		t.Errorf("key text sizes %v, want %v", sizes, want)
	}
}

func TestOverviewColumnsNeverAskForMoreWidth(t *testing.T) {
	wide := canvas.NewRectangle(color.Transparent)
	wide.SetMinSize(fyne.NewSize(500, 10))
	columns := newOverviewColumns(12, 0, overviewEvenWeights(3), wide, canvas.NewRectangle(color.Transparent))

	if got := columns.MinSize(); got != fyne.NewSize(24, 10) {
		t.Errorf("minimum size %v, want the gaps and the row", got)
	}
}
