package ui

import (
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNodeActionAllowed(t *testing.T) {
	tests := []struct {
		actions                []NodeAction
		remote, local, unknown bool
	}{
		{
			actions: []NodeAction{
				NodeActionInfo, NodeActionShare,
				NodeActionTelemetryLog, NodeActionPositionLog, NodeActionIdentityLog,
			},
			remote: true, local: true, unknown: true,
		},
		{
			actions: []NodeAction{
				NodeActionDirectMessage, NodeActionTraceroute, NodeActionFavorite, NodeActionUnfavorite,
				NodeActionRequestDeviceMetrics, NodeActionRequestPower,
				NodeActionRequestEnvironment, NodeActionRequestAirQuality,
			},
			remote: true, unknown: true,
		},
		{actions: []NodeAction{NodeActionRequestUserInfo}, remote: true},
		{actions: []NodeAction{NodeActionSettings}, local: true},
		{actions: []NodeAction{"no_such_action"}},
	}

	for _, test := range tests {
		for _, action := range test.actions {
			for locality, want := range map[nodeLocality]bool{
				nodeRemote:          test.remote,
				nodeLocal:           test.local,
				nodeLocalityUnknown: test.unknown,
			} {
				if got := nodeActionAllowed(action, locality); got != want {
					t.Errorf("%s with locality %d: %t, want %t", action, locality, got, want)
				}
			}
		}
	}
}

func TestNodeLocalityOf(t *testing.T) {
	for name, test := range map[string]struct {
		nodeID, localID string
		want            nodeLocality
	}{
		"remote":  {nodeID: "!00000002", localID: "!00000001", want: nodeRemote},
		"local":   {nodeID: " !00000001", localID: "!00000001 ", want: nodeLocal},
		"unknown": {nodeID: "!00000001", localID: " ", want: nodeLocalityUnknown},
	} {
		if got := nodeLocalityOf(test.nodeID, test.localID); got != test.want {
			t.Errorf("%s: %d, want %d", name, got, test.want)
		}
	}
}

func TestNodeActionAvailable(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!00000001"})
	localID := "!00000001"
	dep := RuntimeDependencies{Data: DataDependencies{
		NodeStore:   store,
		LocalNodeID: func() string { return localID },
	}}

	if nodeActionAvailable(dep, "!00000001", NodeActionTraceroute) {
		t.Error("our own node can be traced")
	}
	localID = "!00000002"
	if !nodeActionAvailable(dep, "!00000001", NodeActionTraceroute) {
		t.Error("the answer didn't follow the local ID")
	}
	if nodeActionAvailable(dep, "!00000003", NodeActionInfo) {
		t.Error("a node without a record has actions")
	}
	if nodeActionAvailable(RuntimeDependencies{}, "!00000001", NodeActionInfo) {
		t.Error("there are actions without a node store")
	}
}
