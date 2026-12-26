package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// firstRegionNode has no region set. Like firmware 2.8, it changes its number
// while it applies the first one, and doesn't acknowledge that message.
func firstRegionNode(t *testing.T, applies bool) (*NodeSettingsService, *settingsNode, *uint32) {
	t.Helper()
	service, node := newSettingsNode(t)
	node.configs[generated.AdminMessage_LORA_CONFIG] = loraConfigOf(&generated.Config_LoRaConfig{})
	var first uint32
	node.hook = func(sent sentAdmin) bool {
		lora := sent.message.GetSetConfig().GetLora()
		if lora == nil || sent.to != 1 {
			return false
		}
		first = sent.id
		if applies {
			applied := proto.CloneOf(lora)
			applied.TxEnabled, applied.IgnoreMqtt = true, true
			node.configs[generated.AdminMessage_LORA_CONFIG] = loraConfigOf(applied)
		}
		node.renumber()

		return true
	}

	return service, node, &first
}

func loraConfigOf(lora *generated.Config_LoRaConfig) *generated.Config {
	return &generated.Config{PayloadVariant: &generated.Config_Lora{Lora: lora}}
}

// firstRegionWrites are the ways to set a region.
func firstRegionWrites() map[string]func(context.Context, *NodeSettingsService) error {
	region := generated.Config_LoRaConfig_EU_868
	lora := &generated.Config_LoRaConfig{UsePreset: true, Region: region}
	importProfile := func(profile *generated.DeviceProfile) func(context.Context, *NodeSettingsService) error {
		return func(ctx context.Context, s *NodeSettingsService) error {
			return s.ImportProfile(ctx, mustLocalNodeTarget(), profile, NodeProfileImportOptions{})
		}
	}
	url, err := BuildChannelShareURL([]NodeChannelSettings{{Name: "A"}},
		NodeLoRaSettings{UsePreset: true, Region: int32(region)}, false)
	if err != nil {
		panic(err)
	}

	return map[string]func(context.Context, *NodeSettingsService) error{
		"LoRa page": func(ctx context.Context, s *NodeSettingsService) error {
			return s.SaveLoRaSettings(ctx, mustLocalNodeTarget(), NodeLoRaSettings{UsePreset: true, Region: int32(region)})
		},
		"profile":     importProfile(&generated.DeviceProfile{Config: &generated.LocalConfig{Lora: lora}}),
		"channel URL": importProfile(&generated.DeviceProfile{ChannelUrl: &url}),
	}
}

func loraWrites(node *settingsNode) []uint32 {
	var out []uint32
	for _, sent := range node.written() {
		if sent.message.GetSetConfig().GetLora() != nil {
			out = append(out, sent.to)
		}
	}

	return out
}

func TestFirstRegionIsNotSentAgainOnceApplied(t *testing.T) {
	for name, write := range firstRegionWrites() {
		for _, applies := range []bool{true, false} {
			want := []uint32{1}
			if !applies {
				name += ", lost"
				want = []uint32{1, 2}
			}
			t.Run(name, func(t *testing.T) {
				service, node, _ := firstRegionNode(t, applies)
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()

				if err := write(ctx, service); err != nil {
					t.Fatalf("save: %v", err)
				}

				if got := loraWrites(node); !slices.Equal(got, want) {
					t.Fatalf("LoRa config sent to %v, want %v", got, want)
				}
				if last := node.written()[len(node.written())-1]; !last.message.GetCommitEditSettings() || last.to != 2 {
					t.Fatalf("last message %v to %d", last.message, last.to)
				}
			})
		}
	}
}

func TestFirstRegionAcknowledgedAfterTheChange(t *testing.T) {
	service, node, first := firstRegionNode(t, false)
	hook := node.hook
	node.hook = func(sent sentAdmin) bool {
		// The acknowledgement overtakes the reading of the config at the new number.
		if sent.to == 2 && sent.message.GetGetConfigRequest() == generated.AdminMessage_LORA_CONFIG {
			node.status(*first, domain.MessageStatusAcked)
		}

		return hook(sent)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	if err := firstRegionWrites()["LoRa page"](ctx, service); err != nil {
		t.Fatalf("save: %v", err)
	}

	if got := loraWrites(node); !slices.Equal(got, []uint32{1}) {
		t.Fatalf("LoRa config sent to %v", got)
	}
}

// A channel URL doesn't show the hardware settings, so they stay as the node has them.
func TestImportChannelURLKeepsHardwareLoRaSettings(t *testing.T) {
	service, node := newSettingsNode(t)
	node.configs[generated.AdminMessage_LORA_CONFIG] = loraConfigOf(&generated.Config_LoRaConfig{
		FemLnaMode:    generated.Config_LoRaConfig_ENABLED,
		SerialHalOnly: true, TransparentMode: true,
	})
	url, err := BuildChannelShareURL([]NodeChannelSettings{{Name: "A"}},
		NodeLoRaSettings{UsePreset: true, Region: int32(generated.Config_LoRaConfig_US)}, false)
	if err != nil {
		t.Fatalf("build URL: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	if err := service.ImportProfile(ctx, mustLocalNodeTarget(), &generated.DeviceProfile{ChannelUrl: &url}, NodeProfileImportOptions{}); err != nil {
		t.Fatalf("import: %v", err)
	}

	var sent *generated.Config_LoRaConfig
	for _, message := range node.written() {
		if lora := message.message.GetSetConfig().GetLora(); lora != nil {
			sent = lora
		}
	}
	if sent.GetFemLnaMode() != generated.Config_LoRaConfig_ENABLED || !sent.GetSerialHalOnly() || !sent.GetTransparentMode() || sent.GetRegion() != generated.Config_LoRaConfig_US {
		t.Fatalf("sent LoRa config %v", sent)
	}
}

// With the region already set, nothing tells whether the node took the message,
// so it is sent again.
func TestLoRaConfigWithoutANewRegionIsSentAgain(t *testing.T) {
	for name, write := range firstRegionWrites() {
		t.Run(name, func(t *testing.T) {
			service, node, _ := firstRegionNode(t, false)
			node.configs[generated.AdminMessage_LORA_CONFIG] = loraConfigOf(&generated.Config_LoRaConfig{
				Region: generated.Config_LoRaConfig_EU_868, HopLimit: 7,
			})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()

			if err := write(ctx, service); err != nil {
				t.Fatalf("save: %v", err)
			}

			if got := loraWrites(node); !slices.Equal(got, []uint32{1, 2}) {
				t.Fatalf("LoRa config sent to %v", got)
			}
		})
	}
}
