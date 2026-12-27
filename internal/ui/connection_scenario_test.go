package ui

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
	"github.com/skobkin/meshgo/internal/resources"
)

// What the app shows must agree with what the radio service accepts, not only on
// the first connect.
func TestMainViewAgreesWithTheServiceAfterEveryChange(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	node := radiotest.NewNode("Alpha")
	// More than are sent, so that a held download stops short of the count.
	node.SetNodes(5, radiotest.PeerNum, 3)
	node.Hold()
	app := startMainViewApp(t, ui, node)

	header := app.view.header
	chats := app.view.rightStack.Objects[0]
	composer := composerOf(chats)

	check := func(step string, open bool) {
		t.Helper()
		ui.run()
		revision := readShownChats(app.rt.Domain.ChatStore, 0).Revision
		result := <-app.service.SendText("channel:0", step, radio.TextSendOptions{ChatRevision: revision})
		if accepted := result.Err == nil; accepted != open {
			t.Fatalf("%s: expected the service to accept: %t, got %v", step, open, result.Err)
		}
		state := header.State()
		if got := state.glyph == resources.UIIconConnected; got != open {
			t.Fatalf("%s: expected a green check: %t", step, open)
		}
		if got := composer.state.CanSend; got != open {
			t.Fatalf("%s: expected Send to be enabled: %t", step, open)
		}
		if got := state.stage == "" && state.text == "Connected"; got != open {
			t.Fatalf("%s: expected no progress: %t, the header says %q", step, open, state.fullText())
		}
	}
	awaitHeader := func(text string) {
		t.Helper()
		ui.waitFor(t, func() bool { return strings.Contains(header.State().fullText(), text) })
	}
	finishDownload := func(step string) {
		t.Helper()
		awaitHeader("Connected\nSyncing · 3 / 5 nodes")
		check(step+", loading", false)
		node.Release()
		ui.waitFor(t, func() bool { return header.State().glyph == resources.UIIconConnected })
		check(step+", ready", true)
	}

	finishDownload("connect")

	node.Hold()
	node.Drop()
	awaitHeader("Reconnecting")
	awaitHeader("Error: connection dropped")
	check("dropped", false)
	if state := header.State(); state.glyph != resources.UIIconNodeReconnecting || state.stage != "Reconnecting…" {
		t.Fatalf("dropped: expected a recovering node, got %q with %q", state.stage, state.glyph)
	}
	finishDownload("reconnect")

	node.Hold()
	settings := meshapp.NewNodeSettingsService(app.rt.Domain.Bus, app.service,
		app.dep.Data.CurrentConnStatus, slog.New(slog.NewTextHandler(io.Discard, nil)))
	saved := make(chan error, 1)
	go func() { saved <- saveNewChannel(t.Context(), settings, "Beta") }()
	var saveErr error
	ui.waitFor(t, func() bool {
		select {
		case saveErr = <-saved:
			return true
		default:
			return false
		}
	})
	if saveErr != nil {
		t.Fatalf("save channel: %v", saveErr)
	}
	finishDownload("channel saved")
	ui.waitFor(t, func() bool { return shownChatRow(chats, "Beta") != nil })
}

// addressedNode is a scripted node whose target can be changed, and which counts
// the connections to it.
type addressedNode struct {
	*radiotest.Node
	connects atomic.Int64
	target   atomic.Pointer[string]
}

func (n *addressedNode) Connect(ctx context.Context) error {
	n.connects.Add(1)

	return n.Node.Connect(ctx)
}

func (n *addressedNode) StatusTarget() string { return *n.target.Load() }

// From Disconnect in the dialog to Connect in the header nothing reaches the
// node, whatever is saved meanwhile.
func TestMainViewStaysDisconnectedUntilConnect(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	node := &addressedNode{Node: radiotest.NewNode("Alpha")}
	first := "192.0.2.10"
	node.target.Store(&first)
	node.Hold()
	var window fyne.Window
	app := startMainViewApp(t, ui, node,
		func(rt *meshapp.Runtime, service *radio.Service, dep *RuntimeDependencies) {
			connection, err := meshapp.NewConnectionTransport(rt.Core.Config.Connection)
			if err != nil {
				t.Fatalf("create transport: %v", err)
			}
			// Only asked for the pairing permission; the radio uses the node.
			rt.Connectivity.ConnectionTransport, rt.Connectivity.Radio = connection, service
			dep.Actions.OnRetryConnection = rt.RetryConnection
			dep.Actions.OnDisconnect = rt.DisconnectNode
			// What saving a changed connection does to the radio.
			dep.Actions.OnSave = func(cfg config.AppConfig) error {
				host := cfg.Connection.Host
				node.target.Store(&host)
				service.RetryNow()

				return nil
			}
			dep.UIHooks = synchronousUIHooks()
			dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
		})
	window = app.window
	header := app.view.header

	// Longer than the first delay before another attempt, which is a second.
	// The radio's own tests let hours pass on a fake clock.
	pass := func() {
		time.Sleep(1500 * time.Millisecond)
		ui.run()
	}
	ready := func() bool { return header.State().glyph == resources.UIIconConnected }
	send := func() error {
		revision := readShownChats(app.rt.Domain.ChatStore, 0).Revision
		result := <-app.service.SendText("channel:0", "hello", radio.TextSendOptions{ChatRevision: revision})

		return result.Err
	}

	ui.waitFor(t, func() bool { return header.State().syncing })
	node.Release()
	ui.waitFor(t, ready)
	if got := node.connects.Load(); got != 1 {
		t.Fatalf("expected one connection, got %d", got)
	}

	fynetest.Tap(header.statusArea)
	fynetest.Tap(detailsButton(t, window, headerDisconnect))
	if header.details != nil || window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected the dialog closed at once")
	}
	ui.waitFor(t, func() bool { return header.State().text == "Disconnected" })
	offline := func(step, target string) {
		t.Helper()
		ui.run()
		state := header.State()
		if state.text != "Disconnected" || state.target != target || state.errorLine != "" || !header.retryArea.Visible() {
			t.Fatalf("%s: expected to be offline at %s, got %q", step, target, state.fullText())
		}
		if got := node.connects.Load(); got != 1 {
			t.Fatalf("%s: expected no other connection, got %d", step, got)
		}
		if window.Canvas().Overlays().Top() != nil {
			t.Fatalf("%s: expected no dialog", step)
		}
	}
	offline("disconnected", first)
	if send() == nil {
		t.Fatal("expected a message to be refused while offline")
	}
	requests := len(node.Requests())
	pass()
	offline("later", first)

	var settings *settingsTabWidget
	for _, tab := range app.view.rightStack.Objects {
		if found, ok := tab.(*settingsTabWidget); ok {
			settings = found
		}
	}
	const second = "192.0.2.11"
	mustFindEntryByText(t, settings, "node.invalid").SetText(second)
	fynetest.Tap(mustFindButtonByText(t, settings, "Save"))
	ui.waitFor(t, func() bool { return header.State().target == second })
	pass()
	offline("saved", second)
	mustFindLabelByText(t, settings, "Saved")
	if got := app.view.connStatusPresenter.statusLabel.Text; got != "test disconnected ("+second+")" {
		t.Fatalf("unexpected status in the settings %q", got)
	}
	if got := len(node.Requests()); got != requests {
		t.Fatalf("expected nothing asked of the node while offline, got %d requests", got-requests)
	}

	// Twice, before the header has heard of the first press.
	fynetest.Tap(header.retryArea)
	fynetest.Tap(header.retryArea)
	ui.waitFor(t, ready)
	pass()
	if got := node.connects.Load(); got != 2 || len(node.Requests()) != requests+1 {
		t.Fatalf("expected one new connection, got %d and %d requests", got-1, len(node.Requests())-requests)
	}
	if !ready() || header.retryArea.Visible() {
		t.Fatalf("expected to stay connected, got %q", header.State().fullText())
	}
	if err := send(); err != nil {
		t.Fatalf("send after connecting: %v", err)
	}
}

// saveNewChannel adds a channel as the channel settings of the node do.
func saveNewChannel(ctx context.Context, settings *meshapp.NodeSettingsService, name string) error {
	target := meshapp.NodeSettingsTarget{NodeID: "!00000001", IsLocal: true}
	channels, err := settings.LoadChannelSettings(ctx, target)
	if err != nil {
		return err
	}
	channels.Channels = append(channels.Channels, meshapp.NodeChannelSettings{Name: name, PSK: []byte{1}})

	return settings.SaveChannelSettings(ctx, target, channels)
}

func mustFindEntryByText(t *testing.T, root fyne.CanvasObject, text string) *widget.Entry {
	t.Helper()
	var found *widget.Entry
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		if entry, ok := object.(*widget.Entry); ok && entry.Text == text {
			found = entry
		}

		return found != nil
	})
	if found == nil {
		t.Fatalf("no entry with %q", text)
	}

	return found
}

// The node icon blinks for the download while syncing, and for mesh traffic once
// ready, until the user turns that off.
func TestMainViewPulsesOnPacketActivity(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	node := &addressedNode{Node: radiotest.NewNode("Alpha")}
	target := "192.0.2.10"
	node.target.Store(&target)
	node.SetNodes(5, radiotest.PeerNum, 3)
	node.Hold()
	var window fyne.Window
	app := startMainViewApp(t, ui, node,
		func(_ *meshapp.Runtime, _ *radio.Service, dep *RuntimeDependencies) {
			dep.Data.Config.UI.ActivityBlink = config.ActivityBlinkConfig{Connection: true, MQTT: true}
			dep.Actions.OnSave = func(config.AppConfig) error { return nil }
			dep.UIHooks = synchronousUIHooks()
			dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
		})
	window = app.window
	header := app.view.header
	pulse := &header.pulses[headerPulseNode]
	// The test driver ends an animation at once, so the starts are what counts.
	lastPulse := func() time.Time { return pulse.clock.last }
	// What the radio reports reaches the UI within this.
	settle := func() {
		for range 10 {
			time.Sleep(20 * time.Millisecond)
			ui.run()
		}
	}
	nodeInfo := &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
		NodeInfo: &generated.NodeInfo{Num: radiotest.PeerNum},
	}}

	ui.waitFor(t, func() bool { return header.State().syncing })
	settle()
	if !restsOn(header.glyph, resources.UIIconNodeSyncingIdle, theme.VariantDark) {
		t.Fatalf("expected to rest on the syncing icon, got %v", header.glyph.Resource)
	}
	time.Sleep(headerPulseSpacing)
	before := lastPulse()
	node.Send(nodeInfo)
	ui.waitFor(t, func() bool { return lastPulse().After(before) })

	node.Release()
	ui.waitFor(t, func() bool { return header.State().glyph == resources.UIIconConnected })
	settle()
	time.Sleep(headerPulseSpacing)
	before = lastPulse()
	// What a node answers to a heartbeat.
	node.Send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_QueueStatus{
		QueueStatus: &generated.QueueStatus{Free: 1},
	}})
	settle()
	if lastPulse() != before {
		t.Fatal("expected no pulse for a queue status")
	}
	node.Send(radiotest.Text(0, 900, "hello"))
	ui.waitFor(t, func() bool { return lastPulse().After(before) })

	var settings *settingsTabWidget
	for _, tab := range app.view.rightStack.Objects {
		if found, ok := tab.(*settingsTabWidget); ok {
			settings = found
		}
	}
	walkCanvasObjects(settings, func(object fyne.CanvasObject) bool {
		if check, ok := object.(*widget.Check); ok && check.Text == activityBlinkText {
			check.SetChecked(false)
		}

		return false
	})
	fynetest.Tap(mustFindButtonByText(t, settings, "Save"))
	ui.waitFor(t, func() bool {
		return restsOn(header.glyph, resources.UIIconConnected, theme.VariantDark)
	})
	time.Sleep(headerPulseSpacing)
	before = lastPulse()
	node.Send(radiotest.Text(0, 901, "hello again"))
	settle()
	if lastPulse() != before {
		t.Fatal("expected no pulse with blinking turned off")
	}
	if got := node.connects.Load(); got != 1 {
		t.Fatalf("expected the connection to stay, got %d", got)
	}
}
