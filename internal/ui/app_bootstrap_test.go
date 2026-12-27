package ui

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// scriptedRunApp replaces the Fyne event loop with a test script.
type scriptedRunApp struct {
	*lifecycleAppSpy
	run func()
}

func (a scriptedRunApp) Run() { a.run() }

// stubSelfUpdate keeps bootstrap tests away from the real self-update, whose
// cleanup works next to the running test binary.
func stubSelfUpdate(t *testing.T, setup selfUpdateSetup) {
	t.Helper()

	previous := newSelfUpdateSetup
	newSelfUpdateSetup = func(string, *slog.Logger) selfUpdateSetup { return setup }
	t.Cleanup(func() { newSelfUpdateSetup = previous })
}

func updatableSetup(cleanup func(context.Context) error) selfUpdateSetup {
	guard := testInstallGuard(nil)

	return selfUpdateSetup{
		selfUpdate: fyneupdate.SelfUpdate{Updater: guard},
		guard:      guard,
		cleanup:    cleanup,
	}
}

func noCleanup(context.Context) error { return nil }

func bootstrapDeps(t *testing.T) RuntimeDependencies {
	t.Helper()

	return RuntimeDependencies{
		Data: DataDependencies{
			Config:    config.Default(),
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),
		},
	}
}

// captureSelfUpdate records what the main view is given for its update dialog.
func captureSelfUpdate(t *testing.T) *fyneupdate.SelfUpdate {
	t.Helper()

	captured := &fyneupdate.SelfUpdate{}
	previous := newMainView
	newMainView = func(
		dep RuntimeDependencies,
		window fyne.Window,
		variant fyne.ThemeVariant,
		status busmsg.ConnectionStatus,
		selfUpdate fyneupdate.SelfUpdate,
	) mainView {
		*captured = selfUpdate

		return previous(dep, window, variant, status, selfUpdate)
	}
	t.Cleanup(func() { newMainView = previous })

	return captured
}

func newScriptedRunApp(t *testing.T, lifecycle *lifecycleSpy, run func()) scriptedRunApp {
	t.Helper()

	base := fynetest.NewApp()
	t.Cleanup(base.Quit)

	return scriptedRunApp{lifecycleAppSpy: &lifecycleAppSpy{App: base, lifecycle: lifecycle}, run: run}
}

func awaitSignal(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()

	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestRunReportsRestartRequest(t *testing.T) {
	tests := []struct {
		name    string
		restart bool
	}{
		{name: "restart chosen", restart: true},
		{name: "plain exit"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubSelfUpdate(t, updatableSetup(noCleanup))
			selfUpdate := captureSelfUpdate(t)

			fyApp := newScriptedRunApp(t, &lifecycleSpy{}, func() {
				if selfUpdate.Restart == nil {
					t.Fatal("expected Restart to be offered")
				}

				if tc.restart {
					if err := selfUpdate.Restart(); err != nil {
						t.Fatalf("restart: %v", err)
					}
				}
			})
			previousFactory := newFyneApp
			newFyneApp = func() fyne.App { return fyApp }
			t.Cleanup(func() { newFyneApp = previousFactory })

			dep := bootstrapDeps(t)
			dep.Launch.Executable = "/opt/meshgo/meshgo"

			restart, err := Run(dep)
			if err != nil {
				t.Fatalf("run returned error: %v", err)
			}

			if restart != tc.restart {
				t.Fatalf("restart = %v, want %v", restart, tc.restart)
			}
		})
	}
}

func TestRunOffersRestartOnlyWhenItCanWork(t *testing.T) {
	tests := []struct {
		name       string
		setup      selfUpdateSetup
		executable string
	}{
		{name: "unknown executable", setup: updatableSetup(noCleanup)},
		{
			name:       "nothing to update",
			setup:      selfUpdateSetup{selfUpdate: fyneupdate.SelfUpdate{Disabled: true}, cleanup: noCleanup},
			executable: "/opt/meshgo/meshgo",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubSelfUpdate(t, tc.setup)
			selfUpdate := captureSelfUpdate(t)

			dep := bootstrapDeps(t)
			dep.Launch.Executable = tc.executable

			if _, err := runWithApp(dep, newScriptedRunApp(t, &lifecycleSpy{}, func() {})); err != nil {
				t.Fatalf("run returned error: %v", err)
			}

			if selfUpdate.Restart != nil {
				t.Fatal("expected no Restart action")
			}

			if selfUpdate.Updater != tc.setup.selfUpdate.Updater || selfUpdate.Disabled != tc.setup.selfUpdate.Disabled {
				t.Fatalf("self-update = %+v, want the one that was set up", selfUpdate)
			}
		})
	}
}

func TestRunStartsUpdateChecksAfterCleanup(t *testing.T) {
	var events []string

	checksStarted := make(chan struct{})

	stubSelfUpdate(t, updatableSetup(func(context.Context) error {
		events = append(events, "cleanup")

		return nil
	}))

	dep := bootstrapDeps(t)
	dep.Actions.OnStartUpdateChecker = func() {
		events = append(events, "checks")

		close(checksStarted)
	}

	lifecycle := &lifecycleSpy{}
	fyApp := newScriptedRunApp(t, lifecycle, func() {
		if len(events) != 0 {
			t.Fatalf("events before the app started = %v, want none", events)
		}

		if lifecycle.onStarted == nil {
			t.Fatal("expected a started hook")
		}

		lifecycle.onStarted()
		awaitSignal(t, checksStarted, "update checks")
	})

	if _, err := runWithApp(dep, fyApp); err != nil {
		t.Fatalf("run returned error: %v", err)
	}

	if len(events) != 2 || events[0] != "cleanup" || events[1] != "checks" {
		t.Fatalf("events = %v, want cleanup before checks", events)
	}
}

func TestRunStartsNoUpdateChecksAfterQuitDuringCleanup(t *testing.T) {
	entered := make(chan struct{})
	finished := make(chan struct{})

	stubSelfUpdate(t, updatableSetup(func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		defer close(finished)

		return ctx.Err()
	}))

	dep := bootstrapDeps(t)
	dep.Actions.OnStartUpdateChecker = func() {
		t.Error("update checks started after quitting")
	}

	lifecycle := &lifecycleSpy{}
	fyApp := newScriptedRunApp(t, lifecycle, func() {
		lifecycle.onStarted()
		awaitSignal(t, entered, "cleanup")
	})

	if _, err := runWithApp(dep, fyApp); err != nil {
		t.Fatalf("run returned error: %v", err)
	}

	awaitSignal(t, finished, "cleanup to be canceled")
}

func TestRunShowsConnectionProgress(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	stubSelfUpdate(t, updatableSetup(noCleanup))
	var header *windowHeader
	previous := newMainView
	newMainView = func(
		dep RuntimeDependencies,
		window fyne.Window,
		variant fyne.ThemeVariant,
		status busmsg.ConnectionStatus,
		selfUpdate fyneupdate.SelfUpdate,
	) mainView {
		view := previous(dep, window, variant, status, selfUpdate)
		header = view.header

		return view
	}
	t.Cleanup(func() { newMainView = previous })

	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)
	dep := bootstrapDeps(t)
	dep.Data.Bus = messageBus

	var ui *uiQueue
	fyApp := newScriptedRunApp(t, &lifecycleSpy{}, func() {
		// A failure is of the target which was tried before it.
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
			State:  busmsg.ConnectionStateConnecting,
			Target: "node",
		})
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
			State:  busmsg.ConnectionStateReconnecting,
			Target: "node",
			Err:    "refused",
		})
		ui.waitFor(t, func() bool {
			return header.State().text == "Reconnecting" && header.State().errorLine == "refused"
		})
	})
	ui = useQueuedUI(t)

	if _, err := runWithApp(dep, fyApp); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
}

func TestRunKeepsTheSendGateInformed(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	stubSelfUpdate(t, updatableSetup(noCleanup))
	var gate *channelSendGate
	previous := newMainView
	newMainView = func(
		dep RuntimeDependencies,
		window fyne.Window,
		variant fyne.ThemeVariant,
		status busmsg.ConnectionStatus,
		selfUpdate fyneupdate.SelfUpdate,
	) mainView {
		view := previous(dep, window, variant, status, selfUpdate)
		gate = view.sendGate
		// The chats learn from it whether the window can be seen.
		if dep.activity == nil {
			t.Error("expected the view to be told about the window")
		}

		return view
	}
	t.Cleanup(func() { newMainView = previous })

	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)
	dep := bootstrapDeps(t)
	dep.Data.Bus = messageBus
	dep.Data.CurrentDownloadStatus = gateDeps(false).Data.CurrentDownloadStatus

	var ui *uiQueue
	fyApp := newScriptedRunApp(t, &lifecycleSpy{}, func() {
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
		ui.waitFor(t, func() bool { return gate.Reason("channel:0") == gateLoadingReason })
	})
	ui = useQueuedUI(t)

	if _, err := runWithApp(dep, fyApp); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
}

func TestRunStartedHiddenShowsAnUpToDateWindow(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	stubSelfUpdate(t, updatableSetup(noCleanup))
	var view mainView
	var window fyne.Window
	previous := newMainView
	newMainView = func(
		dep RuntimeDependencies,
		w fyne.Window,
		variant fyne.ThemeVariant,
		status busmsg.ConnectionStatus,
		selfUpdate fyneupdate.SelfUpdate,
	) mainView {
		window = w
		view = previous(dep, w, variant, status, selfUpdate)

		return view
	}
	t.Cleanup(func() { newMainView = previous })

	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)
	dep := bootstrapDeps(t)
	dep.Data.Bus = messageBus
	dep.Launch.StartHidden = true

	var ui *uiQueue
	fyApp := newScriptedRunApp(t, &lifecycleSpy{}, func() {
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
			State: busmsg.ConnectionStateConnected, Target: "node",
		})
		ui.waitFor(t, func() bool { return view.header.State().text == "Connected" })
		window.Show()
		if window.Padded() {
			t.Error("expected the window without its own padding")
		}
		if got := view.header.Size(); got != fyne.NewSize(defaultWindowWidth, headerHeight) {
			t.Errorf("expected the header across the window, got %v", got)
		}
		if !strings.HasSuffix(window.Title(), "— Connected") {
			t.Errorf("unexpected title %q", window.Title())
		}
	})
	ui = useQueuedUI(t)

	if _, err := runWithApp(dep, fyApp); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
}
