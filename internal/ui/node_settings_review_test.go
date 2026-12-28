package ui

import (
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// downloading makes the fixture's node download. The returned func ends it.
func (f *capabilitiesFixture) downloading() func() {
	set := f.downloads()

	return func() { set(true) }
}

// downloads is downloading for more than one download: the returned func says
// whether the channels of the node are ready, and announces it.
func (f *capabilitiesFixture) downloads() (setReady func(bool)) {
	var ready atomic.Bool
	f.dep.Data.CurrentDownloadStatus = func() busmsg.DownloadStatus {
		return busmsg.DownloadStatus{ChannelsReady: ready.Load()}
	}

	return func(next bool) {
		ready.Store(next)
		f.bus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	}
}

func TestNodeTabLoadsAPageAfterTheDownload(t *testing.T) {
	noHardware := firmware("2.8.4")
	noHardware.Metadata.HasBluetooth, noHardware.Metadata.HasWifi, noHardware.Metadata.HasEthernet = false, false, false

	for _, tc := range []struct {
		section, tab string
		unavailable  app.NodeCapabilitiesSource
		loads        func(*nodeSettingsActionSpy) int32
	}{
		{"Module configuration", "Serial", excluding(generated.ExcludedModules_SERIAL_CONFIG),
			func(s *nodeSettingsActionSpy) int32 { return s.loadSerialCalls.Load() }},
		{"Device configuration", "Network", noHardware,
			func(s *nodeSettingsActionSpy) int32 { return s.loadNetworkCalls.Load() }},
		{"Device configuration", "Bluetooth", noHardware,
			func(s *nodeSettingsActionSpy) int32 { return s.loadBluetoothCalls.Load() }},
	} {
		// What becomes known may also be nothing, as with another node.
		for name, next := range map[string]app.NodeCapabilitiesSource{"known": firmware("2.8.4"), "unknown": {}} {
			t.Run(tc.tab+" "+name, func(t *testing.T) {
				f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
				finishDownload := f.downloading()
				f.set(tc.unavailable)
				tab := f.nodeTab()
				selectTabs(t, tab, tc.section)
				selectTabs(t, tab, tc.tab)
				_, item := mustFindTab(t, tab, tc.tab)
				reload := mustFindButtonByText(t, item.Content, "Reload")

				f.change(next)
				f.ui.waitFor(t, func() bool { return pageNote(t, tab, tc.tab) == "" })
				// A started load disables the button until its result is run.
				if reload.Disabled() || tc.loads(f.spy) != 0 {
					t.Fatal("loaded in the middle of the download")
				}

				finishDownload()
				f.ui.waitFor(t, func() bool { return tc.loads(f.spy) == 1 })
			})
		}
	}
}

func TestNodeTabExcludedModules(t *testing.T) {
	modules := map[string]generated.ExcludedModules{
		"MQTT":                  generated.ExcludedModules_MQTT_CONFIG,
		"Serial":                generated.ExcludedModules_SERIAL_CONFIG,
		"External notification": generated.ExcludedModules_EXTNOTIF_CONFIG,
		"Store & Forward":       generated.ExcludedModules_STOREFORWARD_CONFIG,
		"Range test":            generated.ExcludedModules_RANGETEST_CONFIG,
		"Telemetry":             generated.ExcludedModules_TELEMETRY_CONFIG,
		"Canned Message":        generated.ExcludedModules_CANNEDMSG_CONFIG,
		"Audio":                 generated.ExcludedModules_AUDIO_CONFIG,
		"Remote Hardware":       generated.ExcludedModules_REMOTEHARDWARE_CONFIG,
		"Neighbor Info":         generated.ExcludedModules_NEIGHBORINFO_CONFIG,
		"Ambient Lighting":      generated.ExcludedModules_AMBIENTLIGHTING_CONFIG,
		"Detection Sensor":      generated.ExcludedModules_DETECTIONSENSOR_CONFIG,
		"Paxcounter":            generated.ExcludedModules_PAXCOUNTER_CONFIG,
		"Status Message":        generated.ExcludedModules_STATUSMESSAGE_CONFIG,
		"TAK":                   generated.ExcludedModules_TAK_CONFIG,
	}
	for excluded, bit := range modules {
		t.Run(excluded, func(t *testing.T) {
			f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
			source := excluding(bit)
			role := generated.Config_DeviceConfig_TAK
			source.Role = &role
			f.set(source)
			tab := f.nodeTab()
			for title := range modules {
				want := ""
				if title == excluded {
					want = excludedNote
				}
				if got := pageNote(t, tab, title); got != want {
					t.Errorf("%s: note %q, want %q", title, got, want)
				}
			}
		})
	}
}

func TestNodeSecuritySettingsPageWithoutSignatureSupportKeepsThePolicy(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(signing())
	page := f.show(newNodeSecuritySettingsPage, "Reloaded security settings from device.")
	policy, _ := gatedField[*widget.Select](t, page, "Packet authenticity")
	policy.SetSelected(balancedLabel)

	f.change(firmware("2.8.4"))
	f.ui.waitFor(t, func() bool { return policy.Disabled() })
	fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	f.ui.waitFor(t, func() bool { return hasLabelText(page, "Saved security settings.") })
	if saved := f.spy.savedSecurity.Load(); saved.PacketSignaturePolicy != 0 {
		t.Fatalf("saved policy %d", saved.PacketSignaturePolicy)
	}
}

func TestNodeSecuritySettingsPageDropsAStrictConfirmationWithoutSupport(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(signing())
	var window fyne.Window
	f.dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
	page, open := newNodeSecuritySettingsPage(f.dep, &nodeSettingsSaveGate{})
	window = fynetest.NewTempWindow(t, page)
	window.Resize(fyne.NewSize(800, 900))
	open()
	f.ui.waitFor(t, func() bool { return hasLabelText(page, "Reloaded security settings from device.") })
	policy, _ := gatedField[*widget.Select](t, page, "Packet authenticity")

	policy.SetSelected(strictLabel)
	f.set(firmware("2.8.4"))
	fynetest.Tap(mustFindLaidOutButton(t, window.Canvas().Overlays().Top(), "Enable Strict"))
	if policy.Selected != compatibleLabel {
		t.Fatalf("selected %q", policy.Selected)
	}
}

func TestNodeDisplaySettingsSaveKeepsNameAndBubbleSettings(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{
		display: app.NodeDisplaySettings{UseLongNodeName: true, EnableMessageBubbles: true},
	})
	page := f.show(newNodeDisplaySettingsPage, "Reloaded display settings from device.")
	compass, _ := gatedField[*widget.Check](t, page, "Always point north")
	compass.SetChecked(true)
	save := mustFindButtonByText(t, page, "Save")
	fynetest.Tap(save)
	f.ui.waitFor(t, func() bool { return f.spy.savedDisplay.Load() != nil && hasLabelText(page, "Saved display settings.") })
	if saved := f.spy.savedDisplay.Load(); !saved.UseLongNodeName || !saved.EnableMessageBubbles {
		t.Fatalf("saved %+v", saved)
	}

	for _, label := range []string{"Long node names", "Message bubbles"} {
		check, _ := gatedField[*widget.Check](t, page, label)
		check.SetChecked(false)
	}
	f.spy.savedDisplay.Store(nil)
	fynetest.Tap(save)
	f.ui.waitFor(t, func() bool { return f.spy.savedDisplay.Load() != nil })
	if saved := f.spy.savedDisplay.Load(); saved.UseLongNodeName || saved.EnableMessageBubbles {
		t.Fatalf("saved %+v", saved)
	}
}

func TestNodeSettingsPagesKeepUnlistedValues(t *testing.T) {
	const unlisted = 99
	spy := &nodeSettingsActionSpy{
		serial: app.NodeSerialSettings{Mode: unlisted},
		audio:  app.NodeAudioSettings{Bitrate: unlisted},
	}
	for _, tc := range []struct {
		build                func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())
		loaded, label, other string
		saved                func() (int32, bool)
	}{
		{newNodeSerialSettingsPage, "Serial settings loaded.", "Mode", "Echo enabled", func() (int32, bool) {
			if saved := spy.savedSerial.Load(); saved != nil {
				return saved.Mode, true
			}

			return 0, false
		}},
		{newNodeAudioSettingsPage, "Audio settings loaded.", "Bitrate", "Codec2 enabled", func() (int32, bool) {
			if saved := spy.savedAudio.Load(); saved != nil {
				return saved.Bitrate, true
			}

			return 0, false
		}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f := newCapabilitiesFixture(t, spy)
			f.set(firmware("2.8.4"))
			page := f.show(tc.build, tc.loaded)
			options, ok := mustFindFormItem(t, page, tc.label).Widget.(*widget.Select)
			if !ok {
				t.Fatal("expected a select")
			}
			if options.Selected != "Custom (99)" || options.Options[len(options.Options)-1] != "Custom (99)" {
				t.Fatalf("selected %q of %q", options.Selected, options.Options)
			}
			mustFindFormCheck(t, page, tc.other).SetChecked(true)
			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			f.ui.waitFor(t, func() bool {
				_, ok := tc.saved()

				return ok
			})
			if got, _ := tc.saved(); got != unlisted {
				t.Fatalf("saved %d", got)
			}
		})
	}
}

func mapReportingFields(t *testing.T, page fyne.CanvasObject) (enabled, consent *widget.Check) {
	t.Helper()
	grid, ok := mustFindFormItem(t, page, "Map reporting").Widget.(*fyne.Container)
	if !ok || len(grid.Objects) != 2 {
		t.Fatal("expected the map reporting grid")
	}
	check := func(object fyne.CanvasObject) *widget.Check {
		box, ok := object.(*fyne.Container)
		if !ok {
			t.Fatal("expected a box")
		}
		field, ok := box.Objects[0].(*widget.Check)
		if !ok {
			t.Fatal("expected a checkbox")
		}

		return field
	}

	return check(grid.Objects[0]), check(grid.Objects[1])
}

func TestNodeMQTTSettingsPageConsentFollowsMapReportingAndSaving(t *testing.T) {
	saves := make(chan struct{})
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{mqttSaves: saves})
	f.set(firmware("2.8.4"))
	page := f.show(newNodeMQTTSettingsPage, "Reloaded MQTT settings from device.")
	enabled, consent := mapReportingFields(t, page)

	if !consent.Disabled() {
		t.Fatal("enabled without map reporting")
	}
	enabled.SetChecked(true)
	if consent.Disabled() {
		t.Fatal("disabled with map reporting")
	}
	consent.SetChecked(true)
	fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	disabled := consent.Disabled()
	saves <- struct{}{}
	f.ui.waitFor(t, func() bool { return !consent.Disabled() })
	if !disabled {
		t.Fatal("enabled during the save")
	}
}

func TestNodeMQTTSettingsPageKeepsMapReportingLevel(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	f.set(firmware("2.6.0"))
	page, open := newNodeMQTTSettingsPage(f.dep, &nodeSettingsSaveGate{})
	window := fynetest.NewTempWindow(t, page)
	window.Resize(fyne.NewSize(420, 900))
	open()
	f.ui.waitFor(t, func() bool { return hasLabelText(page, "Reloaded MQTT settings from device.") })

	enabled, consent := mapReportingFields(t, page)
	position := fyne.CurrentApp().Driver().AbsolutePositionForObject
	if got, want := position(enabled).Y, position(consent).Y; got != want {
		t.Fatalf("checkboxes at %v and %v", got, want)
	}
}

func TestNodeMQTTSettingsPageKeepsASetJSONFlagEditable(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{mqtt: app.NodeMQTTSettings{JSONEnabled: true}})
	f.set(firmware("2.8.4"))
	page := f.show(newNodeMQTTSettingsPage, "Reloaded MQTT settings from device.")

	field, _ := gatedField[*widget.Check](t, page, mqttJSONLabel)
	// A mistaken click can be undone before the save.
	for _, checked := range []bool{false, true} {
		field.SetChecked(checked)
		assertGated(t, page, mqttJSONLabel, "")
	}
	field.SetChecked(false)
	fynetest.Tap(mustFindButtonByText(t, page, "Cancel"))
	assertGated(t, page, mqttJSONLabel, "")
	if !field.Checked {
		t.Fatal("Cancel didn't restore the node's value")
	}
}

func TestNodeMQTTSettingsPageKeepsAnUnsavedJSONFlagEditable(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	page := f.show(newNodeMQTTSettingsPage, "Reloaded MQTT settings from device.")
	field, _ := gatedField[*widget.Check](t, page, mqttJSONLabel)
	field.SetChecked(true)

	f.change(firmware("2.8.4"))
	f.ui.runNext(t)
	assertGated(t, page, mqttJSONLabel, "")

	field.SetChecked(false)
	assertGated(t, page, mqttJSONLabel, "Removed in firmware 2.8.0")
}
