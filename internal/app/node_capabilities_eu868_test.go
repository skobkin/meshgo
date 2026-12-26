package app

import (
	"testing"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// getRegionPresetMap of firmware v2.8.4 for the US and the 868 MHz EU regions,
// which all list the same presets.
func realLoRaPresetMap() *generated.LoRaRegionPresetMap {
	eu := []generated.Config_LoRaConfig_ModemPreset{
		generated.Config_LoRaConfig_LONG_FAST,
		generated.Config_LoRaConfig_ModemPreset(LoRaModemPresetLongSlow),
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

// Firmware restores the old config if a new region comes with a sibling's preset.
func TestPresetForRegionChangeAmongEU868Regions(t *testing.T) {
	const (
		eu868  = generated.Config_LoRaConfig_EU_868
		eu866  = generated.Config_LoRaConfig_EU_866
		euN868 = generated.Config_LoRaConfig_EU_N_868
	)
	capabilities := NewNodeCapabilities(NodeCapabilitiesSource{
		Metadata:      &generated.DeviceMetadata{FirmwareVersion: "2.8.4"},
		RegionPresets: realLoRaPresetMap(),
	})
	for _, tc := range []struct {
		previous, next generated.Config_LoRaConfig_RegionCode
		current, want  generated.Config_LoRaConfig_ModemPreset
	}{
		{eu868, eu866, generated.Config_LoRaConfig_LONG_FAST, generated.Config_LoRaConfig_LITE_FAST},
		{eu868, euN868, generated.Config_LoRaConfig_MEDIUM_FAST, generated.Config_LoRaConfig_NARROW_SLOW},
		{eu866, eu868, generated.Config_LoRaConfig_LITE_SLOW, generated.Config_LoRaConfig_LONG_FAST},
		{euN868, eu868, generated.Config_LoRaConfig_NARROW_FAST, generated.Config_LoRaConfig_LONG_FAST},
		{eu868, eu866, generated.Config_LoRaConfig_LITE_SLOW, generated.Config_LoRaConfig_LITE_SLOW},
	} {
		if got := capabilities.PresetForRegionChange(tc.previous, tc.next, tc.current); got != tc.want {
			t.Errorf("%v to %v with %v: %v, want %v", tc.previous, tc.next, tc.current, got, tc.want)
		}
	}
}
