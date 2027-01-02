package ui

import (
	"errors"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
)

// synchronousUIHooks makes background work of the settings tab finish before the
// tap which started it returns.
func synchronousUIHooks() UIHooks {
	run := func(fn func()) { fn() }

	return UIHooks{RunOnUI: run, RunAsync: run}
}

// heldUIHooks keeps background work until the test calls the returned function.
func heldUIHooks() (UIHooks, func()) {
	var pending []func()
	hooks := synchronousUIHooks()
	hooks.RunAsync = func(fn func()) { pending = append(pending, fn) }

	return hooks, func() {
		work := pending
		pending = nil
		for _, fn := range work {
			fn()
		}
	}
}

func mustFindSettingsButtons(t *testing.T, tab fyne.CanvasObject) []*widget.Button {
	t.Helper()

	return []*widget.Button{
		mustFindButtonByText(t, tab, "Save"),
		mustFindButtonByText(t, tab, "Revert"),
		mustFindButtonByText(t, tab, "Clear database"),
	}
}

func assertButtonsDisabled(t *testing.T, buttons []*widget.Button, disabled bool) {
	t.Helper()
	for _, button := range buttons {
		if button.Disabled() != disabled {
			t.Fatalf("button %q: disabled %t, want %t", button.Text, button.Disabled(), disabled)
		}
	}
}

func TestSettingsTabSaveDoesNotBlockUI(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	queue := useQueuedUI(t)

	release := make(chan struct{})
	calls := make(chan struct{}, 2)
	dep := RuntimeDependencies{
		Data: DataDependencies{Config: config.Default()},
		Actions: ActionDependencies{
			OnSave: func(config.AppConfig) error {
				calls <- struct{}{}
				select {
				case <-release:
				case <-time.After(5 * time.Second):
					t.Error("saving blocks the UI")
				}

				return nil
			},
			OnClearDB: func() error { return nil },
		},
	}
	tab := newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	buttons := mustFindSettingsButtons(t, tab)

	fynetest.Tap(buttons[0])
	mustFindLabelByPrefix(t, tab, "Saving…")
	assertButtonsDisabled(t, buttons, true)
	<-calls
	fynetest.Tap(buttons[0])

	close(release)
	queue.waitFor(t, func() bool { return findLabelByPrefix(tab, "Saved") != nil })
	assertButtonsDisabled(t, buttons, false)
	mustFindLabelByPrefix(t, tab, "Saved")
	if findLabelByPrefix(tab, "Saved. Later") != nil {
		t.Fatalf("an unchanged form is reported as changed")
	}
	if len(calls) != 0 {
		t.Fatalf("saved again while the first save was running")
	}
}

func TestSettingsTabSaveFailureRestoresButtons(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	hooks, finish := heldUIHooks()
	tab := newSettingsTab(RuntimeDependencies{
		Data: DataDependencies{Config: config.Default()},
		Actions: ActionDependencies{
			OnSave: func(config.AppConfig) error { return errors.New("boom") },
		},
		UIHooks: hooks,
	}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	save := mustFindButtonByText(t, tab, "Save")
	revert := mustFindButtonByText(t, tab, "Revert")

	fynetest.Tap(save)
	assertButtonsDisabled(t, []*widget.Button{save, revert}, true)
	finish()

	mustFindLabelByPrefix(t, tab, "Save failed: boom")
	assertButtonsDisabled(t, []*widget.Button{save, revert}, false)
	if !mustFindButtonByText(t, tab, "Clear database").Disabled() {
		t.Fatalf("clearing the database got enabled without an action for it")
	}
}

// The runtime clears the database once it knows that it can save, so the tab
// only confirms.
func TestSettingsTabTransportSwitchOnlyConfirms(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	for _, tc := range []struct {
		name    string
		saveErr error
		status  string
	}{
		{name: "saved", status: "Saved"},
		{name: "refused", saveErr: errors.New("boom"), status: "Save failed: boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks, finish := heldUIHooks()
			var window fyne.Window
			hooks.CurrentWindow = func() fyne.Window { return window }
			clears, saves := 0, 0
			tab := newSettingsTab(RuntimeDependencies{
				Data: DataDependencies{Config: config.Default()},
				Actions: ActionDependencies{
					OnClearDB: func() error {
						clears++

						return nil
					},
					OnSave: func(config.AppConfig) error {
						saves++

						return tc.saveErr
					},
				},
				UIHooks: hooks,
			}, widget.NewLabel(""))
			window = fynetest.NewTempWindow(t, tab)
			mustSelectAppTabByText(t, tab, "Connection")
			buttons := mustFindSettingsButtons(t, tab)

			mustFindTransportSelect(t, tab).SetSelected(transportOptionSerial)
			fynetest.Tap(buttons[0])
			var confirm *widget.Button
			walkRenderedObjects(window.Canvas().Overlays().Top(), func(object fyne.CanvasObject) {
				if button, ok := object.(*widget.Button); ok && button.Text == "Yes" {
					confirm = button
				}
			})
			if confirm == nil {
				t.Fatalf("no confirmation of the transport switch")
			}
			fynetest.Tap(confirm)
			if saves != 0 {
				t.Fatalf("saved on the UI thread")
			}
			assertButtonsDisabled(t, buttons, true)
			finish()

			if got := mustFindLabelByPrefix(t, tab, tc.status).Text; got != tc.status {
				t.Fatalf("unexpected status %q", got)
			}
			assertButtonsDisabled(t, buttons, false)
			if clears != 0 || saves != 1 {
				t.Fatalf("got %d clears and %d saves", clears, saves)
			}
		})
	}
}

// Clearing waits for the writes which are queued, which must not freeze the UI.
func TestSettingsTabClearDatabaseRunsInBackground(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	for _, tc := range []struct {
		name     string
		clearErr error
		status   string
	}{
		{name: "cleared", status: "Database cleared"},
		{name: "failed", clearErr: errors.New("boom"), status: "Database clear failed: boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hooks, finish := heldUIHooks()
			clears := 0
			tab := newSettingsTab(RuntimeDependencies{
				Data: DataDependencies{Config: config.Default()},
				Actions: ActionDependencies{
					OnSave: func(config.AppConfig) error { return nil },
					OnClearDB: func() error {
						clears++

						return tc.clearErr
					},
				},
				UIHooks: hooks,
			}, widget.NewLabel(""))
			_ = fynetest.NewTempWindow(t, tab)
			buttons := mustFindSettingsButtons(t, tab)

			fynetest.Tap(buttons[2])
			if clears != 0 {
				t.Fatalf("cleared on the UI thread")
			}
			assertButtonsDisabled(t, buttons, true)
			mustFindLabelByPrefix(t, tab, "Clearing database…")
			finish()

			mustFindLabelByPrefix(t, tab, tc.status)
			assertButtonsDisabled(t, buttons, false)
			if clears != 1 {
				t.Fatalf("got %d clears", clears)
			}
		})
	}
}

// A switch which is going to be refused must not ask to clear anything.
func TestSettingsTabTransportSwitchWithoutANodeAsksNothing(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	hooks := synchronousUIHooks()
	var window fyne.Window
	hooks.CurrentWindow = func() fyne.Window { return window }
	cfg := config.Default()
	cfg.Connection.Host = "192.168.1.10"
	tab := newSettingsTab(RuntimeDependencies{
		Data: DataDependencies{Config: cfg},
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error { return next.Connection.MissingTarget() },
		},
		UIHooks: hooks,
	}, widget.NewLabel(""))
	window = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")

	mustFindTransportSelect(t, tab).SetSelected(transportOptionSerial)
	fynetest.Tap(mustFindButtonByText(t, tab, "Save"))

	if window.Canvas().Overlays().Top() != nil {
		t.Fatal("asked to confirm")
	}
	mustFindLabelByPrefix(t, tab, "Save failed: serial port is required")
}

func TestSettingsTabEditDuringSaveIsNotShownAsSaved(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	hooks, finish := heldUIHooks()
	var saved config.AppConfig
	cfg := config.Default()
	cfg.Connection.Host = "192.168.1.10"
	tab := newSettingsTab(RuntimeDependencies{
		Data: DataDependencies{Config: cfg},
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return nil
			},
		},
		UIHooks: hooks,
	}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	mustSelectAppTabByText(t, tab, "Connection")
	host := mustFindEntryByPlaceholder(t, tab, "IP address or hostname")
	save := mustFindButtonByText(t, tab, "Save")

	fynetest.Tap(save)
	host.SetText("192.168.1.20")
	finish()

	if saved.Connection.Host != "192.168.1.10" || host.Text != "192.168.1.20" {
		t.Fatalf("saved host %q, shown host %q", saved.Connection.Host, host.Text)
	}
	mustFindLabelByPrefix(t, tab, "Saved. Later changes are not saved yet.")

	fynetest.Tap(save)
	finish()
	if saved.Connection.Host != "192.168.1.20" {
		t.Fatalf("the later change was not saved: %q", saved.Connection.Host)
	}
	if findLabelByPrefix(tab, "Saved. Later") != nil {
		t.Fatalf("the note about later changes stayed after saving them")
	}
}
