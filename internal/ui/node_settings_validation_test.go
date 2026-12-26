package ui

import (
	"bytes"
	"testing"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func assertValidationMessage(t *testing.T, err error, want string) {
	t.Helper()

	got := ""
	if err != nil {
		got = err.Error()
	}
	if got != want {
		t.Errorf("unexpected validation result: got %q want %q", got, want)
	}
}

func TestNodeSettingsValidatorAdapters(t *testing.T) {
	t.Parallel()

	applies := false
	validator := nodeSettingsValidatorWhen(
		func() bool { return applies },
		nodeSettingsFieldValidator("button GPIO", parseNodeDeviceUint32Field),
	)
	assertValidationMessage(t, validator("x"), "")

	applies = true
	assertValidationMessage(t, validator("x"), "button GPIO must be a non-negative integer")
	assertValidationMessage(t, validator(""), "button GPIO is required")
	assertValidationMessage(t, validator("7"), "")
}

func TestOptionalNumberParsersReportReadableErrors(t *testing.T) {
	t.Parallel()

	const (
		unsigned = "must be an integer from 0 to 4294967295"
		signed   = "must be an integer from -2147483648 to 2147483647"
	)

	tests := []struct {
		raw          string
		wantUnsigned string
		wantSigned   string
	}{
		{raw: ""},
		{raw: " 12 "},
		{raw: "-1", wantUnsigned: unsigned},
		{raw: "x", wantUnsigned: unsigned, wantSigned: signed},
		{raw: "4294967296", wantUnsigned: unsigned, wantSigned: signed},
		{raw: "2147483648", wantSigned: signed},
	}
	for _, tt := range tests {
		assertValidationMessage(t, nodeSettingsValidator(parseOptionalUint32)(tt.raw), tt.wantUnsigned)
		assertValidationMessage(t, nodeSettingsValidator(parseOptionalInt32)(tt.raw), tt.wantSigned)
	}

	assertValidationMessage(t, nodeSettingsValidator(parseUint32List)("1, 2"), "")
	assertValidationMessage(t, nodeSettingsValidator(parseUint32List)("1, x"), unsigned)
}

func TestParseNodeBluetoothFixedPINForMode(t *testing.T) {
	t.Parallel()

	const (
		fixed  = int32(generated.Config_BluetoothConfig_FIXED_PIN)
		random = int32(generated.Config_BluetoothConfig_RANDOM_PIN)
	)

	tests := []struct {
		name string
		raw  string
		mode int32
		want string
	}{
		{name: "fixed valid", raw: "123456", mode: fixed},
		{name: "fixed empty", raw: "", mode: fixed, want: "fixed PIN must be 6 digits when pairing mode is Fixed PIN"},
		{name: "fixed zero", raw: "0", mode: fixed, want: "fixed PIN must be 6 digits when pairing mode is Fixed PIN"},
		{name: "random empty", raw: "", mode: random},
		{name: "random zero", raw: "0", mode: random},
		{name: "short PIN is rejected in any mode", raw: "12", mode: random, want: "fixed PIN must be 6 digits"},
		{name: "text is rejected in any mode", raw: "x", mode: random, want: "fixed PIN must be a non-negative integer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := parseNodeBluetoothFixedPINForMode(tt.raw, tt.mode)
			assertValidationMessage(t, err, tt.want)
		})
	}
}

func TestParseNodePowerADCMultiplier(t *testing.T) {
	t.Parallel()

	validator := nodeSettingsValidator(parseNodePowerADCMultiplier)
	assertValidationMessage(t, validator("2.5"), "")
	assertValidationMessage(t, validator("0"), "ADC multiplier override ratio must be greater than zero")
	assertValidationMessage(t, validator("-1"), "ADC multiplier override ratio must be greater than zero")
	assertValidationMessage(t, validator(""), "ADC multiplier override ratio is required")
	assertValidationMessage(t, validator("x"), "ADC multiplier override ratio must be a number")
}

func TestValidateNodeLoRaFrequencySlot(t *testing.T) {
	t.Parallel()

	settings := app.NodeLoRaSettings{
		Region:      int32(generated.Config_LoRaConfig_US),
		UsePreset:   true,
		ModemPreset: app.LoRaModemPresetLongFast,
	}
	assertValidationMessage(t, validateNodeLoRaFrequencySlot(settings, 104, 0), "")
	assertValidationMessage(t, validateNodeLoRaFrequencySlot(settings, 105, 0), "frequency slot must be between 0 and 104 for selected region/settings")

	// An unknown region has no slot count to check against.
	settings.Region = 9999
	assertValidationMessage(t, validateNodeLoRaFrequencySlot(settings, 1000, 0), "")
}

func TestParseNodeSecurityAdminKeys(t *testing.T) {
	t.Parallel()

	key := encodeNodeSettingsKeyBase64(bytes.Repeat([]byte{0x11}, 32))

	tests := []struct {
		name    string
		raw     string
		managed bool
		want    string
	}{
		{name: "unmanaged empty", raw: ""},
		{name: "managed with key", raw: key, managed: true},
		{name: "managed empty", raw: "", managed: true, want: "managed mode requires at least one admin key"},
		{name: "managed separators only", raw: "\n, ;", managed: true, want: "managed mode requires at least one admin key"},
		{name: "invalid key", raw: "??", want: "admin key #1 is not valid base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := parseNodeSecurityAdminKeys(tt.raw, tt.managed)
			assertValidationMessage(t, err, tt.want)
		})
	}
}

func TestParseNodeChannelName(t *testing.T) {
	t.Parallel()

	validator := nodeSettingsValidator(parseNodeChannelName)
	assertValidationMessage(t, validator(""), "")
	assertValidationMessage(t, validator("  elevenbytes  "), "")
	assertValidationMessage(t, validator("twelve bytes"), "name must be at most 11 bytes")
	// The limit counts bytes, not characters.
	assertValidationMessage(t, validator("éééééé"), "name must be at most 11 bytes")
}
