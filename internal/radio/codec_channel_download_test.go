package radio

import (
	"maps"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func wireMyInfo() *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 1}}}
}

func wireLoRa(preset generated.Config_LoRaConfig_ModemPreset) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Config{Config: &generated.Config{
		PayloadVariant: &generated.Config_Lora{Lora: &generated.Config_LoRaConfig{UsePreset: true, ModemPreset: preset}},
	}}}
}

func wireChannel(index int32, role generated.Channel_Role, name string) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Channel{Channel: &generated.Channel{
		Index: index, Role: role, Settings: &generated.ChannelSettings{Name: name, Psk: []byte{1}},
	}}}
}

func wireConfigComplete(id uint32) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: id}}
}

func decodeWire(t *testing.T, codec *MeshtasticCodec, wire *generated.FromRadio) DecodedFrame {
	t.Helper()
	raw, err := proto.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode frame: %v", err)
	}

	return frame
}

func TestMeshtasticCodec_HandsOverTheChannelsOfADownload(t *testing.T) {
	primary, secondary, disabled := generated.Channel_PRIMARY, generated.Channel_SECONDARY, generated.Channel_DISABLED
	lora := wireLoRa(generated.Config_LoRaConfig_MEDIUM_FAST)
	tests := []struct {
		name   string
		frames []*generated.FromRadio
		// otherID completes another request than the awaited one.
		otherID bool
		titles  map[int]string
	}{
		{
			name: "complete",
			frames: []*generated.FromRadio{
				wireMyInfo(), wireChannel(0, primary, ""), wireChannel(1, secondary, "Ops"),
				wireChannel(2, disabled, ""), lora,
			},
			titles: map[int]string{0: "MediumFast", 1: "Ops"},
		},
		{name: "no LoRa config", frames: []*generated.FromRadio{wireMyInfo(), wireChannel(0, primary, "")}},
		{name: "no channels", frames: []*generated.FromRadio{wireMyInfo(), lora}},
		{
			// A lost frame must not look like a removed channel.
			name: "a slot is missing",
			frames: []*generated.FromRadio{
				wireMyInfo(), wireChannel(0, primary, ""), wireChannel(2, disabled, ""), lora,
			},
		},
		{name: "the first slot is missing", frames: []*generated.FromRadio{wireMyInfo(), wireChannel(1, secondary, "Ops"), lora}},
		{
			name:    "completion of another request",
			frames:  []*generated.FromRadio{wireMyInfo(), wireChannel(0, primary, ""), lora},
			otherID: true,
		},
		{
			name: "a new download starts over",
			frames: []*generated.FromRadio{
				wireMyInfo(), wireChannel(1, secondary, "Old"), lora,
				wireMyInfo(), wireChannel(0, primary, ""),
			},
		},
		{
			name: "nothing is kept from a completed download",
			frames: []*generated.FromRadio{
				wireMyInfo(), wireChannel(0, primary, ""), lora, wireConfigComplete(1),
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			codec := mustNewMeshtasticCodec(t)
			_, id, err := codec.EncodeWantConfig()
			if err != nil {
				t.Fatalf("encode want_config: %v", err)
			}
			if tc.otherID {
				id++
			}
			for _, wire := range tc.frames {
				if frame := decodeWire(t, codec, wire); frame.ChannelDownload != nil && wire.GetConfigCompleteId() == 0 {
					t.Fatal("channels handed over before the download has completed")
				}
			}
			got := decodeWire(t, codec, wireConfigComplete(id)).ChannelDownload
			if tc.titles == nil {
				if got != nil {
					t.Fatalf("handed over %+v", got)
				}

				return
			}
			if got == nil {
				t.Fatal("nothing was handed over")
			}
			titles := make(map[int]string)
			for _, slot := range got.Set.Slots {
				titles[slot.Index] = slot.Title
			}
			if !maps.Equal(titles, tc.titles) {
				t.Fatalf("got titles %v", titles)
			}
		})
	}
}

// Every preset which MeshGo knows must be recognised once the node has one which
// it does not know, and the other way round.
func TestMeshtasticCodec_RecognizesUnnamedChannelsAcrossAnUnknownPreset(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	download := func(lora *generated.FromRadio) domain.ChannelSet {
		t.Helper()
		_, id, err := codec.EncodeWantConfig()
		if err != nil {
			t.Fatalf("encode want_config: %v", err)
		}
		for _, wire := range []*generated.FromRadio{wireMyInfo(), wireChannel(0, generated.Channel_PRIMARY, ""), lora} {
			decodeWire(t, codec, wire)
		}
		got := decodeWire(t, codec, wireConfigComplete(id)).ChannelDownload
		if got == nil {
			t.Fatal("nothing was handed over")
		}

		return got.Set
	}
	custom := wireLoRa(0)
	custom.GetConfig().GetLora().UsePreset = false
	known := []*generated.FromRadio{custom}
	for preset := range modemPresetTitles {
		known = append(known, wireLoRa(generated.Config_LoRaConfig_ModemPreset(preset)))
	}
	unknown := download(wireLoRa(1000))

	for _, lora := range known {
		set := download(lora)
		for _, pair := range [][2]domain.ChannelSet{{set, unknown}, {unknown, set}} {
			if plan := domain.PlanChannelMoves(pair[0].Slots, pair[1], nil); len(plan.Moves) != 0 {
				t.Fatalf("%q to %q moves %+v", pair[0].Slots[0].Title, pair[1].Slots[0].Title, plan.Moves)
			}
		}
	}
}
