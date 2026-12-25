package ui

import "testing"

func TestNodeColumns(t *testing.T) {
	const scrollbar = 12
	tests := []struct {
		name         string
		width, scale float32
		mode         nodesColumnsMode
		// identity, board, signal, power and age are widths; 0 is not checked.
		widths [5]float32
	}{
		{name: "default window", width: 936, scale: 1, mode: nodesColumnsWide, widths: [5]float32{257, 209, 134, 106, 91}},
		{name: "raw boundary", width: 820, scale: 1, mode: nodesColumnsWide},
		{name: "below raw boundary", width: 819, scale: 1, mode: nodesColumnsMedium},
		{name: "small window", width: 678, scale: 1, mode: nodesColumnsMedium},
		{name: "narrow boundary", width: 650, scale: 1, mode: nodesColumnsMedium},
		{name: "below narrow boundary", width: 649, scale: 1, mode: nodesColumnsNarrow},
		{name: "narrow", width: 560, scale: 1, mode: nodesColumnsNarrow},
		{name: "large text", width: 936, scale: 1.5, mode: nodesColumnsNarrow},
		{name: "large text wide", width: 1230, scale: 1.5, mode: nodesColumnsWide},
		{name: "large text medium", width: 1229, scale: 1.5, mode: nodesColumnsMedium},
		{name: "tiny", width: 100, scale: 1, mode: nodesColumnsNarrow},
	}
	for _, tt := range tests {
		got := nodeColumns(tt.width, tt.scale, scrollbar)
		if got.Mode != tt.mode {
			t.Errorf("%s: mode %d, want %d", tt.name, got.Mode, tt.mode)

			continue
		}
		spans := []nodesColumnSpan{got.Identity, got.Board, got.Signal, got.Power, got.Age}
		for i, want := range tt.widths {
			if want != 0 && spans[i].Width != want {
				t.Errorf("%s: column %d is %v wide, want %v", tt.name, i, spans[i].Width, want)
			}
		}
		if tt.mode == nodesColumnsNarrow {
			if got.Board.Width != 0 || got.Power != got.Signal {
				t.Errorf("%s: board %+v, power %+v, signal %+v", tt.name, got.Board, got.Power, got.Signal)
			}
			spans = []nodesColumnSpan{got.Identity, got.Signal, got.Age}
		}
		end := float32(0)
		for _, span := range append(spans, got.Menu) {
			if span.Width < 0 || span.X < end {
				t.Errorf("%s: overlapping or negative columns %+v", tt.name, got)
			}
			end = span.end()
		}
		if tt.width >= 560 && got.Menu.end() > tt.width-scrollbar {
			t.Errorf("%s: the menu ends at %v under the scrollbar", tt.name, got.Menu.end())
		}
	}
}
