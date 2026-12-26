package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

func TestDefaultReactionEmojis_ListContract(t *testing.T) {
	// The picker exposes a curated 14-emoji strip; the exact set is
	// part of the UI contract, not just a stylistic choice. Locking the
	// count and the two emoji swaps requested in the issue thread
	// (🫡 replaces ✨, 🤷 replaces ❓) prevents accidental drift.
	if got, want := len(defaultReactionEmojis), 14; got != want {
		t.Fatalf("expected %d emojis, got %d (%v)", want, got, defaultReactionEmojis)
	}

	seen := make(map[string]struct{}, len(defaultReactionEmojis))
	for _, emoji := range defaultReactionEmojis {
		if emoji == "" {
			t.Fatalf("defaultReactionEmojis contains an empty entry")
		}
		if _, dup := seen[emoji]; dup {
			t.Fatalf("defaultReactionEmojis contains duplicate entry %q", emoji)
		}
		seen[emoji] = struct{}{}
	}

	for _, must := range []string{"🫡", "🤷", "🖐️", "🤔", "✅", "🎉"} {
		if _, ok := seen[must]; !ok {
			t.Fatalf("expected defaultReactionEmojis to include %q", must)
		}
	}
	for _, banned := range []string{"✨", "❓"} {
		if _, ok := seen[banned]; ok {
			t.Fatalf("defaultReactionEmojis must not include %q (replaced per issue #51)", banned)
		}
	}
}

func TestReactionPickerPosition(t *testing.T) {
	edge := theme.Padding()
	canvasSize := fyne.NewSize(800, 600)
	pickerSize := fyne.NewSize(300, 50)

	tests := []struct {
		name   string
		anchor fyne.Position
		picker fyne.Size
		want   fyne.Position
	}{
		{name: "fits at anchor", anchor: fyne.NewPos(100, 200), picker: pickerSize, want: fyne.NewPos(100, 200)},
		{name: "clamps right edge", anchor: fyne.NewPos(700, 200), picker: pickerSize, want: fyne.NewPos(800-300-edge, 200)},
		{name: "clamps bottom edge", anchor: fyne.NewPos(100, 590), picker: pickerSize, want: fyne.NewPos(100, 600-50-edge)},
		{name: "clamps left and top", anchor: fyne.NewPos(-40, -10), picker: pickerSize, want: fyne.NewPos(edge, edge)},
		{name: "keeps margin at origin", anchor: fyne.NewPos(0, 0), picker: pickerSize, want: fyne.NewPos(edge, edge)},
		{name: "wider than canvas", anchor: fyne.NewPos(100, 200), picker: fyne.NewSize(900, 50), want: fyne.NewPos(0, 200)},
		{name: "taller than canvas", anchor: fyne.NewPos(100, 200), picker: fyne.NewSize(300, 700), want: fyne.NewPos(100, 0)},
		{name: "no room for margins", anchor: fyne.NewPos(100, 200), picker: fyne.NewSize(798, 50), want: fyne.NewPos(2, 200)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reactionPickerPosition(tt.anchor, tt.picker, canvasSize); got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}
