package ui

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// loRaPageNode is the node behind a LoRa page: each load returns the next of
// loads, the last one again, and saves are recorded.
type loRaPageNode struct {
	*nodeSettingsActionSpy

	mu      sync.Mutex
	loads   []app.NodeLoRaSettings
	loadErr []error
	saved   chan app.NodeLoRaSettings
	// hold, if set, keeps a save running until it gets a value.
	hold chan struct{}
}

func newLoRaPageNode(loads ...app.NodeLoRaSettings) *loRaPageNode {
	return &loRaPageNode{
		nodeSettingsActionSpy: &nodeSettingsActionSpy{},
		loads:                 loads,
		saved:                 make(chan app.NodeLoRaSettings, 4),
	}
}

func (n *loRaPageNode) LoadLoRaSettings(context.Context, app.NodeSettingsTarget) (app.NodeLoRaSettings, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var err error
	if len(n.loadErr) > 0 {
		err, n.loadErr = n.loadErr[0], n.loadErr[1:]
	}
	settings := n.loads[0]
	if len(n.loads) > 1 {
		n.loads = n.loads[1:]
	}

	return settings, err
}

func (n *loRaPageNode) SaveLoRaSettings(_ context.Context, _ app.NodeSettingsTarget, settings app.NodeLoRaSettings) error {
	n.saved <- settings
	if n.hold != nil {
		<-n.hold
	}

	return nil
}

func (n *loRaPageNode) awaitSave(t *testing.T) app.NodeLoRaSettings {
	t.Helper()
	select {
	case saved := <-n.saved:
		return saved
	case <-time.After(2 * time.Second):
		t.Fatalf("settings were not saved")

		return app.NodeLoRaSettings{}
	}
}

func openLoRaTestPage(
	t *testing.T,
	node *loRaPageNode,
	capabilities app.NodeCapabilities,
	options ...func(*RuntimeDependencies),
) fyne.CanvasObject {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	dep := newNodeSettingsRuntimeDeps(node.nodeSettingsActionSpy)
	dep.Actions.NodeSettings = node
	dep.Data.CurrentNodeCapabilities = func() app.NodeCapabilities { return capabilities }
	for _, option := range options {
		option(&dep)
	}
	page, onOpened := newNodeLoRaSettingsPage(dep, nil)
	loadNodeSettingsTestPage(t, page, onOpened)

	return page
}

func loRaTestSettings() app.NodeLoRaSettings {
	return app.NodeLoRaSettings{
		UsePreset:   true,
		ModemPreset: app.LoRaModemPresetLongFast,
		Region:      int32(generated.Config_LoRaConfig_US),
		ChannelNum:  5,
		TxEnabled:   true,
		TxPower:     20,
		HopLimit:    3,
	}
}

func mustFindSelect(t *testing.T, page fyne.CanvasObject, label string) *widget.Select {
	t.Helper()
	selectWidget, ok := mustFindFormItem(t, page, label).Widget.(*widget.Select)
	if !ok {
		t.Fatalf("form item %q is not a select", label)
	}

	return selectWidget
}

func hasVisibleText(page fyne.CanvasObject, part string) bool {
	return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
		label, ok := object.(*widget.Label)

		return ok && label.Visible() && strings.Contains(label.Text, part)
	})
}

// loRaTestPresetMap lets EU_868 use LongFast and EU_866 the Lite presets, and
// reserves ITU1_2M for licensed operators.
func loRaTestPresetMap() *generated.LoRaRegionPresetMap {
	return &generated.LoRaRegionPresetMap{
		Groups: []*generated.LoRaPresetGroup{
			{
				DefaultPreset: generated.Config_LoRaConfig_LONG_FAST,
				Presets:       []generated.Config_LoRaConfig_ModemPreset{generated.Config_LoRaConfig_LONG_FAST},
			},
			{
				DefaultPreset: generated.Config_LoRaConfig_LITE_FAST,
				Presets:       []generated.Config_LoRaConfig_ModemPreset{generated.Config_LoRaConfig_LITE_FAST},
			},
			{
				DefaultPreset: generated.Config_LoRaConfig_TINY_FAST,
				Presets:       []generated.Config_LoRaConfig_ModemPreset{generated.Config_LoRaConfig_TINY_FAST},
				LicensedOnly:  true,
			},
		},
		RegionGroups: []*generated.LoRaRegionPresets{
			{Region: generated.Config_LoRaConfig_US, GroupIndex: 0},
			{Region: generated.Config_LoRaConfig_EU_868, GroupIndex: 0},
			{Region: generated.Config_LoRaConfig_EU_866, GroupIndex: 1},
			{Region: generated.Config_LoRaConfig_ITU1_2M, GroupIndex: 2},
		},
	}
}

func TestNodeLoRaPageRepairsPresetAndSlotOnRegionChange(t *testing.T) {
	node := newLoRaPageNode(loRaTestSettings())
	page := openLoRaTestPage(t, node, loRaTestCapabilities("2.8.4", loRaTestPresetMap(), nil))

	fyne.DoAndWait(func() {
		region := mustFindSelect(t, page, "Region frequency plan")
		preset := mustFindSelect(t, page, "Modem preset")
		slot := mustFindFormEntry(t, page, "Frequency slot")

		region.SetSelected("European Union 866MHz")
		if preset.Selected != "Lite - Fast" {
			t.Errorf("preset %q, want the region's default", preset.Selected)
		}
		assertChoices(t, preset.Options, []string{"Lite - Fast"}, []string{"Long Range - Fast"})
		// EU_866 has four slots, and LiteFast hashes to one of them.
		if slot.Text == "5" {
			t.Errorf("expected the slot of the old region to be dropped")
		}

		region.SetSelected("United States")
		if slot.Text != "5" {
			t.Errorf("slot %q, want the node's again", slot.Text)
		}
		region.SetSelected("European Union 866MHz")
		fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	})

	saved := node.awaitSave(t)
	if saved.ChannelNum != 0 || saved.ModemPreset != int32(generated.Config_LoRaConfig_LITE_FAST) {
		t.Errorf("saved slot %d preset %d", saved.ChannelNum, saved.ModemPreset)
	}
}

func TestNodeLoRaPageBlocksLicensedRegionForUnlicensedOwner(t *testing.T) {
	const note = "licensed (amateur radio) operators only"
	unlicensed, licensed := false, true
	cases := map[string]struct {
		licensed *bool
		blocked  bool
	}{
		"unlicensed": {&unlicensed, true},
		"licensed":   {&licensed, false},
		"unknown":    {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			node := newLoRaPageNode(loRaTestSettings())
			page := openLoRaTestPage(t, node, loRaTestCapabilities("2.8.4", loRaTestPresetMap(), tc.licensed))

			fyne.DoAndWait(func() {
				region := mustFindSelect(t, page, "Region frequency plan")
				region.SetSelected("ITU Region 1 / Amateur 2m")
				preset := mustFindSelect(t, page, "Modem preset")
				save := mustFindButtonByText(t, page, "Save")
				if preset.Disabled() != tc.blocked || save.Disabled() != tc.blocked || hasVisibleText(page, note) != tc.blocked {
					t.Errorf("preset disabled %v, save disabled %v, note %v; want all %v",
						preset.Disabled(), save.Disabled(), hasVisibleText(page, note), tc.blocked)
				}
				region.SetSelected("United States")
				if preset.Disabled() || hasVisibleText(page, note) {
					t.Errorf("expected the block to be lifted with the region")
				}
			})
		})
	}
}

func TestNodeLoRaPageCodingRateOverride(t *testing.T) {
	const label = "Coding rate override"
	cases := map[string]struct {
		stored uint32
		choose string
		want   uint32
	}{
		"override":       {0, "4/7", 7},
		"preset default": {7, "Preset default (4/5)", 5},
		// Sent 0, firmware would store 4/5, whatever the preset has.
		"untouched unset":     {0, "", 5},
		"untouched effective": {6, "", 6},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			settings := loRaTestSettings()
			settings.CodingRate = tc.stored
			node := newLoRaPageNode(settings)
			page := openLoRaTestPage(t, node, loRaTestCapabilities("2.7.26", nil, nil))

			fyne.DoAndWait(func() {
				rate := mustFindSelect(t, page, label)
				assertChoices(t, rate.Options, []string{"Preset default (4/5)", "4/6", "4/7", "4/8"}, []string{"4/5"})
				assertSettingsNotDirty(t, page)
				if tc.choose != "" {
					rate.SetSelected(tc.choose)
				} else {
					mustFindCheck(t, page, "TX enabled").SetChecked(false)
				}
				fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			})

			if got := node.awaitSave(t).CodingRate; got != tc.want {
				t.Errorf("saved coding rate %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNodeLoRaPageCodingRateFollowsPresetAndFirmware(t *testing.T) {
	const label = "Coding rate override"
	visible := func(page fyne.CanvasObject) bool {
		return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
			form, ok := object.(*widget.Form)

			return ok && form.Visible() && form.Items[0].Text == label
		})
	}

	t.Run("highest rate", func(t *testing.T) {
		page := openLoRaTestPage(t, newLoRaPageNode(loRaTestSettings()), loRaTestCapabilities("2.7.26", nil, nil))
		fyne.DoAndWait(func() {
			mustFindSelect(t, page, "Modem preset").SetSelected("Long Range - Moderate")
			if rate := mustFindSelect(t, page, label); !rate.Disabled() || rate.Selected != "Preset default (4/8)" {
				t.Errorf("select %q, disabled %v", rate.Selected, rate.Disabled())
			}
		})
	})
	t.Run("old firmware", func(t *testing.T) {
		settings := loRaTestSettings()
		settings.CodingRate = 5
		node := newLoRaPageNode(settings)
		page := openLoRaTestPage(t, node, loRaTestCapabilities("2.7.17", nil, nil))
		fyne.DoAndWait(func() {
			if visible(page) {
				t.Errorf("expected no override before 2.7.18")
			}
			mustFindCheck(t, page, "TX enabled").SetChecked(false)
			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
		})
		if got := node.awaitSave(t).CodingRate; got != 5 {
			t.Errorf("saved coding rate %d, want the node's 5", got)
		}
	})
}

func mustFindCheck(t *testing.T, page fyne.CanvasObject, label string) *widget.Check {
	t.Helper()
	check, ok := mustFindFormItem(t, page, label).Widget.(*widget.Check)
	if !ok {
		t.Fatalf("form item %q is not a check", label)
	}

	return check
}

func TestNodeLoRaPageShowsWhatTheNodeKept(t *testing.T) {
	const adjusted = "The node adjusted them."
	sentBack := loRaTestSettings()
	sentBack.TxEnabled = false
	corrected := sentBack
	corrected.IgnoreMqtt = true

	// What firmware makes of the values which a preset doesn't use.
	filled := sentBack
	filled.CodingRate, filled.SpreadFactor, filled.Bandwidth = 5, 11, 250
	raised := filled
	raised.CodingRate = 7

	cases := map[string]struct {
		version string
		read    app.NodeLoRaSettings
		readErr error
		status  string
		// ignoreMqtt is what the next save sends.
		ignoreMqtt bool
	}{
		"corrected":     {"2.8.4", corrected, nil, adjusted, true},
		"as sent":       {"2.8.4", sentBack, nil, "Saved LoRa settings.", false},
		"read failed":   {"2.8.4", corrected, context.DeadlineExceeded, "reload", false},
		"old firmware":  {"2.7.26", corrected, nil, adjusted, true},
		"old filled":    {"2.7.26", filled, nil, "Saved LoRa settings.", false},
		"no version":    {"", corrected, nil, adjusted, true},
		"unused filled": {"2.8.4", filled, nil, "Saved LoRa settings.", false},
		"other rate":    {"2.8.4", raised, nil, adjusted, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			node := newLoRaPageNode(loRaTestSettings(), tc.read)
			node.loadErr = []error{nil, tc.readErr}
			page := openLoRaTestPage(t, node, loRaTestCapabilities(tc.version, nil, nil))

			fyne.DoAndWait(func() {
				mustFindCheck(t, page, "TX enabled").SetChecked(false)
				fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			})
			node.awaitSave(t)
			waitForCondition(t, func() bool { return hasVisibleText(page, "Saved LoRa settings.") })

			fyne.DoAndWait(func() {
				if !hasVisibleText(page, tc.status) {
					t.Errorf("status lacks %q", tc.status)
				}
				if tc.status != adjusted && hasVisibleText(page, adjusted) {
					t.Errorf("status must not claim an adjustment")
				}
				assertSettingsNotDirty(t, page)
				if got := mustFindCheck(t, page, "Ignore MQTT").Checked; got != tc.ignoreMqtt {
					t.Errorf("Ignore MQTT shows %v, want %v", got, tc.ignoreMqtt)
				}
				mustFindCheck(t, page, "OK to MQTT").SetChecked(true)
				fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			})
			if got := node.awaitSave(t).IgnoreMqtt; got != tc.ignoreMqtt {
				t.Errorf("next save sends ignore_mqtt %v, want %v", got, tc.ignoreMqtt)
			}
		})
	}
}

func TestNodeLoRaPageCodingRateIsRelativeToThePreset(t *testing.T) {
	const label = "Coding rate override"
	t.Run("back to the default", func(t *testing.T) {
		page := openLoRaTestPage(t, newLoRaPageNode(loRaTestSettings()), loRaTestCapabilities("2.7.26", nil, nil))
		fyne.DoAndWait(func() {
			rate := mustFindSelect(t, page, label)
			rate.SetSelected("4/7")
			rate.SetSelected("Preset default (4/5)")
			assertSettingsNotDirty(t, page)
		})
	})
	t.Run("preset change", func(t *testing.T) {
		settings := loRaTestSettings()
		settings.ModemPreset, settings.CodingRate = app.LoRaModemPresetLongModerate, 8
		node := newLoRaPageNode(settings)
		page := openLoRaTestPage(t, node, loRaTestCapabilities("2.7.26", nil, nil))
		fyne.DoAndWait(func() {
			preset := mustFindSelect(t, page, "Modem preset")
			preset.SetSelected("Long Range - Fast")
			preset.SetSelected("Long Range - Moderate")
			assertSettingsNotDirty(t, page)
			preset.SetSelected("Long Range - Fast")
			if rate := mustFindSelect(t, page, label); rate.Selected != "Preset default (4/5)" {
				t.Errorf("rate %q after the preset change", rate.Selected)
			}
			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
		})
		if got := node.awaitSave(t).CodingRate; got != 5 {
			t.Errorf("saved coding rate %d, want 5", got)
		}
	})
}

// getRegionPresetMap of firmware v2.8.4 for the US and the 868 MHz EU regions.
func loRaTestEU868PresetMap() *generated.LoRaRegionPresetMap {
	eu := []generated.Config_LoRaConfig_ModemPreset{
		generated.Config_LoRaConfig_LONG_FAST,
		generated.Config_LoRaConfig_ModemPreset(app.LoRaModemPresetLongSlow),
		generated.Config_LoRaConfig_MEDIUM_SLOW,
		generated.Config_LoRaConfig_MEDIUM_FAST,
		generated.Config_LoRaConfig_SHORT_SLOW,
		generated.Config_LoRaConfig_SHORT_FAST,
		generated.Config_LoRaConfig_LONG_MODERATE,
		generated.Config_LoRaConfig_LITE_FAST,
		generated.Config_LoRaConfig_LITE_SLOW,
		generated.Config_LoRaConfig_NARROW_FAST,
		generated.Config_LoRaConfig_NARROW_SLOW,
	}
	group := func(preset generated.Config_LoRaConfig_ModemPreset) *generated.LoRaPresetGroup {
		return &generated.LoRaPresetGroup{DefaultPreset: preset, Presets: eu}
	}

	return &generated.LoRaRegionPresetMap{
		Groups: []*generated.LoRaPresetGroup{
			group(generated.Config_LoRaConfig_LONG_FAST),
			group(generated.Config_LoRaConfig_LITE_FAST),
			group(generated.Config_LoRaConfig_NARROW_SLOW),
		},
		RegionGroups: []*generated.LoRaRegionPresets{
			{Region: generated.Config_LoRaConfig_EU_868, GroupIndex: 0},
			{Region: generated.Config_LoRaConfig_EU_866, GroupIndex: 1},
			{Region: generated.Config_LoRaConfig_EU_N_868, GroupIndex: 2},
		},
	}
}

func TestNodeLoRaPageSwapsAmongEU868Regions(t *testing.T) {
	node := newLoRaPageNode(loRaTestSettings())
	page := openLoRaTestPage(t, node, loRaTestCapabilities("2.8.4", loRaTestEU868PresetMap(), nil))

	fyne.DoAndWait(func() {
		region := mustFindSelect(t, page, "Region frequency plan")
		preset := mustFindSelect(t, page, "Modem preset")
		for _, step := range []struct{ region, preset string }{
			{"European Union 868MHz", "Long Range - Fast"},
			{"European Union 866MHz", "Lite - Fast"},
			{"European Union 868MHz (Narrow)", "Narrow - Slow"},
		} {
			region.SetSelected(step.region)
			if preset.Selected != step.preset {
				t.Errorf("%s: preset %q, want %q", step.region, preset.Selected, step.preset)
			}
		}
		preset.SetSelected("Long Range - Fast")
		if region.Selected != "European Union 868MHz" {
			t.Errorf("region %q, want the preset's", region.Selected)
		}
		fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	})

	saved := node.awaitSave(t)
	if saved.Region != int32(generated.Config_LoRaConfig_EU_868) || saved.ModemPreset != app.LoRaModemPresetLongFast {
		t.Errorf("saved region %d preset %d", saved.Region, saved.ModemPreset)
	}
}

func TestNodeLoRaPageSavesANodeInALicensedRegion(t *testing.T) {
	unlicensed := false
	settings := loRaTestSettings()
	settings.Region = int32(generated.Config_LoRaConfig_ITU1_2M)
	settings.ModemPreset = int32(generated.Config_LoRaConfig_TINY_FAST)
	node := newLoRaPageNode(settings)
	page := openLoRaTestPage(t, node, loRaTestCapabilities("2.8.4", loRaTestPresetMap(), &unlicensed))

	fyne.DoAndWait(func() {
		mustFindCheck(t, page, "TX enabled").SetChecked(false)
		if !mustFindSelect(t, page, "Modem preset").Disabled() || !hasVisibleText(page, "licensed (amateur radio)") {
			t.Errorf("expected the presets to stay blocked")
		}
		fynetest.Tap(mustFindButtonByText(t, page, "Save"))
	})
	if node.awaitSave(t).TxEnabled {
		t.Errorf("expected transmitting to be switched off")
	}
}

func TestNodeLoRaPageIsDisabledWhileSaving(t *testing.T) {
	node := newLoRaPageNode(loRaTestSettings())
	node.hold = make(chan struct{})
	page := openLoRaTestPage(t, node, loRaTestCapabilities("2.7.26", nil, nil))
	labels := []string{
		"Region frequency plan", "Use modem preset", "Modem preset", "Ignore MQTT", "OK to MQTT", "TX enabled",
		"Override duty cycle", "Hop limit", "Frequency slot", "SX126X RX boosted gain", "Override frequency (MHz)",
		"TX power (dBm)",
	}
	disabled := func(label string) bool {
		item, ok := mustFindFormItem(t, page, label).Widget.(fyne.Disableable)

		return ok && item.Disabled()
	}

	fyne.DoAndWait(func() {
		mustFindCheck(t, page, "TX enabled").SetChecked(false)
		fynetest.Tap(mustFindButtonByText(t, page, "Save"))
		for _, label := range labels {
			if !disabled(label) {
				t.Errorf("%q is enabled during the save", label)
			}
		}
	})
	node.awaitSave(t)
	close(node.hold)
	waitForCondition(t, func() bool { return hasVisibleText(page, "Saved LoRa settings.") })
	// The page enables its fields right after that text, and the test driver doesn't
	// run both sides on one thread.
	waitForCondition(t, func() bool { return !slices.ContainsFunc(labels, disabled) })
}

func TestNodeLoRaPageUses2_8MathWithoutAVersion(t *testing.T) {
	settings := loRaTestSettings()
	settings.Region = int32(generated.Config_LoRaConfig_EU_866)
	settings.ModemPreset = int32(generated.Config_LoRaConfig_LITE_FAST)
	settings.ChannelNum = 0
	page := openLoRaTestPage(t, newLoRaPageNode(settings), loRaTestCapabilities("", loRaTestPresetMap(), nil))

	want := app.LoRaEffectiveRadioFreq(settings, "LiteFast", app.FirmwareVersion2_8)
	fyne.DoAndWait(func() {
		got := mustFindFormEntry(t, page, "Override frequency (MHz)").Text
		if got != strconv.FormatFloat(float64(want), 'f', -1, 32) {
			t.Errorf("frequency %s, want %v", got, want)
		}
	})
}

func TestNodeLoRaPageAppliesLateCapabilities(t *testing.T) {
	const eu866 = "European Union 866MHz"
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	t.Cleanup(messageBus.Close)
	var current atomic.Pointer[app.NodeCapabilities]
	old := loRaTestCapabilities("2.7.26", nil, nil)
	current.Store(&old)
	var nodeID atomic.Value
	nodeID.Store("!00000001")
	settings := loRaTestSettings()
	settings.NodeID = "!00000001"
	page := openLoRaTestPage(t, newLoRaPageNode(settings), old, func(dep *RuntimeDependencies) {
		dep.Data.Bus = messageBus
		dep.Data.LocalNodeID = func() string {
			id, _ := nodeID.Load().(string)

			return id
		}
		dep.Data.CurrentNodeCapabilities = func() app.NodeCapabilities { return *current.Load() }
	})

	fyne.DoAndWait(func() {
		assertChoices(t, mustFindSelect(t, page, "Region frequency plan").Options, nil, []string{eu866})
	})
	next := loRaTestCapabilities("2.8.4", nil, nil)
	current.Store(&next)
	nodeID.Store("!00000002")
	messageBus.Publish(bus.TopicNodeCapabilities, struct{}{})

	waitForCondition(t, func() bool {
		label, ok := mustFindFormItem(t, page, "Node ID").Widget.(*widget.Label)

		return slices.Contains(mustFindSelect(t, page, "Region frequency plan").Options, eu866) &&
			ok && label.Text == "!00000002"
	})
}

// After a cancel or a reload the slot must be dropped again on a region change.
func TestNodeLoRaPageSlotAfterCancelAndReload(t *testing.T) {
	page := openLoRaTestPage(t, newLoRaPageNode(loRaTestSettings()), loRaTestCapabilities("2.8.4", loRaTestPresetMap(), nil))
	moveAway := func(after string) {
		mustFindSelect(t, page, "Region frequency plan").SetSelected("European Union 866MHz")
		if mustFindFormEntry(t, page, "Frequency slot").Text == "5" {
			t.Errorf("%s: the slot of the old region stayed", after)
		}
	}

	fyne.DoAndWait(func() {
		moveAway("load")
		fynetest.Tap(mustFindButtonByText(t, page, "Cancel"))
		moveAway("cancel")
		fynetest.Tap(mustFindButtonByText(t, page, "Reload"))
	})
	waitForCondition(t, func() bool { return hasVisibleText(page, "Reloaded LoRa settings") })
	fyne.DoAndWait(func() { moveAway("reload") })
}

func TestNodeLoRaPageHashesTheChannelName(t *testing.T) {
	settings := loRaTestSettings()
	settings.ChannelNum = 0
	short := settings
	short.ModemPreset = app.LoRaModemPresetShortFast
	capabilities := loRaTestCapabilities("2.7.26", nil, nil)
	slot := func(title string) string {
		return strconv.FormatUint(uint64(app.LoRaEffectiveChannelNum(short, title, capabilities.FirmwareVersion())), 10)
	}
	check := func(t *testing.T, page fyne.CanvasObject, want string) {
		t.Helper()
		mustFindSelect(t, page, "Modem preset").SetSelected("Short Range - Fast")
		if got := mustFindFormEntry(t, page, "Frequency slot").Text; got != want {
			t.Errorf("slot %s, want %s", got, want)
		}
	}

	t.Run("unnamed channel", func(t *testing.T) {
		store := domain.NewChatStore()
		store.UpsertChat(domain.Chat{Key: domain.ChatKeyForChannel(0), Title: "LongFast"})
		page := openLoRaTestPage(t, newLoRaPageNode(settings), capabilities, func(dep *RuntimeDependencies) {
			dep.Data.ChatStore = store
		})
		fyne.DoAndWait(func() { check(t, page, slot("ShortFast")) })
	})
	t.Run("named like the preset", func(t *testing.T) {
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		t.Cleanup(messageBus.Close)
		page := openLoRaTestPage(t, newLoRaPageNode(settings), capabilities, func(dep *RuntimeDependencies) {
			dep.Data.Bus = messageBus
		})
		messageBus.Publish(bus.TopicChannels, domain.ChannelList{
			Items: []domain.ChannelInfo{{Index: 0, Title: "LongFast", Named: true}},
		})
		if slot("LongFast") == slot("ShortFast") {
			t.Fatalf("the two names must differ in their slot")
		}
		// The list arrives on another goroutine; nothing on the page shows it.
		time.Sleep(100 * time.Millisecond)
		fyne.DoAndWait(func() { check(t, page, slot("LongFast")) })
	})
}

func TestNodeLoRaPageShowsALowerRateOfOldFirmware(t *testing.T) {
	const label = "Coding rate override"
	open := func(t *testing.T, preset int32, stored uint32, version string) (*loRaPageNode, fyne.CanvasObject) {
		settings := loRaTestSettings()
		settings.ModemPreset, settings.CodingRate = preset, stored
		node := newLoRaPageNode(settings)

		return node, openLoRaTestPage(t, node, loRaTestCapabilities(version, nil, nil))
	}

	t.Run("lower rate", func(t *testing.T) {
		node, page := open(t, app.LoRaModemPresetLongModerate, 5, "2.7.26")
		fyne.DoAndWait(func() {
			rate := mustFindSelect(t, page, label)
			if rate.Selected != "4/5" || rate.Disabled() {
				t.Errorf("select %q, disabled %v", rate.Selected, rate.Disabled())
			}
			assertSettingsNotDirty(t, page)
			preset := mustFindSelect(t, page, "Modem preset")
			preset.SetSelected("Long Range - Slow")
			if rate.Selected != "Preset default (4/8)" {
				t.Errorf("another preset shows %q", rate.Selected)
			}
			preset.SetSelected("Long Range - Moderate")
			assertSettingsNotDirty(t, page)
			mustFindCheck(t, page, "TX enabled").SetChecked(false)
			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
		})
		if got := node.awaitSave(t).CodingRate; got != 5 {
			t.Errorf("an untouched rate was sent as %d", got)
		}
	})
	t.Run("corrected", func(t *testing.T) {
		node, page := open(t, app.LoRaModemPresetLongModerate, 5, "2.7.26")
		fyne.DoAndWait(func() {
			mustFindSelect(t, page, label).SetSelected("Preset default (4/8)")
			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
		})
		if got := node.awaitSave(t).CodingRate; got != 8 {
			t.Errorf("saved coding rate %d, want 8", got)
		}
	})
	for name, tc := range map[string]struct {
		preset  int32
		stored  uint32
		version string
		want    string
	}{
		"unset":           {app.LoRaModemPresetLongModerate, 0, "2.7.26", "Preset default (4/8)"},
		"the preset's":    {app.LoRaModemPresetLongFast, 5, "2.7.26", "Preset default (4/5)"},
		"ignored by 2.8":  {app.LoRaModemPresetLongModerate, 5, "2.8.4", "Preset default (4/8)"},
		"unset, 4/5 node": {app.LoRaModemPresetLongFast, 0, "2.7.26", "Preset default (4/5)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, page := open(t, tc.preset, tc.stored, tc.version)
			fyne.DoAndWait(func() {
				if got := mustFindSelect(t, page, label).Selected; got != tc.want {
					t.Errorf("select %q, want %q", got, tc.want)
				}
				assertSettingsNotDirty(t, page)
			})
		})
	}
}

// A node with custom settings keeps a preset which may belong to a sibling region.
func TestNodeLoRaPageSwitchingPresetsOnKeepsTheRegion(t *testing.T) {
	for name, presets := range map[string]*generated.LoRaRegionPresetMap{
		"mapped":   loRaTestEU868PresetMap(),
		"unmapped": nil,
	} {
		t.Run(name, func(t *testing.T) {
			settings := loRaTestSettings()
			settings.Region = int32(generated.Config_LoRaConfig_EU_866)
			settings.UsePreset = false
			settings.Bandwidth, settings.SpreadFactor, settings.CodingRate = 125, 9, 7
			node := newLoRaPageNode(settings)
			page := openLoRaTestPage(t, node, loRaTestCapabilities("2.8.4", presets, nil))

			fyne.DoAndWait(func() {
				use := mustFindCheck(t, page, "Use modem preset")
				region := mustFindSelect(t, page, "Region frequency plan")
				use.SetChecked(true)
				if got := mustFindSelect(t, page, "Modem preset").Selected; got != "Lite - Fast" {
					t.Errorf("preset %q, want the region's default", got)
				}
				if region.Selected != "European Union 866MHz" {
					t.Errorf("region moved to %q", region.Selected)
				}
				use.SetChecked(false)
				if region.Selected != "European Union 866MHz" {
					t.Errorf("region stayed at %q", region.Selected)
				}
				assertSettingsNotDirty(t, page)
				use.SetChecked(true)
				fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			})
			saved := node.awaitSave(t)
			if saved.Region != settings.Region || saved.ModemPreset != int32(generated.Config_LoRaConfig_LITE_FAST) {
				t.Errorf("saved region %d preset %d", saved.Region, saved.ModemPreset)
			}
		})
	}
}

// The coding rate of custom settings is the user's, whatever the unused preset does.
func TestNodeLoRaPageRegionChangeKeepsTheCustomCodingRate(t *testing.T) {
	settings := loRaTestSettings()
	settings.Region = int32(generated.Config_LoRaConfig_EU_868)
	settings.UsePreset = false
	settings.Bandwidth, settings.SpreadFactor, settings.CodingRate = 125, 9, 5
	page := openLoRaTestPage(t, newLoRaPageNode(settings), loRaTestCapabilities("2.8.4", loRaTestEU868PresetMap(), nil))

	fyne.DoAndWait(func() {
		mustFindSelect(t, page, "Region frequency plan").SetSelected("European Union 868MHz (Narrow)")
		if got := mustFindFormEntry(t, page, "Coding rate").Text; got != "5" {
			t.Errorf("coding rate %s, want 5", got)
		}
	})
}
