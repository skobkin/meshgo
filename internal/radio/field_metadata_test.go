package radio

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// Firmware version checks rely on these annotations being readable at runtime.
func TestSchemaFirmwareMetadataIsReadableFromDescriptors(t *testing.T) {
	t.Parallel()

	display := (&generated.Config_DisplayConfig{}).ProtoReflect().Descriptor().Fields()
	moduleConfig := (&generated.ModuleConfig{}).ProtoReflect().Descriptor().Fields()
	regions := generated.Config_LoRaConfig_UNSET.Descriptor().Values()

	tests := []struct {
		name            string
		descriptor      protoreflect.Descriptor
		extension       protoreflect.ExtensionType
		sinceFirmware   string
		deprecatedSince string
	}{
		{
			name:          "field since firmware",
			descriptor:    display.ByName("use_long_node_name"),
			extension:     generated.E_FieldMetadata,
			sinceFirmware: "2.7.13",
		},
		{
			name:          "tak module since firmware",
			descriptor:    moduleConfig.ByName("tak"),
			extension:     generated.E_FieldMetadata,
			sinceFirmware: "2.8.0",
		},
		{
			name:          "status message module since firmware",
			descriptor:    moduleConfig.ByName("statusmessage"),
			extension:     generated.E_FieldMetadata,
			sinceFirmware: "2.7.20",
		},
		{
			name:            "field deprecated since",
			descriptor:      moduleConfig.ByName("range_test"),
			extension:       generated.E_FieldMetadata,
			deprecatedSince: "2.8.0",
		},
		{
			name:            "enum value deprecated since",
			descriptor:      regions.ByName("UA_868"),
			extension:       generated.E_EnumValueMetadata,
			deprecatedSince: "2.8.0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			metadata, ok := proto.GetExtension(tc.descriptor.Options(), tc.extension).(*generated.FieldMetadata)
			if !ok {
				t.Fatalf("unexpected extension type")
			}
			if got := metadata.GetSinceFirmware(); got != tc.sinceFirmware {
				t.Fatalf("since_firmware = %q, want %q", got, tc.sinceFirmware)
			}
			if got := metadata.GetDeprecatedSince(); got != tc.deprecatedSince {
				t.Fatalf("deprecated_since = %q, want %q", got, tc.deprecatedSince)
			}
		})
	}
}
