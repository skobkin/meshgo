package app

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestChannelSettingsCarryWhatMeshGoDoesNotShow(t *testing.T) {
	service, node := newSettingsNode(t)
	first := filled(&generated.ChannelSettings{})
	second := &generated.ChannelSettings{Name: "B"}
	node.channels[0] = &generated.Channel{Index: 0, Role: generated.Channel_PRIMARY, Settings: first}
	node.channels[1] = &generated.Channel{Index: 1, Role: generated.Channel_SECONDARY, Settings: second}
	list, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
		t.Fatalf("save unchanged: %v", err)
	}
	if written := node.written(); len(written) != 0 {
		t.Fatalf("an unchanged list was written: %v", written[0].message)
	}

	// Reorder and rename: what is hidden belongs to the channel, not the slot.
	list.Channels[0], list.Channels[1] = list.Channels[1], list.Channels[0]
	list.Channels[1].Name = "renamed"
	if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
		t.Fatalf("save: %v", err)
	}

	sent := map[int32]*generated.ChannelSettings{}
	for _, item := range node.written() {
		if channel := item.message.GetSetChannel(); channel != nil {
			sent[channel.GetIndex()] = channel.GetSettings()
		}
	}
	moved := proto.Clone(first).(*generated.ChannelSettings)
	moved.Name = "renamed"
	if !proto.Equal(sent[1], moved) {
		t.Fatalf("moved channel: %v\nwant %v", sent[1], moved)
	}
	if sent[0].GetName() != "B" || sent[0].GetUseAead() || len(sent[0].ProtoReflect().GetUnknown()) != 0 {
		t.Fatalf("other channel: %v", sent[0])
	}
}

func TestChannelSettingsDifferInHiddenFieldsAlone(t *testing.T) {
	plain := NodeChannelSettingsFromProto(&generated.ChannelSettings{Name: "A"})
	aead := NodeChannelSettingsFromProto(&generated.ChannelSettings{Name: "A", UseAead: true})
	if plain.Equal(aead) {
		t.Fatal("use_aead must count")
	}
	if !plain.Equal(NodeChannelSettings{Name: "A"}) {
		t.Fatal("a new channel with the same visible fields is equal")
	}
	edited := NodeChannelSettings{Name: "C"}.WithHiddenFieldsOf(aead)
	if got := edited.Proto(); !got.GetUseAead() || got.GetName() != "C" {
		t.Fatalf("edited: %v", got)
	}
}

func TestChannelShareURLIncludesAEAD(t *testing.T) {
	channel := NodeChannelSettingsFromProto(&generated.ChannelSettings{Name: "A", UseAead: true})
	raw, err := BuildChannelShareURL([]NodeChannelSettings{channel}, NodeLoRaSettings{}, false)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	set, err := ParseChannelShareURL(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !set.GetSettings()[0].GetUseAead() || strings.TrimSpace(set.GetSettings()[0].GetName()) != "A" {
		t.Fatalf("shared: %v", set.GetSettings()[0])
	}
}
