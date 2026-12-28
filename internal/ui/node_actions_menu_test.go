package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestNewNodeContextMenu(t *testing.T) {
	node := domain.Node{NodeID: "!0000002a", LongName: "Alpha", ShortName: "ALPH"}
	remoteLabels := []string{"Direct message", "Share", "Favorite", "Traceroute", "Node info"}
	remoteActions := []NodeAction{
		NodeActionDirectMessage, NodeActionShare, NodeActionFavorite, NodeActionTraceroute, NodeActionInfo,
	}

	tests := []struct {
		name     string
		localID  string
		favorite bool
		labels   []string
		actions  []NodeAction
	}{
		{name: "remote", localID: "!00000001", labels: remoteLabels, actions: remoteActions},
		{name: "local ID unknown", labels: remoteLabels, actions: remoteActions},
		{
			name:     "favorite remote",
			localID:  "!00000001",
			favorite: true,
			labels:   []string{"Direct message", "Share", "Unfavorite", "Traceroute", "Node info"},
			actions: []NodeAction{
				NodeActionDirectMessage, NodeActionShare, NodeActionUnfavorite, NodeActionTraceroute, NodeActionInfo,
			},
		},
		{
			name:    "local",
			localID: "!0000002a",
			labels:  []string{"Node info", "Node settings", "Share"},
			actions: []NodeAction{NodeActionInfo, NodeActionSettings, NodeActionShare},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			node := node
			node.IsFavorite = &test.favorite
			var actions []NodeAction
			menu := newNodeContextMenu(node, test.localID, false, func(nodeID string, action NodeAction) {
				if nodeID != node.NodeID {
					t.Errorf("action on %q", nodeID)
				}
				actions = append(actions, action)
			})
			var labels []string
			for _, item := range menu.Items {
				labels = append(labels, item.Label)
				item.Action()
			}
			if !slices.Equal(labels, test.labels) {
				t.Errorf("items %v, want %v", labels, test.labels)
			}
			if !slices.Equal(actions, test.actions) {
				t.Errorf("actions %v, want %v", actions, test.actions)
			}
		})
	}
}

func TestNodeFavoriteAction(t *testing.T) {
	if got := nodeFavoriteAction(domain.Node{}); got != NodeActionFavorite {
		t.Fatalf("unexpected default favorite action: %q", got)
	}
	isFavorite := true
	if got := nodeFavoriteAction(domain.Node{IsFavorite: &isFavorite}); got != NodeActionUnfavorite {
		t.Fatalf("unexpected action for marked node: %q", got)
	}
}

func TestShowNodeContextMenu_FavoriteKeepsItsLabelsMeaning(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	const peerID = "!0000002a"

	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	window.Resize(fyne.NewSize(600, 400))
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: peerID})
	spy := &nodeFavoriteActionSpy{}
	dep := RuntimeDependencies{
		Data:    DataDependencies{NodeStore: store},
		Actions: ActionDependencies{NodeFavorite: spy},
	}

	showNodeContextMenu(window, dep, nodeNavigation{}, peerID, fyne.NewPos(10, 10))
	isFavorite := true
	store.Upsert(domain.Node{NodeID: peerID, IsFavorite: &isFavorite})
	nodeMenuTestTap(t, window, "Favorite")

	waitForCondition(t, func() bool {
		calls, _, _ := spy.snapshot()

		return calls == 1
	})
	if _, _, favorite := spy.snapshot(); !favorite {
		t.Error(`"Favorite" removed the mark`)
	}
}

// nodeMenuTestTap activates an item of the node menu on top.
func nodeMenuTestTap(t *testing.T, window fyne.Window, label string) {
	t.Helper()
	// The menu item is the innermost tappable with its label.
	var found fyne.Tappable
	walkRenderedObjects(window.Canvas().Overlays().Top(), func(object fyne.CanvasObject) {
		if item, ok := object.(fyne.Tappable); ok && slices.Contains(renderedTexts(object), label) {
			found = item
		}
	})
	if found == nil {
		t.Fatalf("the node menu has no %q item", label)
	}
	found.Tapped(&fyne.PointEvent{})
}

func TestShowNodeContextMenu_RechecksBeforeActing(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	const peerID = "!0000002a"

	for name, test := range map[string]struct {
		change func(localID *string, store *domain.NodeStore)
		item   string
	}{
		"chat with what became our node": {
			change: func(localID *string, _ *domain.NodeStore) { *localID = peerID },
			item:   "Direct message",
		},
		"record gone": {
			change: func(_ *string, store *domain.NodeStore) { store.Reset() },
			item:   "Direct message",
		},
		"info of a gone record": {
			change: func(_ *string, store *domain.NodeStore) { store.Reset() },
			item:   "Node info",
		},
	} {
		t.Run(name, func(t *testing.T) {
			window := fynetest.NewTempWindow(t, widget.NewLabel(""))
			window.Resize(fyne.NewSize(600, 400))
			store := domain.NewNodeStore()
			store.Upsert(domain.Node{NodeID: peerID})
			chats := domain.NewChatStore()
			localID := "!00000001"
			dep := RuntimeDependencies{Data: DataDependencies{
				NodeStore:   store,
				ChatStore:   chats,
				LocalNodeID: func() string { return localID },
			}}
			opened := 0
			nav := nodeNavigation{openDMChat: func(string) { opened++ }}

			showNodeContextMenu(window, dep, nav, peerID, fyne.NewPos(10, 10))
			test.change(&localID, store)
			nodeMenuTestTap(t, window, test.item)

			if opened != 0 {
				t.Errorf("opened %d chats", opened)
			}
			if _, ok := chats.ChatByKey(domain.ChatKeyForDM(peerID)); ok {
				t.Error("a chat was created")
			}
			if got := len(window.Canvas().Overlays().List()); got != 0 {
				t.Errorf("%d overlays open", got)
			}
		})
	}
}
