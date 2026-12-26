package app

import (
	"math"
	"strings"

	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	LoRaModemPresetLongFast     = int32(generated.Config_LoRaConfig_LONG_FAST)
	LoRaModemPresetMediumSlow   = int32(generated.Config_LoRaConfig_MEDIUM_SLOW)
	LoRaModemPresetMediumFast   = int32(generated.Config_LoRaConfig_MEDIUM_FAST)
	LoRaModemPresetShortSlow    = int32(generated.Config_LoRaConfig_SHORT_SLOW)
	LoRaModemPresetShortFast    = int32(generated.Config_LoRaConfig_SHORT_FAST)
	LoRaModemPresetLongModerate = int32(generated.Config_LoRaConfig_LONG_MODERATE)
	LoRaModemPresetShortTurbo   = int32(generated.Config_LoRaConfig_SHORT_TURBO)
	LoRaModemPresetLongTurbo    = int32(generated.Config_LoRaConfig_LONG_TURBO)

	// LoRaModemPresetLongSlow and LoRaModemPresetVeryLongSlow are preserved for firmware compatibility; upstream enum names are deprecated.
	LoRaModemPresetLongSlow     int32 = 1
	LoRaModemPresetVeryLongSlow int32 = 2
)

// loRaPresetBandwidth is modemPresetToParams of firmware's MeshRadio.h: the
// bandwidth in kHz, and the one in a wide (2.4 GHz) region.
type loRaPresetBandwidth struct {
	narrow float32
	wide   float32
}

var loRaPresetBandwidths = map[generated.Config_LoRaConfig_ModemPreset]loRaPresetBandwidth{
	generated.Config_LoRaConfig_SHORT_TURBO:                          {500, 1625},
	generated.Config_LoRaConfig_SHORT_FAST:                           {250, 812.5},
	generated.Config_LoRaConfig_SHORT_SLOW:                           {250, 812.5},
	generated.Config_LoRaConfig_MEDIUM_FAST:                          {250, 812.5},
	generated.Config_LoRaConfig_MEDIUM_SLOW:                          {250, 812.5},
	generated.Config_LoRaConfig_MEDIUM_TURBO:                         {500, 1625},
	generated.Config_LoRaConfig_LONG_TURBO:                           {500, 1625},
	generated.Config_LoRaConfig_LONG_FAST:                            {250, 812.5},
	generated.Config_LoRaConfig_LONG_MODERATE:                        {125, 406.25},
	generated.Config_LoRaConfig_ModemPreset(LoRaModemPresetLongSlow): {125, 406.25},
	generated.Config_LoRaConfig_LITE_FAST:                            {125, 125},
	generated.Config_LoRaConfig_LITE_SLOW:                            {125, 125},
	generated.Config_LoRaConfig_NARROW_FAST:                          {62.5, 62.5},
	generated.Config_LoRaConfig_NARROW_SLOW:                          {62.5, 62.5},
	generated.Config_LoRaConfig_TINY_FAST:                            {15.6, 15.6},
	generated.Config_LoRaConfig_TINY_SLOW:                            {15.6, 15.6},
}

// presetBandwidthKHz returns zero for a preset which MeshGo doesn't know.
func presetBandwidthKHz(preset generated.Config_LoRaConfig_ModemPreset, wide bool, version FirmwareVersion) float32 {
	if int32(preset) == LoRaModemPresetVeryLongSlow {
		// Firmware which lacks the preset runs LONG_FAST.
		if version < firmware2_6_5 {
			return 62.5
		}
		preset = generated.Config_LoRaConfig_LONG_FAST
	}
	bandwidth := loRaPresetBandwidths[preset]
	if wide {
		return bandwidth.wide
	}

	return bandwidth.narrow
}

// bandwidthCodeKHz is bwCodeToKHz of firmware's MeshRadio.h.
func bandwidthCodeKHz(code uint32, version FirmwareVersion) float32 {
	if version >= FirmwareVersion2_8 {
		switch code {
		case 0:
			return 250
		case 8:
			return 7.8
		case 10:
			return 10.4
		case 16:
			return 15.6
		case 21:
			return 20.8
		case 42:
			return 41.7
		}
	}
	switch code {
	case 31:
		return 31.25
	case 62:
		return 62.5
	case 200:
		return 203.125
	case 400:
		return 406.25
	case 800:
		return 812.5
	case 1600:
		return 1625
	default:
		return float32(code)
	}
}

func LoRaPrimaryChannelTitle(settings NodeLoRaSettings, knownTitle string) string {
	if title := strings.TrimSpace(knownTitle); title != "" {
		return title
	}
	if title := radio.ModemPresetTitle(settings.UsePreset, settings.ModemPreset); title != "" {
		return title
	}

	return "Invalid"
}

// loRaTuning is what the slots of a config depend on.
type loRaTuning struct {
	band         loRaBand
	bandwidthMHz float32
	// slotMHz is the distance between slots.
	slotMHz float32
	slots   uint32
}

// loRaTune follows frequencySlotCount and applyModemConfig of firmware 2.8, and
// applyModemConfig of 2.7 below that or if the version is unknown.
func loRaTune(settings NodeLoRaSettings, version FirmwareVersion) (loRaTuning, bool) {
	region := generated.Config_LoRaConfig_RegionCode(settings.Region)
	preset := generated.Config_LoRaConfig_ModemPreset(settings.ModemPreset)
	modern := version >= FirmwareVersion2_8
	if modern && settings.UsePreset {
		region = LoRaSwappedRegion(region, preset)
	}
	band, ok := loRaBandOf(region, version)
	if !ok {
		return loRaTuning{}, false
	}
	if !modern {
		band.spacingMHz, band.paddingMHz, band.fixedSlot, band.defaultPreset = 0, 0, 0, 0
	}

	var bandwidthKHz float32
	if settings.UsePreset {
		bandwidthKHz = presetBandwidthKHz(preset, band.wideLoRa, version)
	} else {
		bandwidthKHz = bandwidthCodeKHz(settings.Bandwidth, version)
	}
	span := band.endMHz - band.startMHz
	edges := band.spacingMHz + float32(band.paddingMHz*2)
	// A bandwidth wider than the region runs at the region's default preset,
	// which is LONG_FAST before 2.8.
	if span < edges+bandwidthKHz/1000 {
		bandwidthKHz = presetBandwidthKHz(band.defaultPreset, band.wideLoRa, version)
	}
	if bandwidthKHz <= 0 {
		return loRaTuning{}, false
	}

	tuning := loRaTuning{band: band, bandwidthMHz: bandwidthKHz / 1000}
	tuning.slotMHz = edges + tuning.bandwidthMHz
	count := float64((span + band.spacingMHz) / tuning.slotMHz)
	if modern {
		count = math.Round(count)
	} else {
		count = math.Floor(count)
	}
	tuning.slots = uint32(max(count, 1))

	return tuning, true
}

// LoRaSwappedRegion is regionSwapForPreset: from one of the 868 MHz EU regions,
// firmware moves to the sibling which has the preset.
func LoRaSwappedRegion(
	region generated.Config_LoRaConfig_RegionCode,
	preset generated.Config_LoRaConfig_ModemPreset,
) generated.Config_LoRaConfig_RegionCode {
	switch region {
	case generated.Config_LoRaConfig_EU_868, generated.Config_LoRaConfig_EU_866, generated.Config_LoRaConfig_EU_N_868:
	default:
		return region
	}
	switch preset {
	case generated.Config_LoRaConfig_LITE_FAST, generated.Config_LoRaConfig_LITE_SLOW:
		return generated.Config_LoRaConfig_EU_866
	case generated.Config_LoRaConfig_NARROW_FAST, generated.Config_LoRaConfig_NARROW_SLOW:
		return generated.Config_LoRaConfig_EU_N_868
	case generated.Config_LoRaConfig_LONG_FAST,
		generated.Config_LoRaConfig_ModemPreset(LoRaModemPresetLongSlow),
		generated.Config_LoRaConfig_MEDIUM_SLOW,
		generated.Config_LoRaConfig_MEDIUM_FAST,
		generated.Config_LoRaConfig_SHORT_SLOW,
		generated.Config_LoRaConfig_SHORT_FAST,
		generated.Config_LoRaConfig_LONG_MODERATE:
		return generated.Config_LoRaConfig_EU_868
	default:
		return region
	}
}

// LoRaNumChannels returns the number of frequency slots, or zero for a region
// which has no definition.
func LoRaNumChannels(settings NodeLoRaSettings, version FirmwareVersion) uint32 {
	tuning, ok := loRaTune(settings, version)
	if !ok {
		return 0
	}

	return tuning.slots
}

// LoRaEffectiveChannelNum is the slot which the node uses.
func LoRaEffectiveChannelNum(settings NodeLoRaSettings, primaryChannelTitle string, version FirmwareVersion) uint32 {
	tuning, ok := loRaTune(settings, version)
	if !ok {
		return settings.ChannelNum
	}

	return tuning.slot(settings.ChannelNum, primaryChannelTitle, version)
}

// slot is resolveFrequencySlot of firmware.
func (t loRaTuning) slot(channelNum uint32, primaryChannelTitle string, version FirmwareVersion) uint32 {
	if channelNum > 0 && channelNum <= t.slots {
		return channelNum
	}
	// Before 2.8 a slot past the last one wraps around.
	if channelNum > 0 && version < FirmwareVersion2_8 {
		return (channelNum-1)%t.slots + 1
	}
	if t.band.fixedSlot > 0 && t.band.fixedSlot <= t.slots {
		return t.band.fixedSlot
	}

	return loRaDJB2(primaryChannelTitle)%t.slots + 1
}

// LoRaEffectiveRadioFreq is the frequency which the node uses, in MHz.
func LoRaEffectiveRadioFreq(settings NodeLoRaSettings, primaryChannelTitle string, version FirmwareVersion) float32 {
	if settings.OverrideFrequency != 0 {
		return settings.OverrideFrequency + settings.FrequencyOffset
	}
	tuning, ok := loRaTune(settings, version)
	if !ok {
		return 0
	}
	index := float32(tuning.slot(settings.ChannelNum, primaryChannelTitle, version) - 1)
	// The conversions keep the compiler from fusing, which firmware's floats don't.
	first := tuning.band.startMHz + tuning.bandwidthMHz/2 + tuning.band.paddingMHz

	return first + float32(index*tuning.slotMHz) + settings.FrequencyOffset
}

// LoRaBandwidthMHz is the bandwidth which the config asks for.
func LoRaBandwidthMHz(settings NodeLoRaSettings, version FirmwareVersion) float32 {
	if !settings.UsePreset {
		return bandwidthCodeKHz(settings.Bandwidth, version) / 1000
	}
	band, _ := loRaBandOf(generated.Config_LoRaConfig_RegionCode(settings.Region), version)

	return presetBandwidthKHz(generated.Config_LoRaConfig_ModemPreset(settings.ModemPreset), band.wideLoRa, version) / 1000
}

func loRaDJB2(name string) uint32 {
	hash := uint32(5381)
	for _, b := range []byte(name) {
		hash += (hash << 5) + uint32(b)
	}

	return hash
}

// LoRaFirmware is the version whose slot math applies to the config. A node of
// unknown version is taken for 2.8 if it has sent what only 2.8 has.
func (c NodeCapabilities) LoRaFirmware(settings NodeLoRaSettings) FirmwareVersion {
	if c.version.Known() {
		return c.version
	}
	older := NodeCapabilities{version: FirmwareVersion2_8 - 1}
	needs2_8 := func(availability Availability) bool {
		return availability.Reason == UnavailableNeedsFirmware && availability.Firmware == FirmwareVersion2_8
	}
	if c.source.RegionPresets != nil ||
		needs2_8(older.SupportsRegion(generated.Config_LoRaConfig_RegionCode(settings.Region))) ||
		(settings.UsePreset && needs2_8(older.SupportsPreset(generated.Config_LoRaConfig_ModemPreset(settings.ModemPreset)))) {
		return FirmwareVersion2_8
	}

	return 0
}

// PresetForSwitchingOn returns the preset to select when presets are switched
// on in region: current, unless it belongs to a sibling 868 MHz EU region.
func (c NodeCapabilities) PresetForSwitchingOn(
	region generated.Config_LoRaConfig_RegionCode,
	current generated.Config_LoRaConfig_ModemPreset,
) generated.Config_LoRaConfig_ModemPreset {
	settings := NodeLoRaSettings{UsePreset: true, Region: int32(region), ModemPreset: int32(current)}
	if c.LoRaFirmware(settings) < FirmwareVersion2_8 || LoRaSwappedRegion(region, current) == region {
		return current
	}
	if constraint, ok := c.mappedConstraint(region); ok {
		return constraint.Default
	}
	band, _ := loRaBandOf(region, FirmwareVersion2_8)

	return band.defaultPreset
}
