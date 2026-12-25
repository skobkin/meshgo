package ui

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"fyne.io/fyne/v2/theme"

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

	strip := app.view.connectionProgress
	chats := app.view.rightStack.Objects[0]
	send := mustFindButtonByText(t, chats, "Send")
	green := resources.UIIconResource(resources.UIIconConnected, theme.VariantDark)

	check := func(step string, open bool) {
		t.Helper()
		ui.run()
		revision := readShownChats(app.rt.Domain.ChatStore, 0).Revision
		result := <-app.service.SendText("channel:0", step, radio.TextSendOptions{ChatRevision: revision})
		if accepted := result.Err == nil; accepted != open {
			t.Fatalf("%s: expected the service to accept: %t, got %v", step, open, result.Err)
		}
		if got := app.view.connStatusPresenter.SidebarIcon().Resource == green; got != open {
			t.Fatalf("%s: expected a green icon: %t", step, open)
		}
		if got := !send.Disabled(); got != open {
			t.Fatalf("%s: expected Send to be enabled: %t", step, open)
		}
		if got := !strip.object.Visible(); got != open {
			t.Fatalf("%s: expected the strip to be hidden: %t, it says %q", step, open, strip.label.Text)
		}
	}
	awaitStrip := func(text string) {
		t.Helper()
		ui.waitFor(t, func() bool { return strip.label.Text == text })
	}
	finishDownload := func(step string) {
		t.Helper()
		awaitStrip("Loading nodes: 3 of 5")
		check(step+", loading", false)
		node.Release()
		ui.waitFor(t, func() bool { return !strip.object.Visible() })
		check(step+", ready", true)
	}

	finishDownload("connect")

	node.Hold()
	node.Drop()
	awaitStrip("Reconnecting to test-node: connection dropped")
	check("dropped", false)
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
	ui.waitFor(t, func() bool { return findLabelByPrefix(chats, "Beta") != nil })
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
