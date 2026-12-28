package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func unknownField() []byte {
	return protowire.AppendVarint(protowire.AppendTag(nil, 1000, protowire.VarintType), 1)
}

func TestExportProfileKeepsChannelsAsTheNodeHasThem(t *testing.T) {
	service, node := profileNode(t, nil)
	primary := &generated.ChannelSettings{Name: "Main", ChannelNum: 3} //nolint:staticcheck // kept as the node has it
	primary.ProtoReflect().SetUnknown(unknownField())
	secondary := &generated.ChannelSettings{Name: "Ops", ModuleSettings: &generated.ModuleSettings{}}
	node.channels[0] = &generated.Channel{Role: generated.Channel_PRIMARY, Settings: primary}
	node.channels[1] = &generated.Channel{Index: 1, Role: generated.Channel_SECONDARY, Settings: secondary}

	set, err := ParseChannelShareURL(exportProfile(t, service).GetChannelUrl())
	if err != nil {
		t.Fatalf("parse channel URL: %v", err)
	}
	for i, want := range []*generated.ChannelSettings{primary, secondary} {
		if got := set.GetSettings()[i]; !proto.Equal(got, want) {
			t.Errorf("channel %d = %v, want %v", i, got, want)
		}
	}
}

func writtenLoRa(node *settingsNode) *generated.Config_LoRaConfig {
	for _, sent := range node.written() {
		if lora := sent.message.GetSetConfig().GetLora(); lora != nil {
			return lora
		}
	}

	return nil
}

func TestImportProfileChoosesTheLoRaConfig(t *testing.T) {
	full := &generated.Config_LoRaConfig{
		UsePreset: true, Region: generated.Config_LoRaConfig_EU_868, HopLimit: 5, CodingRate: 8,
		FemLnaMode: generated.Config_LoRaConfig_ENABLED, SerialHalOnly: true, TransparentMode: true,
	}
	full.ProtoReflect().SetUnknown(unknownField())
	// What an older MeshGo put into the URL.
	old := &generated.Config_LoRaConfig{
		UsePreset: true, Region: generated.Config_LoRaConfig_EU_868, HopLimit: 5, ChannelNum: 2,
	}
	manual := &generated.Config_LoRaConfig{
		Region: generated.Config_LoRaConfig_EU_868, CodingRate: 5, FemLnaMode: generated.Config_LoRaConfig_ENABLED,
	}
	oldManual := &generated.Config_LoRaConfig{Region: generated.Config_LoRaConfig_EU_868, CodingRate: 5}
	different := proto.CloneOf(old)
	different.HopLimit = 7
	otherSlot := proto.CloneOf(full)
	otherSlot.ChannelNum = 4
	chosenSlot := proto.CloneOf(full)
	chosenSlot.ChannelNum = 9

	for _, tc := range []struct {
		name             string
		config, url, out *generated.Config_LoRaConfig
	}{
		{name: "older MeshGo", config: full, url: old, out: full},
		{name: "older MeshGo without preset", config: manual, url: oldManual, out: manual},
		{name: "Android", config: full, url: full, out: full},
		{name: "really different", config: full, url: different, out: different},
		// The node has none of the hardware settings.
		{name: "different slot", config: chosenSlot, url: otherSlot, out: withoutHardwareLoRa(otherSlot)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.configs[generated.AdminMessage_LORA_CONFIG] = loraConfigOf(&generated.Config_LoRaConfig{})

			importProfile(t, service, &generated.DeviceProfile{
				Config:     &generated.LocalConfig{Lora: tc.config},
				ChannelUrl: proto.String(channelURLOf(t, tc.url, &generated.ChannelSettings{Name: "Main"})),
			})

			if got := writtenLoRa(node); !proto.Equal(got, tc.out) {
				t.Fatalf("written = %v, want %v", got, tc.out)
			}
		})
	}
}

func withoutHardwareLoRa(lora *generated.Config_LoRaConfig) *generated.Config_LoRaConfig {
	out := proto.CloneOf(lora)
	out.FemLnaMode, out.SerialHalOnly, out.TransparentMode = 0, false, false

	return out
}

func channelURLOf(t *testing.T, lora *generated.Config_LoRaConfig, settings ...*generated.ChannelSettings) string {
	t.Helper()
	channels := make([]NodeChannelSettings, 0, len(settings))
	for _, item := range settings {
		channels = append(channels, NodeChannelSettings{source: item})
	}
	url, err := profileChannelURL(channels, lora)
	if err != nil {
		t.Fatalf("build channel URL: %v", err)
	}

	return url
}

func TestImportProfileDropsBlankSecondaryChannels(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	url := channelURLOf(t, nil,
		&generated.ChannelSettings{},
		&generated.ChannelSettings{},
		&generated.ChannelSettings{Name: "Ops"},
		&generated.ChannelSettings{Name: " "},
		&generated.ChannelSettings{Psk: []byte{1}},
	)

	importProfile(t, service, &generated.DeviceProfile{ChannelUrl: &url})

	var active []string
	for _, channel := range node.channels {
		if channel.GetRole() != generated.Channel_DISABLED {
			active = append(active, channel.GetSettings().GetName())
		}
	}
	// The primary stays even if it is blank; the last one has only a key.
	if want := []string{"", "Ops", ""}; !slices.Equal(active, want) {
		t.Fatalf("active channels %q, want %q", active, want)
	}
}

func TestImportProfileSkipsLicensedOnlyForAnUnlicensedNode(t *testing.T) {
	for licensed, want := range map[bool][]NodeProfileSkip{
		true:  nil,
		false: {{Section: NodeProfileSectionLicensed}},
	} {
		service, node := newSettingsNode(t)
		node.owner = &generated.User{IsLicensed: licensed}

		if got := importProfile(t, service, &generated.DeviceProfile{IsLicensed: proto.Bool(true)}); !slices.Equal(got, want) {
			t.Errorf("licensed %t: skipped %v, want %v", licensed, got, want)
		}
	}
}

// Firmware applies the defaults of a new role when the device config arrives, and
// takes a missing unmessageable flag for false.
func TestImportProfileOrdersOwnerAndDeviceConfig(t *testing.T) {
	name := "New"
	device := &generated.LocalConfig{Device: &generated.Config_DeviceConfig{Role: generated.Config_DeviceConfig_ROUTER}}
	for _, tc := range []struct {
		name          string
		unmessageable *bool
		ownerLast     bool
	}{
		{name: "the profile's value wins over the role's default", unmessageable: proto.Bool(false), ownerLast: true},
		{name: "without one the role's default stays"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)

			importProfile(t, service, &generated.DeviceProfile{
				LongName: &name, IsUnmessagable: tc.unmessageable, Config: device,
			})

			owner, config := -1, -1
			for i, sent := range node.written() {
				if sent.message.GetSetOwner() != nil {
					owner = i
				}
				if sent.message.GetSetConfig().GetDevice() != nil {
					config = i
				}
			}
			if owner < 0 || config < 0 || (owner > config) != tc.ownerLast {
				t.Fatalf("owner at %d, device config at %d", owner, config)
			}
		})
	}
}

func TestExportProfileTellsWhatItLeavesOut(t *testing.T) {
	coordinates := NodeProfileSkip{Section: NodeProfileSectionFixedCoordinates}
	for _, tc := range []struct {
		name string
		set  func(*settingsNode)
		want []NodeProfileSkip
	}{
		{name: "nothing set", set: func(*settingsNode) {}},
		{
			// What firmware 2.8.4 sets on a new node (NodeDB.cpp).
			name: "firmware defaults",
			set: func(node *settingsNode) {
				node.modules[generated.AdminMessage_TRAFFICMANAGEMENT_CONFIG].GetTrafficManagement().PositionMinIntervalSecs = 6 * 60 * 60
				node.modules[generated.AdminMessage_MESHBEACON_CONFIG].GetMeshBeacon().Flags = uint32(
					generated.ModuleConfig_MeshBeaconConfig_FLAG_LISTEN_ENABLED |
						generated.ModuleConfig_MeshBeaconConfig_FLAG_LEGACY_SPLIT)
			},
		},
		{
			name: "broadcasting beacon",
			set: func(node *settingsNode) {
				node.modules[generated.AdminMessage_MESHBEACON_CONFIG].GetMeshBeacon().Flags = uint32(
					generated.ModuleConfig_MeshBeaconConfig_FLAG_BROADCAST_ENABLED)
			},
			want: []NodeProfileSkip{{Section: NodeProfileSectionMeshBeacon}},
		},
		{
			name: "everything",
			set: func(node *settingsNode) {
				node.modules[generated.AdminMessage_TRAFFICMANAGEMENT_CONFIG].GetTrafficManagement().PositionMinIntervalSecs = 5
				node.modules[generated.AdminMessage_MESHBEACON_CONFIG].GetMeshBeacon().BroadcastMessage = "hi"
				node.configs[generated.AdminMessage_POSITION_CONFIG].GetPosition().FixedPosition = true
			},
			want: []NodeProfileSkip{
				{Section: NodeProfileSectionMeshBeacon},
				coordinates,
			},
		},
		{
			name: "unreadable",
			set: func(node *settingsNode) {
				delete(node.modules, generated.AdminMessage_MESHBEACON_CONFIG)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node := profileNode(t, nil)
			trackFirmware(service, &generated.DeviceMetadata{FirmwareVersion: "2.8.4"})
			tc.set(node)

			ctx, report := WithSaveReport(context.Background())
			if _, err := service.ExportProfile(ctx, mustLocalNodeTarget()); err != nil {
				t.Fatalf("export profile: %v", err)
			}
			if got := report.Skipped(); !slices.Equal(got, tc.want) {
				t.Fatalf("skipped = %v, want %v", got, tc.want)
			}
		})
	}
}

// Firmware 2.7.26 answers a request for a section which it doesn't have with an
// empty ModuleConfig.
func TestExportProfileFromFirmwareWithoutTAK(t *testing.T) {
	service, node := profileNode(t, nil)
	for _, kind := range []generated.AdminMessage_ModuleConfigType{
		generated.AdminMessage_TAK_CONFIG,
		generated.AdminMessage_TRAFFICMANAGEMENT_CONFIG,
		generated.AdminMessage_MESHBEACON_CONFIG,
	} {
		node.modules[kind] = &generated.ModuleConfig{}
	}

	ctx, report := WithSaveReport(context.Background())
	profile, err := service.ExportProfile(ctx, mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("export profile: %v", err)
	}
	if profile.GetModuleConfig().GetTak() != nil || len(report.Skipped()) != 0 {
		t.Fatalf("TAK %v, skipped %v", profile.GetModuleConfig().GetTak(), report.Skipped())
	}
}

func TestImportProfileNotesACutLongName(t *testing.T) {
	// 13 runes of two bytes each.
	name := strings.Repeat("é", 13)
	for version, want := range map[string][]NodeProfileSkip{
		"2.8.4":  {{Section: NodeProfileSectionLongName, Limit: 24}},
		"2.7.26": nil,
	} {
		service, _ := newSettingsNode(t)
		trackFirmware(service, &generated.DeviceMetadata{FirmwareVersion: version})

		if got := importProfile(t, service, &generated.DeviceProfile{LongName: &name}); !slices.Equal(got, want) {
			t.Errorf("%s: skipped %v, want %v", version, got, want)
		}
	}
}

func TestImportProfileReadFailureIsNotPartial(t *testing.T) {
	service, node := newSettingsNode(t)

	err := service.ImportProfile(t.Context(), mustLocalNodeTarget(), &generated.DeviceProfile{
		Config: &generated.LocalConfig{Lora: &generated.Config_LoRaConfig{}},
	}, NodeProfileImportOptions{})

	if err == nil || strings.Contains(err.Error(), "partially applied") {
		t.Fatalf("error = %v", err)
	}
	if len(node.written()) != 0 {
		t.Fatalf("unexpected writes: %v", node.written())
	}
}

// Another node connects during the import, so the tracker forgets the firmware
// of the one which the import began with.
func TestImportProfileDecidesAboutTAKBeforeTheSave(t *testing.T) {
	service, node := newSettingsNode(t)
	tracker := NewNodeCapabilitiesTracker()
	feed(tracker, localNodeFrame(1, 1), metadataFrame("2.7.26"))
	service.TrackCapabilities(tracker)
	node.hook = func(sent sentAdmin) bool {
		if sent.message.GetBeginEditSettings() {
			feed(tracker, localNodeFrame(2, 2))
		}

		return false
	}

	skipped := importProfile(t, service, &generated.DeviceProfile{ModuleConfig: &generated.LocalModuleConfig{
		Tak: &generated.ModuleConfig_TAKConfig{},
	}})

	if tak, _, _ := writtenModules(node); tak || len(skipped) != 1 {
		t.Fatalf("TAK written %t, skipped %v", tak, skipped)
	}
}

func TestImportProfileDoesNotRecordTheRoleOfAFailedImport(t *testing.T) {
	service, node := newSettingsNode(t)
	tracker := trackFirmware(service, nil)
	node.hook = func(sent sentAdmin) bool {
		if !sent.message.GetCommitEditSettings() {
			return false
		}
		node.status(sent.id, domain.MessageStatusFailed)

		return true
	}

	err := service.ImportProfile(t.Context(), mustLocalNodeTarget(), &generated.DeviceProfile{
		Config: &generated.LocalConfig{Device: &generated.Config_DeviceConfig{Role: generated.Config_DeviceConfig_TAK}},
	}, NodeProfileImportOptions{})

	if err == nil {
		t.Fatal("expected the import to fail")
	}
	if _, known := tracker.Current().DeviceRole(); known {
		t.Fatal("the role of a failed import was recorded")
	}
}

func TestImportProfileIntoARemoteNodeIgnoresTheLocalFirmware(t *testing.T) {
	service, node := newSettingsNode(t)
	trackFirmware(service, &generated.DeviceMetadata{FirmwareVersion: "2.7.26"})

	err := service.ImportProfile(t.Context(), NodeSettingsTarget{NodeID: "!00000001"}, &generated.DeviceProfile{
		ModuleConfig: &generated.LocalModuleConfig{Tak: &generated.ModuleConfig_TAKConfig{}},
	}, NodeProfileImportOptions{})
	if err != nil {
		t.Fatalf("import profile: %v", err)
	}

	if tak, _, _ := writtenModules(node); !tak {
		t.Fatal("expected TAK to be written")
	}
}

func TestImportProfileNotesUnknownFieldsAtEveryLevel(t *testing.T) {
	for name, message := range map[string]func(*generated.DeviceProfile) proto.Message{
		"profile": func(p *generated.DeviceProfile) proto.Message { return p },
		"config": func(p *generated.DeviceProfile) proto.Message {
			p.Config = &generated.LocalConfig{}

			return p.Config
		},
		"module config": func(p *generated.DeviceProfile) proto.Message {
			p.ModuleConfig = &generated.LocalModuleConfig{}

			return p.ModuleConfig
		},
	} {
		service, _ := newSettingsNode(t)
		profile := &generated.DeviceProfile{}
		message(profile).ProtoReflect().SetUnknown(unknownField())

		want := []NodeProfileSkip{{Section: NodeProfileSectionUnknown}}
		if got := importProfile(t, service, profile); !slices.Equal(got, want) {
			t.Errorf("%s: skipped %v, want %v", name, got, want)
		}
	}
}

func TestExportProfileNotesMissingStrings(t *testing.T) {
	service, node := profileNode(t, nil)
	withoutStrings(node)

	ctx, report := WithSaveReport(context.Background())
	if _, err := service.ExportProfile(ctx, mustLocalNodeTarget()); err != nil {
		t.Fatalf("export profile: %v", err)
	}

	want := []NodeProfileSkip{{Section: NodeProfileSectionRingtone}, {Section: NodeProfileSectionCannedMessages}}
	if got := report.Skipped(); !slices.Equal(got, want) {
		t.Fatalf("skipped = %v, want %v", got, want)
	}
}

// The node doesn't send its LoRa config, which the import reads before writing.
func TestImportProfileThatWroteNothingLeftNothingOut(t *testing.T) {
	service, _ := newSettingsNode(t)

	ctx, report := WithSaveReport(context.Background())
	err := service.ImportProfile(ctx, mustLocalNodeTarget(), &generated.DeviceProfile{
		Config:       &generated.LocalConfig{Lora: &generated.Config_LoRaConfig{}},
		ModuleConfig: &generated.LocalModuleConfig{MeshBeacon: &generated.ModuleConfig_MeshBeaconConfig{}},
	}, NodeProfileImportOptions{})

	if err == nil || len(report.Skipped()) != 0 {
		t.Fatalf("error %v, skipped %v", err, report.Skipped())
	}
}
