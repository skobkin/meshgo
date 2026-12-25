package ui

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func (g tracerouteGraph) rowSpan(edge tracerouteGraphEdge) (top, bottom int) {
	from, to := g.nodes[edge.from].row, g.nodes[edge.to].row

	return min(from, to), max(from, to)
}

// tracerouteTestLayout draws one string per row: "X" is a centered node, "X|" a
// node in the left lane, "|Y" one in the right lane and "?" an anonymous hop.
func tracerouteTestLayout(graph tracerouteGraph) []string {
	rows := make([][3]string, graph.rows)
	for _, node := range graph.nodes {
		id := node.id
		if id == "" {
			id = "?"
		}
		rows[node.row][node.lane] += id
	}

	layout := make([]string, 0, len(rows))
	for _, row := range rows {
		left, center, right := row[tracerouteLaneLeft], row[tracerouteLaneCenter], row[tracerouteLaneRight]
		if left == "" && right == "" {
			layout = append(layout, center)

			continue
		}
		layout = append(layout, left+center+"|"+right)
	}

	return layout
}

// checkTracerouteGraph verifies what must hold for any pair of routes.
func checkTracerouteGraph(t *testing.T, update busmsg.TracerouteUpdate, graph tracerouteGraph) {
	t.Helper()

	routes := map[tracerouteDirection][]string{
		tracerouteForward: update.ForwardRoute,
		tracerouteReturn:  update.ReturnRoute,
	}
	snrs := map[tracerouteDirection][]int32{
		tracerouteForward: update.ForwardSNR,
		tracerouteReturn:  update.ReturnSNR,
	}
	paths := map[tracerouteDirection]traceroutePath{
		tracerouteForward: graph.forward,
		tracerouteReturn:  graph.back,
	}
	for direction, route := range routes {
		var want []string
		for _, id := range route {
			want = append(want, domain.NormalizeNodeID(id))
		}
		wantSNR := make([]int32, max(len(route)-1, 0))
		for i := range wantSNR {
			wantSNR[i] = tracerouteUnknownSNR
			if len(snrs[direction]) == len(wantSNR) {
				wantSNR[i] = snrs[direction][i]
			}
		}

		if !slices.Equal(paths[direction].nodeIDs, want) {
			t.Fatalf("direction %d: path %q, want %q", direction, paths[direction].nodeIDs, want)
		}
		for i, edge := range paths[direction].edges {
			if edge.from != i || edge.to != i+1 || edge.snr != wantSNR[i] {
				t.Fatalf("direction %d: unexpected path edge %d: %+v", direction, i, edge)
			}
		}

		// Every occurrence is on exactly one node.
		occurrences := make([]int, len(route))
		for _, node := range graph.nodes {
			occurrence := node.forward
			if direction == tracerouteReturn {
				occurrence = node.back
			}
			if occurrence < 0 {
				continue
			}
			occurrences[occurrence]++
			if node.id != want[occurrence] {
				t.Fatalf("direction %d: occurrence %d is %q, placed as %q", direction, occurrence, want[occurrence], node.id)
			}
		}
		for i, count := range occurrences {
			if count != 1 {
				t.Fatalf("direction %d: occurrence %d placed %d times", direction, i, count)
			}
		}

		var walked []string
		var walkedSNR []int32
		previous := -1
		for _, edge := range graph.edges {
			if edge.direction != direction {
				continue
			}
			if edge.index != len(walkedSNR) || (previous >= 0 && edge.from != previous) {
				t.Fatalf("direction %d: edges do not form a chain: %+v", direction, edge)
			}
			if previous < 0 {
				walked = append(walked, graph.nodes[edge.from].id)
			}
			walked = append(walked, graph.nodes[edge.to].id)
			walkedSNR = append(walkedSNR, edge.snr)
			previous = edge.to

			down := graph.nodes[edge.to].row > graph.nodes[edge.from].row
			if down != (direction == tracerouteForward) || graph.nodes[edge.to].row == graph.nodes[edge.from].row {
				t.Fatalf("direction %d: edge runs the wrong way: %+v", direction, edge)
			}
		}
		if len(want) > 1 && !slices.Equal(walked, want) {
			t.Fatalf("direction %d: walking the edges gives %q, want %q", direction, walked, want)
		}
		if !slices.Equal(walkedSNR, wantSNR) {
			t.Fatalf("direction %d: edge SNRs %v, want %v", direction, walkedSNR, wantSNR)
		}
	}

	perRow := make([][]tracerouteGraphNode, graph.rows)
	for _, node := range graph.nodes {
		perRow[node.row] = append(perRow[node.row], node)
		shared := node.forward >= 0 && node.back >= 0
		switch {
		case shared && (node.lane != tracerouteLaneCenter || node.id == ""):
			t.Fatalf("shared node must be centered and identified: %+v", node)
		case !shared && node.forward >= 0 && node.lane == tracerouteLaneRight,
			!shared && node.back >= 0 && node.lane == tracerouteLaneLeft:
			t.Fatalf("node in the other direction's lane: %+v", node)
		}
	}
	for row, nodes := range perRow {
		switch {
		case len(nodes) == 0:
			t.Fatalf("row %d is empty", row)
		case len(nodes) == 2 && (nodes[0].lane == nodes[1].lane ||
			nodes[0].lane == tracerouteLaneCenter || nodes[1].lane == tracerouteLaneCenter):
			t.Fatalf("row %d: cards overlap: %+v", row, nodes)
		case len(nodes) > 2:
			t.Fatalf("row %d: too many cards: %+v", row, nodes)
		}
	}

	// An edge that skips rows runs down its own lane, so neither that lane nor
	// the center may hold a card there.
	for _, edge := range graph.edges {
		own := tracerouteLaneLeft
		if edge.direction == tracerouteReturn {
			own = tracerouteLaneRight
		}
		top, bottom := graph.rowSpan(edge)
		for row := top + 1; row < bottom; row++ {
			for _, node := range perRow[row] {
				if node.lane == own || node.lane == tracerouteLaneCenter {
					t.Fatalf("edge %+v runs through %+v", edge, node)
				}
			}
		}
	}
}

func tracerouteTestUpdate(forward, back string) busmsg.TracerouteUpdate {
	return busmsg.TracerouteUpdate{
		TargetNodeID: "T",
		ForwardRoute: strings.Fields(forward),
		ReturnRoute:  strings.Fields(back),
	}
}

func buildCheckedTracerouteGraph(t *testing.T, update busmsg.TracerouteUpdate, localID string) tracerouteGraph {
	t.Helper()
	graph := buildTracerouteGraph(update, localID)
	checkTracerouteGraph(t, update, graph)

	return graph
}

func TestBuildTracerouteGraph_Fixtures(t *testing.T) {
	const (
		local    = tracerouteFixtureLocalID
		target   = tracerouteFixtureTargetID
		knkr     = tracerouteFixtureKnkrID
		asol     = tracerouteFixtureAsolID
		unstored = tracerouteFixtureUnstoredID
	)
	fork := []string{local, knkr, unstored + "|" + asol, target}
	line := []string{local, knkr, unstored, target}
	want := map[string][]string{
		"01-asymmetric":      fork,
		"02-unequal":         {local, knkr, unstored + "|", target},
		"03-symmetric":       {local, knkr, asol, target},
		"04-direct":          {local, target},
		"05-waiting":         {},
		"06-partial-timeout": line,
		"07-missing-data":    fork,
	}

	for _, fixture := range tracerouteFixtures() {
		t.Run(fixture.name, func(t *testing.T) {
			graph := buildCheckedTracerouteGraph(t, fixture.update, local)
			if got := tracerouteTestLayout(graph); !slices.Equal(got, want[fixture.name]) {
				t.Fatalf("layout %q, want %q", got, want[fixture.name])
			}
			for _, node := range graph.nodes {
				if node.isLocal != (node.id == local) || node.isTarget != (node.id == target) {
					t.Fatalf("unexpected endpoint flags: %+v", node)
				}
			}
		})
	}
}

func TestBuildTracerouteGraph_Layout(t *testing.T) {
	// Routes are in transmission order, so the return one reads bottom to top.
	tests := []struct {
		name    string
		forward string
		back    string
		want    []string
	}{
		{name: "empty"},
		{name: "single node", forward: "L", want: []string{"L"}},
		{name: "single node on both sides", forward: "L", back: "L", want: []string{"L"}},
		{name: "single node matches only the first occurrence", forward: "A", back: "A B A", want: []string{"A", "B", "A"}},
		{name: "single node matches the far end", forward: "A", back: "A B", want: []string{"B", "A"}},
		{name: "multiple splits", forward: "L A M B T", back: "T D M C L", want: []string{"L", "A|C", "M", "B|D", "T"}},
		{name: "unequal branches centered", forward: "L A B C T", back: "T D L", want: []string{"L", "A|", "B|D", "C|", "T"}},
		{name: "repeated id", forward: "L A B A T", back: "T A L", want: []string{"L", "A", "B|", "A|", "T"}},
		{name: "repeated target keeps the last one shared", forward: "L A T", back: "T C T B L", want: []string{"L", "|B", "A|T", "|C", "T"}},
		{name: "conflicting order", forward: "L A B T", back: "T A B L", want: []string{"L", "A|", "B", "|A", "T"}},
		{name: "no shared nodes", forward: "A B C", back: "E D", want: []string{"A|D", "B|E", "C"}},
		{name: "anonymous hops never match", forward: "L !ffffffff unknown T", back: "T !ffffffff L", want: []string{"L", "?|?", "?|", "T"}},
		{name: "return is a suffix", forward: "L A B T", back: "T B", want: []string{"L", "A", "B", "T"}},
		{name: "return is a prefix", forward: "L A B T", back: "A L", want: []string{"L", "A", "B", "T"}},
		{name: "open segment packs against the shared node below", forward: "A B C S", back: "S D", want: []string{"A", "B", "C|D", "S"}},
		{name: "open segment packs against the shared node above", forward: "S A B C", back: "D S", want: []string{"S", "A|D", "B", "C"}},

		// Endpoints missing from one direction stay centered and outermost.
		{name: "return without endpoints", forward: "L T", back: "P", want: []string{"L", "|P", "T"}},
		{name: "return without local", forward: "L X T", back: "Y X", want: []string{"L", "X", "|Y", "T"}},
		{name: "return without both endpoints", forward: "L X T", back: "Z Y X", want: []string{"L", "X", "|Y", "|Z", "T"}},
		{name: "longer return between endpoints", forward: "L T", back: "R Q P", want: []string{"L", "|P", "|Q", "|R", "T"}},
		{name: "outbound without endpoints", forward: "P", back: "T L", want: []string{"L", "P|", "T"}},
		{name: "endpoints split between directions", forward: "L A", back: "T B", want: []string{"L", "A|B", "T"}},
		{name: "crossed endpoints", forward: "L T", back: "L T", want: []string{"L", "T", "L"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			graph := buildCheckedTracerouteGraph(t, tracerouteTestUpdate(tc.forward, tc.back), "L")
			if got := tracerouteTestLayout(graph); !slices.Equal(got, tc.want) {
				t.Fatalf("layout %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildTracerouteGraph_UnknownLocalNode(t *testing.T) {
	graph := buildCheckedTracerouteGraph(t, tracerouteTestUpdate("L !ffffffff T", "P"), "")

	for _, node := range graph.nodes {
		if node.isLocal {
			t.Fatalf("expected no local node: %+v", node)
		}
	}
	// Without a local ID the first node is not held at the top.
	if got, want := tracerouteTestLayout(graph), []string{"L|P", "?", "T"}; !slices.Equal(got, want) {
		t.Fatalf("layout %q, want %q", got, want)
	}
}

func TestBuildTracerouteGraph_UnknownTargetNode(t *testing.T) {
	update := tracerouteTestUpdate("L !ffffffff T", "P")
	update.TargetNodeID = ""
	graph := buildCheckedTracerouteGraph(t, update, "L")

	for _, node := range graph.nodes {
		if node.isTarget {
			t.Fatalf("expected no target node: %+v", node)
		}
	}
}

// Only a node that is both local and target can claim two outermost rows; the
// top one wins.
func TestBuildTracerouteGraph_LocalIsTarget(t *testing.T) {
	graph := buildCheckedTracerouteGraph(t, tracerouteTestUpdate("T", "B"), "T")

	if got, want := tracerouteTestLayout(graph), []string{"T", "B"}; !slices.Equal(got, want) {
		t.Fatalf("layout %q, want %q", got, want)
	}
}

func TestBuildTracerouteGraph_SNR(t *testing.T) {
	update := tracerouteTestUpdate("L A T", "T A L")
	update.ForwardSNR = []int32{-43}
	update.ReturnSNR = []int32{4, -128}
	graph := buildCheckedTracerouteGraph(t, update, "L")

	var got []int32
	for _, edge := range graph.edges {
		got = append(got, edge.snr)
	}
	if want := []int32{-128, -128, 4, -128}; !slices.Equal(got, want) {
		t.Fatalf("SNRs %v, want %v", got, want)
	}
}

func TestBuildTracerouteGraph_DoesNotMutateAndRepeats(t *testing.T) {
	update := tracerouteTestUpdate("L !ffffffff A T", "T B A L")
	update.ForwardSNR = []int32{1, 2, 3}
	update.ReturnSNR = []int32{4}
	want := fmt.Sprintf("%q %v %q %v", update.ForwardRoute, update.ForwardSNR, update.ReturnRoute, update.ReturnSNR)

	first := fmt.Sprintf("%+v", buildTracerouteGraph(update, "L"))
	for range 10 {
		if got := fmt.Sprintf("%+v", buildTracerouteGraph(update, "L")); got != first {
			t.Fatalf("output differs between runs:\n%s\n%s", first, got)
		}
	}
	if got := fmt.Sprintf("%q %v %q %v", update.ForwardRoute, update.ForwardSNR, update.ReturnRoute, update.ReturnSNR); got != want {
		t.Fatalf("update mutated: %s, want %s", got, want)
	}
}

func TestBuildTracerouteGraph_RandomRoutes(t *testing.T) {
	random := rand.New(rand.NewPCG(161, 1)) //nolint:gosec // seeded on purpose, to repeat the cases
	alphabet := []string{"L", "T", "A", "B", "C", "!ffffffff"}
	route := func(letters int) []string {
		ids := make([]string, random.IntN(8))
		for i := range ids {
			ids[i] = alphabet[random.IntN(letters)]
		}
		// Usually start and end like a real route.
		if len(ids) > 1 && random.IntN(2) == 0 {
			ids[0], ids[len(ids)-1] = "L", "T"
		}

		return ids
	}

	for i := range 5000 {
		letters := 2 + i%(len(alphabet)-1)
		update := busmsg.TracerouteUpdate{
			TargetNodeID: "T",
			ForwardRoute: route(letters),
			ReturnRoute:  route(letters),
		}
		if i%2 == 0 {
			slices.Reverse(update.ReturnRoute)
		}
		localID := []string{"L", "", "T"}[i%3]
		t.Run(fmt.Sprintf("%q %q local %q", update.ForwardRoute, update.ReturnRoute, localID), func(t *testing.T) {
			buildCheckedTracerouteGraph(t, update, localID)
		})
	}
}
