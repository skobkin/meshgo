package app

import (
	"testing"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestLoRaStoredCodingRate(t *testing.T) {
	for _, tc := range []struct {
		preset       int32
		stored, want uint32
	}{
		{LoRaModemPresetLongFast, 0, 5},
		{LoRaModemPresetLongFast, 7, 7},
		// Firmware before 2.8 would run a lower rate than the preset's.
		{LoRaModemPresetLongModerate, 0, 8},
		{LoRaModemPresetLongModerate, 5, 8},
		{99, 6, 6},
	} {
		if got := LoRaStoredCodingRate(tc.preset, tc.stored); got != tc.want {
			t.Errorf("preset %d with %d: %d, want %d", tc.preset, tc.stored, got, tc.want)
		}
	}
}

func TestShareLinkCarriesThePresetsCodingRate(t *testing.T) {
	raw, err := BuildChannelShareURL([]NodeChannelSettings{{Name: "A"}},
		NodeLoRaSettings{UsePreset: true, ModemPreset: LoRaModemPresetLongModerate}, false)
	if err != nil {
		t.Fatalf("build URL: %v", err)
	}
	set, err := ParseChannelShareURL(raw)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got := set.GetLoraConfig().GetCodingRate(); got != 8 {
		t.Errorf("coding rate %d, want 8", got)
	}
}

// Before 2.8 firmware runs any stored rate of 5 to 8, also one below the preset's.
func TestNodeCodingRateOverride(t *testing.T) {
	version := func(raw string) NodeCapabilities {
		return NewNodeCapabilities(NodeCapabilitiesSource{Metadata: &generated.DeviceMetadata{FirmwareVersion: raw}})
	}
	for _, tc := range []struct {
		version      string
		preset       int32
		stored, want uint32
	}{
		{"2.7.26", LoRaModemPresetLongModerate, 5, 5},
		{"2.7.18", LoRaModemPresetLongModerate, 7, 7},
		{"2.7.26", LoRaModemPresetLongModerate, 8, 0},
		// Ignored by firmware, which then runs the preset's own.
		{"2.7.26", LoRaModemPresetLongModerate, 0, 0},
		{"2.7.26", LoRaModemPresetLongModerate, 4, 0},
		{"2.7.26", LoRaModemPresetLongFast, 5, 0},
		{"2.7.17", LoRaModemPresetLongModerate, 5, 0},
		{"2.8.4", LoRaModemPresetLongModerate, 5, 0},
		{"", LoRaModemPresetLongModerate, 5, 0},
		{"2.8.4", LoRaModemPresetLongFast, 7, 7},
	} {
		if got := version(tc.version).NodeCodingRateOverride(tc.preset, tc.stored); got != tc.want {
			t.Errorf("%s preset %d with %d: %d, want %d", tc.version, tc.preset, tc.stored, got, tc.want)
		}
	}
}
