package ui

// The pure model of the route diagram: both directed paths and where their
// occurrences go. Rows run from the local node at the top to the target.

import (
	"slices"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// tracerouteUnknownSNR marks a hop without a measurement, in quarter-dB units.
const tracerouteUnknownSNR = -128

type tracerouteDirection int

const (
	tracerouteForward tracerouteDirection = iota
	tracerouteReturn
)

type tracerouteLane int

const (
	tracerouteLaneLeft tracerouteLane = iota
	tracerouteLaneCenter
	tracerouteLaneRight
)

// traceroutePath is one direction in transmission order.
type traceroutePath struct {
	// nodeIDs are normalized; an anonymous hop is empty.
	nodeIDs []string
	edges   []traceroutePathEdge
}

type traceroutePathEdge struct {
	from, to int
	snr      int32
}

type tracerouteGraphNode struct {
	id       string
	row      int
	lane     tracerouteLane
	isLocal  bool
	isTarget bool
	// forward and back are the occurrences in the two paths, or -1.
	forward, back int
}

type tracerouteGraphEdge struct {
	direction tracerouteDirection
	// from and to index tracerouteGraph.nodes.
	from, to int
	snr      int32
	// index is the position of the hop in its path.
	index int
}

type tracerouteGraph struct {
	forward, back traceroutePath
	rows          int
	nodes         []tracerouteGraphNode
	edges         []tracerouteGraphEdge
}

// tracerouteHopSNRs returns one value per hop. A list of the wrong length can't
// be attributed to hops, so all of them become unknown.
func tracerouteHopSNRs(hops int, snr []int32) []int32 {
	if len(snr) == hops {
		return snr
	}
	unknown := make([]int32, hops)
	for i := range unknown {
		unknown[i] = tracerouteUnknownSNR
	}

	return unknown
}

func buildTraceroutePath(route []string, snr []int32) traceroutePath {
	var path traceroutePath
	for _, id := range route {
		path.nodeIDs = append(path.nodeIDs, domain.NormalizeNodeID(id))
	}
	for i, value := range tracerouteHopSNRs(max(len(route)-1, 0), snr) {
		path.edges = append(path.edges, traceroutePathEdge{from: i, to: i + 1, snr: value})
	}

	return path
}

func buildTracerouteGraph(update busmsg.TracerouteUpdate, localID string) tracerouteGraph {
	localID = domain.NormalizeNodeID(localID)
	targetID := domain.NormalizeNodeID(update.TargetNodeID)
	graph := tracerouteGraph{
		forward: buildTraceroutePath(update.ForwardRoute, update.ForwardSNR),
		back:    buildTraceroutePath(update.ReturnRoute, update.ReturnSNR),
	}

	// Both views read top to bottom, so the return path is reversed.
	down := graph.forward.nodeIDs
	up := slices.Clone(graph.back.nodeIDs)
	slices.Reverse(up)

	anchors := alignTracerouteViews(down, up)
	downRows, upRows, rows := placeTracerouteRows(down, up, anchors, localID, targetID)
	graph.rows = rows

	downAt := tracerouteOccurrencesByRow(downRows, rows)
	upAt := tracerouteOccurrencesByRow(upRows, rows)
	downNodes := make([]int, len(down))
	upNodes := make([]int, len(up))
	add := func(id string, row int, lane tracerouteLane, forward, back int) int {
		graph.nodes = append(graph.nodes, tracerouteGraphNode{
			id:       id,
			row:      row,
			lane:     lane,
			isLocal:  id != "" && id == localID,
			isTarget: id != "" && id == targetID,
			forward:  forward,
			back:     back,
		})

		return len(graph.nodes) - 1
	}
	// A node may take the center unless the other direction has a card or a
	// passing connector in its row.
	lane := func(side tracerouteLane, otherRows []int, row int) tracerouteLane {
		if len(otherRows) > 0 && row >= otherRows[0] && row <= otherRows[len(otherRows)-1] {
			return side
		}

		return tracerouteLaneCenter
	}
	for row := range rows {
		d, u := downAt[row], upAt[row]
		if d >= 0 && u >= 0 && slices.Contains(anchors, tracerouteAnchor{down: d, up: u}) {
			node := add(down[d], row, tracerouteLaneCenter, d, len(up)-1-u)
			downNodes[d], upNodes[u] = node, node

			continue
		}
		if d >= 0 {
			downNodes[d] = add(down[d], row, lane(tracerouteLaneLeft, upRows, row), d, -1)
		}
		if u >= 0 {
			upNodes[u] = add(up[u], row, lane(tracerouteLaneRight, downRows, row), -1, len(up)-1-u)
		}
	}

	for i, edge := range graph.forward.edges {
		graph.edges = append(graph.edges, tracerouteGraphEdge{
			direction: tracerouteForward,
			from:      downNodes[edge.from],
			to:        downNodes[edge.to],
			snr:       edge.snr,
			index:     i,
		})
	}
	for i, edge := range graph.back.edges {
		graph.edges = append(graph.edges, tracerouteGraphEdge{
			direction: tracerouteReturn,
			from:      upNodes[len(up)-1-edge.from],
			to:        upNodes[len(up)-1-edge.to],
			snr:       edge.snr,
			index:     i,
		})
	}

	return graph
}

// tracerouteAnchor is a pair of occurrences drawn as one shared node.
type tracerouteAnchor struct {
	down, up int
}

// alignTracerouteViews pins matching first and last IDs and takes the longest
// common subsequence of the rest. Anonymous hops never match. The anchors are
// increasing on both sides.
func alignTracerouteViews(down, up []string) []tracerouteAnchor {
	same := func(d, u int) bool { return down[d] != "" && down[d] == up[u] }
	var anchors, last []tracerouteAnchor
	downFrom, upFrom, downTo, upTo := 0, 0, len(down), len(up)
	if downFrom < downTo && upFrom < upTo && same(downFrom, upFrom) {
		anchors = append(anchors, tracerouteAnchor{down: downFrom, up: upFrom})
		downFrom++
		upFrom++
	}
	if downFrom < downTo && upFrom < upTo && same(downTo-1, upTo-1) {
		downTo--
		upTo--
		last = append(last, tracerouteAnchor{down: downTo, up: upTo})
	}

	// length[d][u] is the longest common subsequence of down[d:downTo] and up[u:upTo].
	length := make([][]int, len(down)+1)
	for i := range length {
		length[i] = make([]int, len(up)+1)
	}
	for d := downTo - 1; d >= downFrom; d-- {
		for u := upTo - 1; u >= upFrom; u-- {
			if same(d, u) {
				length[d][u] = length[d+1][u+1] + 1
			} else {
				length[d][u] = max(length[d+1][u], length[d][u+1])
			}
		}
	}
	for d, u := downFrom, upFrom; d < downTo && u < upTo; {
		switch {
		case same(d, u):
			anchors = append(anchors, tracerouteAnchor{down: d, up: u})
			d++
			u++
		case length[d+1][u] >= length[d][u+1]:
			d++
		default:
			u++
		}
	}

	return append(anchors, last...)
}

// placeTracerouteRows gives every occurrence a row. Each stretch between shared
// nodes is as tall as its longer branch. An unmatched local node at the very top,
// or target at the very bottom, gets a row of its own.
func placeTracerouteRows(
	down, up []string,
	anchors []tracerouteAnchor,
	localID, targetID string,
) (downRows, upRows []int, rows int) {
	downRows = make([]int, len(down))
	upRows = make([]int, len(up))
	downFrom, upFrom := 0, 0
	for segment := range len(anchors) + 1 {
		openAbove, openBelow := segment == 0, segment == len(anchors)
		downTo, upTo := len(down), len(up)
		if !openBelow {
			downTo, upTo = anchors[segment].down, anchors[segment].up
		}

		// Equal IDs at the top are always matched, so only one side can claim it;
		// the same holds at the bottom.
		if openAbove {
			claimed := false
			if localID != "" && downFrom < downTo && down[downFrom] == localID {
				downRows[downFrom] = rows
				downFrom++
				claimed = true
			}
			if localID != "" && upFrom < upTo && up[upFrom] == localID {
				upRows[upFrom] = rows
				upFrom++
				claimed = true
			}
			if claimed {
				rows++
			}
		}
		downLast := openBelow && targetID != "" && downFrom < downTo && down[downTo-1] == targetID
		upLast := openBelow && targetID != "" && upFrom < upTo && up[upTo-1] == targetID
		if downLast {
			downTo--
		}
		if upLast {
			upTo--
		}

		height := max(downTo-downFrom, upTo-upFrom)
		place := func(branch []int) {
			offset := (height - len(branch)) / 2
			// A stretch open at one end hangs from its shared node.
			switch {
			case openAbove && !openBelow:
				offset = height - len(branch)
			case openBelow && !openAbove:
				offset = 0
			}
			for i := range branch {
				branch[i] = rows + offset + i
			}
		}
		place(downRows[downFrom:downTo])
		place(upRows[upFrom:upTo])
		rows += height

		if downLast {
			downRows[downTo] = rows
		}
		if upLast {
			upRows[upTo] = rows
		}
		if downLast || upLast {
			rows++
		}

		if !openBelow {
			anchor := anchors[segment]
			downRows[anchor.down], upRows[anchor.up] = rows, rows
			rows++
			downFrom, upFrom = anchor.down+1, anchor.up+1
		}
	}

	return downRows, upRows, rows
}

// tracerouteOccurrencesByRow returns the occurrence in each row, or -1.
func tracerouteOccurrencesByRow(occurrenceRows []int, rows int) []int {
	byRow := make([]int, rows)
	for i := range byRow {
		byRow[i] = -1
	}
	for occurrence, row := range occurrenceRows {
		byRow[row] = occurrence
	}

	return byRow
}
