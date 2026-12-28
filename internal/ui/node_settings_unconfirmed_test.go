package ui

import (
	"context"
	"fmt"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

type unconfirmedSaveSpy struct{ *nodeSettingsActionSpy }

func (unconfirmedSaveSpy) SaveMQTTSettings(context.Context, app.NodeSettingsTarget, app.NodeMQTTSettings) error {
	return fmt.Errorf("%w: connection changed", app.ErrSaveUnconfirmed)
}

func (unconfirmedSaveSpy) SaveSerialSettings(context.Context, app.NodeSettingsTarget, app.NodeSerialSettings) error {
	return fmt.Errorf("%w: connection changed", app.ErrSaveUnconfirmed)
}

func TestNodeSettingsPagesDoNotClaimAnUnconfirmedSave(t *testing.T) {
	for _, tc := range []struct {
		name   string
		build  func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		loaded string
	}{
		{"mqtt", newNodeMQTTSettingsPage, "Reloaded MQTT settings from device."},
		{"serial", newNodeSerialSettingsPage, "Serial settings loaded."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
			f.dep.Actions.NodeSettings = unconfirmedSaveSpy{f.spy}
			f.dep.UIHooks.ShowErrorDialog = func(err error, _ fyne.Window) { t.Errorf("error dialog: %v", err) }
			f.set(firmware("2.7.26"))
			page := f.show(tc.build, tc.loaded)
			walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
				check, ok := object.(*widget.Check)
				if !ok || check.Disabled() {
					return false
				}
				check.SetChecked(!check.Checked)

				return true
			})

			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			f.ui.waitFor(t, func() bool { return hasLabelText(page, nodeSettingsUnconfirmedStatus) })
			if mustFindButtonByText(t, page, "Save").Disabled() {
				t.Fatal("the form is taken for saved")
			}
		})
	}
}
