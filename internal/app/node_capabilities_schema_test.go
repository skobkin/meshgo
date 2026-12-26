package app

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// An Offers call on something without metadata silently answers "available", so
// the versions of everything which pages gate are pinned here. Module versions
// are on ModuleConfig: LocalModuleConfig doesn't have them.
func TestSchemaGatesOfSettings(t *testing.T) {
	t.Parallel()

	var (
		device    = &generated.Config_DeviceConfig{}
		position  = &generated.Config_PositionConfig{}
		network   = &generated.Config_NetworkConfig{}
		display   = &generated.Config_DisplayConfig{}
		security  = &generated.Config_SecurityConfig{}
		module    = &generated.ModuleConfig{}
		mqtt      = &generated.ModuleConfig_MQTTConfig{}
		mapReport = &generated.ModuleConfig_MapReportSettings{}
		rangeTest = &generated.ModuleConfig_RangeTestConfig{} //nolint:staticcheck // under test
		telemetry = &generated.ModuleConfig_TelemetryConfig{}
		canned    = &generated.ModuleConfig_CannedMessageConfig{}
	)
	fields := []struct {
		message        proto.Message
		field          string
		since, removed string
	}{
		{message: device, field: "buzzer_mode", since: "2.7.0"},
		{message: device, field: "serial_enabled", removed: "2.5.0"},
		{message: device, field: "is_managed", removed: "2.5.0"},
		{message: position, field: "gps_enabled", removed: "2.2.21"},
		{message: position, field: "gps_attempt_time", removed: "2.2.18"},
		{message: network, field: "enabled_protocols", since: "2.6.0"},
		{message: network, field: "ipv6_enabled", since: "2.7.16"},
		{message: display, field: "gps_format", removed: "2.7.10"},
		{message: display, field: "compass_north_top", removed: "2.7.1"},
		{message: display, field: "use_12h_clock", since: "2.5.22"},
		{message: display, field: "use_long_node_name", since: "2.7.13"},
		{message: display, field: "enable_message_bubbles", since: "2.7.19"},
		{message: security, field: "packet_signature_policy", since: "2.8.0"},
		{message: module, field: "statusmessage", since: "2.7.20"},
		{message: module, field: "tak", since: "2.8.0"},
		{message: module, field: "range_test", removed: "2.8.0"},
		{message: mqtt, field: "json_enabled", removed: "2.8.0"},
		{message: mapReport, field: "should_report_location", since: "2.6.8"},
		{message: rangeTest, field: "clear_on_reboot", since: "2.7.11"},
		{message: telemetry, field: "device_telemetry_enabled", since: "2.7.13"},
		{message: telemetry, field: "air_quality_screen_enabled", since: "2.7.18"},
		{message: canned, field: "enabled", removed: "2.7.0"},
		{message: canned, field: "allow_input_source", removed: "2.7.0"},
	}
	for _, tc := range fields {
		check := func(version FirmwareVersion, want Availability) {
			t.Helper()
			c := capabilitiesFor(version.String())
			if got := c.OffersField(tc.message, tc.field, false); got != want {
				t.Errorf("%s on %s: got %+v, want %+v", tc.field, version, got, want)
			}
		}
		if since := ParseFirmwareVersion(tc.since); since.Known() {
			check(since-1, Availability{Reason: UnavailableNeedsFirmware, Firmware: since})
			check(since, Availability{})
		}
		if removed := ParseFirmwareVersion(tc.removed); removed.Known() {
			check(removed-1, Availability{})
			check(removed, Availability{Reason: UnavailableRemoved, Firmware: removed})
		}
	}

	values := []struct {
		value   protoreflect.Enum
		removed string
	}{
		{value: generated.Config_DeviceConfig_ROUTER_CLIENT, removed: "2.3.15"}, //nolint:staticcheck // under test
		{value: generated.Config_DeviceConfig_REPEATER, removed: "2.7.11"},      //nolint:staticcheck // under test
		{value: generated.Config_LoRaConfig_UA_868, removed: "2.8.0"},           //nolint:staticcheck // under test
		{value: generated.Config_LoRaConfig_VERY_LONG_SLOW, removed: "2.6.5"},   //nolint:staticcheck // under test
	}
	for _, tc := range values {
		removed := ParseFirmwareVersion(tc.removed)
		if got := capabilitiesFor((removed - 1).String()).OffersEnumValue(tc.value, false); !got.OK() {
			t.Errorf("%v before %s: %+v", tc.value, removed, got)
		}
		want := Availability{Reason: UnavailableRemoved, Firmware: removed}
		if got := capabilitiesFor(tc.removed).OffersEnumValue(tc.value, false); got != want {
			t.Errorf("%v on %s: %+v", tc.value, removed, got)
		}
	}

	// Offered only while set, whatever the version is.
	onlyWhileSet := []struct {
		value protoreflect.Enum
		want  UnavailableReason
	}{
		{value: generated.ModuleConfig_SerialConfig_VE_DIRECT, want: UnavailableDeprecated}, //nolint:staticcheck // under test
		{value: generated.ModuleConfig_SerialConfig_LOG, want: UnavailableDeprecated},       //nolint:staticcheck // under test
		{value: generated.ModuleConfig_SerialConfig_LOGTEXT, want: UnavailableDeprecated},   //nolint:staticcheck // under test
		{value: generated.ModuleConfig_SerialConfig_MODBUS, want: UnavailableUnsupported},
		{value: generated.ModuleConfig_AudioConfig_CODEC2_700C, want: UnavailableUnsupported},
		{value: generated.ModuleConfig_AudioConfig_CODEC2_450, want: UnavailableUnsupported},
	}
	for _, tc := range onlyWhileSet {
		for _, version := range []string{"", "2.7.26", "2.8.4"} {
			c := capabilitiesFor(version)
			if got := c.OffersEnumValue(tc.value, false); got != (Availability{Reason: tc.want}) {
				t.Errorf("%v on %q: %+v", tc.value, version, got)
			}
			if got := c.OffersEnumValue(tc.value, true); !got.OK() {
				t.Errorf("%v on %q while set: %+v", tc.value, version, got)
			}
		}
	}
}

// The schema deprecates them, but older firmware runs them and Android offers
// them.
func TestSchemaGateOldCodec2Modes(t *testing.T) {
	t.Parallel()

	for _, value := range []generated.ModuleConfig_AudioConfig_Audio_Baud{
		generated.ModuleConfig_AudioConfig_CODEC2_700,  //nolint:staticcheck // under test
		generated.ModuleConfig_AudioConfig_CODEC2_700B, //nolint:staticcheck // under test
	} {
		for _, version := range []string{"", "2.7.26", "2.8.4"} {
			if got := capabilitiesFor(version).OffersEnumValue(value, false); !got.OK() {
				t.Errorf("%v on %q: %+v", value, version, got)
			}
		}
	}
}

func TestOffersEnumValueTakesPointersAndTables(t *testing.T) {
	t.Parallel()

	c := capabilitiesFor("2.7.26")
	if got := c.OffersEnumValue(generated.ModuleConfig_SerialConfig_MODBUS.Enum(), false); got.Reason != UnavailableUnsupported {
		t.Errorf("MODBUS by pointer: %+v", got)
	}
	for _, region := range []generated.Config_LoRaConfig_RegionCode{
		generated.Config_LoRaConfig_EU_874, generated.Config_LoRaConfig_EU_866, generated.Config_LoRaConfig_US,
	} {
		want := c.SupportsRegion(region)
		if got := c.OffersEnumValue(region, false); got != want {
			t.Errorf("%v: %+v, want %+v", region, got, want)
		}
		if got := c.OffersEnumValue(region.Enum(), false); got != want {
			t.Errorf("%v by pointer: %+v, want %+v", region, got, want)
		}
	}
	preset := generated.Config_LoRaConfig_LONG_SLOW //nolint:staticcheck // under test
	if got, want := c.OffersEnumValue(preset, false), c.SupportsPreset(preset); got != want {
		t.Errorf("%v: %+v, want %+v", preset, got, want)
	}
	// As for other values, a set one stays unless the firmware is too old.
	if got := c.OffersEnumValue(generated.Config_LoRaConfig_EU_874, true); !got.OK() {
		t.Errorf("set EU_874: %+v", got)
	}
	if got := c.OffersEnumValue(generated.Config_LoRaConfig_EU_866, true); got.Reason != UnavailableNeedsFirmware {
		t.Errorf("set EU_866: %+v", got)
	}
}
