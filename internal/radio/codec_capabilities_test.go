package radio

import (
	"testing"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func myInfoFrame(num uint32) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{
		MyInfo: &generated.MyNodeInfo{MyNodeNum: num, DeviceId: []byte{1, 2, 3}},
	}}
}

func TestDecodeFromRadioCapabilityData(t *testing.T) {
	t.Parallel()

	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("new codec: %v", err)
	}

	my := decodeWire(t, codec, myInfoFrame(7)).MyInfo
	if my == nil || my.NodeNum != 7 || string(my.DeviceID) != "\x01\x02\x03" {
		t.Fatalf("unexpected my info: %+v", my)
	}

	metadata := &generated.DeviceMetadata{FirmwareVersion: "2.8.4.24904d0", HasXeddsa: true, ExcludedModules: 0x10}
	frame := decodeWire(t, codec, &generated.FromRadio{PayloadVariant: &generated.FromRadio_Metadata{Metadata: metadata}})
	if !proto.Equal(frame.DeviceMetadata, metadata) {
		t.Fatalf("unexpected metadata: %v", frame.DeviceMetadata)
	}

	presets := &generated.LoRaRegionPresetMap{Groups: []*generated.LoRaPresetGroup{{LicensedOnly: true}}}
	frame = decodeWire(t, codec, &generated.FromRadio{PayloadVariant: &generated.FromRadio_RegionPresets{RegionPresets: presets}})
	if !proto.Equal(frame.RegionPresets, presets) {
		t.Fatalf("unexpected region presets: %v", frame.RegionPresets)
	}
	if !frame.DownloadFrame {
		t.Fatalf("region presets are a part of the download")
	}

	for _, tc := range []struct {
		num  uint32
		want bool
	}{{num: 7, want: true}, {num: 8, want: false}} {
		frame = decodeWire(t, codec, &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{Num: tc.num, User: &generated.User{IsLicensed: true}},
		}})
		if got := frame.LocalUser.GetIsLicensed(); got != tc.want {
			t.Fatalf("node %d: local user = %v, want %v", tc.num, frame.LocalUser, tc.want)
		}
	}
}
