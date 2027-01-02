package radio

import (
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func packetFrame(packet *generated.MeshPacket) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: packet}}
}

func TestDecodeTellsWhichPacketsAreHeard(t *testing.T) {
	const local, other = 1, 2
	rssi := proto.Int32(-80)
	encrypted := &generated.MeshPacket_Encrypted{Encrypted: []byte{1, 2}}
	text := &generated.MeshPacket_Decoded{Decoded: &generated.Data{
		Portnum: generated.PortNum_TEXT_MESSAGE_APP, Payload: []byte("hi"),
	}}
	lora := generated.MeshPacket_TRANSPORT_LORA
	mqtt := generated.MeshPacket_TRANSPORT_MQTT
	tests := []struct {
		name    string
		wire    *generated.FromRadio
		want    bool
		viaMQTT bool
	}{
		{"received", packetFrame(&generated.MeshPacket{
			From: other, Id: 5, RxRssi: rssi, TransportMechanism: lora, PayloadVariant: text,
		}), true, false},
		{"can't be decrypted", packetFrame(&generated.MeshPacket{
			From: other, Id: 5, RxRssi: rssi, TransportMechanism: lora, PayloadVariant: encrypted,
		}), true, false},
		{"from a broker", packetFrame(&generated.MeshPacket{
			From: other, Id: 5, ViaMqtt: true, TransportMechanism: mqtt, PayloadVariant: encrypted,
		}), true, true},
		{"from a broker with older firmware", packetFrame(&generated.MeshPacket{
			From: other, Id: 5, ViaMqtt: true, PayloadVariant: encrypted,
		}), true, true},
		{"rebroadcast of one from a broker", packetFrame(&generated.MeshPacket{
			From: other, Id: 5, ViaMqtt: true, RxRssi: rssi, TransportMechanism: lora, PayloadVariant: encrypted,
		}), true, false},
		{"own", packetFrame(&generated.MeshPacket{From: local, Id: 5, PayloadVariant: text}), false, false},
		{"without a sender", packetFrame(&generated.MeshPacket{Id: 5, PayloadVariant: text}), false, false},
		{"replay", packetFrame(&generated.MeshPacket{
			From: other, Id: 5, TransportMechanism: lora, PayloadVariant: text,
		}), false, false},
		{"node database", &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{Num: other},
		}}, false, false},
	}
	codec := newTestCodec(t)
	codec.localNodeNum.Store(local)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := proto.Marshal(tt.wire)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			before := time.Now()
			frame, err := codec.DecodeFromRadio(payload)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if !tt.want {
				if frame.Heard != nil {
					t.Fatalf("heard %+v", frame.Heard)
				}

				return
			}
			got := frame.Heard
			if got == nil {
				t.Fatal("not heard")
			}
			if got.From != other || got.ID != 5 || got.ViaMQTT != tt.viaMQTT || got.At.Before(before) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestServicePublishesThePacketsWhichAreHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = answerEveryRequest
		run := startSources(t, node)
		heard := run.svc.bus.Subscribe(bus.TopicPacketHeard)

		node.send(packetFrame(&generated.MeshPacket{
			From: 2, Id: 9, PayloadVariant: &generated.MeshPacket_Encrypted{Encrypted: []byte{1}},
		}))
		synctest.Wait()

		if len(heard) != 1 {
			t.Fatalf("%d events", len(heard))
		}
		event, _ := (<-heard).(busmsg.PacketHeard)
		if event.From != 2 || event.ID != 9 {
			t.Fatalf("got %+v", event)
		}
	})
}

func TestDecodeTellsBrokerPacketsByTheirTransport(t *testing.T) {
	rssi := proto.Int32(-80)
	tests := []struct {
		name      string
		transport generated.MeshPacket_TransportMechanism
		rssi      *int32
		want      bool
	}{
		{"MQTT", generated.MeshPacket_TRANSPORT_MQTT, nil, true},
		{"older firmware", generated.MeshPacket_TRANSPORT_INTERNAL, nil, true},
		{"rebroadcast heard by older firmware", generated.MeshPacket_TRANSPORT_INTERNAL, rssi, false},
		{"LoRa", generated.MeshPacket_TRANSPORT_LORA, rssi, false},
		{"LoRa ALT1", generated.MeshPacket_TRANSPORT_LORA_ALT1, rssi, false},
		{"LoRa ALT2", generated.MeshPacket_TRANSPORT_LORA_ALT2, rssi, false},
		{"LoRa ALT3", generated.MeshPacket_TRANSPORT_LORA_ALT3, rssi, false},
		{"multicast UDP", generated.MeshPacket_TRANSPORT_MULTICAST_UDP, nil, false},
		{"unicast UDP", generated.MeshPacket_TRANSPORT_UNICAST_UDP, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			packet := &generated.MeshPacket{From: 2, ViaMqtt: true, TransportMechanism: tt.transport, RxRssi: tt.rssi}
			if got := fromBroker(packet); got != tt.want {
				t.Fatalf("got %t", got)
			}
		})
	}
}

func TestDecodeKeepsTheBacklogApart(t *testing.T) {
	now := time.Now()
	ago := func(age time.Duration) uint32 { return uint32(now.Add(-age).Unix()) } //nolint:gosec // A time of today.
	tests := []struct {
		name string
		// downloaded is how long ago the download was completed, or 0 while none is.
		downloaded time.Duration
		rxTime     uint32
		backlog    bool
	}{
		{"just received", time.Second, ago(0), false},
		{"clocks a little apart", time.Second, ago(backlogAge - 5*time.Second), false},
		{"kept by the node", time.Second, ago(time.Hour), true},
		{"kept, before the download is done", 0, ago(time.Hour), true},
		{"node with a clock far behind, later", backlogWindow + time.Second, ago(time.Hour), false},
		{"node with a clock ahead", time.Second, ago(-time.Hour), false},
		{"without a time", time.Second, 0, false},
		{"uptime for a time", time.Second, 5000, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			codec := newTestCodec(t)
			codec.localNodeNum.Store(1)
			if tt.downloaded != 0 {
				codec.downloadedAt.Store(now.Add(-tt.downloaded).UnixNano())
			}
			packet := &generated.MeshPacket{From: 2, Id: 5, PayloadVariant: &generated.MeshPacket_Decoded{
				Decoded: &generated.Data{Portnum: generated.PortNum_TEXT_MESSAGE_APP, Payload: []byte("hi")},
			}}
			if tt.rxTime != 0 {
				packet.RxTime = &tt.rxTime
			}
			payload, err := proto.Marshal(packetFrame(packet))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			frame, err := codec.DecodeFromRadio(payload)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if frame.TextMessage == nil {
				t.Fatal("no message")
			}
			if frame.TextMessage.Delayed != tt.backlog || (frame.Heard == nil) != tt.backlog {
				t.Fatalf("delayed %t, heard %+v", frame.TextMessage.Delayed, frame.Heard)
			}
		})
	}
}

func TestDecodeStartsTheBacklogAgainWithADownload(t *testing.T) {
	codec := newTestCodec(t)
	codec.wantConfigID.Store(7)
	decode := func(wire *generated.FromRadio) {
		t.Helper()
		payload, err := proto.Marshal(wire)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := codec.DecodeFromRadio(payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}

	decode(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: 7}})
	if codec.downloadedAt.Load() == 0 {
		t.Fatal("the download is not noted")
	}
	decode(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 1}}})
	if codec.downloadedAt.Load() != 0 {
		t.Fatal("the last download still counts")
	}
}
