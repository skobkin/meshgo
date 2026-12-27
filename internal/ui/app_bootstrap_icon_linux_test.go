//go:build linux

package ui

import (
	"bytes"
	"log/slog"
	"os"
	"testing"

	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// A notification of the running UI shows the icon which was saved last.
func TestRunNotificationFollowsSavedIcon(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)

	r := newIconRun(t, otherIcons()[0])
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	t.Cleanup(messageBus.Close)
	r.dep.Data.Bus = messageBus
	r.dep.Data.Paths.CacheDir = t.TempDir()
	// Hidden, so that the window doesn't count as looked at.
	r.dep.Launch.StartHidden = true

	assertNotificationIcon := func(state busmsg.ConnectionState) {
		t.Helper()
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: state})
		got := server.next(t)
		content, err := os.ReadFile(got.icon)
		if err != nil || !bytes.Equal(content, r.spy.icon.Content()) {
			t.Errorf("notification icon %q is not the app icon %q: %v", got.icon, r.spy.icon.Name(), err)
		}
	}
	r.spy.run = func() {
		assertNotificationIcon(busmsg.ConnectionStateConnected)

		tab := r.settings(t)
		tapTile(t, mustFindObject[*appIconPicker](t, tab), r.next)
		fynetest.Tap(mustFindButtonByText(t, tab, "Save"))

		r.spy.assertIconInUse(t, r.next, bootstrapVariant)
		assertNotificationIcon(busmsg.ConnectionStateDisconnected)
	}
	r.run(t)
}
