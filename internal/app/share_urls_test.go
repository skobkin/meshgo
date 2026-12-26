package app

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"google.golang.org/protobuf/proto"
)

func TestBuildChannelShareURLReplace(t *testing.T) {
	rawURL, err := BuildChannelShareURL([]NodeChannelSettings{
		{
			Name:            "General",
			PSK:             []byte{0x01},
			ID:              11,
			UplinkEnabled:   true,
			DownlinkEnabled: true,
		},
	}, NodeLoRaSettings{
		UsePreset:   true,
		ModemPreset: int32(generated.Config_LoRaConfig_LONG_FAST),
		Region:      int32(generated.Config_LoRaConfig_EU_868),
	}, false)
	if err != nil {
		t.Fatalf("build replace URL: %v", err)
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.Path; got != channelSharePrefix {
		t.Fatalf("unexpected channel URL prefix: %q", got)
	}
	if parsed.RawQuery != "" {
		t.Fatalf("expected no query, got %q", parsed.RawQuery)
	}

	var set generated.ChannelSet
	if err := proto.Unmarshal(decodeRawFragment(t, parsed.Fragment), &set); err != nil {
		t.Fatalf("decode channel set: %v", err)
	}
	if len(set.GetSettings()) != 1 {
		t.Fatalf("expected one channel, got %d", len(set.GetSettings()))
	}
	if got := set.GetSettings()[0].GetName(); got != "General" {
		t.Fatalf("unexpected channel name: %q", got)
	}
	if set.GetLoraConfig().GetModemPreset() != generated.Config_LoRaConfig_LONG_FAST {
		t.Fatalf("unexpected modem preset: %v", set.GetLoraConfig().GetModemPreset())
	}
}

func TestBuildChannelShareURLMatchesAndroidPresetPayload(t *testing.T) {
	rawURL, err := BuildChannelShareURL([]NodeChannelSettings{
		{
			PSK:             []byte{0x01},
			UplinkEnabled:   true,
			DownlinkEnabled: true,
		},
	}, NodeLoRaSettings{
		UsePreset:           true,
		ModemPreset:         int32(generated.Config_LoRaConfig_LONG_FAST),
		Bandwidth:           250,
		SpreadFactor:        11,
		CodingRate:          5,
		Region:              int32(generated.Config_LoRaConfig_RU),
		HopLimit:            7,
		TxEnabled:           true,
		TxPower:             20,
		Sx126XRxBoostedGain: true,
		ConfigOkToMqtt:      true,
	}, false)
	if err != nil {
		t.Fatalf("build Android-compatible replace URL: %v", err)
	}

	const want = "https://meshtastic.org/e/#CgcSAQEoATABEhYIARj6ASALKAU4CUAHSAFQFGgByAYB"
	if rawURL != want {
		t.Fatalf("unexpected Android-compatible URL:\nwant: %s\ngot:  %s", want, rawURL)
	}
}

func TestParseChannelShareURLAndroidFixture(t *testing.T) {
	const rawURL = "https://meshtastic.org/e/#CgcSAQEoATABEhQIARj6ASALOAlAB0gBUBRoAcgGAQ"

	channelSet, err := ParseChannelShareURL(rawURL)
	if err != nil {
		t.Fatalf("parse Android channel URL: %v", err)
	}
	if len(channelSet.GetSettings()) != 1 {
		t.Fatalf("expected one channel, got %d", len(channelSet.GetSettings()))
	}
	if got := channelSet.GetSettings()[0].GetPsk(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("unexpected channel PSK: %v", got)
	}
	if channelSet.GetLoraConfig().GetModemPreset() != generated.Config_LoRaConfig_LONG_FAST {
		t.Fatalf("unexpected modem preset: %v", channelSet.GetLoraConfig().GetModemPreset())
	}
	if channelSet.GetLoraConfig().GetRegion() != generated.Config_LoRaConfig_RU {
		t.Fatalf("unexpected region: %v", channelSet.GetLoraConfig().GetRegion())
	}
}

func TestParseChannelShareURLRejectsNonMeshtasticURL(t *testing.T) {
	if _, err := ParseChannelShareURL("https://example.com/e/#CgcSAQEoATAB"); err == nil {
		t.Fatalf("expected non-Meshtastic URL to be rejected")
	}
}

func TestBuildChannelShareURLAdd(t *testing.T) {
	rawURL, err := BuildChannelShareURL([]NodeChannelSettings{
		{
			PSK:             []byte{0x01},
			UplinkEnabled:   true,
			DownlinkEnabled: true,
		},
	}, NodeLoRaSettings{
		UsePreset:           true,
		ModemPreset:         int32(generated.Config_LoRaConfig_LONG_FAST),
		Bandwidth:           250,
		SpreadFactor:        11,
		CodingRate:          5,
		Region:              int32(generated.Config_LoRaConfig_RU),
		HopLimit:            7,
		TxEnabled:           true,
		TxPower:             20,
		Sx126XRxBoostedGain: true,
		ConfigOkToMqtt:      true,
	}, true)
	if err != nil {
		t.Fatalf("build add URL: %v", err)
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got := parsed.RawQuery; got != channelShareAddFlag {
		t.Fatalf("unexpected add query: %q", got)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.Path + "#" + parsed.Fragment; got != "https://meshtastic.org/e/#CgcSAQEoATABEhYIARj6ASALKAU4CUAHSAFQFGgByAYB" {
		t.Fatalf("unexpected add payload URL body: %q", got)
	}
}

func TestBuildSharedContactURL(t *testing.T) {
	isUnmessageable := true
	const roleRouter = "ROUTER"
	rawURL, err := BuildSharedContactURL(domain.Node{
		NodeID:          "!0000002a",
		LongName:        "Alpha",
		ShortName:       "AL",
		PublicKey:       []byte{1, 2, 3},
		BoardModel:      generated.HardwareModel_T_ECHO.String(),
		Role:            roleRouter,
		IsUnmessageable: &isUnmessageable,
	})
	if err != nil {
		t.Fatalf("build shared contact URL: %v", err)
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.Path + "#"; got != contactSharePrefix {
		t.Fatalf("unexpected contact URL prefix: %q", got)
	}

	var contact generated.SharedContact
	if err := proto.Unmarshal(decodeRawFragment(t, parsed.Fragment), &contact); err != nil {
		t.Fatalf("decode shared contact: %v", err)
	}
	if contact.GetNodeNum() != 0x2a {
		t.Fatalf("unexpected node num: %d", contact.GetNodeNum())
	}
	if got := strings.TrimSpace(contact.GetUser().GetLongName()); got != "Alpha" {
		t.Fatalf("unexpected long name: %q", got)
	}
	if got := contact.GetUser().GetHwModel(); got != generated.HardwareModel_T_ECHO {
		t.Fatalf("unexpected hw model: %v", got)
	}
	if got := contact.GetUser().GetRole().String(); got != roleRouter {
		t.Fatalf("unexpected role: %v", got)
	}
	if !contact.GetUser().GetIsUnmessagable() {
		t.Fatalf("expected unmessageable flag to be preserved")
	}
}

func decodeRawFragment(t *testing.T, fragment string) []byte {
	t.Helper()

	out, err := base64.RawURLEncoding.DecodeString(fragment)
	if err != nil {
		t.Fatalf("decode fragment: %v", err)
	}

	return out
}

func TestBuildChannelShareURLKeepsAutomaticSlotAndValidCodingRate(t *testing.T) {
	cases := []struct {
		name string
		lora NodeLoRaSettings
		want uint32
	}{
		{"override above the preset's rate", NodeLoRaSettings{UsePreset: true, ModemPreset: LoRaModemPresetLongFast, CodingRate: 7}, 7},
		{"the preset's own rate", NodeLoRaSettings{UsePreset: true, ModemPreset: LoRaModemPresetLongFast, CodingRate: 5}, 5},
		{"below the preset's rate", NodeLoRaSettings{UsePreset: true, ModemPreset: LoRaModemPresetLongModerate, CodingRate: 6}, 8},
		{"out of range", NodeLoRaSettings{UsePreset: true, ModemPreset: LoRaModemPresetLongFast, CodingRate: 9}, 5},
		{"custom modem", NodeLoRaSettings{CodingRate: 5}, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.lora.Region = int32(generated.Config_LoRaConfig_US)
			raw, err := BuildChannelShareURL([]NodeChannelSettings{{Name: "A"}}, tc.lora, false)
			if err != nil {
				t.Fatalf("build URL: %v", err)
			}
			set, err := ParseChannelShareURL(raw)
			if err != nil {
				t.Fatalf("parse URL: %v", err)
			}
			if got := set.GetLoraConfig().GetCodingRate(); got != tc.want {
				t.Errorf("coding rate %d, want %d", got, tc.want)
			}
			if got := set.GetLoraConfig().GetChannelNum(); got != 0 {
				t.Errorf("slot %d, want automatic", got)
			}
		})
	}
}
