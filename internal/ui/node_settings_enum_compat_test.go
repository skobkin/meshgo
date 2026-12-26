package ui

import (
	"testing"

	"fyne.io/fyne/v2/widget"
)

// Stands for a value added by a firmware newer than the schema.
const unknownEnumValue int32 = 1000

func TestNodeLoRaUnknownEnumsRoundTrip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		value   int32
		options []nodeLoRaEnumOption
	}{
		{
			name:    "region",
			value:   unknownEnumValue,
			options: nodeLoRaRegionOptions,
		},
		{
			name:    "modem preset",
			value:   unknownEnumValue,
			options: nodeLoRaModemPresetOptions,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			selectWidget := widget.NewSelect(nodeLoRaChoices(tc.options, []int32{tc.value}, func(int32) bool { return true }), nil)
			selectWidget.SetSelected(nodeLoRaEnumLabel(tc.value, tc.options))

			got, err := nodeLoRaParseEnumLabel(tc.name, selectWidget.Selected, tc.options)
			if err != nil {
				t.Fatalf("parse unsupported value: %v", err)
			}
			if got != tc.value {
				t.Fatalf("round-trip value = %d, want %d", got, tc.value)
			}
		})
	}
}

func TestNodeDisplayUnknownOLEDTypeRoundTrips(t *testing.T) {
	t.Parallel()

	selectWidget := widget.NewSelect(nil, nil)
	nodeDisplaySetEnumSelect(selectWidget, nodeDisplayOledTypeOptions, unknownEnumValue)

	got, err := nodeDisplayParseEnumLabel("OLED type", selectWidget.Selected, nodeDisplayOledTypeOptions)
	if err != nil {
		t.Fatalf("parse unsupported value: %v", err)
	}
	if got != unknownEnumValue {
		t.Fatalf("round-trip value = %d, want %d", got, unknownEnumValue)
	}
}
