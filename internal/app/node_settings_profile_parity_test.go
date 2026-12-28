package app

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// profileNode is a node which answers every read of a profile export. prepare
// sets up each of its empty sections.
func profileNode(t *testing.T, prepare func(protoreflect.Message)) (*NodeSettingsService, *settingsNode) {
	t.Helper()
	service, node := newSettingsNode(t)
	node.storeWrites = true
	section := func(message protoreflect.Message, kind int32) {
		field := message.Descriptor().Oneofs().Get(0).Fields().ByNumber(protoreflect.FieldNumber(kind) + 1)
		inner := message.Mutable(field).Message()
		if prepare != nil {
			prepare(inner)
		}
	}
	for kind := range generated.AdminMessage_SECURITY_CONFIG + 1 {
		config := &generated.Config{}
		section(config.ProtoReflect(), int32(kind))
		node.configs[kind] = config
	}
	for kind := range generated.AdminMessage_MESHBEACON_CONFIG + 1 {
		config := &generated.ModuleConfig{}
		section(config.ProtoReflect(), int32(kind))
		node.modules[kind] = config
	}

	return service, node
}

func trackFirmware(service *NodeSettingsService, metadata *generated.DeviceMetadata) *NodeCapabilitiesTracker {
	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, localNodeFrame(1, 1))
	if metadata != nil {
		feed(tracker, radio.DecodedFrame{DeviceMetadata: metadata})
	}
	service.TrackCapabilities(tracker)

	return tracker
}

func requestsTAK(node *settingsNode) bool {
	return slices.ContainsFunc(node.sent, func(sent sentAdmin) bool {
		request, ok := sent.message.GetPayloadVariant().(*generated.AdminMessage_GetModuleConfigRequest)

		return ok && request.GetModuleConfigRequest == generated.AdminMessage_TAK_CONFIG
	})
}

func writtenModules(node *settingsNode) (tak, traffic, beacon bool) {
	for _, sent := range node.written() {
		config := sent.message.GetSetModuleConfig()
		tak = tak || config.GetTak() != nil
		traffic = traffic || config.GetTrafficManagement() != nil
		beacon = beacon || config.GetMeshBeacon() != nil
	}

	return tak, traffic, beacon
}

func writtenOwner(node *settingsNode) *generated.User {
	for _, sent := range node.written() {
		if owner := sent.message.GetSetOwner(); owner != nil {
			return owner
		}
	}

	return nil
}

func exportProfile(t *testing.T, service *NodeSettingsService) *generated.DeviceProfile {
	t.Helper()
	profile, err := service.ExportProfile(t.Context(), mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("export profile: %v", err)
	}

	return profile
}

func importProfile(t *testing.T, service *NodeSettingsService, profile *generated.DeviceProfile) []NodeProfileSkip {
	t.Helper()
	ctx, report := WithSaveReport(context.Background())
	if err := service.ImportProfile(ctx, mustLocalNodeTarget(), profile, NodeProfileImportOptions{}); err != nil {
		t.Fatalf("import profile: %v", err)
	}

	return report.Skipped()
}

func TestProfileRoundTripBetweenNodes(t *testing.T) {
	source, sourceNode := profileNode(t, fill)
	sourceNode.owner = &generated.User{
		LongName: "Source", ShortName: "S", IsLicensed: true, IsUnmessagable: proto.Bool(true),
	}
	sourceNode.channels[0] = &generated.Channel{
		Role:     generated.Channel_PRIMARY,
		Settings: &generated.ChannelSettings{Name: "Main", Psk: []byte{1}, Id: 7},
	}
	target, targetNode := profileNode(t, nil)
	targetNode.owner = &generated.User{LongName: "Target", ShortName: "T", IsUnmessagable: proto.Bool(false)}
	targetNode.ringtone, targetNode.canned = "", ""

	exported := exportProfile(t, source)
	if exported.GetModuleConfig().GetTak() == nil || !exported.GetIsUnmessagable() || !exported.GetIsLicensed() {
		t.Fatalf("expected TAK and the owner's flags in the export: %v", exported)
	}
	if exported.GetModuleConfig().GetTrafficManagement() != nil || exported.GetModuleConfig().GetMeshBeacon() != nil {
		t.Fatalf("unexpected sections in the export: %v", exported.GetModuleConfig())
	}

	raw, err := EncodeDeviceProfile(exported)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeDeviceProfile(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	importProfile(t, target, decoded)
	again := exportProfile(t, target)

	// Licensed mode is not imported.
	if again.GetIsLicensed() {
		t.Fatal("the import has switched licensed mode on")
	}
	again.IsLicensed = exported.IsLicensed
	if !proto.Equal(exported, again) {
		t.Fatalf("profiles differ:\nfirst:  %v\nsecond: %v", exported, again)
	}
}

func TestImportProfileUnmessageable(t *testing.T) {
	name := "New"
	for _, tc := range []struct {
		name    string
		current *bool
		profile *generated.DeviceProfile
		want    *bool
	}{
		{name: "absent keeps set", current: proto.Bool(true), profile: &generated.DeviceProfile{LongName: &name}, want: proto.Bool(true)},
		{name: "absent keeps unset", profile: &generated.DeviceProfile{LongName: &name}},
		{name: "false alone", current: proto.Bool(true), profile: &generated.DeviceProfile{IsUnmessagable: proto.Bool(false)}, want: proto.Bool(false)},
		{name: "true alone", profile: &generated.DeviceProfile{IsUnmessagable: proto.Bool(true)}, want: proto.Bool(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.owner = &generated.User{LongName: "Old", ShortName: "O", IsLicensed: true, IsUnmessagable: tc.current}

			importProfile(t, service, tc.profile)

			owner := writtenOwner(node)
			if owner == nil {
				t.Fatal("expected the owner to be written")
			}
			if !owner.GetIsLicensed() || owner.GetShortName() != "O" {
				t.Fatalf("unexpected owner: %v", owner)
			}
			if !equalPointed(owner.IsUnmessagable, tc.want) {
				t.Fatalf("unmessageable = %v, want %v", owner.IsUnmessagable, tc.want)
			}
		})
	}
}

func TestProfileTAKFollowsSupport(t *testing.T) {
	takExcluded := uint32(generated.ExcludedModules_TAK_CONFIG)
	for _, tc := range []struct {
		name     string
		metadata *generated.DeviceMetadata
		want     Availability
	}{
		{
			name:     "old firmware",
			metadata: &generated.DeviceMetadata{FirmwareVersion: "2.7.26"},
			want:     Availability{Reason: UnavailableNeedsFirmware, Firmware: FirmwareVersion2_8},
		},
		{
			name:     "built without",
			metadata: &generated.DeviceMetadata{FirmwareVersion: "2.8.4", ExcludedModules: takExcluded},
			want:     Availability{Reason: UnavailableUnsupported},
		},
		{name: "supported", metadata: &generated.DeviceMetadata{FirmwareVersion: "2.8.0"}},
		{name: "unknown version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := profileNode(t, nil)
			trackFirmware(service, tc.metadata)

			profile := exportProfile(t, service)
			if got := profile.GetModuleConfig().GetTak() != nil; got != tc.want.OK() {
				t.Fatalf("TAK exported: %t", got)
			}
			if requestsTAK(node) != tc.want.OK() {
				t.Fatalf("TAK requested: %t", requestsTAK(node))
			}

			skipped := importProfile(t, service, &generated.DeviceProfile{ModuleConfig: &generated.LocalModuleConfig{
				Tak: &generated.ModuleConfig_TAKConfig{Team: generated.Team_Red},
			}})
			if tak, _, _ := writtenModules(node); tak != tc.want.OK() {
				t.Fatalf("TAK written: %t", tak)
			}
			var want []NodeProfileSkip
			if !tc.want.OK() {
				want = []NodeProfileSkip{{Section: NodeProfileSectionTAK, Availability: tc.want}}
			}
			if !slices.Equal(skipped, want) {
				t.Fatalf("skipped = %v, want %v", skipped, want)
			}
		})
	}
}

func TestExportProfileWhenTAKCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		fails   bool
	}{
		{name: "unknown version"},
		{name: "supporting firmware", version: "2.8.4", fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := profileNode(t, nil)
			if tc.version != "" {
				trackFirmware(service, &generated.DeviceMetadata{FirmwareVersion: tc.version})
			}
			delete(node.modules, generated.AdminMessage_TAK_CONFIG)

			ctx, report := WithSaveReport(context.Background())
			profile, err := service.ExportProfile(ctx, mustLocalNodeTarget())
			if tc.fails {
				if err == nil {
					t.Fatal("expected the export to fail")
				}

				return
			}
			if err != nil {
				t.Fatalf("export profile: %v", err)
			}
			if profile.GetModuleConfig().GetTak() != nil || profile.Ringtone == nil {
				t.Fatalf("unexpected profile: %v", profile)
			}
			want := []NodeProfileSkip{{Section: NodeProfileSectionTAK}}
			if !slices.Equal(report.Skipped(), want) {
				t.Fatalf("skipped = %v, want %v", report.Skipped(), want)
			}
		})
	}
}

func TestImportProfileTellsWhatItLeavesOut(t *testing.T) {
	service, node := newSettingsNode(t)
	modules := &generated.LocalModuleConfig{
		TrafficManagement: &generated.ModuleConfig_TrafficManagementConfig{},
		MeshBeacon:        &generated.ModuleConfig_MeshBeaconConfig{},
	}
	unknown := protowire.AppendVarint(protowire.AppendTag(nil, 1000, protowire.VarintType), 1)
	modules.ProtoReflect().SetUnknown(unknown)

	skipped := importProfile(t, service, &generated.DeviceProfile{
		ModuleConfig: modules,
		IsLicensed:   proto.Bool(true),
	})

	want := []NodeProfileSkip{
		{Section: NodeProfileSectionTrafficManagement},
		{Section: NodeProfileSectionMeshBeacon},
		{Section: NodeProfileSectionUnknown},
		{Section: NodeProfileSectionLicensed},
	}
	if !slices.Equal(skipped, want) {
		t.Fatalf("skipped = %v, want %v", skipped, want)
	}
	if _, traffic, beacon := writtenModules(node); traffic || beacon {
		t.Fatal("unexpected module writes")
	}
	if writtenOwner(node) != nil {
		t.Fatal("licensed mode alone must not write the owner")
	}
}

func TestImportProfileRecordsTheDeviceRole(t *testing.T) {
	service, _ := newSettingsNode(t)
	tracker := trackFirmware(service, nil)

	importProfile(t, service, &generated.DeviceProfile{Config: &generated.LocalConfig{
		Device: &generated.Config_DeviceConfig{Role: generated.Config_DeviceConfig_TAK},
	}})

	if role, known := tracker.Current().DeviceRole(); !known || role != generated.Config_DeviceConfig_TAK {
		t.Fatalf("role = %v, known %t", role, known)
	}
}

func TestExportProfileChannelURLCarriesTheWholeLoRaConfig(t *testing.T) {
	service, node := profileNode(t, fill)
	node.channels[0] = &generated.Channel{Role: generated.Channel_PRIMARY, Settings: &generated.ChannelSettings{Name: "Main"}}

	set, err := ParseChannelShareURL(exportProfile(t, service).GetChannelUrl())
	if err != nil {
		t.Fatalf("parse channel URL: %v", err)
	}
	want := node.configs[generated.AdminMessage_LORA_CONFIG].GetLora()
	if !proto.Equal(set.GetLoraConfig(), want) {
		t.Fatalf("LoRa config = %v, want %v", set.GetLoraConfig(), want)
	}
}
