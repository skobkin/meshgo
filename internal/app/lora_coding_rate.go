package app

import generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"

// LoRaMaxCodingRate is the most redundant coding rate, 4/8.
const LoRaMaxCodingRate uint32 = 8

// The coding rates (4/x) of modemPresetToParams in firmware's MeshRadio.h.
// VERY_LONG_SLOW is as on Android, as current firmware lacks it.
var loRaPresetCodingRates = map[int32]uint32{
	LoRaModemPresetShortTurbo:                       5,
	LoRaModemPresetShortFast:                        5,
	LoRaModemPresetShortSlow:                        5,
	LoRaModemPresetMediumFast:                       5,
	LoRaModemPresetMediumSlow:                       5,
	int32(generated.Config_LoRaConfig_MEDIUM_TURBO): 5,
	LoRaModemPresetLongFast:                         5,
	LoRaModemPresetLongModerate:                     8,
	LoRaModemPresetLongTurbo:                        8,
	LoRaModemPresetLongSlow:                         8,
	LoRaModemPresetVeryLongSlow:                     8,
	int32(generated.Config_LoRaConfig_LITE_FAST):    5,
	int32(generated.Config_LoRaConfig_LITE_SLOW):    5,
	int32(generated.Config_LoRaConfig_NARROW_FAST):  6,
	int32(generated.Config_LoRaConfig_NARROW_SLOW):  6,
	int32(generated.Config_LoRaConfig_TINY_FAST):    5,
	int32(generated.Config_LoRaConfig_TINY_SLOW):    6,
}

// LoRaPresetCodingRate returns the preset's own coding rate (4/x), or false for
// a preset which MeshGo doesn't know.
func LoRaPresetCodingRate(preset int32) (uint32, bool) {
	rate, ok := loRaPresetCodingRates[preset]

	return rate, ok
}

// LoRaCodingRateOverride returns the rate if it raises the preset's own, else 0.
// It keeps the value of an unknown preset.
func LoRaCodingRateOverride(preset int32, stored uint32) uint32 {
	own, ok := LoRaPresetCodingRate(preset)
	if !ok || (stored > own && stored <= LoRaMaxCodingRate) {
		return stored
	}

	return 0
}

// LoRaStoredCodingRate is what to send with a preset: the override, or else the
// preset's own rate. Sent 0, firmware stores 4/5, which before 2.8 it also runs
// with a preset of 4/8.
func LoRaStoredCodingRate(preset int32, rate uint32) uint32 {
	own, ok := LoRaPresetCodingRate(preset)
	if !ok {
		return rate
	}

	return max(LoRaCodingRateOverride(preset, rate), own)
}

// NodeCodingRateOverride is the rate which the node runs instead of the preset's
// own, if it holds stored, or 0. Unlike LoRaCodingRateOverride, it can be lower
// than the preset's before 2.8, which takes any valid rate.
func (c NodeCapabilities) NodeCodingRateOverride(preset int32, stored uint32) uint32 {
	own, ok := LoRaPresetCodingRate(preset)
	before2_8 := c.version.Known() && c.version < FirmwareVersion2_8
	if ok && before2_8 && c.SupportsCodingRateOverride() && stored >= 5 && stored <= LoRaMaxCodingRate && stored != own {
		return stored
	}

	return LoRaCodingRateOverride(preset, stored)
}
