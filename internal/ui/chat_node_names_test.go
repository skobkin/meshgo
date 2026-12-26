package ui

import (
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestChatsTabRedrawsOnlyWhenADisplayedNameChanges(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	const (
		peerID    = "!00000001"
		relayID   = "!00000002"
		reactorID = "!00000003"
		chatKey   = "dm:" + peerID
	)
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{NodeID: peerID, LongName: "Alpha"})
	nodeStore.Upsert(domain.Node{NodeID: relayID, LongName: "Relay"})
	nodeStore.Upsert(domain.Node{NodeID: reactorID, LongName: "Carol"})
	chatStore := domain.NewChatStore()
	chatStore.Load(
		[]domain.Chat{{Key: chatKey, Type: domain.ChatTypeDM, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{chatKey: {
			{
				ChatKey: chatKey, DeviceMessageID: "1", Direction: domain.MessageDirectionIn, Body: "hello", At: time.Now(),
				MetaJSON: `{"from":"` + peerID + `","hops":2,"relay_node":2}`,
			},
			{
				ChatKey: chatKey, DeviceMessageID: "2", ReplyToDeviceMessageID: "1", Emoji: 1,
				Direction: domain.MessageDirectionIn, Body: "+", At: time.Now(),
				MetaJSON: `{"from":"` + reactorID + `"}`,
			},
		}},
	)
	<-chatStore.Changes()
	tab := newChatsTab(chatsTabOptions{
		Store:       chatStore,
		NodeName:    resolveNodeDisplayName(nodeStore),
		RelayNames:  resolveRelayNodeDisplayNames(nodeStore),
		Bus:         messageBus,
		SelectedKey: chatKey,
	})
	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(900, 600))
	ui.run()

	root, ok := tab.(*fyne.Container)
	if !ok {
		t.Fatalf("expected chats tab container")
	}
	tooltips := root.Objects[1]
	// Publishing past the subscriber buffer returns only after the tab has taken
	// events off it, so its callback is queued.
	nodesChanged := func() {
		publishNodeStoreChanged(messageBus, 200)
		ui.run()
	}

	if !showTooltipContaining(tab, tooltips, "Received from: Relay") {
		t.Fatalf("expected hop tooltip")
	}
	var titles []*widget.Label
	for _, object := range fynetest.LaidOutObjects(tab) {
		if label, ok := object.(*widget.Label); ok && label.Text == "Alpha" {
			label.SetText("untouched")
			titles = append(titles, label)
		}
	}
	if len(titles) < 2 {
		t.Fatalf("expected chat title and chat list row, got %d labels", len(titles))
	}

	battery := uint32(50)
	latitude, longitude := 1.0, 2.0
	nodeStore.Upsert(domain.Node{NodeID: "!00000004", LongName: "Stranger", BatteryLevel: &battery})
	nodeStore.Upsert(domain.Node{NodeID: peerID, Latitude: &latitude, Longitude: &longitude})
	nodesChanged()
	if !strings.Contains(tooltipText(tooltips), "Received from: Relay") {
		t.Fatalf("expected tooltip to survive an unrelated node update")
	}
	for _, label := range titles {
		if label.Text != "untouched" {
			t.Fatalf("expected lists to be left alone, label became %q", label.Text)
		}
	}

	nodeStore.Upsert(domain.Node{NodeID: peerID, LongName: "Bravo"})
	nodesChanged()
	// The list may swap row widgets on redraw, so read the current ones.
	renamed := 0
	for _, object := range fynetest.LaidOutObjects(tab) {
		if label, ok := object.(*widget.Label); ok && label.Text == "Bravo" {
			renamed++
		}
	}
	if renamed != 2 {
		t.Fatalf("expected renamed chat title and chat list row, got %d", renamed)
	}
	if !hasLabelText(tab, "Bravo: hello") {
		t.Fatalf("expected renamed preview")
	}

	nodeStore.Upsert(domain.Node{NodeID: relayID, LongName: "Repeater"})
	nodesChanged()
	if !showTooltipContaining(tab, tooltips, "Received from: Repeater") {
		t.Fatalf("expected renamed relay in hop tooltip")
	}

	nodeStore.Upsert(domain.Node{NodeID: reactorID, LongName: "Dave"})
	nodesChanged()
	if !showTooltipContaining(tab, tooltips, "Dave") {
		t.Fatalf("expected renamed reaction sender")
	}
}

func TestChatNodeNamesChanged(t *testing.T) {
	const peerID = "!00000001"
	tests := []struct {
		name  string
		apply func(store *domain.NodeStore, localID *string, names *chatNodeNames)
		want  bool
	}{
		{
			name: "no change",
			apply: func(store *domain.NodeStore, _ *string, names *chatNodeNames) {
				store.Upsert(domain.Node{NodeID: "!00000009", LongName: "Stranger"})
				names.nameByID(peerID)
				names.relayNameByLastByte(2)
			},
		},
		{
			name: "node renamed",
			apply: func(store *domain.NodeStore, _ *string, _ *chatNodeNames) {
				store.Upsert(domain.Node{NodeID: peerID, LongName: "Bravo"})
			},
			want: true,
		},
		{
			name: "relay renamed",
			apply: func(store *domain.NodeStore, _ *string, _ *chatNodeNames) {
				store.Upsert(domain.Node{NodeID: "!00000002", LongName: "Repeater"})
			},
			want: true,
		},
		{
			name: "relay became ambiguous",
			apply: func(store *domain.NodeStore, _ *string, _ *chatNodeNames) {
				store.Upsert(domain.Node{NodeID: "!00000102", LongName: "Twin"})
			},
			want: true,
		},
		{
			name: "local node changed",
			apply: func(_ *domain.NodeStore, localID *string, _ *chatNodeNames) {
				*localID = "!00000008"
			},
			want: true,
		},
		{
			name: "node name drawn and then changed back",
			apply: func(store *domain.NodeStore, _ *string, names *chatNodeNames) {
				store.Upsert(domain.Node{NodeID: peerID, LongName: "Bravo"})
				names.nameByID(peerID)
				store.Upsert(domain.Node{NodeID: peerID, LongName: "Alpha"})
			},
			want: true,
		},
		{
			name: "relay name drawn and then changed back",
			apply: func(store *domain.NodeStore, _ *string, names *chatNodeNames) {
				store.Upsert(domain.Node{NodeID: "!00000002", LongName: "Repeater"})
				names.relayNameByLastByte(2)
				store.Upsert(domain.Node{NodeID: "!00000002", LongName: "Relay"})
			},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := domain.NewNodeStore()
			store.Upsert(domain.Node{NodeID: peerID, LongName: "Alpha"})
			store.Upsert(domain.Node{NodeID: "!00000002", LongName: "Relay"})
			localID := "!00000007"
			names := newChatNodeNames(
				resolveNodeDisplayName(store), resolveRelayNodeDisplayNames(store), func() string { return localID },
			)
			names.nameByID(peerID)
			names.relayNameByLastByte(2)
			if names.changed() {
				t.Fatalf("expected no change right after the names were read")
			}

			tc.apply(store, &localID, names)

			if got := names.changed(); got != tc.want {
				t.Fatalf("changed() = %v, want %v", got, tc.want)
			}
			if names.changed() {
				t.Fatalf("expected a change to be reported once")
			}
		})
	}
}

// showTooltipContaining hovers the tab's tooltip widgets until one shows text.
func showTooltipContaining(tab, layer fyne.CanvasObject, text string) bool {
	for _, object := range fynetest.LaidOutObjects(tab) {
		hoverable, ok := object.(*widgets.TooltipWidget)
		if !ok || !hoverable.Visible() {
			continue
		}
		hoverable.MouseIn(nil)
		if strings.Contains(tooltipText(layer), text) {
			return true
		}
	}

	return false
}

func tooltipText(layer fyne.CanvasObject) string {
	var text strings.Builder
	for _, object := range fynetest.LaidOutObjects(layer) {
		switch shown := object.(type) {
		case *widget.Label:
			text.WriteString(shown.Text)
		case *widget.RichText:
			text.WriteString(shown.String())
		}
	}

	return text.String()
}
