package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

// nodeDispatchSpy records every service call. History calls then wait for
// release, so that the log dialog can be checked while it still loads.
type nodeDispatchSpy struct {
	calls   chan string
	release chan struct{}
}

func (s nodeDispatchSpy) RequestUserInfo(_ context.Context, id string, _ app.LocalNodeSnapshot) error {
	s.calls <- "user info " + id

	return nil
}

func (s nodeDispatchSpy) RequestTelemetry(_ context.Context, id, localNodeID string, kind radio.TelemetryRequestKind) error {
	s.calls <- fmt.Sprintf("telemetry %s %v via %s", id, kind, localNodeID)

	return nil
}

func (s nodeDispatchSpy) SetFavorite(_ context.Context, id string, favorite bool) error {
	s.calls <- fmt.Sprintf("favorite %s %t", id, favorite)

	return nil
}

func (s nodeDispatchSpy) ListTelemetryHistory(
	_ context.Context, id string, _ int,
) ([]domain.NodeTelemetryHistoryEntry, error) {
	s.calls <- "telemetry history " + id
	<-s.release

	return nil, nil
}

func (s nodeDispatchSpy) ListPositionHistory(
	_ context.Context, id string, _ int,
) ([]domain.NodePositionHistoryEntry, error) {
	s.calls <- "position history " + id
	<-s.release

	return nil, nil
}

func (s nodeDispatchSpy) ListIdentityHistory(
	_ context.Context, id string, _ int,
) ([]domain.NodeIdentityHistoryEntry, error) {
	s.calls <- "identity history " + id
	<-s.release

	return nil, nil
}

// assertNoMore fails if another call arrives shortly.
func (s nodeDispatchSpy) assertNoMore(t *testing.T) {
	t.Helper()
	select {
	case call := <-s.calls:
		t.Errorf("unexpected call %q", call)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestDispatchNodeAction(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	const peerID = "!0000002a"

	telemetry := func(kind radio.TelemetryRequestKind) string {
		return fmt.Sprintf("telemetry %s %v via !00000001", peerID, kind)
	}
	tests := []struct {
		action NodeAction
		call   string
		// dialog and loaded are texts of the dialog which opens, at once and
		// after its data has arrived.
		dialog, loaded string
		// refusedFor is a local ID which forbids the action.
		refusedFor string
	}{
		{action: NodeActionRequestDeviceMetrics, call: telemetry(radio.TelemetryRequestDevice), refusedFor: peerID},
		{action: NodeActionRequestPower, call: telemetry(radio.TelemetryRequestPower), refusedFor: peerID},
		{action: NodeActionRequestEnvironment, call: telemetry(radio.TelemetryRequestEnvironment), refusedFor: peerID},
		{action: NodeActionRequestAirQuality, call: telemetry(radio.TelemetryRequestAirQuality), refusedFor: peerID},
		{action: NodeActionRequestUserInfo, call: "user info " + peerID, refusedFor: peerID},
		{action: NodeActionFavorite, call: "favorite " + peerID + " true", refusedFor: peerID},
		{action: NodeActionUnfavorite, call: "favorite " + peerID + " false", refusedFor: peerID},
		{
			action: NodeActionTelemetryLog, call: "telemetry history " + peerID,
			dialog: "Loading telemetry history...", loaded: "Telemetry log",
		},
		{
			action: NodeActionPositionLog, call: "position history " + peerID,
			dialog: "Loading position history...", loaded: "Position log",
		},
		{
			action: NodeActionIdentityLog, call: "identity history " + peerID,
			dialog: "Loading identity history...", loaded: "Identity log",
		},
		{action: NodeActionShare, dialog: "Share contact"},
	}

	for _, test := range tests {
		t.Run(string(test.action), func(t *testing.T) {
			window := fynetest.NewTempWindow(t, widget.NewLabel(""))
			window.Resize(fyne.NewSize(1100, 700))
			store := domain.NewNodeStore()
			spy := nodeDispatchSpy{calls: make(chan string, 8), release: make(chan struct{})}
			localID := "!00000001"
			requested := make(chan struct{}, 8)
			dep := RuntimeDependencies{
				Data: DataDependencies{NodeStore: store, LocalNodeID: func() string { return localID }},
				Actions: ActionDependencies{
					NodeOverview: spy,
					NodeFavorite: spy,
				},
				UIHooks: UIHooks{
					CurrentWindow:   func() fyne.Window { return window },
					ShowErrorDialog: func(err error, _ fyne.Window) { t.Errorf("error dialog: %v", err) },
					ShowInfoDialog:  func(string, string, fyne.Window) { requested <- struct{}{} },
				},
			}
			dispatch := func() { dispatchNodeAction(window, dep, nodeNavigation{}, peerID, test.action) }
			overlays := func() int { return len(window.Canvas().Overlays().List()) }
			shows := func(text string) bool {
				return slices.Contains(renderedTexts(window.Canvas().Overlays().Top()), text)
			}

			// No record yet.
			dispatch()
			spy.assertNoMore(t)
			if got := overlays(); got != 0 {
				t.Fatalf("%d dialogs for an unknown node", got)
			}

			store.Upsert(domain.Node{NodeID: peerID, PublicKey: make([]byte, 32)})
			if test.refusedFor != "" {
				localID = test.refusedFor
				dispatch()
				spy.assertNoMore(t)
				localID = "!00000001"
			}

			dispatch()
			if test.call != "" {
				if got := receiveWithin(t, spy.calls, "the service call"); got != test.call {
					t.Errorf("call %q, want %q", got, test.call)
				}
			}
			spy.assertNoMore(t)
			switch {
			case test.dialog == "":
				if got := overlays(); got != 0 {
					t.Errorf("%d dialogs open", got)
				}
			case overlays() != 1 || !shows(test.dialog):
				t.Errorf("%d dialogs open, no %q on top", overlays(), test.dialog)
			}

			// Let the goroutines finish before the window goes.
			close(spy.release)
			if test.loaded != "" {
				waitForCondition(t, func() bool { return shows(test.loaded) })
			}
			if strings.HasPrefix(string(test.action), "request_") {
				receiveWithin(t, requested, "the request notice")
			}
		})
	}
}
