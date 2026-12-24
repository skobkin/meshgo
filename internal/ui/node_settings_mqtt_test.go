package ui

import (
	"context"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

func TestNodeMQTTSettingsLegacyJSONControlIsReadOnly(t *testing.T) {
	page, _ := newNodeMQTTSettingsPage(RuntimeDependencies{}, nil)

	var jsonCheck *widget.Check
	walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
		form, ok := object.(*widget.Form)
		if !ok {
			return false
		}
		for _, item := range form.Items {
			if item.Text != "JSON output enabled (legacy, read-only)" {
				continue
			}
			jsonCheck, ok = item.Widget.(*widget.Check)
			if !ok {
				t.Fatalf("expected legacy JSON form item to contain a check, got %T", item.Widget)
			}

			return true
		}

		return false
	})

	if jsonCheck == nil {
		t.Fatal("legacy JSON control not found")
	}
	if !jsonCheck.Disabled() {
		t.Fatal("legacy JSON control must be read-only")
	}
}

type mqttSettingsSpy struct {
	*nodeSettingsActionSpy
	loaded app.NodeMQTTSettings
	saved  chan app.NodeMQTTSettings
}

func (s mqttSettingsSpy) LoadMQTTSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeMQTTSettings, error) {
	loaded := s.loaded
	loaded.NodeID = target.NodeID

	return loaded, nil
}

func (s mqttSettingsSpy) SaveMQTTSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeMQTTSettings) error {
	s.saved <- settings

	return nil
}

func loadNodeMQTTTestPage(t *testing.T, loaded app.NodeMQTTSettings) (fyne.CanvasObject, mqttSettingsSpy) {
	t.Helper()

	spy := mqttSettingsSpy{nodeSettingsActionSpy: &nodeSettingsActionSpy{}, loaded: loaded, saved: make(chan app.NodeMQTTSettings, 1)}
	dep := newNodeSettingsRuntimeDeps(spy.nodeSettingsActionSpy)
	dep.Actions.NodeSettings = spy
	page, onOpened := newNodeMQTTSettingsPage(dep, nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	return page, spy
}

func assertNodeMQTTEnforcedTLSIsUnsaved(t *testing.T, page fyne.CanvasObject) {
	t.Helper()

	tls := mustFindFormCheck(t, page, "TLS enabled")
	if !tls.Checked || !tls.Disabled() {
		t.Errorf("expected TLS to be enforced, got checked=%t disabled=%t", tls.Checked, tls.Disabled())
	}
	if mustFindButtonByText(t, page, "Save").Disabled() || mustFindButtonByText(t, page, "Cancel").Disabled() {
		t.Errorf("expected enforced TLS to mark the page dirty")
	}
}

func TestNodeMQTTSettingsEnforcedTLSCanBeSaved(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, spy := loadNodeMQTTTestPage(t, app.NodeMQTTSettings{ProxyToClientEnabled: true})

	fyne.DoAndWait(func() {
		assertNodeMQTTEnforcedTLSIsUnsaved(t, page)
		// TLS is enforced again after reverting, so the difference stays.
		fynetest.Tap(mustFindButtonByText(t, page, "Cancel"))
		assertNodeMQTTEnforcedTLSIsUnsaved(t, page)
		fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	})

	select {
	case saved := <-spy.saved:
		if !saved.TLSEnabled {
			t.Errorf("expected Save to send TLS enabled")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("settings were not saved")
	}

	save := mustFindButtonByText(t, page, "Save")
	cancel := mustFindButtonByText(t, page, "Cancel")
	waitForCondition(t, func() bool { return save.Disabled() && cancel.Disabled() })
}

func TestNodeMQTTSettingsEnforcedTLSAfterRestoringAddress(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, _ := loadNodeMQTTTestPage(t, app.NodeMQTTSettings{ProxyToClientEnabled: true})

	fyne.DoAndWait(func() {
		address := mustFindFormEntry(t, page, "Address")
		address.SetText("broker.example")
		mustFindFormCheck(t, page, "TLS enabled").SetChecked(false)
		// Every field now matches the device until TLS is enforced again.
		address.SetText("")
		assertNodeMQTTEnforcedTLSIsUnsaved(t, page)
	})
}

func TestNodeMQTTSettingsLoadedAndRevertedSettingsAreClean(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	tests := []struct {
		name   string
		loaded app.NodeMQTTSettings
	}{
		{name: "enforced TLS already on", loaded: app.NodeMQTTSettings{ProxyToClientEnabled: true, TLSEnabled: true}},
		{name: "no proxy", loaded: app.NodeMQTTSettings{}},
		{name: "proxy with a custom address", loaded: app.NodeMQTTSettings{ProxyToClientEnabled: true, Address: "broker.example"}},
		{name: "unusual map values", loaded: app.NodeMQTTSettings{
			MapReportingEnabled: true, MapReportShouldReportLocation: true,
			MapReportPositionPrecision: 10, MapReportPublishIntervalSecs: 1234,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page, _ := loadNodeMQTTTestPage(t, tt.loaded)

			fyne.DoAndWait(func() {
				assertSettingsNotDirty(t, page)
				mustFindFormEntry(t, page, "Username").SetText("edited")
				cancel := mustFindButtonByText(t, page, "Cancel")
				if cancel.Disabled() {
					t.Fatalf("expected an edit to mark the page dirty")
				}
				fynetest.Tap(cancel)
				assertSettingsNotDirty(t, page)
			})
		})
	}
}
