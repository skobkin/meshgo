package app

import (
	"math"
	"testing"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	firmware2_7_26 FirmwareVersion = 20726
	firmware2_8_4  FirmwareVersion = 20804
)

func loRaPresetSettings(region generated.Config_LoRaConfig_RegionCode, preset generated.Config_LoRaConfig_ModemPreset) NodeLoRaSettings {
	return NodeLoRaSettings{UsePreset: true, Region: int32(region), ModemPreset: int32(preset)}
}

func assertMHz(t *testing.T, got float32, want float64) {
	t.Helper()
	// float32 keeps about four decimals at 2.4 GHz.
	if math.Abs(float64(got)-want) > 0.0003 {
		t.Errorf("frequency %v MHz, want %v", got, want)
	}
}

// The numbers come from firmware src/mesh/RadioInterface.cpp (the region table,
// frequencySlotCount, resolveFrequencySlot, applyModemConfig) and MeshRadio.h,
// tags v2.7.26 and v2.8.4.
func TestLoRaSlotsAndFrequencyFollowFirmware(t *testing.T) {
	const (
		longFast   = generated.Config_LoRaConfig_LONG_FAST
		liteFast   = generated.Config_LoRaConfig_LITE_FAST
		narrowSlow = generated.Config_LoRaConfig_NARROW_SLOW
		tinyFast   = generated.Config_LoRaConfig_TINY_FAST
	)
	cases := []struct {
		name    string
		region  generated.Config_LoRaConfig_RegionCode
		preset  generated.Config_LoRaConfig_ModemPreset
		title   string
		version FirmwareVersion
		count   uint32
		slot    uint32
		freq    float64
	}{
		{"US 2.7", generated.Config_LoRaConfig_US, longFast, "LongFast", firmware2_7_26, 104, 20, 906.875},
		{"US 2.8", generated.Config_LoRaConfig_US, longFast, "LongFast", firmware2_8_4, 104, 20, 906.875},
		{"unknown version", generated.Config_LoRaConfig_US, longFast, "LongFast", 0, 104, 20, 906.875},
		{"EU_868", generated.Config_LoRaConfig_EU_868, longFast, "LongFast", firmware2_8_4, 1, 1, 869.525},
		{"floor before 2.8", generated.Config_LoRaConfig_ANZ_433, longFast, "LongFast", firmware2_7_26, 6, 0, 0},
		{"round from 2.8", generated.Config_LoRaConfig_ANZ_433, longFast, "LongFast", firmware2_8_4, 7, 0, 0},
		{"unknown version floors", generated.Config_LoRaConfig_ANZ_433, longFast, "LongFast", 0, 6, 0, 0},
		{"wide floor", generated.Config_LoRaConfig_LORA_24, longFast, "LongFast", firmware2_7_26, 102, 0, 0},
		{"wide round", generated.Config_LoRaConfig_LORA_24, longFast, "LongFast", firmware2_8_4, 103, 0, 0},
		{"KZ_863 isn't wide", generated.Config_LoRaConfig_KZ_863, longFast, "LongFast", firmware2_8_4, 20, 0, 0},
		{"spacing and padding", generated.Config_LoRaConfig_EU_866, liteFast, "LiteFast", firmware2_8_4, 4, 0, 0},
		{"fixed slot", generated.Config_LoRaConfig_EU_N_868, narrowSlow, "NarrowSlow", firmware2_8_4, 3, 1, 869.4416},
		{"ham 2m fixed slot", generated.Config_LoRaConfig_ITU1_2M, tinyFast, "TinyFast", firmware2_8_4, 100, 26, 144.51},
		{"ham 70cm fixed slot", generated.Config_LoRaConfig_ITU2_70CM, narrowSlow, "NarrowSlow", firmware2_8_4, 300, 137, 433.65},
		{"ham 125cm", generated.Config_LoRaConfig_ITU2_125CM, narrowSlow, "NarrowSlow", firmware2_8_4, 50, 37, 223.65},
		{"unset is no band from 2.8", generated.Config_LoRaConfig_UNSET, longFast, "LongFast", firmware2_8_4, 0, 0, 0},
		{"UA_868 is gone", generated.Config_LoRaConfig_UA_868, longFast, "LongFast", firmware2_8_4, 0, 0, 0}, //nolint:staticcheck // still valid on firmware before 2.8
		{"no definition", generated.Config_LoRaConfig_EU_874, longFast, "LongFast", firmware2_8_4, 0, 0, 0},
		{"no definition before 2.8", generated.Config_LoRaConfig_EU_917, longFast, "LongFast", firmware2_7_26, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := loRaPresetSettings(tc.region, tc.preset)
			if got := LoRaNumChannels(settings, tc.version); got != tc.count {
				t.Errorf("slot count %d, want %d", got, tc.count)
			}
			if tc.count == 0 {
				if slot, freq := LoRaEffectiveChannelNum(settings, tc.title, tc.version), LoRaEffectiveRadioFreq(settings, tc.title, tc.version); slot != 0 || freq != 0 {
					t.Errorf("slot %d frequency %v, want none", slot, freq)
				}

				return
			}
			if tc.slot == 0 {
				return
			}
			if got := LoRaEffectiveChannelNum(settings, tc.title, tc.version); got != tc.slot {
				t.Errorf("slot %d, want %d", got, tc.slot)
			}
			assertMHz(t, LoRaEffectiveRadioFreq(settings, tc.title, tc.version), tc.freq)
		})
	}
}

func TestLoRaCustomBandwidth(t *testing.T) {
	cases := []struct {
		code    uint32
		version FirmwareVersion
		kHz     float64
	}{
		{8, firmware2_8_4, 7.8},
		{10, firmware2_8_4, 10.4},
		{16, firmware2_8_4, 15.6},
		{21, firmware2_8_4, 20.8},
		{42, firmware2_8_4, 41.7},
		{31, firmware2_8_4, 31.25},
		{200, firmware2_8_4, 203.125},
		{125, firmware2_8_4, 125},
		{0, firmware2_8_4, 250},
		{16, firmware2_7_26, 16},
		{16, 0, 16},
		{31, firmware2_7_26, 31.25},
		{1600, firmware2_7_26, 1625},
	}
	for _, tc := range cases {
		settings := NodeLoRaSettings{Region: int32(generated.Config_LoRaConfig_US), Bandwidth: tc.code}
		if got := float64(LoRaBandwidthMHz(settings, tc.version)) * 1000; math.Abs(got-tc.kHz) > 0.0001 {
			t.Errorf("code %d on %q: %v kHz, want %v", tc.code, tc.version, got, tc.kHz)
		}
	}
}

func TestLoRaCustomBandwidthWiderThanRegion(t *testing.T) {
	// frequencySlotCount uses the region's default preset then.
	settings := NodeLoRaSettings{Region: int32(generated.Config_LoRaConfig_EU_868), Bandwidth: 500}
	if got := LoRaNumChannels(settings, firmware2_8_4); got != 1 {
		t.Errorf("slot count %d, want 1", got)
	}
	assertMHz(t, LoRaEffectiveRadioFreq(settings, "Custom", firmware2_8_4), 869.525)
}

func TestLoRaExplicitSlotAndOffset(t *testing.T) {
	settings := loRaPresetSettings(generated.Config_LoRaConfig_ANZ_433, generated.Config_LoRaConfig_LONG_FAST)
	settings.ChannelNum = 7
	assertMHz(t, LoRaEffectiveRadioFreq(settings, "LongFast", firmware2_8_4), 434.675)
	// Before 2.8 a slot past the last one wraps around.
	assertMHz(t, LoRaEffectiveRadioFreq(settings, "LongFast", firmware2_7_26), 433.175)

	settings.ChannelNum = 2
	settings.FrequencyOffset = 0.01
	assertMHz(t, LoRaEffectiveRadioFreq(settings, "LongFast", firmware2_8_4), 433.435)
}

// A preset of a sibling 868 MHz region moves the node there (regionSwapForPreset).
func TestLoRaEU868PresetSwapsRegion(t *testing.T) {
	settings := loRaPresetSettings(generated.Config_LoRaConfig_EU_868, generated.Config_LoRaConfig_LITE_FAST)
	if got := LoRaNumChannels(settings, firmware2_8_4); got != 4 {
		t.Errorf("slot count %d, want the 4 of EU_866", got)
	}
}

// Firmware hashes the bytes of the name.
func TestLoRaSlotHashOfNonASCIIName(t *testing.T) {
	settings := loRaPresetSettings(generated.Config_LoRaConfig_US, generated.Config_LoRaConfig_LONG_FAST)
	hash := uint32(5381)
	for _, b := range []byte("Ж") {
		hash = hash*33 + uint32(b)
	}
	if got, want := LoRaEffectiveChannelNum(settings, "Ж", firmware2_8_4), hash%104+1; got != want {
		t.Errorf("slot %d, want %d", got, want)
	}
}
