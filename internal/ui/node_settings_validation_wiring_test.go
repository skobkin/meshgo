package ui

import (
	"context"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

func mustFindFormCheck(t *testing.T, root fyne.CanvasObject, label string) *widget.Check {
	t.Helper()

	check, ok := mustFindFormItem(t, root, label).Widget.(*widget.Check)
	if !ok {
		t.Fatalf("form item %q is not a checkbox", label)
	}

	return check
}

func TestNodeSettingsFieldsShowValidationErrors(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	const (
		unsigned = "must be an integer from 0 to 4294967295"
		signed   = "must be an integer from -2147483648 to 2147483647"
		ipv4     = "must be a dotted-decimal IPv4 address"
	)

	type field struct {
		label   string
		bad     string
		message string
		good    string
		signed  bool
	}
	number := func(labels ...string) []field {
		var out []field
		for _, label := range labels {
			out = append(out, field{label: label, bad: "x", message: unsigned, good: "1"})
		}

		return out
	}
	signedNumber := func(labels ...string) []field {
		var out []field
		for _, label := range labels {
			out = append(out, field{label: label, bad: "x", message: signed, good: "-1", signed: true})
		}

		return out
	}
	enable := func(labels ...string) func(*testing.T, fyne.CanvasObject) {
		return func(t *testing.T, page fyne.CanvasObject) {
			for _, label := range labels {
				mustFindFormCheck(t, page, label).SetChecked(true)
			}
		}
	}

	pages := []struct {
		name   string
		build  func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		setup  func(*testing.T, fyne.CanvasObject)
		fields []field
	}{
		{name: "ambient lighting", build: newNodeAmbientLightingSettingsPage, fields: number("Current", "Red", "Green", "Blue")},
		{name: "audio", build: newNodeAudioSettingsPage, fields: number("PTT pin", "I2S WS", "I2S SD", "I2S DIN", "I2S SCK")},
		{name: "canned message", build: newNodeCannedMessageSettingsPage, fields: append(
			number("Input broker pin A", "Input broker pin B", "Input broker pin press"),
			signedNumber("Input broker event CW", "Input broker event CCW", "Input broker event press")...,
		)},
		{name: "detection sensor", build: newNodeDetectionSensorSettingsPage, fields: number("Monitor pin")},
		{name: "external notification", build: newNodeExternalNotificationSettingsPage, fields: number("Output LED GPIO", "Output buzzer GPIO", "Output vibra GPIO")},
		{name: "paxcounter", build: newNodePaxcounterSettingsPage, fields: signedNumber("Wi-Fi threshold", "BLE threshold")},
		{name: "serial", build: newNodeSerialSettingsPage, fields: number("RX GPIO", "TX GPIO", "Timeout")},
		{name: "store and forward", build: newNodeStoreForwardSettingsPage, fields: number("Records", "History return max", "History return window")},
		{name: "remote hardware", build: newNodeRemoteHardwareSettingsPage, fields: []field{
			{label: "Available pins", bad: "1, x", message: unsigned, good: "1, 2"},
		}},
		{name: "network", build: newNodeNetworkSettingsPage, fields: []field{
			{label: "IPv4 address", bad: "x", message: ipv4, good: "10.0.0.2"},
			{label: "IPv4 gateway", bad: "x", message: ipv4, good: "10.0.0.1"},
			{label: "IPv4 subnet", bad: "x", message: ipv4, good: "255.0.0.0"},
			{label: "IPv4 DNS", bad: "x", message: ipv4, good: "10.0.0.1"},
		}},
		{name: "device", build: newNodeDeviceSettingsPage, fields: []field{
			{label: "Button GPIO", bad: "x", message: "button GPIO must be a non-negative integer", good: "1"},
			{label: "Buzzer GPIO", bad: "x", message: "buzzer GPIO must be a non-negative integer", good: "1"},
		}},
		{
			name:  "position",
			build: newNodePositionSettingsPage,
			setup: enable("Smart position enabled", "Use fixed position"),
			fields: []field{
				{label: "Smart minimum distance (meters)", bad: "x", message: "smart minimum distance must be a non-negative integer", good: "1"},
				{label: "Fixed latitude", bad: "91", message: "fixed latitude must be between -90 and 90", good: "1"},
				{label: "Fixed longitude", bad: "181", message: "fixed longitude must be between -180 and 180", good: "1"},
				{label: "Fixed altitude (meters)", bad: "x", message: "fixed altitude must be an integer", good: "-1", signed: true},
				{label: "GPS RX GPIO", bad: "x", message: "GPS RX GPIO must be a non-negative integer", good: "1"},
				{label: "GPS TX GPIO", bad: "x", message: "GPS TX GPIO must be a non-negative integer", good: "1"},
				{label: "GPS EN GPIO", bad: "x", message: "GPS EN GPIO must be a non-negative integer", good: "1"},
			},
		},
		{
			name:  "power",
			build: newNodePowerSettingsPage,
			setup: enable("ADC multiplier override"),
			fields: []field{
				{label: "ADC multiplier override ratio", bad: "0", message: "ADC multiplier override ratio must be greater than zero", good: "2"},
				{label: "Battery INA 2xx I2C address", bad: "x", message: "battery INA 2xx I2C address must be a non-negative integer", good: "1"},
			},
		},
		{name: "bluetooth", build: newNodeBluetoothSettingsPage, fields: []field{
			{label: "Fixed PIN", bad: "12", message: "fixed PIN must be 6 digits", good: "123456"},
		}},
		{name: "LoRa", build: newNodeLoRaSettingsPage, fields: []field{
			{label: "Bandwidth", bad: "x", message: "bandwidth must be a non-negative integer", good: "250"},
			{label: "Spread factor", bad: "x", message: "spread factor must be a non-negative integer", good: "11"},
			{label: "Coding rate", bad: "x", message: "coding rate must be a non-negative integer", good: "5"},
			{label: "Frequency slot", bad: "x", message: "frequency slot must be a non-negative integer", good: "1"},
			{label: "Override frequency (MHz)", bad: "x", message: "override frequency must be a number", good: "1"},
			{label: "TX power (dBm)", bad: "x", message: "TX power must be an integer", good: "-1", signed: true},
		}},
		{name: "security", build: newNodeSecuritySettingsPage, fields: []field{
			{label: "Admin keys (base64, one key per line)", bad: "??", message: "admin key #1 is not valid base64", good: encodeNodeSettingsKeyBase64(make([]byte, 32))},
		}},
		{name: "MQTT", build: newNodeMQTTSettingsPage, fields: []field{
			{label: "Address", bad: strings.Repeat("a", 64), message: "address must be at most 63 characters", good: "host"},
			{label: "Username", bad: strings.Repeat("a", 64), message: "username must be at most 63 characters", good: "user"},
			{label: "Password", bad: strings.Repeat("a", 64), message: "password must be at most 63 characters", good: "pass"},
			{label: "Root topic", bad: strings.Repeat("a", 32), message: "root topic must be at most 31 characters", good: "msh"},
		}},
	}

	for _, tt := range pages {
		t.Run(tt.name, func(t *testing.T) {
			page, onOpened := tt.build(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
			loadNodeSettingsTestPage(t, page, onOpened)

			fyne.DoAndWait(func() {
				if tt.setup != nil {
					tt.setup(t, page)
				}
				for _, f := range tt.fields {
					entry := mustFindFormEntry(t, page, f.label)
					typeAndLeave(entry, f.bad)
					assertRenderedText(t, page, f.message, true)

					typeAndLeave(entry, f.good)
					assertRenderedText(t, page, f.message, false)
					if f.signed && entry.Validate() != nil {
						t.Errorf("expected %q to accept %q: %v", f.label, f.good, entry.Validate())
					}
				}
			})
		})
	}
}

func TestNodeLoRaSettingsManualModemFieldsIgnoredWithPreset(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeLoRaSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		usePreset := mustFindFormCheck(t, page, "Use modem preset")
		labels := []string{"Bandwidth", "Spread factor", "Coding rate"}
		for _, label := range labels {
			typeAndLeave(mustFindFormEntry(t, page, label), "x")
		}
		for _, preset := range []bool{true, false} {
			usePreset.SetChecked(preset)
			for _, label := range labels {
				if isMarkedRequired(mustFindFormItem(t, page, label)) == preset {
					t.Errorf("unexpected %q marker with preset=%t", label, preset)
				}
				if err := mustFindFormEntry(t, page, label).Validate(); (err == nil) != preset {
					t.Errorf("unexpected %q validation with preset=%t: %v", label, preset, err)
				}
			}
		}
	})
}

func TestNodeLoRaSettingsAutomaticValuesAreNotValidated(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodeLoRaSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		// Save sends 0 for automatic values whatever the field shows.
		for _, label := range []string{"Frequency slot", "Override frequency (MHz)"} {
			if err := mustFindFormEntry(t, page, label).Validator("x"); err != nil {
				t.Errorf("expected automatic %q not to be validated: %v", label, err)
			}
		}
	})
}

func TestNodePowerSettingsOverrideRevalidatesRatio(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	page, onOpened := newNodePowerSettingsPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	fyne.DoAndWait(func() {
		override := mustFindFormCheck(t, page, "ADC multiplier override")
		item := mustFindFormItem(t, page, "ADC multiplier override ratio")
		entry := mustFindFormEntry(t, page, "ADC multiplier override ratio")

		const message = "ADC multiplier override ratio must be a number"
		override.SetChecked(true)
		typeAndLeave(entry, "x")
		for _, enabled := range []bool{true, false, true} {
			override.SetChecked(enabled)
			if isMarkedRequired(item) != enabled {
				t.Errorf("unexpected marker with override=%t: %q", enabled, item.Text)
			}
			assertRenderedText(t, page, message, enabled)
		}
	})
}

type populatedSettingsSpy struct {
	*nodeSettingsActionSpy
}

func (populatedSettingsSpy) LoadPositionSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodePositionSettings, error) {
	latitude, longitude, altitude := 55.75, 37.61, int32(150)

	return app.NodePositionSettings{
		NodeID:        target.NodeID,
		FixedPosition: true,
		FixedLatitude: &latitude, FixedLongitude: &longitude, FixedAltitude: &altitude,
		RxGPIO: 12,
	}, nil
}

func (populatedSettingsSpy) LoadAmbientLightingSettings(_ context.Context, target app.NodeSettingsTarget) (app.NodeAmbientLightingSettings, error) {
	return app.NodeAmbientLightingSettings{NodeID: target.NodeID, LEDState: true, Current: 10, Red: 20}, nil
}

func TestNodeSettingsCancelAndReloadClearErrors(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	tests := []struct {
		name    string
		build   func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		label   string
		loaded  string
		message string
	}{
		{name: "custom page", build: newNodePositionSettingsPage, label: "GPS RX GPIO", loaded: "12", message: "GPS RX GPIO must be a non-negative integer"},
		{name: "managed page", build: newNodeAmbientLightingSettingsPage, label: "Red", loaded: "20", message: "must be an integer from 0 to 4294967295"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spy := &nodeSettingsActionSpy{}
			dep := newNodeSettingsRuntimeDeps(spy)
			dep.Actions.NodeSettings = populatedSettingsSpy{spy}
			page, onOpened := tt.build(dep, nil)
			loadNodeSettingsTestPage(t, page, onOpened)

			var entry *widget.Entry
			var cancel *widget.Button
			fyne.DoAndWait(func() {
				entry = mustFindFormEntry(t, page, tt.label)
				cancel = mustFindButtonByText(t, page, "Cancel")
				assertSettingsNotDirty(t, page)
				if entry.Text != tt.loaded {
					t.Fatalf("unexpected loaded value %q", entry.Text)
				}

				typeAndLeave(entry, "x")
				assertRenderedText(t, page, tt.message, true)
				fynetest.Tap(cancel)
				assertRenderedText(t, page, tt.message, false)
				assertSettingsNotDirty(t, page)

				typeAndLeave(entry, "x")
				assertRenderedText(t, page, tt.message, true)
				fynetest.Tap(mustFindButtonByText(t, page, "Reload"))
			})
			waitForCondition(t, func() bool { return entry.Text == tt.loaded && cancel.Disabled() })
			fyne.DoAndWait(func() {
				assertRenderedText(t, page, tt.message, false)
				assertSettingsNotDirty(t, page)
			})
		})
	}
}
