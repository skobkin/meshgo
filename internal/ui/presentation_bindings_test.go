package ui

import (
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

func TestPresentationCallbackGateDropsQueuedCallbackAfterStop(t *testing.T) {
	var queued func()
	gate := newPresentationCallbackGate(func(callback func()) {
		queued = callback
	})

	var calls atomic.Int64
	gate.Do(func() {
		calls.Add(1)
	})
	if queued == nil {
		t.Fatal("expected callback to be queued")
	}

	gate.Stop()
	queued()

	if calls.Load() != 0 {
		t.Fatalf("expected stopped gate to drop queued callback, got %d calls", calls.Load())
	}
}

func TestPresentationCallbackGateDoesNotQueueAfterStop(t *testing.T) {
	var queuedCalls atomic.Int64
	gate := newPresentationCallbackGate(func(func()) {
		queuedCalls.Add(1)
	})

	gate.Stop()
	gate.Do(func() {})

	if queuedCalls.Load() != 0 {
		t.Fatalf("expected stopped gate not to queue callbacks, got %d", queuedCalls.Load())
	}
}

func TestPresentationCallbackGateStopWaitsForExecutingCallback(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	gate := newPresentationCallbackGate(func(callback func()) {
		go callback()
	})

	gate.Do(func() {
		close(started)
		<-release
	})
	<-started

	stopped := make(chan struct{})
	go func() {
		gate.Stop()
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Fatal("expected stop to wait for the executing callback")
	case <-time.After(25 * time.Millisecond):
	}

	close(release)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stop after callback completed")
	}
}

func TestPresentationCallbackGateSchedulerPanicDoesNotBlockStop(t *testing.T) {
	gate := newPresentationCallbackGate(func(func()) {
		panic("schedule failed")
	})

	func() {
		defer func() {
			if recovered := recover(); recovered == nil {
				t.Fatal("expected scheduler panic")
			}
		}()
		gate.Do(func() {})
	}()

	stopped := make(chan struct{})
	go func() {
		gate.Stop()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stop after scheduler panic")
	}
}

func TestBindPresentationListenersAppliesInitialAndLiveUpdates(t *testing.T) {
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()

	window := app.NewWindow("bindings")
	header := newWindowHeader(nil, nil, windowHeaderActions{})
	indicator := newUpdateIndicator(app.Settings().ThemeVariant(), false, nil)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	var refreshCalls atomic.Int64

	dep := RuntimeDependencies{
		Data: DataDependencies{
			Bus: messageBus,
			CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
				return busmsg.ConnectionStatus{
					State:         busmsg.ConnectionStateConnected,
					TransportName: "serial",
					Target:        "/dev/ttyUSB0",
				}, true
			},
		},
	}

	presenter := newConnectionStatusPresenter(dep, window, widget.NewLabel(""), header)
	stopUI, stopUpdates := bindPresentationListeners(dep, presenter, nil, nil, indicator, func() {
		refreshCalls.Add(1)
	})
	defer func() {
		stopUpdates()
		stopUI()
		messageBus.Close()
	}()

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "0.6.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "0.7.0"},
	})

	ui.waitFor(t, func() bool {
		status := presenter.conn
		snapshot, known := indicator.Snapshot()

		return status.State == busmsg.ConnectionStateConnected &&
			status.TransportName == "serial" &&
			status.Target == "/dev/ttyUSB0" &&
			known &&
			updateAvailable(snapshot) &&
			latestVersion(snapshot) == "0.7.0" &&
			refreshCalls.Load() >= 1
	})

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateDisconnected,
		TransportName: "serial",
		Target:        "/dev/ttyUSB0",
		Err:           "link lost",
	})
	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "0.7.0",
		Status:         updates.StatusUpToDate,
		Latest:         &updates.Release{Version: "0.7.0"},
	})

	ui.waitFor(t, func() bool {
		status := presenter.conn
		snapshot, known := indicator.Snapshot()

		return status.State == busmsg.ConnectionStateDisconnected &&
			status.TransportName == "serial" &&
			status.Target == "/dev/ttyUSB0" &&
			status.Err == "link lost" &&
			known &&
			!updateAvailable(snapshot) &&
			latestVersion(snapshot) == "0.7.0" &&
			refreshCalls.Load() >= 2
	})
}

func TestBindPresentationListenersFollowsDownloadStatus(t *testing.T) {
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()
	messageBus := newListenerTestBus()
	defer messageBus.Close()

	var current atomic.Pointer[busmsg.DownloadStatus]
	current.Store(&busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
	var reads atomic.Int64
	connected := busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}
	dep := RuntimeDependencies{Data: DataDependencies{
		Bus:               messageBus,
		CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) { return connected, true },
		CurrentDownloadStatus: func() busmsg.DownloadStatus {
			reads.Add(1)

			return *current.Load()
		},
	}}
	header := newWindowHeader(nil, nil, windowHeaderActions{})
	presenter := newConnectionStatusPresenter(dep, app.NewWindow(""), widget.NewLabel(""), header)

	stopUI, stopUpdates := bindPresentationListeners(dep, presenter, nil, nil, nil, nil)
	defer stopUpdates()
	defer stopUI()

	// The snapshot is applied without any event.
	if got := header.State(); got.stage != "Syncing · Loading settings…" || got.glyph != resources.UIIconConnecting {
		t.Fatalf("expected the initial download status, got %q with %q", got.stage, got.glyph)
	}

	// A burst while the UI is busy ends on the latest value. Publishing past the
	// subscriber buffer returns only after the listener has taken events off it.
	before := reads.Load()
	for received := 1; received <= 200; received++ {
		current.Store(&busmsg.DownloadStatus{
			Stage:         busmsg.DownloadStageNodes,
			NodesReceived: received,
			NodesTotal:    200,
		})
		messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	}
	ui.waitFor(t, func() bool { return header.State().stage == "Syncing · 200 / 200 nodes" })
	if got := reads.Load() - before; got >= 100 {
		t.Fatalf("expected the burst to be merged, got %d reads", got)
	}

	current.Store(&busmsg.DownloadStatus{ChannelsReady: true})
	messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	ui.waitFor(t, func() bool { return header.State().stage == "" })

	stopUI()
	before = reads.Load()
	messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	time.Sleep(100 * time.Millisecond)
	ui.run()
	if reads.Load() != before {
		t.Fatalf("expected no reads after stop")
	}
}

func TestBindPresentationListenersFeedsTheSendGate(t *testing.T) {
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	defer messageBus.Close()

	var ready atomic.Bool
	dep := RuntimeDependencies{Data: DataDependencies{
		Bus: messageBus,
		CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
			return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
		},
		CurrentDownloadStatus: func() busmsg.DownloadStatus {
			return busmsg.DownloadStatus{ChannelsReady: ready.Load()}
		},
	}}
	// Behind what the listeners read once they are subscribed.
	ready.Store(true)
	gate := newChannelSendGate(dep, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting})
	ready.Store(false)
	stopUI, stopUpdates := bindPresentationListeners(dep, nil, nil, gate, nil, nil)
	defer stopUpdates()
	defer stopUI()

	// The snapshots are applied without any event.
	if got := gate.Reason("channel:0"); got != gateLoadingReason {
		t.Fatalf("expected the initial statuses, got %q", got)
	}

	ready.Store(true)
	messageBus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	ui.waitFor(t, func() bool { return gate.Reason("channel:0") == "" })

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	ui.waitFor(t, func() bool { return gate.Reason("channel:0") == gateOfflineReason })
}

func TestBindPresentationListenersShowsPacketActivity(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	dep := RuntimeDependencies{Data: DataDependencies{
		Bus: messageBus,
		CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
			return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
		},
	}}
	window := fyne.CurrentApp().NewWindow("")
	header := newWindowHeader(window, nil, windowHeaderActions{})
	window.SetContent(header)
	window.Resize(fyne.NewSize(998, headerHeight))
	header.SetActivityBlink(config.ActivityBlinkConfig{Connection: true})
	presenter := newConnectionStatusPresenter(dep, window, widget.NewLabel(""), header)
	stopUI, stopUpdates := bindPresentationListeners(dep, presenter, nil, nil, nil, nil)
	defer stopUpdates()
	pulse := &header.pulses[headerPulseNode]
	publish := func() time.Time {
		at := time.Now()
		messageBus.Publish(bus.TopicPacketActivity, busmsg.PacketActivity{Kind: busmsg.ActivityNodeData, At: at})

		return at
	}

	at := publish()
	ui.waitFor(t, func() bool { return pulse.clock.last.Equal(at) })

	// Nothing after the shutdown, also not an event which already waits for the UI.
	time.Sleep(headerPulseSpacing)
	publish()
	time.Sleep(20 * time.Millisecond)
	stopUI()
	publish()
	time.Sleep(20 * time.Millisecond)
	ui.run()
	if !pulse.clock.last.Equal(at) || pulse.animation != nil {
		t.Fatal("expected no pulse after stop")
	}
}
