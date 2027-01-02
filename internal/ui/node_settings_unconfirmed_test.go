package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type unconfirmedSaveSpy struct{ *nodeSettingsActionSpy }

var errUnconfirmed = fmt.Errorf("%w: connection changed", app.ErrSaveUnconfirmed)

func (unconfirmedSaveSpy) SaveMQTTSettings(context.Context, app.NodeSettingsTarget, app.NodeMQTTSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveSerialSettings(context.Context, app.NodeSettingsTarget, app.NodeSerialSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveBluetoothSettings(context.Context, app.NodeSettingsTarget, app.NodeBluetoothSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveSecuritySettings(context.Context, app.NodeSettingsTarget, app.NodeSecuritySettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SavePositionSettings(context.Context, app.NodeSettingsTarget, app.NodePositionSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SavePowerSettings(context.Context, app.NodeSettingsTarget, app.NodePowerSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveDeviceSettings(context.Context, app.NodeSettingsTarget, app.NodeDeviceSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveUserSettings(context.Context, app.NodeSettingsTarget, app.NodeUserSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveLoRaSettings(context.Context, app.NodeSettingsTarget, app.NodeLoRaSettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveDisplaySettings(context.Context, app.NodeSettingsTarget, app.NodeDisplaySettings) error {
	return errUnconfirmed
}

func (unconfirmedSaveSpy) SaveRangeTestSettings(context.Context, app.NodeSettingsTarget, app.NodeRangeTestSettings) error {
	return errUnconfirmed
}

func TestNodeSettingsPagesDoNotClaimAnUnconfirmedSave(t *testing.T) {
	for _, tc := range []struct {
		name   string
		build  func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		loaded string
	}{
		{"mqtt", newNodeMQTTSettingsPage, "Reloaded MQTT settings from device."},
		{"serial", newNodeSerialSettingsPage, "Serial settings loaded."},
		{"bluetooth", newNodeBluetoothSettingsPage, "Reloaded bluetooth settings from device."},
		{"security", newNodeSecuritySettingsPage, "Reloaded security settings from device."},
		{"position", newNodePositionSettingsPage, "Reloaded position settings from device."},
		{"power", newNodePowerSettingsPage, "Reloaded power settings from device."},
		{"device", newNodeDeviceSettingsPage, "Reloaded device settings from device."},
		{"user", newNodeUserSettingsPage, "Reloaded user settings from device."},
		{"lora", newNodeLoRaSettingsPage, "Reloaded LoRa settings from device."},
		{"display", newNodeDisplaySettingsPage, "Reloaded display settings from device."},
		{"range test", newNodeRangeTestSettingsPage, "Reloaded range test settings from device."},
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

func TestNodeSettingsSaveFailureStatus(t *testing.T) {
	local, remote := app.NodeSettingsTarget{IsLocal: true}, app.NodeSettingsTarget{}
	for _, tc := range []struct {
		target app.NodeSettingsTarget
		err    error
		want   string
	}{
		{local, errUnconfirmed, nodeSettingsUnconfirmedStatus},
		{remote, errUnconfirmed, nodeSettingsRemoteUnconfirmedStatus},
		{local, errors.New("boom"), "Save failed: boom"},
		{remote, errors.New("boom"), "Save failed: boom"},
	} {
		if got := nodeSettingsSaveFailureStatus(tc.target, tc.err); got != tc.want {
			t.Errorf("target %+v, error %v: %q", tc.target, tc.err, got)
		}
	}
}

func TestImportStatusOfAnUnconfirmedImport(t *testing.T) {
	spy := leavingImportSpy{nodeSettingsActionSpy: &nodeSettingsActionSpy{}, err: errUnconfirmed}
	status, err := importProfileStatus(spy, app.NodeSettingsTarget{IsLocal: true}, &generated.DeviceProfile{},
		app.NodeProfileImportOptions{}, "p.cfg")

	if !errors.Is(err, app.ErrSaveUnconfirmed) || !strings.HasPrefix(status, "No confirmation from the node") ||
		strings.Contains(status, "Import failed") {
		t.Fatalf("status %q, error %v", status, err)
	}
	if strings.Contains(status, "set them on the") {
		t.Fatalf("advice in %q", status)
	}
}
