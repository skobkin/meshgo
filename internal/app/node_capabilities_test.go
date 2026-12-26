package app

import (
	"testing"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type (
	testRegion = generated.Config_LoRaConfig_RegionCode
	testPreset = generated.Config_LoRaConfig_ModemPreset
)

// capabilitiesFor returns what a node with this firmware reports. An empty
// version stands for a node which hasn't reported anything.
func capabilitiesFor(version string) NodeCapabilities {
	if version == "" {
		return NodeCapabilities{}
	}

	return NewNodeCapabilities(NodeCapabilitiesSource{
		Metadata: &generated.DeviceMetadata{FirmwareVersion: version},
	})
}

func TestParseFirmwareVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw  string
		want FirmwareVersion
		text string
	}{
		{raw: "2.8.4.24904d0", want: 20804, text: "2.8.4"},
		{raw: "2.7.26", want: 20726, text: "2.7.26"},
		{raw: "v2.7.26.54e0d8d", want: 20726, text: "2.7.26"},
		{raw: "2.8", want: 20800, text: "2.8.0"},
		{raw: "2.10.0", want: 21000, text: "2.10.0"},
		{raw: ""},
		{raw: "garbage"},
		{raw: "2"},
		{raw: "0.0.0"},
		{raw: "a.b.c"},
	}
	for _, tc := range tests {
		got := ParseFirmwareVersion(tc.raw)
		if got != tc.want || got.Known() != (tc.want != 0) || got.String() != tc.text {
			t.Errorf("ParseFirmwareVersion(%q) = %d %q, want %d %q", tc.raw, got, got, tc.want, tc.text)
		}
	}
}

func TestNodeCapabilitiesOffersField(t *testing.T) {
	t.Parallel()

	display := &generated.Config_DisplayConfig{}
	module := &generated.ModuleConfig{}

	needs := func(v FirmwareVersion) Availability {
		return Availability{Reason: UnavailableNeedsFirmware, Firmware: v}
	}
	removed := func(v FirmwareVersion) Availability {
		return Availability{Reason: UnavailableRemoved, Firmware: v}
	}

	tests := []struct {
		name    string
		version string
		message proto.Message
		field   string
		isSet   bool
		want    Availability
	}{
		{name: "since, below", version: "2.7.12", message: display, field: "use_long_node_name", want: needs(20713)},
		{name: "since, below but set", version: "2.7.12", message: display, field: "use_long_node_name", isSet: true, want: needs(20713)},
		{name: "since, at", version: "2.7.13", message: display, field: "use_long_node_name"},
		{name: "since, unknown", message: display, field: "use_long_node_name"},
		{name: "since, garbage", version: "nightly", message: display, field: "use_long_node_name"},
		{name: "removed, below", version: "2.7.26", message: module, field: "range_test"},
		{name: "removed, at", version: "2.8.0", message: module, field: "range_test", want: removed(20800)},
		{name: "removed, set", version: "2.8.0", message: module, field: "range_test", isSet: true},
		{name: "removed, unknown", message: module, field: "range_test"},
		{name: "no gates", version: "2.0.0", message: &generated.Config_PositionConfig{}, field: "gps_update_interval"},
		{name: "no release", message: &generated.User{}, field: "macaddr", want: Availability{Reason: UnavailableDeprecated}},
		{name: "no release, set", message: &generated.User{}, field: "macaddr", isSet: true},
	}
	for _, tc := range tests {
		got := capabilitiesFor(tc.version).OffersField(tc.message, tc.field, tc.isSet)
		if got != tc.want || got.OK() != (tc.want == Availability{}) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestNodeCapabilitiesRegionAndPresetSupport(t *testing.T) {
	t.Parallel()

	needs := func(v FirmwareVersion) Availability {
		return Availability{Reason: UnavailableNeedsFirmware, Firmware: v}
	}
	removed := func(v FirmwareVersion) Availability {
		return Availability{Reason: UnavailableRemoved, Firmware: v}
	}
	unsupported := Availability{Reason: UnavailableUnsupported}

	// Every region and preset of the schema: what 2.7.26 lacks and 2.8.0 lacks.
	regions := generated.Config_LoRaConfig_UNSET.Descriptor().Values()
	newRegions := map[testRegion]bool{}
	for _, region := range []testRegion{27, 28, 29, 32, 33, 34, 35, 36, 37} {
		newRegions[region] = true
	}
	for i := range regions.Len() {
		region := testRegion(regions.Get(i).Number())
		want27, want28 := Availability{}, Availability{}
		switch {
		case region == generated.Config_LoRaConfig_EU_874 || region == generated.Config_LoRaConfig_EU_917:
			want27, want28 = unsupported, unsupported
		case region == generated.Config_LoRaConfig_UA_868: //nolint:staticcheck // under test
			want28 = removed(20800)
		case newRegions[region]:
			want27 = needs(20800)
		}
		if got := capabilitiesFor("2.7.26").SupportsRegion(region); got != want27 {
			t.Errorf("region %v on 2.7.26: got %+v, want %+v", region, got, want27)
		}
		if got := capabilitiesFor("2.8.0").SupportsRegion(region); got != want28 {
			t.Errorf("region %v on 2.8.0: got %+v, want %+v", region, got, want28)
		}
	}

	presets := []struct {
		version string
		preset  testPreset
		want    Availability
	}{
		{version: "2.7.16", preset: generated.Config_LoRaConfig_LONG_TURBO, want: needs(20717)},
		{version: "2.7.17", preset: generated.Config_LoRaConfig_LONG_TURBO},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_MEDIUM_TURBO, want: needs(20800)},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_LITE_FAST, want: needs(20800)},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_LITE_SLOW, want: needs(20800)},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_NARROW_FAST, want: needs(20800)},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_NARROW_SLOW, want: needs(20800)},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_TINY_FAST, want: needs(20800)},
		{version: "2.7.26", preset: generated.Config_LoRaConfig_TINY_SLOW, want: needs(20800)},
		{version: "2.8.0", preset: generated.Config_LoRaConfig_TINY_SLOW},
		{version: "2.8.4", preset: generated.Config_LoRaConfig_LONG_SLOW},                            //nolint:staticcheck // under test
		{version: "2.6.4", preset: generated.Config_LoRaConfig_VERY_LONG_SLOW},                       //nolint:staticcheck // under test
		{version: "2.6.5", preset: generated.Config_LoRaConfig_VERY_LONG_SLOW, want: removed(20605)}, //nolint:staticcheck // under test
		{version: "", preset: generated.Config_LoRaConfig_NARROW_FAST},
		{version: "", preset: testPreset(99), want: unsupported},
	}
	for _, tc := range presets {
		if got := capabilitiesFor(tc.version).SupportsPreset(tc.preset); got != tc.want {
			t.Errorf("preset %v on %q: got %+v, want %+v", tc.preset, tc.version, got, tc.want)
		}
	}
	// Nothing in the schema is missing from the table.
	values := generated.Config_LoRaConfig_LONG_FAST.Descriptor().Values()
	for i := range values.Len() {
		preset := values.Get(i).Number()
		if got := (NodeCapabilities{}).SupportsPreset(testPreset(preset)); !got.OK() {
			t.Errorf("preset %d of the schema: %+v", preset, got)
		}
	}
}

func TestNodeCapabilitiesVersionLimits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		version    string
		longName   int
		codingRate bool
	}{
		{version: "2.7.17", longName: 39},
		{version: "2.7.18", longName: 39, codingRate: true},
		{version: "2.7.26", longName: 39, codingRate: true},
		{version: "2.8.0", longName: 24, codingRate: true},
		{version: "", longName: 39, codingRate: true},
	}
	for _, tc := range tests {
		c := capabilitiesFor(tc.version)
		if got := c.MaxLongNameBytes(); got != tc.longName {
			t.Errorf("%q: long name limit = %d, want %d", tc.version, got, tc.longName)
		}
		if got := c.SupportsCodingRateOverride(); got != tc.codingRate {
			t.Errorf("%q: coding rate override = %v, want %v", tc.version, got, tc.codingRate)
		}
	}
}

func TestNodeCapabilitiesMetadata(t *testing.T) {
	t.Parallel()

	with := func(metadata *generated.DeviceMetadata) NodeCapabilities {
		return NewNodeCapabilities(NodeCapabilitiesSource{Metadata: metadata})
	}
	unknown := NodeCapabilities{}
	if unknown.ExcludesModule(generated.ExcludedModules_RANGETEST_CONFIG) || !unknown.HasBluetooth() ||
		!unknown.HasNetwork() || !unknown.HasWifi() || !unknown.HasEthernet() {
		t.Errorf("an unknown node must have everything")
	}
	if unknown.SignatureSupport() != SignatureUnknown {
		t.Errorf("unexpected signature support: %v", unknown.SignatureSupport())
	}
	// Firmware with lockdown hides all metadata from a client which hasn't logged in.
	if hidden := with(&generated.DeviceMetadata{}); !hidden.HasBluetooth() || !hidden.HasNetwork() || hidden.SignatureSupport() != SignatureUnknown {
		t.Errorf("empty metadata must count as unknown")
	}

	bare := with(&generated.DeviceMetadata{
		FirmwareVersion: "2.8.0",
		ExcludedModules: uint32(generated.ExcludedModules_RANGETEST_CONFIG | generated.ExcludedModules_AUDIO_CONFIG),
	})
	if !bare.ExcludesModule(generated.ExcludedModules_AUDIO_CONFIG) || bare.ExcludesModule(generated.ExcludedModules_MQTT_CONFIG) {
		t.Errorf("unexpected module exclusion")
	}
	if bare.HasBluetooth() || bare.HasNetwork() {
		t.Errorf("expected no bluetooth and no network")
	}
	if got := bare.SignatureSupport(); got != SignatureNotBuilt {
		t.Errorf("2.8 without signing: %v", got)
	}

	if c := with(&generated.DeviceMetadata{FirmwareVersion: "2.7.26", HasEthernet: true}); !c.HasNetwork() || c.HasWifi() || !c.HasEthernet() || c.SignatureSupport() != SignatureFirmwareTooOld {
		t.Errorf("unexpected 2.7 capabilities")
	}
	if c := with(&generated.DeviceMetadata{FirmwareVersion: "2.8.0", HasXeddsa: true, HasWifi: true, HasBluetooth: true}); !c.HasNetwork() || !c.HasBluetooth() || c.SignatureSupport() != SignatureSupported {
		t.Errorf("unexpected 2.8 capabilities")
	}
}

func TestNodeCapabilitiesOwner(t *testing.T) {
	t.Parallel()

	if _, known := (NodeCapabilities{}).Licensed(); known {
		t.Errorf("license of an unknown node")
	}
	if _, known := (NodeCapabilities{}).DeviceRole(); known {
		t.Errorf("role of an unknown node")
	}
	licensed, role := true, generated.Config_DeviceConfig_TAK
	c := NewNodeCapabilities(NodeCapabilitiesSource{Licensed: &licensed, Role: &role})
	licensed, role = false, generated.Config_DeviceConfig_CLIENT
	if got, known := c.Licensed(); !got || !known {
		t.Errorf("licensed = %v %v", got, known)
	}
	if got, known := c.DeviceRole(); got != generated.Config_DeviceConfig_TAK || !known {
		t.Errorf("role = %v %v", got, known)
	}
}
