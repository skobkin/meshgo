package ui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNewNodesTabNilStoreShowsPlaceholder(t *testing.T) {
	tab := newNodesTab(nil, nil, DefaultNodeRowRenderer())
	_ = fynetest.NewTempWindow(t, tab)

	if !hasLabelText(tab, "Nodes are unavailable") {
		t.Fatalf("expected placeholder message for nil node store")
	}
	if !hasLabelText(tab, "Nodes (0)") {
		t.Fatalf("expected empty nodes title for nil node store")
	}
}

func TestNodeDisplayName(t *testing.T) {
	tests := []struct {
		name string
		node domain.Node
		want string
	}{
		{
			name: "short and long",
			node: domain.Node{NodeID: "!abcd1234", ShortName: "ABCD", LongName: "Alpha Bravo"},
			want: "[ABCD] Alpha Bravo",
		},
		{
			name: "long only",
			node: domain.Node{NodeID: "!abcd1234", LongName: "Alpha Bravo"},
			want: "Alpha Bravo",
		},
		{
			name: "short only",
			node: domain.Node{NodeID: "!abcd1234", ShortName: "ABCD"},
			want: "[ABCD]",
		},
		{
			name: "fallback id",
			node: domain.Node{NodeID: "!abcd1234"},
			want: "!abcd1234",
		},
		{
			name: "infrastructure node suffix",
			node: domain.Node{
				NodeID:    "!abcd1234",
				ShortName: "ABCD",
				LongName:  "Alpha Bravo",
				IsUnmessageable: func() *bool {
					v := true

					return &v
				}(),
			},
			want: "[ABCD] Alpha Bravo {INFRA}",
		},
	}

	for _, tt := range tests {
		if got := nodeDisplayName(tt.node); got != tt.want {
			t.Fatalf("%s: got %q want %q", tt.name, got, tt.want)
		}
	}
}

func TestNodeCharge(t *testing.T) {
	level := uint32(75)
	if got := nodeCharge(domain.Node{BatteryLevel: &level}); got != "Charge: 75%" {
		t.Fatalf("unexpected charge line: %q", got)
	}
	external := uint32(101)
	if got := nodeCharge(domain.Node{BatteryLevel: &external}); got != "Charge: ext" {
		t.Fatalf("unexpected external power line: %q", got)
	}
	if got := nodeCharge(domain.Node{}); got != "" {
		t.Fatalf("unexpected empty charge line: %q", got)
	}
}

func TestFormatSeenAgo(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	if got := formatSeenAgo(now.Add(-90*time.Second), now); got != "2 min" {
		t.Fatalf("unexpected minutes line: %q", got)
	}
	if got := formatSeenAgo(now.Add(-110*time.Minute), now); got != "2 hours" {
		t.Fatalf("unexpected hours line: %q", got)
	}
	if got := formatSeenAgo(now.Add(-(72*time.Hour + 2*time.Hour)), now); got != "3 days" {
		t.Fatalf("unexpected days line: %q", got)
	}
}

func TestDefaultNodeRowRenderer_UsesMonospaceIDAndCenteredRole(t *testing.T) {
	renderer := DefaultNodeRowRenderer()
	obj := renderer.Create()
	rssi := -114
	snr := -6.9
	isFavorite := true
	renderer.Update(obj, domain.Node{
		NodeID:     "!abcd1234",
		BoardModel: "T-Echo",
		Role:       "CLIENT",
		IsFavorite: &isFavorite,
		RSSI:       &rssi,
		SNR:        &snr,
		BatteryLevel: func() *uint32 {
			v := uint32(80)

			return &v
		}(),
	})

	row, ok := extractNodeRowLabels(obj)
	if !ok {
		t.Fatalf("failed to parse row labels")
	}
	role := row.role
	model := row.model
	id := row.id
	favorite := row.favorite
	signal := row.signal

	if model.Text != "T-Echo" {
		t.Fatalf("unexpected model text: %q", model.Text)
	}
	if role.Text != "CLIENT" {
		t.Fatalf("unexpected role text: %q", role.Text)
	}
	if !id.TextStyle.Monospace {
		t.Fatalf("node id label should be monospace")
	}
	if role.Alignment != fyne.TextAlignCenter {
		t.Fatalf("role label should be center aligned")
	}
	if !favorite.Visible() {
		t.Fatalf("favorite icon should be visible")
	}
	if favorite.Resource == nil {
		t.Fatalf("favorite icon resource should be set")
	}
	if !signal.Visible() {
		t.Fatalf("signal should be visible")
	}
	if signal.Text != "▂▅█ Good" {
		t.Fatalf("unexpected signal text: %q", signal.Text)
	}
}

func TestNodeLine2Signal(t *testing.T) {
	goodRSSI, goodSNR := -110, -6.0
	fairRSSI, fairSNR := -125, -14.0
	badRSSI, badSNR := -127, -15.5

	tests := []struct {
		name string
		node domain.Node
		want string
		show bool
	}{
		{name: "unknown without metrics", node: domain.Node{}, want: "", show: false},
		{name: "good", node: domain.Node{RSSI: &goodRSSI, SNR: &goodSNR}, want: "▂▅█ Good", show: true},
		{name: "fair", node: domain.Node{RSSI: &fairRSSI, SNR: &fairSNR}, want: "▂▅  Fair", show: true},
		{name: "bad", node: domain.Node{RSSI: &badRSSI, SNR: &badSNR}, want: "▂   Bad", show: true},
	}

	for _, tt := range tests {
		got := nodeLine2Signal(tt.node)
		if got.Text != tt.want {
			t.Fatalf("%s: got %q want %q", tt.name, got.Text, tt.want)
		}
		if got.Visible != tt.show {
			t.Fatalf("%s: got visible=%v want visible=%v", tt.name, got.Visible, tt.show)
		}
	}
}

func TestFilterNodes(t *testing.T) {
	nodes := []domain.Node{
		{NodeID: "!00000001", ShortName: "ABCD", LongName: "Alpha Bravo"},
		{NodeID: "!000000a2", ShortName: "EFGH", LongName: "Echo Foxtrot"},
		{NodeID: "!00000003", ShortName: "", LongName: "Golf Hotel"},
		{NodeID: "!00000004", ShortName: "IJKL", LongName: ""},
	}

	t.Run("empty filter keeps all", func(t *testing.T) {
		filtered := filterNodes(nodes, "")
		if len(filtered) != 4 {
			t.Fatalf("expected all nodes, got %d", len(filtered))
		}
	})

	t.Run("matches short name", func(t *testing.T) {
		filtered := filterNodes(nodes, "ef")
		if len(filtered) != 1 || filtered[0].NodeID != "!000000a2" {
			t.Fatalf("unexpected filtered result: %+v", filtered)
		}
	})

	t.Run("matches long name case insensitive", func(t *testing.T) {
		filtered := filterNodes(nodes, "golf")
		if len(filtered) != 1 || filtered[0].NodeID != "!00000003" {
			t.Fatalf("unexpected filtered result: %+v", filtered)
		}
	})

	t.Run("trim spaces in filter", func(t *testing.T) {
		filtered := filterNodes(nodes, "  bravo  ")
		if len(filtered) != 1 || filtered[0].NodeID != "!00000001" {
			t.Fatalf("unexpected filtered result: %+v", filtered)
		}
	})

	t.Run("matches node id", func(t *testing.T) {
		filtered := filterNodes(nodes, "a2")
		if len(filtered) != 1 || filtered[0].NodeID != "!000000a2" {
			t.Fatalf("unexpected filtered result: %+v", filtered)
		}
	})

	t.Run("matches node id case insensitive", func(t *testing.T) {
		filtered := filterNodes(nodes, "A2")
		if len(filtered) != 1 || filtered[0].NodeID != "!000000a2" {
			t.Fatalf("unexpected filtered result: %+v", filtered)
		}
	})

	t.Run("no match returns empty", func(t *testing.T) {
		filtered := filterNodes(nodes, "zzz")
		if len(filtered) != 0 {
			t.Fatalf("expected empty result, got %d", len(filtered))
		}
	})
}

func TestNodeCountLabelText(t *testing.T) {
	tests := []struct {
		name     string
		total    int
		visible  int
		filter   string
		expected string
	}{
		{name: "no filter shows total", total: 52, visible: 52, filter: "", expected: "Nodes (52)"},
		{name: "whitespace filter counts as empty", total: 52, visible: 52, filter: "  ", expected: "Nodes (52)"},
		{name: "active filter shows visible over total", total: 52, visible: 7, filter: "abc", expected: "Nodes (7/52)"},
	}

	for _, tt := range tests {
		got := nodeCountLabelText(tt.total, tt.visible, tt.filter)
		if got != tt.expected {
			t.Fatalf("%s: got %q want %q", tt.name, got, tt.expected)
		}
	}
}

func TestDisplayNodes(t *testing.T) {
	nodes := []domain.Node{
		{NodeID: "!a"},
		{NodeID: "!b"},
		{NodeID: "!c"},
	}

	t.Run("pins local first without filter", func(t *testing.T) {
		got := displayNodes(nodes, "", "!b")
		if len(got) != 3 {
			t.Fatalf("unexpected length: %d", len(got))
		}
		if got[0].NodeID != "!b" {
			t.Fatalf("expected local first, got %q", got[0].NodeID)
		}
		if got[1].NodeID != "!a" || got[2].NodeID != "!c" {
			t.Fatalf("expected stable order for non-local nodes, got %+v", got)
		}
	})

	t.Run("keeps filtered order", func(t *testing.T) {
		got := displayNodes(nodes, "c", "!c")
		if len(got) != 1 || got[0].NodeID != "!c" {
			t.Fatalf("expected filtered result to stay unchanged, got %+v", got)
		}
	})
}

func TestShouldHideFavoriteIcon(t *testing.T) {
	node := domain.Node{NodeID: "!0000002a"}
	if !shouldHideFavoriteIcon(node, "!0000002a") {
		t.Fatalf("expected local node favorite icon to be hidden")
	}
	if shouldHideFavoriteIcon(node, "!0000002b") {
		t.Fatalf("did not expect remote node favorite icon to be hidden")
	}
}

func TestNodeRowItemBackgroundStyling(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	row := newNodeRowItem(widget.NewLabel("node"))
	_ = fynetest.NewTempWindow(t, row)

	row.SetBackground(NodeRowBackground{
		ThemeColorName: theme.ColorNameSelection,
		Alpha:          0.4,
	})
	if row.background.FillColor == color.Transparent {
		t.Fatalf("expected non-transparent themed background")
	}

	row.SetBackground(NodeRowBackground{
		CustomColor: color.NRGBA{R: 200, G: 10, B: 20, A: 255},
		Alpha:       0.5,
	})
	got := toNRGBA(row.background.FillColor)
	if got.A == 0 {
		t.Fatalf("expected custom color alpha to be applied")
	}

	row.ClearBackground()
	if row.background.FillColor != color.Transparent {
		t.Fatalf("expected transparent background after clear")
	}
}

func hasLabelText(root fyne.CanvasObject, expected string) bool {
	expected = strings.TrimSpace(expected)
	for _, object := range fynetest.LaidOutObjects(root) {
		label, ok := object.(*widget.Label)
		if !ok {
			continue
		}
		if strings.TrimSpace(label.Text) == expected {
			return true
		}
	}

	return false
}

func TestNodeRowItemTappedSecondaryCallsCallback(t *testing.T) {
	row := newNodeRowItem(widget.NewLabel("node"))
	called := false
	row.onSecondary = func(position fyne.Position) {
		called = true
		if position.X != 12 || position.Y != 34 {
			t.Fatalf("unexpected position: %+v", position)
		}
	}
	row.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(12, 34)})
	if !called {
		t.Fatalf("expected secondary tap callback")
	}
}
