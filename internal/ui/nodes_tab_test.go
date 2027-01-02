package ui

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNewNodesTabNilStoreShowsPlaceholder(t *testing.T) {
	tab := newNodesTab(nil, nil)
	_ = fynetest.NewTempWindow(t, tab)

	if !hasLabelText(tab, "Nodes are unavailable") {
		t.Fatalf("expected placeholder message for nil node store")
	}
	if !hasLabelText(tab, "Nodes") {
		t.Fatalf("expected the nodes title for nil node store")
	}
	walkRenderedObjects(tab, func(object fyne.CanvasObject) {
		if d, ok := object.(fyne.Disableable); ok && !d.Disabled() {
			t.Errorf("expected %T to be disabled", object)
		}
	})
}

func TestNodeDetailedName(t *testing.T) {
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
		if got := nodeDetailedName(tt.node); got != tt.want {
			t.Fatalf("%s: got %q want %q", tt.name, got, tt.want)
		}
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

func TestNodeCountText(t *testing.T) {
	if got := nodeCountText(14, 14, false); got != "14" {
		t.Fatalf("without a filter: got %q", got)
	}
	if got := nodeCountText(14, 3, true); got != "3 / 14" {
		t.Fatalf("with a filter: got %q", got)
	}
}

func TestDisplayNodes(t *testing.T) {
	yes := true
	nodes := []domain.Node{
		{NodeID: "!a", LongName: "alpha", IsFavorite: &yes},
		{NodeID: "!b", LongName: "bravo", IsFavorite: &yes},
		{NodeID: "!c", LongName: "charlie"},
		{NodeID: "!d", LongName: "delta alpha", IsFavorite: &yes},
	}
	tests := []struct {
		name      string
		filter    string
		favorites bool
		local     string
		want      string
	}{
		{name: "local first without a filter", local: "!b", want: "!b !a !c !d"},
		{name: "unknown local keeps the order", want: "!a !b !c !d"},
		{name: "text filter keeps the order", filter: "a", local: "!d", want: "!a !b !c !d"},
		{name: "favorites exclude the local node", favorites: true, local: "!b", want: "!a !d"},
		{name: "favorites with text", filter: "alpha", favorites: true, local: "!a", want: "!d"},
		{name: "no match", filter: "zzz", favorites: true, want: ""},
	}
	for _, tt := range tests {
		var ids []string
		for _, node := range displayNodes(nodes, tt.filter, tt.favorites, tt.local) {
			ids = append(ids, node.NodeID)
		}
		if got := strings.Join(ids, " "); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
	if nodes[0].NodeID != "!a" || nodes[1].NodeID != "!b" || len(nodes) != 4 {
		t.Errorf("the input was changed: %+v", nodes)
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
