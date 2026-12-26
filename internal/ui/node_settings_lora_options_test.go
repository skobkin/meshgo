package ui

import (
	"slices"
	"testing"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func loRaTestCapabilities(version string, presets *generated.LoRaRegionPresetMap, licensed *bool) app.NodeCapabilities {
	return app.NewNodeCapabilities(app.NodeCapabilitiesSource{
		Metadata:      &generated.DeviceMetadata{FirmwareVersion: version},
		RegionPresets: presets,
		Licensed:      licensed,
	})
}

func assertChoices(t *testing.T, got []string, present, absent []string) {
	t.Helper()
	for _, label := range present {
		if !slices.Contains(got, label) {
			t.Errorf("%q is missing from %q", label, got)
		}
	}
	for _, label := range absent {
		if slices.Contains(got, label) {
			t.Errorf("%q must not be offered in %q", label, got)
		}
	}
}

func TestNodeLoRaRegionChoices(t *testing.T) {
	const (
		ua868 = "Ukraine 868MHz"
		eu866 = "European Union 866MHz"
		ham   = "ITU Region 1 / Amateur 2m"
		eu874 = "European Union 874MHz"
		us    = int32(generated.Config_LoRaConfig_US)
	)
	old := loRaTestCapabilities("2.7.26", nil, nil)
	assertChoices(t, nodeLoRaRegionChoices(old, us), []string{ua868}, []string{eu866, ham, eu874})

	current := loRaTestCapabilities("2.8.4", nil, nil)
	assertChoices(t, nodeLoRaRegionChoices(current, us), []string{eu866, ham}, []string{ua868, eu874})
	// The current values stay, known or not.
	assertChoices(t, nodeLoRaRegionChoices(current, int32(generated.Config_LoRaConfig_EU_874), 99),
		[]string{eu874, "Unknown (99)"}, nil)
	assertChoices(t, nodeLoRaRegionChoices(app.NodeCapabilities{}, us), []string{ua868, eu866, ham}, []string{eu874})
}

func TestNodeLoRaPresetChoices(t *testing.T) {
	const (
		longFast  = "Long Range - Fast"
		shortFast = "Short Range - Fast"
		liteFast  = "Lite - Fast"
		turbo     = "Medium Range - Turbo"
		vls       = "Very Long Range - Slow"
	)
	us := generated.Config_LoRaConfig_US
	long := int32(generated.Config_LoRaConfig_LONG_FAST)

	old := loRaTestCapabilities("2.7.26", nil, nil)
	assertChoices(t, nodeLoRaPresetChoices(old, us, long), []string{longFast}, []string{liteFast, turbo, vls})

	// Without a map, the Lite presets are legal in their region only.
	unmapped := loRaTestCapabilities("2.8.4", nil, nil)
	assertChoices(t, nodeLoRaPresetChoices(unmapped, us, long), []string{turbo}, []string{liteFast})
	assertChoices(t, nodeLoRaPresetChoices(unmapped, generated.Config_LoRaConfig_EU_866, long), []string{liteFast}, nil)

	mapped := loRaTestCapabilities("2.8.4", &generated.LoRaRegionPresetMap{
		Groups: []*generated.LoRaPresetGroup{{
			DefaultPreset: generated.Config_LoRaConfig_SHORT_FAST,
			Presets:       []generated.Config_LoRaConfig_ModemPreset{generated.Config_LoRaConfig_SHORT_FAST},
		}},
		RegionGroups: []*generated.LoRaRegionPresets{{Region: us}},
	}, nil)
	assertChoices(t, nodeLoRaPresetChoices(mapped, us, int32(generated.Config_LoRaConfig_SHORT_FAST)),
		[]string{shortFast}, []string{longFast, turbo})
	// The current values stay, legal or not.
	assertChoices(t, nodeLoRaPresetChoices(mapped, us, long, 99), []string{shortFast, longFast, "Unknown (99)"}, nil)
}

func TestNodeLoRaChannelName(t *testing.T) {
	node := app.NodeLoRaSettings{UsePreset: true, ModemPreset: app.LoRaModemPresetLongFast}
	// A channel without its own name is listed under the preset's one.
	if got := nodeLoRaChannelName("LongFast", node); got != "" {
		t.Errorf("unnamed channel %q, want no name", got)
	}
	if got := nodeLoRaChannelName("Ops", node); got != "Ops" {
		t.Errorf("name %q, want Ops", got)
	}
}
