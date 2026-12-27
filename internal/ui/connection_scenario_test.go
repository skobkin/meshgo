package ui

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/radio"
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
