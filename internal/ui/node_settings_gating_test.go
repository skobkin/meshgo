package ui

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// capabilitiesFixture changes what is known about the node under a page.
type capabilitiesFixture struct {
	t       *testing.T
	ui      *uiQueue
	bus     *bus.PubSubBus
	dep     RuntimeDependencies
	spy     *nodeSettingsActionSpy
	current atomic.Pointer[app.NodeCapabilities]
}

func newCapabilitiesFixture(t *testing.T, spy *nodeSettingsActionSpy) *capabilitiesFixture {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := &capabilitiesFixture{t: t, ui: useQueuedUI(t), bus: newListenerTestBus(), spy: spy}
	t.Cleanup(f.bus.Close)
	f.dep = newNodeSettingsRuntimeDeps(spy)
	f.dep.Data.Bus = f.bus
	f.dep.Data.CurrentNodeCapabilities = func() app.NodeCapabilities {
		if current := f.current.Load(); current != nil {
			return *current
		}

		return app.NodeCapabilities{}
	}

	return f
}

// set replaces the capabilities without telling the page.
func (f *capabilitiesFixture) set(source app.NodeCapabilitiesSource) {
	capabilities := app.NewNodeCapabilities(source)
	f.current.Store(&capabilities)
}

// change replaces the capabilities and announces it.
func (f *capabilitiesFixture) change(source app.NodeCapabilitiesSource) {
	f.set(source)
	f.bus.Publish(bus.TopicNodeCapabilities, app.NodeCapabilitiesChanged{})
}

func firmware(version string) app.NodeCapabilitiesSource {
	return app.NodeCapabilitiesSource{Metadata: &generated.DeviceMetadata{
		FirmwareVersion: version,
		HasBluetooth:    true,
		HasWifi:         true,
		HasEthernet:     true,
	}}
}

// show opens a page and waits for its first load.
func (f *capabilitiesFixture) show(
	build func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func()),
	loaded string,
) fyne.CanvasObject {
	f.t.Helper()
	page, open := build(f.dep, &nodeSettingsSaveGate{})
	_ = fynetest.NewTempWindow(f.t, page)
	open()
	f.ui.waitFor(f.t, func() bool { return hasLabelText(page, loaded) })

	return page
}

// gatedContent returns the content of a gated form item. A mark of an
// experimental feature is put right of it.
func gatedContent(t *testing.T, page fyne.CanvasObject, label string) (*fyne.Container, bool) {
	t.Helper()
	content, ok := mustFindFormItem(t, page, label).Widget.(*fyne.Container)
	if ok && len(content.Objects) == 2 {
		if side, isSide := content.Objects[1].(*fyne.Container); isSide && len(marksIn(side)) == 1 {
			content, ok = content.Objects[0].(*fyne.Container)
		}
	}

	return content, ok
}

// gatedField returns the widget of a form item and the note under it.
func gatedField[W fyne.CanvasObject](t *testing.T, page fyne.CanvasObject, label string) (W, string) {
	t.Helper()
	content, ok := gatedContent(t, page, label)
	if !ok || len(content.Objects) != 2 {
		t.Fatalf("%q is not a gated field", label)
	}
	field, ok := content.Objects[0].(W)
	if !ok {
		t.Fatalf("%q holds a %T", label, content.Objects[0])
	}
	note, ok := content.Objects[1].(*widget.Label)
	if !ok {
		t.Fatalf("%q has no note", label)
	}
	if !note.Visible() {
		return field, ""
	}

	return field, note.Text
}

func assertGated(t *testing.T, page fyne.CanvasObject, label string, wantNote string) {
	t.Helper()
	field, note := gatedField[fyne.CanvasObject](t, page, label)
	disableable, ok := field.(fyne.Disableable)
	if !ok {
		t.Fatalf("%q can't be disabled", label)
	}
	// Low importance is the disabled colour, which can't be read.
	if content, _ := gatedContent(t, page, label); content.Objects[1].(*widget.Label).Importance != widget.MediumImportance {
		t.Fatalf("%q: the note isn't of normal importance", label)
	}
	if note != wantNote || disableable.Disabled() != (wantNote != "") {
		t.Fatalf("%q: note %q disabled %t, want note %q", label, note, disableable.Disabled(), wantNote)
	}
}

func TestNodeDisplaySettingsPageFollowsTheFirmware(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	page := f.show(newNodeDisplaySettingsPage, "Reloaded display settings from device.")

	for _, label := range []string{"Always point north", "Use 12-hour time format", "Long node names", "Message bubbles"} {
		assertGated(t, page, label, "")
	}
	bubbles, _ := gatedField[*widget.Check](t, page, "Message bubbles")
	bubbles.SetChecked(true)

	f.change(firmware("2.7.13"))
	f.ui.waitFor(t, func() bool {
		_, note := gatedField[*widget.Check](t, page, "Message bubbles")

		return note != ""
	})
	assertGated(t, page, "Message bubbles", "Requires firmware 2.7.19")
	assertGated(t, page, "Long node names", "")
	assertGated(t, page, "Always point north", "Removed in firmware 2.7.1")

	f.change(firmware("2.7.12"))
	f.ui.waitFor(t, func() bool {
		_, note := gatedField[*widget.Check](t, page, "Long node names")

		return note != ""
	})
	assertGated(t, page, "Long node names", "Requires firmware 2.7.13")
	if !bubbles.Checked || mustFindButtonByText(t, page, "Save").Disabled() {
		t.Fatal("the unsaved edit was lost")
	}
}

func TestNodeDisplaySettingsPageKeepsASetDeprecatedFieldEnabled(t *testing.T) {
	spy := &nodeSettingsActionSpy{display: app.NodeDisplaySettings{CompassNorthTop: true}}
	f := newCapabilitiesFixture(t, spy)
	f.set(firmware("2.8.4"))
	page := f.show(newNodeDisplaySettingsPage, "Reloaded display settings from device.")

	assertGated(t, page, "Always point north", "")
	compass, _ := gatedField[*widget.Check](t, page, "Always point north")
	compass.SetChecked(false)
	assertGated(t, page, "Always point north", "")
}

func TestNodeSettingsPagesDisableFieldsByFirmware(t *testing.T) {
	const newer, older = "2.8.4", "2.6.0"
	for _, tc := range []struct {
		name    string
		build   func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		loaded  string
		version string
		notes   map[string]string
	}{
		{"device", newNodeDeviceSettingsPage, "Reloaded device settings from device.", older,
			map[string]string{"Buzzer mode": "Requires firmware 2.7.0"}},
		{"network", newNodeNetworkSettingsPage, "Network settings loaded.", older,
			map[string]string{"IPv6 enabled": "Requires firmware 2.7.16", "UDP broadcast enabled": ""}},
		{"telemetry", newNodeTelemetrySettingsPage, "Telemetry settings loaded.", older, map[string]string{
			"Device telemetry enabled":   "Requires firmware 2.7.13",
			"Air quality screen enabled": "Requires firmware 2.7.18",
		}},
		{"canned message", newNodeCannedMessageSettingsPage, "Canned message settings loaded.", newer, map[string]string{
			"Enabled":            "Removed in firmware 2.7.0",
			"Allow input source": "Removed in firmware 2.7.0",
		}},
		{"MQTT", newNodeMQTTSettingsPage, "Reloaded MQTT settings from device.", newer,
			map[string]string{mqttJSONLabel: "Removed in firmware 2.8.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
			page := f.show(tc.build, tc.loaded)

			f.change(firmware(tc.version))
			f.ui.waitFor(t, func() bool {
				for label, note := range tc.notes {
					if _, got := gatedField[fyne.CanvasObject](t, page, label); got != note {
						return false
					}
				}

				return true
			})
			for label, note := range tc.notes {
				assertGated(t, page, label, note)
			}
		})
	}
}

func TestNodeCannedMessageSettingsPageKeepsASetInputSourceOfOldFirmwareEnabled(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{
		canned: app.NodeCannedMessageSettings{Enabled: true, AllowInputSource: "rotEnc1"},
	})
	f.set(firmware("2.8.4"))
	page := f.show(newNodeCannedMessageSettingsPage, "Canned message settings loaded.")

	// Firmware 2.7 sets Enabled by itself, so a set value means nothing.
	assertGated(t, page, "Enabled", "Removed in firmware 2.7.0")
	assertGated(t, page, "Allow input source", "")
}

func TestNodeNetworkSettingsPageDisablesMissingHardware(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	source := firmware("2.8.4")
	source.Metadata.HasEthernet = false
	f.set(source)
	page := f.show(newNodeNetworkSettingsPage, "Network settings loaded.")

	assertGated(t, page, "Ethernet enabled", "This device has no Ethernet")
	assertGated(t, page, "Wi-Fi enabled", "")

	source.Metadata.HasEthernet, source.Metadata.HasWifi = true, false
	f.change(source)
	f.ui.waitFor(t, func() bool {
		_, note := gatedField[*widget.Check](t, page, "Wi-Fi enabled")

		return note != ""
	})
	assertGated(t, page, "Wi-Fi enabled", "This device has no Wi-Fi")
	assertGated(t, page, "Ethernet enabled", "")
	for _, label := range []string{"Wi-Fi SSID", "Wi-Fi password"} {
		if !mustFindFormEntry(t, page, label).Disabled() {
			t.Fatalf("%q is enabled", label)
		}
	}
}

func TestNodeMQTTSettingsPageNeedsFirmwareForLocationConsent(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(firmware("2.6.0"))
	page := f.show(newNodeMQTTSettingsPage, "Reloaded MQTT settings from device.")

	grid, ok := mustFindFormItem(t, page, "Map reporting").Widget.(*fyne.Container)
	if !ok || len(grid.Objects) != 2 {
		t.Fatal("expected the map reporting grid")
	}
	enabledBox, ok := grid.Objects[0].(*fyne.Container)
	if !ok {
		t.Fatal("expected the map reporting checkbox")
	}
	enabled := enabledBox.Objects[0].(*widget.Check)
	enabled.SetChecked(true)
	consent, ok := grid.Objects[1].(*fyne.Container)
	if !ok {
		t.Fatal("expected a gated consent checkbox")
	}
	check, note := consent.Objects[0].(*widget.Check), consent.Objects[1].(*widget.Label)
	if !check.Disabled() || note.Text != "Requires firmware 2.6.8" {
		t.Fatalf("disabled %t, note %q", check.Disabled(), note.Text)
	}
}

func TestNodeSettingsPagesOfferRetiredOptionsOnlyIfUsed(t *testing.T) {
	serialModes := []string{"Default", "Simple", "Proto", "Text message", "NMEA", "CalTopo", "WS85", "MS Config"}
	bitrates := []string{"Default", "3200", "2400", "1600", "1400", "1300", "1200", "700", "700B"}
	for _, tc := range []struct {
		name   string
		spy    *nodeSettingsActionSpy
		build  func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		loaded string
		label  string
		held   string
		want   []string
	}{
		{"serial", &nodeSettingsActionSpy{}, newNodeSerialSettingsPage, "Serial settings loaded.", "Mode", "Default", serialModes},
		{"serial Modbus", &nodeSettingsActionSpy{serial: app.NodeSerialSettings{Mode: int32(generated.ModuleConfig_SerialConfig_MODBUS)}},
			newNodeSerialSettingsPage, "Serial settings loaded.", "Mode", "Modbus",
			[]string{"Default", "Simple", "Proto", "Text message", "NMEA", "CalTopo", "WS85", "MS Config", "Modbus"}},
		{"serial log", &nodeSettingsActionSpy{serial: app.NodeSerialSettings{Mode: int32(generated.ModuleConfig_SerialConfig_LOG)}}, //nolint:staticcheck // a node may still use it
			newNodeSerialSettingsPage, "Serial settings loaded.", "Mode", "Log",
			[]string{"Default", "Simple", "Proto", "Text message", "NMEA", "CalTopo", "WS85", "MS Config", "Log"}},
		{"audio", &nodeSettingsActionSpy{}, newNodeAudioSettingsPage, "Audio settings loaded.", "Bitrate", "Default", bitrates},
		{"audio 450", &nodeSettingsActionSpy{audio: app.NodeAudioSettings{Bitrate: int32(generated.ModuleConfig_AudioConfig_CODEC2_450)}},
			newNodeAudioSettingsPage, "Audio settings loaded.", "Bitrate", "450",
			[]string{"Default", "3200", "2400", "1600", "1400", "1300", "1200", "700", "700B", "450"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCapabilitiesFixture(t, tc.spy)
			f.set(firmware("2.8.4"))
			page := f.show(tc.build, tc.loaded)

			options, ok := mustFindFormItem(t, page, tc.label).Widget.(*widget.Select)
			if !ok {
				t.Fatal("expected a select")
			}
			if options.Selected != tc.held || !slices.Equal(options.Options, tc.want) {
				t.Fatalf("selected %q of %q", options.Selected, options.Options)
			}
			// The node's value stays on offer until the save.
			options.SetSelected("Default")
			if !slices.Equal(options.Options, tc.want) {
				t.Fatalf("after a change: %q", options.Options)
			}
		})
	}
}

const longNameTooLong = "Long name is 26 bytes; the node keeps at most 24."

func TestNodeUserSettingsPageLimitsTheLongNameInBytes(t *testing.T) {
	name := strings.Repeat("я", 13)
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{user: app.NodeUserSettings{LongName: name}})
	page := f.show(newNodeUserSettingsPage, "Reloaded user settings from device.")
	unmessageable := mustFindFormCheck(t, page, "Unmessageable")
	save := mustFindButtonByText(t, page, "Save")

	// The limit is 39 bytes while the firmware version is unknown.
	unmessageable.SetChecked(true)
	if save.Disabled() || showsText(page, longNameTooLong) {
		t.Fatal("the name is within the limit")
	}

	f.change(firmware("2.8.4"))
	f.ui.waitFor(t, func() bool { return showsText(page, longNameTooLong) })
	entry, note := gatedField[*widget.Entry](t, page, "Long Name")
	if note != longNameTooLong {
		t.Fatalf("note under the field %q", note)
	}
	if !save.Disabled() || entry.Text != name {
		t.Fatalf("name %q, save disabled %t", entry.Text, save.Disabled())
	}

	entry.SetText(strings.Repeat("я", 12))
	if save.Disabled() || showsText(page, longNameTooLong) {
		t.Fatal("24 bytes fit")
	}
	entry.SetText(strings.Repeat("я", 12) + "  ")
	if save.Disabled() || showsText(page, longNameTooLong) {
		t.Fatal("the spaces around the name aren't sent")
	}
}
