package ui

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
)

const nodeStoreListenerTimeout = 5 * time.Second

func newListenerTestBus() *bus.PubSubBus {
	return bus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func receiveWithin[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(nodeStoreListenerTimeout):
		t.Fatalf("timed out waiting for %s", what)

		var zero T

		return zero
	}
}

func publishNodeStoreChanged(messageBus bus.MessageBus, count int) {
	for range count {
		messageBus.Publish(bus.TopicNodeStoreChanged, domain.NodeStoreChanged{})
	}
}

func TestListenNodeStoreChangesCallsEveryListener(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()

	var calls [3]atomic.Int64
	for i := range calls {
		stop := listenNodeStoreChanges(messageBus, func() { calls[i].Add(1) })
		defer stop()
	}

	publishNodeStoreChanged(messageBus, 1)

	waitForCondition(t, func() bool {
		return calls[0].Load() == 1 && calls[1].Load() == 1 && calls[2].Load() == 1
	})
}

func TestListenNodeStoreChangesCoalescesWithoutBlockingBus(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()

	scheduled := make(chan func(), 1000)
	var calls atomic.Int64
	stop := listenNodeStoreChangesOn(messageBus, func(f func()) { scheduled <- f }, func() { calls.Add(1) })
	defer stop()

	// The UI thread is "busy": nothing runs, yet publishing past the subscriber
	// buffer must still complete.
	published := make(chan struct{})
	go func() {
		publishNodeStoreChanged(messageBus, 1000)
		close(published)
	}()
	receiveWithin(t, published, "publishing with a busy UI thread")
	first := receiveWithin(t, scheduled, "scheduled callback")
	if extra := len(scheduled); extra != 0 {
		t.Fatalf("expected one pending callback, got %d more", extra)
	}

	first()
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one call, got %d", got)
	}
}

func TestListenNodeStoreChangesKeepsChangeArrivingDuringCallback(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()

	scheduled := make(chan func(), 10)
	var rescheduled func()
	stop := listenNodeStoreChangesOn(messageBus, func(f func()) { scheduled <- f }, func() {
		publishNodeStoreChanged(messageBus, 1)
		rescheduled = receiveWithin(t, scheduled, "callback for a change made during a callback")
	})
	defer stop()

	publishNodeStoreChanged(messageBus, 1)
	receiveWithin(t, scheduled, "scheduled callback")()

	if rescheduled == nil {
		t.Fatalf("expected another callback to be scheduled")
	}
}

func TestListenNodeStoreChangesStopPreventsCallbacks(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()

	scheduled := make(chan func(), 10)
	var calls atomic.Int64
	stop := listenNodeStoreChangesOn(messageBus, func(f func()) { scheduled <- f }, func() { calls.Add(1) })

	publishNodeStoreChanged(messageBus, 1)
	queued := receiveWithin(t, scheduled, "scheduled callback")
	stop()
	stop()
	queued()

	if got := calls.Load(); got != 0 {
		t.Fatalf("expected no calls after stop, got %d", got)
	}
}

func TestListenNodeStoreChangesStopAfterBusCloseDoesNotBlock(t *testing.T) {
	messageBus := newListenerTestBus()
	stop := listenNodeStoreChanges(messageBus, func() {})
	messageBus.Close()

	stopped := make(chan struct{})
	go func() {
		stop()
		stop()
		close(stopped)
	}()
	receiveWithin(t, stopped, "stop after bus close")
}

func TestListenNodeStoreChangesNilBus(t *testing.T) {
	stop := listenNodeStoreChanges(nil, func() {})
	stop()
	stop()
}

func TestNodeStoreChangeReachesEveryScreen(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	const nodeID = "!00000001"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	messageBus := newListenerTestBus()
	store := domain.NewNodeStore()
	store.Start(ctx, messageBus)
	chatStore := domain.NewChatStore()
	chatStore.Load(
		[]domain.Chat{{Key: "dm:" + nodeID, Type: domain.ChatTypeDM, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	// Leaves the chats tab's chat store listener idle.
	<-chatStore.Changes()
	dep := RuntimeDependencies{Data: DataDependencies{
		Bus:         messageBus,
		NodeStore:   store,
		LocalNodeID: func() string { return nodeID },
	}}

	nodesTab := newNodesTabWithActions(store, messageBus, nil, NodesTabActions{})
	mapTab := newMapTab(store, messageBus, nil, meshapp.Paths{}, config.MapViewportConfig{}, config.MapDisplayConfig{}, theme.VariantDark, nil).(*mapTabWidget)
	chatsTab := newChatsTab(chatsTabOptions{
		Store:    chatStore,
		NodeName: resolveNodeDisplayName(store),
		Bus:      messageBus,
	})
	userPage, _ := newNodeUserSettingsPage(dep, nil)
	overview, stop := newNodeOverviewContent(nodeOverviewOptions{NodeStore: store, Bus: messageBus, NodeID: func() string { return nodeID }})
	defer stop()
	for _, content := range []fyne.CanvasObject{nodesTab, chatsTab, userPage, overview} {
		_ = fynetest.NewTempWindow(t, content)
	}

	messageBus.Publish(bus.TopicNodeCore, domain.NodeCoreUpdate{Core: domain.NodeCore{NodeID: nodeID, LongName: "Bravo"}})

	ui.waitFor(t, func() bool {
		return nodesTestCount(nodesTab) == "1" &&
			len(mapTab.nodes) == 1 &&
			shownChatRow(chatsTab, "Bravo") != nil &&
			hasEntryText(userPage, "Bravo") &&
			hasLabelText(overview, "Bravo")
	})
}

func TestNodeStoreChangeRefreshesSettingsPages(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	store := domain.NewNodeStore()
	dep := newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{})
	dep.Data.Bus = messageBus
	dep.Data.NodeStore = store
	lora, _ := newNodeLoRaSettingsPage(dep, nil)
	channels, _ := newNodeChannelsSettingsPage(dep, nil)
	overview := newNodeOverviewSettingsPage(dep)
	for _, content := range []fyne.CanvasObject{lora, channels, overview} {
		_ = fynetest.NewTempWindow(t, content)
	}
	// LoRa and Channels only re-evaluate their buttons on a node change, so
	// put one button in a state that the re-evaluation has to correct.
	loraReload := mustFindButtonByText(t, lora, "Reload")
	channelsReload := mustFindButtonByText(t, channels, "Reload")
	loraReload.Disable()
	channelsReload.Disable()

	store.Upsert(domain.Node{NodeID: "!00000001", LongName: "Bravo"})
	publishNodeStoreChanged(messageBus, 1)

	ui.waitFor(t, func() bool {
		return !loraReload.Disabled() && !channelsReload.Disabled() && hasLabelText(overview, "Bravo")
	})
}

func TestNodeUserSettingsPageKeepsSavedSettingsOnNodeUpdates(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!00000001", LongName: "Alpha"})
	dep := newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{})
	dep.Data.Bus = messageBus
	dep.Data.NodeStore = store
	page, open := newNodeUserSettingsPage(dep, nil)
	_ = fynetest.NewTempWindow(t, page)
	open()
	ui.waitFor(t, func() bool { return hasLabelText(page, "Reloaded user settings from device.") })
	// The loaded values come from the node; put back the store's name.
	mustFindFormEntry(t, page, "Long Name").SetText("Alpha")

	ham, ok := mustFindFormItem(t, page, "Licensed amateur radio (HAM)").Widget.(*widget.Check)
	if !ok {
		t.Fatalf("expected HAM checkbox")
	}
	ham.SetChecked(true)
	fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	ui.waitFor(t, func() bool { return hasLabelText(page, "Saved user settings.") })

	// Publishing past the subscriber buffer returns only after the page has
	// taken events off it, so its callback is queued.
	store.Upsert(domain.Node{NodeID: "!00000002", LongName: "Other"})
	publishNodeStoreChanged(messageBus, 200)
	ui.run()
	if !ham.Checked || !hasLabelText(page, "Saved user settings.") {
		t.Fatalf("expected another node's update to leave the saved form alone")
	}

	store.Upsert(domain.Node{NodeID: "!00000001", LongName: "Bravo"})
	publishNodeStoreChanged(messageBus, 1)
	ui.waitFor(t, func() bool { return hasEntryText(page, "Bravo") })
	if !ham.Checked {
		t.Fatalf("expected HAM flag to survive a local node update")
	}
}

func hasEntryText(root fyne.CanvasObject, expected string) bool {
	return walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		entry, ok := object.(*widget.Entry)

		return ok && entry.Text == expected
	})
}
