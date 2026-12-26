package app

import generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"

// loRaBand is a region as firmware defines it in src/mesh/RadioInterface.cpp
// (v2.8.4; before 2.8 the bands are the same and UA_868 exists). Spacing,
// padding and the fixed slot exist from 2.8.
type loRaBand struct {
	startMHz   float32
	endMHz     float32
	spacingMHz float32
	paddingMHz float32
	// fixedSlot is used when the slot is automatic; zero hashes the name.
	fixedSlot uint32
	// defaultPreset is LONG_FAST where not set.
	defaultPreset generated.Config_LoRaConfig_ModemPreset
	wideLoRa      bool
}

// loRaUARemoved is the only region which 2.8 dropped.
const loRaUARemoved = generated.Config_LoRaConfig_UA_868 //nolint:staticcheck // still valid on firmware before 2.8

// EU_874 and EU_917 have no definition in firmware.
var loRaBands = map[generated.Config_LoRaConfig_RegionCode]loRaBand{
	generated.Config_LoRaConfig_UNSET:   {startMHz: 902, endMHz: 928},
	generated.Config_LoRaConfig_US:      {startMHz: 902, endMHz: 928},
	generated.Config_LoRaConfig_EU_433:  {startMHz: 433, endMHz: 434},
	generated.Config_LoRaConfig_EU_868:  {startMHz: 869.4, endMHz: 869.65},
	generated.Config_LoRaConfig_CN:      {startMHz: 470, endMHz: 510},
	generated.Config_LoRaConfig_JP:      {startMHz: 920.5, endMHz: 923.5},
	generated.Config_LoRaConfig_ANZ:     {startMHz: 915, endMHz: 928},
	generated.Config_LoRaConfig_KR:      {startMHz: 920, endMHz: 923},
	generated.Config_LoRaConfig_TW:      {startMHz: 920, endMHz: 925},
	generated.Config_LoRaConfig_RU:      {startMHz: 868.7, endMHz: 869.2},
	generated.Config_LoRaConfig_IN:      {startMHz: 865, endMHz: 867},
	generated.Config_LoRaConfig_NZ_865:  {startMHz: 864, endMHz: 868},
	generated.Config_LoRaConfig_TH:      {startMHz: 920, endMHz: 925},
	generated.Config_LoRaConfig_LORA_24: {startMHz: 2400, endMHz: 2483.5, wideLoRa: true},
	generated.Config_LoRaConfig_UA_433:  {startMHz: 433, endMHz: 434.7},
	loRaUARemoved:                       {startMHz: 868, endMHz: 868.6},
	generated.Config_LoRaConfig_MY_433:  {startMHz: 433, endMHz: 435},
	generated.Config_LoRaConfig_MY_919:  {startMHz: 919, endMHz: 924},
	generated.Config_LoRaConfig_SG_923:  {startMHz: 917, endMHz: 925},
	generated.Config_LoRaConfig_PH_433:  {startMHz: 433, endMHz: 434.7},
	generated.Config_LoRaConfig_PH_868:  {startMHz: 868, endMHz: 869.4},
	generated.Config_LoRaConfig_PH_915:  {startMHz: 915, endMHz: 918},
	generated.Config_LoRaConfig_ANZ_433: {startMHz: 433.05, endMHz: 434.79},
	generated.Config_LoRaConfig_KZ_433:  {startMHz: 433.075, endMHz: 434.775},
	generated.Config_LoRaConfig_KZ_863:  {startMHz: 863, endMHz: 868},
	generated.Config_LoRaConfig_NP_865:  {startMHz: 865, endMHz: 868},
	generated.Config_LoRaConfig_BR_902:  {startMHz: 902, endMHz: 907.5},
	generated.Config_LoRaConfig_EU_866: {
		startMHz: 865.6, endMHz: 867.6, spacingMHz: 0.4, paddingMHz: 0.0375,
		defaultPreset: generated.Config_LoRaConfig_LITE_FAST,
	},
	generated.Config_LoRaConfig_EU_N_868: {
		startMHz: 869.4, endMHz: 869.65, paddingMHz: 0.0104, fixedSlot: 1,
		defaultPreset: generated.Config_LoRaConfig_NARROW_SLOW,
	},
	generated.Config_LoRaConfig_ITU1_2M:    loRaHam2m(144, 146, 26),
	generated.Config_LoRaConfig_ITU2_2M:    loRaHam2m(144, 148, 51),
	generated.Config_LoRaConfig_ITU3_2M:    loRaHam2m(144, 148, 33),
	generated.Config_LoRaConfig_ITU2_125CM: loRaHamNarrow(220, 225, 37),
	generated.Config_LoRaConfig_ITU1_70CM:  loRaHamNarrow(430, 440, 37),
	generated.Config_LoRaConfig_ITU2_70CM:  loRaHamNarrow(420, 450, 137),
	generated.Config_LoRaConfig_ITU3_70CM:  loRaHamNarrow(430, 450, 37),
}

func loRaHam2m(start, end float32, slot uint32) loRaBand {
	return loRaBand{
		startMHz: start, endMHz: end, paddingMHz: 0.0022, fixedSlot: slot,
		defaultPreset: generated.Config_LoRaConfig_TINY_FAST,
	}
}

func loRaHamNarrow(start, end float32, slot uint32) loRaBand {
	return loRaBand{
		startMHz: start, endMHz: end, paddingMHz: 0.01875, fixedSlot: slot,
		defaultPreset: generated.Config_LoRaConfig_NARROW_SLOW,
	}
}

// loRaBandOf returns the region as the firmware knows it.
func loRaBandOf(region generated.Config_LoRaConfig_RegionCode, version FirmwareVersion) (loRaBand, bool) {
	// From 2.8 an unset region is no band.
	if version >= FirmwareVersion2_8 && (region == generated.Config_LoRaConfig_UNSET || region == loRaUARemoved) {
		return loRaBand{}, false
	}
	band, ok := loRaBands[region]

	return band, ok
}
