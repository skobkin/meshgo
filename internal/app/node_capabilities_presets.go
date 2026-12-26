package app

import (
	"slices"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// The rules below are Android's RegionPresetConstraint.kt.

// PresetConstraint is what the node says about the presets of a region.
type PresetConstraint struct {
	Presets []generated.Config_LoRaConfig_ModemPreset
	Default generated.Config_LoRaConfig_ModemPreset
	// LicensedOnly: all of them are for licensed operators.
	LicensedOnly bool
}

// PresetConstraint returns the presets legal in region, or false if the node
// doesn't restrict them. An unset region is never restricted.
func (c NodeCapabilities) PresetConstraint(region generated.Config_LoRaConfig_RegionCode) (PresetConstraint, bool) {
	if region == generated.Config_LoRaConfig_UNSET {
		return PresetConstraint{}, false
	}

	return c.mappedConstraint(region)
}

func (c NodeCapabilities) presetMap() *generated.LoRaRegionPresetMap {
	if !c.atLeast(FirmwareVersion2_8) {
		return nil
	}

	return c.source.RegionPresets
}

func (c NodeCapabilities) mappedConstraint(region generated.Config_LoRaConfig_RegionCode) (PresetConstraint, bool) {
	presets := c.presetMap()
	for _, entry := range presets.GetRegionGroups() {
		if entry.GetRegion() != region {
			continue
		}
		index := int(entry.GetGroupIndex())
		if index >= len(presets.GetGroups()) {
			break
		}
		group := presets.GetGroups()[index]
		if len(group.GetPresets()) == 0 {
			break
		}

		return PresetConstraint{
			Presets:      slices.Clone(group.GetPresets()),
			Default:      group.GetDefaultPreset(),
			LicensedOnly: group.GetLicensedOnly(),
		}, true
	}

	return PresetConstraint{}, false
}

// PresetsGated reports that the region is for licensed operators and the owner is
// known not to be one. Firmware drops such a change.
func (c NodeCapabilities) PresetsGated(region generated.Config_LoRaConfig_RegionCode) bool {
	constraint, ok := c.PresetConstraint(region)
	licensed, known := c.Licensed()

	return ok && constraint.LicensedOnly && known && !licensed
}

// AllowsPreset reports whether the preset is legal in the region: by the node's
// map, or by presetLegalInRegionWithoutMap if it sent none. It says nothing about
// the license (PresetsGated) or the firmware release (SupportsPreset).
func (c NodeCapabilities) AllowsPreset(region generated.Config_LoRaConfig_RegionCode, preset generated.Config_LoRaConfig_ModemPreset) bool {
	if c.presetMap() == nil {
		return presetLegalInRegionWithoutMap(region, preset)
	}
	constraint, ok := c.PresetConstraint(region)

	return !ok || slices.Contains(constraint.Presets, preset)
}

// presetLegalInRegionWithoutMap limits the Lite, Narrow and Tiny presets to the
// regions where firmware accepts them. Other presets are legal everywhere.
func presetLegalInRegionWithoutMap(region generated.Config_LoRaConfig_RegionCode, preset generated.Config_LoRaConfig_ModemPreset) bool {
	switch preset {
	case generated.Config_LoRaConfig_LITE_FAST, generated.Config_LoRaConfig_LITE_SLOW:
		return region == generated.Config_LoRaConfig_EU_866
	case generated.Config_LoRaConfig_NARROW_FAST, generated.Config_LoRaConfig_NARROW_SLOW:
		return slices.Contains([]generated.Config_LoRaConfig_RegionCode{
			generated.Config_LoRaConfig_EU_N_868,
			generated.Config_LoRaConfig_ITU2_125CM,
			generated.Config_LoRaConfig_ITU1_70CM,
			generated.Config_LoRaConfig_ITU2_70CM,
			generated.Config_LoRaConfig_ITU3_70CM,
		}, region)
	case generated.Config_LoRaConfig_TINY_FAST, generated.Config_LoRaConfig_TINY_SLOW:
		return slices.Contains([]generated.Config_LoRaConfig_RegionCode{
			generated.Config_LoRaConfig_ITU1_2M,
			generated.Config_LoRaConfig_ITU2_2M,
			generated.Config_LoRaConfig_ITU3_2M,
		}, region)
	default:
		return true
	}
}

// RepairPreset keeps current if it is legal in region, and otherwise returns a
// preset which is. Without a constraint from the node it returns current.
func (c NodeCapabilities) RepairPreset(
	region generated.Config_LoRaConfig_RegionCode,
	current generated.Config_LoRaConfig_ModemPreset,
) generated.Config_LoRaConfig_ModemPreset {
	// Android repairs for an unset region too, if the node lists it.
	constraint, ok := c.mappedConstraint(region)
	switch {
	case !ok || slices.Contains(constraint.Presets, current):
		return current
	case slices.Contains(constraint.Presets, constraint.Default):
		return constraint.Default
	default:
		return constraint.Presets[0]
	}
}

// firstSetupDefaultPreset is the preset for a first setup in a region where it
// differs from the node's default, if the node lists it.
func (c NodeCapabilities) firstSetupDefaultPreset(
	region generated.Config_LoRaConfig_RegionCode,
) (generated.Config_LoRaConfig_ModemPreset, bool) {
	// Firmware's own region chooser installs this one in the US.
	if region != generated.Config_LoRaConfig_US {
		return 0, false
	}
	constraint, ok := c.mappedConstraint(region)
	if !ok || !slices.Contains(constraint.Presets, generated.Config_LoRaConfig_LONG_TURBO) {
		return 0, false
	}

	return generated.Config_LoRaConfig_LONG_TURBO, true
}

// PresetForRegionChange returns the preset to select when the region changes. A
// factory-new node reports an unset region and LONG_FAST, which doesn't count as
// a choice: it gets the new region's default, unless the node lists presets for
// the unset region, which tells that its build pins one.
func (c NodeCapabilities) PresetForRegionChange(
	previous, next generated.Config_LoRaConfig_RegionCode,
	current generated.Config_LoRaConfig_ModemPreset,
) generated.Config_LoRaConfig_ModemPreset {
	repaired := c.RepairPreset(next, current)
	// The node lists the presets of all 868 MHz EU regions for each of them, but
	// restores the old config if a new region comes with a sibling's preset.
	// Android keeps the preset.
	if constraint, ok := c.mappedConstraint(next); ok && LoRaSwappedRegion(next, repaired) != next {
		repaired = constraint.Default
	}
	_, pinned := c.mappedConstraint(generated.Config_LoRaConfig_UNSET)
	if previous != generated.Config_LoRaConfig_UNSET || pinned || current != generated.Config_LoRaConfig_LONG_FAST {
		return repaired
	}
	preferred, ok := c.firstSetupDefaultPreset(next)
	if !ok {
		constraint, constrained := c.mappedConstraint(next)
		if !constrained {
			return repaired
		}
		preferred = constraint.Default
	}

	return c.RepairPreset(next, preferred)
}
