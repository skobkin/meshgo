package app

import (
	"testing"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestLoRaFirmwareOfAnUnknownVersion(t *testing.T) {
	plain := loRaPresetSettings(generated.Config_LoRaConfig_US, generated.Config_LoRaConfig_LONG_FAST)
	mapped := NewNodeCapabilities(NodeCapabilitiesSource{RegionPresets: realLoRaPresetMap()})
	for _, tc := range []struct {
		name         string
		capabilities NodeCapabilities
		settings     NodeLoRaSettings
		want         FirmwareVersion
	}{
		{"nothing tells", NodeCapabilities{}, plain, 0},
		{"sent a preset map", mapped, plain, FirmwareVersion2_8},
		{"2.8 region", NodeCapabilities{}, loRaPresetSettings(generated.Config_LoRaConfig_EU_866, generated.Config_LoRaConfig_LONG_FAST), FirmwareVersion2_8},
		{"2.8 preset", NodeCapabilities{}, loRaPresetSettings(generated.Config_LoRaConfig_US, generated.Config_LoRaConfig_MEDIUM_TURBO), FirmwareVersion2_8},
		{"2.7 preset", NodeCapabilities{}, loRaPresetSettings(generated.Config_LoRaConfig_US, generated.Config_LoRaConfig_LONG_TURBO), 0},
		{
			"known version wins",
			NewNodeCapabilities(NodeCapabilitiesSource{Metadata: &generated.DeviceMetadata{FirmwareVersion: "2.7.26"}}),
			loRaPresetSettings(generated.Config_LoRaConfig_EU_866, generated.Config_LoRaConfig_LONG_FAST),
			firmware2_7_26,
		},
	} {
		if got := tc.capabilities.LoRaFirmware(tc.settings); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

// Before 2.8 applyModemConfig falls back to LongFast if the bandwidth is wider
// than the region.
func TestLoRaTooWideBeforeFirmware2_8(t *testing.T) {
	for _, preset := range []generated.Config_LoRaConfig_ModemPreset{
		generated.Config_LoRaConfig_SHORT_TURBO, generated.Config_LoRaConfig_LONG_TURBO,
	} {
		settings := loRaPresetSettings(generated.Config_LoRaConfig_EU_868, preset)
		assertMHz(t, LoRaEffectiveRadioFreq(settings, "Custom", firmware2_7_26), 869.525)
	}
	custom := NodeLoRaSettings{Region: int32(generated.Config_LoRaConfig_EU_868), Bandwidth: 500}
	assertMHz(t, LoRaEffectiveRadioFreq(custom, "Custom", firmware2_7_26), 869.525)
}
