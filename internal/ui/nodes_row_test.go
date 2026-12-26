package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func nodesRowTestNode(id, short, long string) domain.Node {
	return domain.Node{NodeID: id, ShortName: short, LongName: long, LastHeardAt: time.Now()}
}

func nodesRowTestFullNode(id string) domain.Node {
	yes := true
	rssi, snr, battery := -112, -10.75, uint32(70)
	node := nodesRowTestNode(id, "ALEX", "Alex T-Echo")
	node.BoardModel, node.Role = "T_ECHO", "CLIENT_MUTE"
	node.RSSI, node.SNR, node.BatteryLevel, node.IsFavorite = &rssi, &snr, &battery, &yes

	return node
}

func nodesRowTestRow(t *testing.T, width float32) *nodeRowItem {
	t.Helper()
	row := newNodeRowItem()
	window := fynetest.NewTempWindow(t, row)
	window.SetPadded(false)
	window.Resize(fyne.NewSize(width, row.MinSize().Height))
	row.Resize(fyne.NewSize(width, row.MinSize().Height))

	return row
}

func nodesRowTestApp(t *testing.T) fyne.App {
	t.Helper()
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(theme.DefaultTheme())

	return app
}

func nodesRowTestEnd(o fyne.CanvasObject) float32 { return o.Position().X + o.Size().Width }

func TestNodesRowModel(t *testing.T) {
	now := time.Now()
	full := nodesRowModelFor(nodesRowTestFullNode("!1"), "!2", now)
	if full.board != "T ECHO" || full.role != "CLIENT MUTE" || !full.identity.Favorite {
		t.Errorf("unexpected model: %+v", full)
	}
	if got := full.name(nodesColumnsWide); got != "Alex T-Echo" {
		t.Errorf("wide name %q", got)
	}
	if got := full.name(nodesColumnsNarrow); got != "[ALEX] Alex T-Echo" {
		t.Errorf("narrow name %q", got)
	}
	short := nodesRowModelFor(domain.Node{NodeID: "!1", ShortName: "AB"}, "", now)
	if got := short.name(nodesColumnsNarrow); got != "AB" {
		t.Errorf("short only: %q", got)
	}
	empty := nodesRowModelFor(domain.Node{NodeID: "!1"}, "!1", now)
	if empty.name(nodesColumnsNarrow) != "!1" || empty.identity.subtitle() != "" ||
		empty.board != nodeMissingText || empty.age != nodeMissingText || empty.identity.Favorite {
		t.Errorf("unexpected empty model: %+v", empty)
	}
}

func TestNodeRowItemReuse(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	row := nodesRowTestRow(t, 936)
	height := row.MinSize().Height

	row.bind(nodesRowModelFor(nodesRowTestFullNode("!1"), "!2", time.Now()))
	for name, o := range map[string]fyne.CanvasObject{
		"badge": row.badge, "star": row.star, "bars": row.bars, "raw": row.raw, "battery": row.battery,
	} {
		if !o.Visible() {
			t.Errorf("favorite remote: %s is hidden", name)
		}
	}
	if row.localTag.Visible() || row.tint.Visible() || row.accent.Visible() || row.plug.Visible() {
		t.Error("favorite remote: unexpected local marks or plug")
	}
	if row.level.Text != "Fair" || row.raw.Text != "-112 dBm · -10.75 dB" || row.power.Text != "70%" {
		t.Errorf("favorite remote: %q, %q, %q", row.level.Text, row.raw.Text, row.power.Text)
	}
	if !row.id.Style.Monospace || row.nodeID != "!1" {
		t.Errorf("favorite remote: ID %q, style %+v", row.nodeID, row.id.Style)
	}

	local := nodesRowTestFullNode("!2")
	external := uint32(101)
	local.BatteryLevel = &external
	row.bind(nodesRowModelFor(local, "!2", time.Now()))
	if !row.localTag.Visible() || !row.tint.Visible() || !row.accent.Visible() || !row.plug.Visible() {
		t.Error("local: missing local marks or plug")
	}
	if row.star.Visible() || row.battery.Visible() || row.power.Text != "Ext." {
		t.Errorf("local: star %t, battery %t, power %q", row.star.Visible(), row.battery.Visible(), row.power.Text)
	}

	row.bind(nodesRowModelFor(domain.Node{NodeID: "!3"}, "!2", time.Now()))
	for name, o := range map[string]fyne.CanvasObject{
		"badge": row.badge, "id": row.id, "star": row.star, "bars": row.bars, "raw": row.raw,
		"battery": row.battery, "plug": row.plug, "local tag": row.localTag, "infra tag": row.infraTag,
		"tint": row.tint,
	} {
		if o.Visible() {
			t.Errorf("unnamed: %s is shown", name)
		}
	}
	if row.name.Text != "!3" || !row.name.Style.Monospace || row.level.Text != nodeMissingText ||
		row.power.Text != nodeMissingText || row.age.Text != nodeMissingText || row.board.Text != nodeMissingText {
		t.Errorf("unnamed: %q, %q, %q", row.name.Text, row.level.Text, row.power.Text)
	}
	if got := row.MinSize(); got.Height != height || got.Width != nodesRowMinWidth {
		t.Errorf("minimum size changed to %v", got)
	}
}

// A recycled row shows nothing of the node it showed before.
func TestNodeRowItemReuseReplacesEveryValue(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	row := nodesRowTestRow(t, 936)
	row.bind(nodesRowModelFor(nodesRowTestFullNode("!1"), "!2", time.Now()))
	before := nodesRowTestSnapshot(row)
	row.more.MouseIn(nil)

	rssi, snr, battery := -101, -6.5, uint32(12)
	row.bind(nodesRowModelFor(domain.Node{
		NodeID: "!9", ShortName: "OMV", LongName: "omavel", BoardModel: "RAK4631", Role: "ROUTER",
		RSSI: &rssi, SNR: &snr, BatteryLevel: &battery, LastHeardAt: time.Now().Add(-21 * time.Minute),
	}, "!2", time.Now()))
	after := nodesRowTestSnapshot(row)
	want := map[string]string{
		"node": "!9", "badge": "OMV", "name": "omavel", "id": "!9", "board": "RAK4631", "role": "ROUTER",
		"level": "Good", "bars": fmt.Sprint(domain.SignalGood), "raw": "-101 dBm · -6.50 dB",
		"battery": "12 true", "power": "12%", "age": "21 min", "star": "false",
		"board color": string(widgets.WindowColorText), "power color": string(widgets.WindowColorText),
		"age color": string(widgets.WindowColorText), "level color": string(nodeColorGood),
	}
	for field, value := range want {
		if after[field] != value {
			t.Errorf("%s: got %q, want %q", field, after[field], value)
		}
		if before[field] == value && !strings.HasSuffix(field, " color") {
			t.Errorf("%s: both nodes show %q", field, value)
		}
	}
	if row.more.hovered || row.hover.Visible() {
		t.Error("the button's hover stayed on the recycled row")
	}

	row.bind(nodesRowModelFor(domain.Node{NodeID: "!3"}, "!2", time.Now()))
	for _, field := range []string{"board color", "power color", "age color", "level color"} {
		if got := nodesRowTestSnapshot(row)[field]; got != string(nodeColorMuted) {
			t.Errorf("missing values: %s is %q", field, got)
		}
	}
	row.bind(nodesRowModelFor(nodesRowTestFullNode("!1"), "!2", time.Now()))
	for field, value := range before {
		if got := nodesRowTestSnapshot(row)[field]; got != value {
			t.Errorf("back to the first node: %s is %q, want %q", field, got, value)
		}
	}

	// The same node bound again keeps the button's hover.
	row.more.MouseIn(nil)
	row.bind(row.model)
	if !row.more.hovered {
		t.Error("binding the same node dropped the hover")
	}
}

func nodesRowTestSnapshot(row *nodeRowItem) map[string]string {
	return map[string]string{
		"node": row.nodeID, "badge": row.badge.shortName, "name": row.name.Text, "id": row.id.Text,
		"board": row.board.Text, "role": row.role.Text, "level": row.level.Text,
		"bars": fmt.Sprint(row.bars.quality), "raw": row.raw.Text,
		"battery": fmt.Sprint(row.battery.power.Percent, " ", row.battery.power.Low),
		"power":   row.power.Text, "age": row.age.Text, "star": fmt.Sprint(row.star.Visible()),
		"board color": string(row.board.ColorName), "power color": string(row.power.ColorName),
		"age color": string(row.age.ColorName), "level color": string(row.level.ColorName),
	}
}

func TestNodeRowItemNarrowPowerLine(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	row := nodesRowTestRow(t, 560)

	node := nodesRowTestFullNode("!1")
	external := uint32(101)
	node.BatteryLevel = &external
	row.bind(nodesRowModelFor(node, "", time.Now()))
	if !row.plug.Visible() || row.battery.Visible() || row.power.Text != "Ext." ||
		row.plug.Position().Y <= row.level.Position().Y || row.power.Position().Y <= row.level.Position().Y {
		t.Error("external power isn't under the signal")
	}

	node.BatteryLevel = nil
	for _, signal := range []bool{true, false} {
		if !signal {
			node.RSSI, node.SNR = nil, nil
		}
		row.bind(nodesRowModelFor(node, "", time.Now()))
		// The second line is where the ID is.
		center := func(o fyne.CanvasObject) float32 { return o.Position().Y + o.Size().Height/2 }
		if !row.power.Visible() || row.power.Text != nodeMissingText || row.power.ColorName != nodeColorMuted ||
			center(row.power) != center(row.id) {
			t.Errorf("signal %t: unknown power isn't on the second line", signal)
		}
	}
}

func TestNodeRowItemNarrow(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	row := nodesRowTestRow(t, 560)
	row.bind(nodesRowModelFor(nodesRowTestFullNode("!1"), "", time.Now()))

	if row.badge.Visible() || row.board.Visible() || row.role.Visible() || row.raw.Visible() {
		t.Error("badge, hardware or raw values are shown in a narrow row")
	}
	if row.name.Text != "[ALEX] Alex T-Echo" {
		t.Errorf("name %q", row.name.Text)
	}
	if row.power.Position().Y <= row.level.Position().Y || row.battery.Position().X != row.bars.Position().X {
		t.Error("power isn't under the signal")
	}
	if !row.id.Visible() || !row.age.Visible() || !row.more.Visible() {
		t.Error("ID, age or menu is hidden")
	}
}

func TestNodeRowItemMarksStayInTheirColumn(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	node := nodesRowTestFullNode("!1")
	yes := true
	node.IsUnmessageable = &yes
	node.LongName = "A very long node name which can't possibly fit into the identity column"
	for _, width := range []float32{936, 820, 678, 650, 560, 380} {
		row := nodesRowTestRow(t, width)
		row.bind(nodesRowModelFor(node, "", time.Now()))
		if got := row.MinSize().Width; got != nodesRowMinWidth {
			t.Errorf("width %v: minimum width %v", width, got)
		}
		end := nodeColumns(width, 1, theme.Size(theme.SizeNameScrollBar)).Identity.end()
		drawn := fynetest.WidgetRenderer(row.name).(*themedTextRenderer).drawn.Text
		if drawn == node.LongName || drawn == textEllipsis {
			t.Errorf("width %v: name drawn as %q", width, drawn)
		}
		previous := nodesRowTestEnd(row.name)
		for _, mark := range []fyne.CanvasObject{row.infraTag, row.star} {
			if !mark.Visible() {
				t.Errorf("width %v: a mark is hidden", width)

				continue
			}
			if mark.Position().X < previous || nodesRowTestEnd(mark) > end+0.5 {
				t.Errorf("width %v: mark at %v..%v, after %v, column ends at %v",
					width, mark.Position().X, nodesRowTestEnd(mark), previous, end)
			}
			previous = nodesRowTestEnd(mark)
		}
		if row.infraTag.Size().Width < row.infraTag.MinSize().Width {
			t.Errorf("width %v: the INFRA tag is cut", width)
		}
	}
}

func TestNodeRowItemRecycledAfterThemeChange(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := nodesRowTestApp(t)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})
	// The row stays out of any window, as a pooled row does.
	row := newNodeRowItem()
	row.Resize(fyne.NewSize(936, row.MinSize().Height))
	model := nodesRowModelFor(nodesRowTestFullNode("!1"), "!1", time.Now())
	row.bind(model)
	height := row.MinSize().Height
	darkAccent := toNRGBA(row.accent.FillColor)
	drawnName := func() *themedTextRenderer {
		return fynetest.WidgetRenderer(row.name).(*themedTextRenderer)
	}
	darkName, size := toNRGBA(drawnName().drawn.Color), drawnName().drawn.TextSize

	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1.5})
	row.bind(model)

	if toNRGBA(row.accent.FillColor) == darkAccent {
		t.Error("the accent kept the dark color")
	}
	if toNRGBA(drawnName().drawn.Color) == darkName || drawnName().drawn.TextSize <= size {
		t.Error("the name kept the old color or size")
	}
	if row.MinSize().Height <= height {
		t.Errorf("row height %v didn't grow with the text from %v", row.MinSize().Height, height)
	}
}
