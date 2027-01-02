package ui

import (
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNodeNameWithIDInTexts(t *testing.T) {
	const id = "!abcd1234"
	yes := true
	tests := []struct {
		name string
		node domain.Node
		want string
	}{
		{name: "short and long", node: domain.Node{ShortName: "ABCD", LongName: "Alpha"}, want: "[ABCD] Alpha (!abcd1234)"},
		{name: "long only", node: domain.Node{LongName: "Alpha"}, want: "Alpha (!abcd1234)"},
		{name: "short only", node: domain.Node{ShortName: "ABCD"}, want: "[ABCD] (!abcd1234)"},
		{name: "unnamed", want: id},
		{name: "unnamed unmessageable", node: domain.Node{IsUnmessageable: &yes}, want: "!abcd1234 {INFRA}"},
		{name: "named unmessageable", node: domain.Node{LongName: "Alpha", IsUnmessageable: &yes}, want: "Alpha {INFRA} (!abcd1234)"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := tc.node
			node.NodeID = id
			store := domain.NewNodeStore()
			store.Upsert(node)

			if got := nodeNameWithID(node); got != tc.want {
				t.Errorf("map tooltip: got %q want %q", got, tc.want)
			}
			if got := tracerouteNodeDisplay(id, store); got != tc.want {
				t.Errorf("traceroute report: got %q want %q", got, tc.want)
			}
		})
	}
}
