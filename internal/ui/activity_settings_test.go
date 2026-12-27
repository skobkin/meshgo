package ui

import (
	"errors"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
)

func TestSettingsTabActivityBlink(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	hooks, finish := heldUIHooks()
	var (
		saved   config.AppConfig
		applied []config.ActivityBlinkConfig
	)
	cfg := config.Default()
	cfg.Connection.Host = "192.0.2.10"
	cfg.UI.ActivityBlink = config.ActivityBlinkConfig{MQTT: true}
	tab := newSettingsTab(RuntimeDependencies{
		Data: DataDependencies{Config: cfg},
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				saved = next

				return nil
			},
			OnActivityBlinkChanged: func(next config.ActivityBlinkConfig) { applied = append(applied, next) },
		},
		UIHooks: hooks,
	}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	// In the order of the sub-tabs: Connection, then MQTT.
	var checks []*widget.Check
	walkCanvasObjects(tab, func(object fyne.CanvasObject) bool {
		if check, ok := object.(*widget.Check); ok && check.Text == activityBlinkText {
			checks = append(checks, check)
		}

		return false
	})
	if len(checks) != 2 {
		t.Fatalf("%d checks", len(checks))
	}
	connection, mqtt := checks[0], checks[1]
	if connection.Checked || !mqtt.Checked {
		t.Fatalf("shown connection %t, MQTT %t", connection.Checked, mqtt.Checked)
	}
	save := mustFindButtonByText(t, tab, "Save")

	// A change made while saving is told to be unsaved.
	fynetest.Tap(save)
	connection.SetChecked(true)
	finish()
	mustFindLabelByPrefix(t, tab, "Saved. Later changes are not saved yet.")
	mqtt.SetChecked(false)
	fynetest.Tap(mustFindButtonByText(t, tab, "Revert"))
	if connection.Checked || !mqtt.Checked {
		t.Fatalf("reverted to connection %t, MQTT %t", connection.Checked, mqtt.Checked)
	}

	for _, want := range []config.ActivityBlinkConfig{
		{Connection: true, MQTT: true},
		{Connection: true},
		{MQTT: true},
		{},
	} {
		connection.SetChecked(want.Connection)
		mqtt.SetChecked(want.MQTT)
		fynetest.Tap(save)
		finish()
		if saved.UI.ActivityBlink != want || applied[len(applied)-1] != want {
			t.Fatalf("saved %+v, applied %+v, want %+v", saved.UI.ActivityBlink, applied, want)
		}
	}
}

func TestSettingsTabAppliesActivityBlinkAfterSave(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	tests := []struct {
		name string
		err  error
		want int
	}{
		{"saved", nil, 1},
		{"autostart warning", &app.AutostartSyncWarning{Err: errors.New("test")}, 1},
		{"dev build", &app.AutostartDevBuildSkipWarning{}, 1},
		{"failed", errors.New("test"), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var applied int
			cfg := config.Default()
			cfg.Connection.Host = "192.0.2.10"
			tab := newSettingsTab(RuntimeDependencies{
				Data: DataDependencies{Config: cfg},
				Actions: ActionDependencies{
					OnSave:                 func(config.AppConfig) error { return tt.err },
					OnActivityBlinkChanged: func(config.ActivityBlinkConfig) { applied++ },
				},
				UIHooks: synchronousUIHooks(),
			}, widget.NewLabel(""))
			_ = fynetest.NewTempWindow(t, tab)

			fynetest.Tap(mustFindButtonByText(t, tab, "Save"))

			if applied != tt.want {
				t.Fatalf("applied %d times, want %d", applied, tt.want)
			}
		})
	}
}

// A save can fail after the config was written.
func TestSettingsTabActivityBlinkAfterAFailedSave(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	cfg := config.Default()
	cfg.Connection.Host = "192.0.2.10"
	stored := cfg
	var applied []config.ActivityBlinkConfig
	tab := newSettingsTab(RuntimeDependencies{
		Data: DataDependencies{Config: cfg, CurrentConfig: func() config.AppConfig { return stored }},
		Actions: ActionDependencies{
			OnSave: func(next config.AppConfig) error {
				stored = next

				return errors.New("transport failed")
			},
			OnActivityBlinkChanged: func(next config.ActivityBlinkConfig) { applied = append(applied, next) },
		},
		UIHooks: synchronousUIHooks(),
	}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	walkCanvasObjects(tab, func(object fyne.CanvasObject) bool {
		if check, ok := object.(*widget.Check); ok && check.Text == activityBlinkText {
			check.SetChecked(false)
		}

		return false
	})
	fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
	mustFindLabelByText(t, tab, "Save failed: transport failed")
	if len(applied) != 1 || applied[0] != (config.ActivityBlinkConfig{}) {
		t.Fatalf("expected the stored preference applied, got %+v", applied)
	}
}
