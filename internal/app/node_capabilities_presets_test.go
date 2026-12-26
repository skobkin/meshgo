package app

import (
	"slices"
	"testing"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	regionUnset = generated.Config_LoRaConfig_UNSET
	regionUS    = generated.Config_LoRaConfig_US
	regionEU868 = generated.Config_LoRaConfig_EU_868
	regionITU2M = generated.Config_LoRaConfig_ITU2_2M
	regionANZ   = generated.Config_LoRaConfig_ANZ

	presetLongFast   = generated.Config_LoRaConfig_LONG_FAST
	presetLongTurbo  = generated.Config_LoRaConfig_LONG_TURBO
	presetShortFast  = generated.Config_LoRaConfig_SHORT_FAST
	presetTinyFast   = generated.Config_LoRaConfig_TINY_FAST
	presetTinySlow   = generated.Config_LoRaConfig_TINY_SLOW
	presetNarrowSlow = generated.Config_LoRaConfig_NARROW_SLOW
)

func testPresetMap(extra ...*generated.LoRaRegionPresets) *generated.LoRaRegionPresetMap {
	return &generated.LoRaRegionPresetMap{
		Groups: []*generated.LoRaPresetGroup{
			{Presets: []testPreset{presetLongFast, presetLongTurbo, presetShortFast}, DefaultPreset: presetLongFast},
			{Presets: []testPreset{presetTinyFast, presetTinySlow}, DefaultPreset: presetTinySlow, LicensedOnly: true},
			{},
			{Presets: []testPreset{presetShortFast, presetLongFast}, DefaultPreset: presetTinyFast},
		},
		RegionGroups: append([]*generated.LoRaRegionPresets{
			{Region: regionUS, GroupIndex: 0},
			{Region: regionITU2M, GroupIndex: 1},
			{Region: regionEU868, GroupIndex: 2},
			{Region: regionANZ, GroupIndex: 9},
		}, extra...),
	}
}

func presetCapabilities(version string, presets *generated.LoRaRegionPresetMap, licensed *bool) NodeCapabilities {
	source := NodeCapabilitiesSource{RegionPresets: presets, Licensed: licensed}
	if version != "" {
		source.Metadata = &generated.DeviceMetadata{FirmwareVersion: version}
	}

	return NewNodeCapabilities(source)
}

func TestNodeCapabilitiesPresetConstraint(t *testing.T) {
	t.Parallel()

	source := testPresetMap(&generated.LoRaRegionPresets{Region: regionUnset})
	c := presetCapabilities("2.8.0", source, nil)
	source.Groups[1].LicensedOnly = false
	got, ok := c.PresetConstraint(regionITU2M)
	if !ok || !got.LicensedOnly || got.Default != presetTinySlow || !slices.Equal(got.Presets, []testPreset{presetTinyFast, presetTinySlow}) {
		t.Fatalf("unexpected constraint: %+v %v", got, ok)
	}
	got.Presets[0] = presetLongFast
	if again, _ := c.PresetConstraint(regionITU2M); again.Presets[0] != presetTinyFast {
		t.Fatalf("the snapshot must not change")
	}
	// Unset, empty group, index out of range, absent region.
	for _, region := range []testRegion{regionUnset, regionEU868, regionANZ, generated.Config_LoRaConfig_JP} {
		if _, ok := c.PresetConstraint(region); ok {
			t.Errorf("region %v must be unconstrained", region)
		}
	}
	for _, other := range []NodeCapabilities{presetCapabilities("2.7.26", testPresetMap(), nil), presetCapabilities("2.8.0", nil, nil), {}} {
		if _, ok := other.PresetConstraint(regionUS); ok {
			t.Errorf("unexpected constraint")
		}
	}
	// The map shows that the node knows it, even if the version doesn't.
	if _, ok := presetCapabilities("", testPresetMap(), nil).PresetConstraint(regionUS); !ok {
		t.Errorf("expected a constraint with an unknown version")
	}
}

func TestNodeCapabilitiesPresetsGated(t *testing.T) {
	t.Parallel()

	yes, no := true, false
	for _, tc := range []struct {
		licensed *bool
		region   testRegion
		want     bool
	}{
		{licensed: &no, region: regionITU2M, want: true},
		{licensed: &yes, region: regionITU2M},
		{licensed: nil, region: regionITU2M},
		{licensed: &no, region: regionUS},
	} {
		if got := presetCapabilities("2.8.0", testPresetMap(), tc.licensed).PresetsGated(tc.region); got != tc.want {
			t.Errorf("region %v: gated = %v, want %v", tc.region, got, tc.want)
		}
	}
}

func TestNodeCapabilitiesAllowsPreset(t *testing.T) {
	t.Parallel()

	mapped := presetCapabilities("2.8.0", testPresetMap(), nil)
	unmapped := presetCapabilities("2.8.0", nil, nil)
	for _, tc := range []struct {
		name   string
		c      NodeCapabilities
		region testRegion
		preset testPreset
		want   bool
	}{
		{name: "listed", c: mapped, region: regionUS, preset: presetShortFast, want: true},
		{name: "not listed", c: mapped, region: regionUS, preset: presetTinyFast},
		{name: "region not in the map", c: mapped, region: regionEU868, preset: presetTinyFast, want: true},
		{name: "no map, tiny elsewhere", c: unmapped, region: regionUS, preset: presetTinyFast},
		{name: "no map, tiny on 2 m", c: unmapped, region: regionITU2M, preset: presetTinyFast, want: true},
		{name: "no map, narrow", c: unmapped, region: generated.Config_LoRaConfig_EU_N_868, preset: presetNarrowSlow, want: true},
		{name: "no map, lite", c: unmapped, region: generated.Config_LoRaConfig_EU_866, preset: generated.Config_LoRaConfig_LITE_SLOW, want: true},
		{name: "no map, lite elsewhere", c: unmapped, region: regionEU868, preset: generated.Config_LoRaConfig_LITE_SLOW},
		{name: "no map, other preset", c: unmapped, region: regionITU2M, preset: presetLongFast, want: true},
	} {
		if got := tc.c.AllowsPreset(tc.region, tc.preset); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}

func TestNodeCapabilitiesPresetRepair(t *testing.T) {
	t.Parallel()

	jp := generated.Config_LoRaConfig_JP
	mapped := presetCapabilities("2.8.0", testPresetMap(&generated.LoRaRegionPresets{Region: jp, GroupIndex: 3}), nil)
	pinned := presetCapabilities("2.8.0", testPresetMap(&generated.LoRaRegionPresets{Region: regionUnset, GroupIndex: 0}), nil)

	for _, tc := range []struct {
		name           string
		c              NodeCapabilities
		previous, next testRegion
		current, want  testPreset
	}{
		{name: "legal is kept", c: mapped, previous: regionITU2M, next: regionUS, current: presetShortFast, want: presetShortFast},
		{name: "default replaces illegal", c: mapped, previous: regionUS, next: regionITU2M, current: presetLongFast, want: presetTinySlow},
		{name: "first legal if default is not", c: mapped, previous: regionUS, next: jp, current: presetTinyFast, want: presetShortFast},
		{name: "unconstrained", c: mapped, previous: regionUS, next: regionEU868, current: presetTinyFast, want: presetTinyFast},
		{name: "no map", c: NodeCapabilities{}, previous: regionUnset, next: regionUS, current: presetLongFast, want: presetLongFast},
		{name: "first setup in US", c: mapped, previous: regionUnset, next: regionUS, current: presetLongFast, want: presetLongTurbo},
		{name: "first setup elsewhere", c: mapped, previous: regionUnset, next: regionITU2M, current: presetLongFast, want: presetTinySlow},
		{name: "first setup, default not legal", c: mapped, previous: regionUnset, next: jp, current: presetLongFast, want: presetShortFast},
		{name: "first setup, chosen preset", c: mapped, previous: regionUnset, next: regionUS, current: presetShortFast, want: presetShortFast},
		{name: "not the first setup", c: mapped, previous: regionANZ, next: regionUS, current: presetLongFast, want: presetLongFast},
		{name: "pinned by the build", c: pinned, previous: regionUnset, next: regionUS, current: presetLongFast, want: presetLongFast},
	} {
		if got := tc.c.PresetForRegionChange(tc.previous, tc.next, tc.current); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	if got := mapped.RepairPreset(regionITU2M, presetLongFast); got != presetTinySlow {
		t.Errorf("repair = %v", got)
	}
	if got, ok := mapped.firstSetupDefaultPreset(regionUS); !ok || got != presetLongTurbo {
		t.Errorf("first setup default = %v %v", got, ok)
	}
	for _, region := range []testRegion{regionITU2M, regionEU868} {
		if _, ok := mapped.firstSetupDefaultPreset(region); ok {
			t.Errorf("region %v has no default of its own", region)
		}
	}
}
