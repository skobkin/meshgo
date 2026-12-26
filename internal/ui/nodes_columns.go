package ui

// nodesColumnsMode says how much of a node the list has room for.
type nodesColumnsMode int

const (
	// nodesColumnsWide shows everything.
	nodesColumnsWide nodesColumnsMode = iota
	// nodesColumnsMedium leaves out the raw signal values.
	nodesColumnsMedium
	// nodesColumnsNarrow also drops the hardware column, puts power under the
	// signal and the short name in front of the name.
	nodesColumnsNarrow
)

// Widths are for the default text size; all but the scrollbar grow with it.
const (
	nodesWideFrom   = 820
	nodesMediumFrom = 650

	// Identity and hardware share what the fixed columns leave in this ratio.
	nodesIdentityShare = 257
	nodesBoardShare    = 209

	nodesMenuWidth = 32
)

type nodesColumnSpan struct {
	X, Width float32
}

func (s nodesColumnSpan) end() float32 { return s.X + s.Width }

// nodesColumnSet is where the header and every row put their columns.
type nodesColumnSet struct {
	Mode nodesColumnsMode
	// Board is empty in the narrow mode, and Power is the Signal column there.
	Identity, Board, Signal, Power, Age, Menu nodesColumnSpan
}

// nodeColumns lays out a row of the given width. The scrollbar is drawn over the
// right edge of the list, so its width is kept free.
func nodeColumns(width, textScale, scrollbar float32) nodesColumnSet {
	s := max(textScale, 0.1)

	out := nodesColumnSet{Mode: nodesColumnsWide}
	left, gap := 21*s, 14*s
	signal, power, age := 134*s, 106*s, 91*s
	switch {
	case width < nodesMediumFrom*s:
		out.Mode = nodesColumnsNarrow
		left, gap = 21*s, 8*s
		signal, power, age = 84*s, 0, 72*s
	case width < nodesWideFrom*s:
		out.Mode = nodesColumnsMedium
		left, gap = 21*s, 8*s
		signal, power, age = 80*s, 86*s, 72*s
	}
	right := 5*s + scrollbar
	menu := nodesMenuWidth * s

	gaps := 5 * gap
	if out.Mode == nodesColumnsNarrow {
		gaps = 3 * gap
	}
	flex := max(width-left-right-gaps-signal-power-age-menu, 0)
	identity, board := flex, float32(0)
	if out.Mode != nodesColumnsNarrow {
		identity = float32(int(flex * nodesIdentityShare / (nodesIdentityShare + nodesBoardShare)))
		board = flex - identity
	}

	x := left
	next := func(columnWidth float32) nodesColumnSpan {
		span := nodesColumnSpan{X: x, Width: columnWidth}
		x += columnWidth + gap

		return span
	}
	out.Identity = next(identity)
	if out.Mode != nodesColumnsNarrow {
		out.Board = next(board)
	}
	out.Signal = next(signal)
	out.Power = out.Signal
	if out.Mode != nodesColumnsNarrow {
		out.Power = next(power)
	}
	out.Age = next(age)
	out.Menu = next(menu)

	return out
}
