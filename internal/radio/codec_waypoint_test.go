package radio

import (
	"math"
	"testing"
	"testing/synctest"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func waypointData(t *testing.T, waypoint *generated.Waypoint) *generated.Data {
	t.Helper()
	payload, err := proto.Marshal(waypoint)
	if err != nil {
		t.Fatalf("marshal waypoint: %v", err)
	}

	return &generated.Data{Portnum: generated.PortNum_WAYPOINT_APP, Payload: payload}
}

func TestDecodeWaypoint(t *testing.T) {
	codec := replayCodec(t)
	rssi := int32(-80)
	frame := decodePacketFrame(t, codec, &generated.MeshPacket{
		From: replayPeerNum, To: broadcastNodeNum, Channel: 2, Id: 99, RxRssi: &rssi,
		TransportMechanism: generated.MeshPacket_TRANSPORT_LORA,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: waypointData(t, &generated.Waypoint{
			Id: 5, LatitudeI: proto.Int32(555000000), LongitudeI: proto.Int32(-375000000),
			Name: "Camp", Description: "Tents", Icon: 0x26fa, Expire: 12, LockedTo: replayPeerNum,
		})},
	})

	got := frame.Waypoint
	if got == nil {
		t.Fatal("expected a waypoint")
	}
	if got.ID != 5 || got.From != "!00000008" || got.LockedTo != "!00000008" || got.Name != "Camp" ||
		got.Description != "Tents" || got.Icon != 0x26fa || got.Expire != 12 {
		t.Fatalf("unexpected fields: %+v", got)
	}
	if got.Latitude == nil || math.Abs(*got.Latitude-55.5) > 1e-9 || math.Abs(*got.Longitude+37.5) > 1e-9 {
		t.Fatalf("unexpected coordinates: %+v", got)
	}
	if got.ChatKey != "channel:2" || got.DeviceMessageID != "99" || got.Replayed || len(got.Payload) == 0 {
		t.Fatalf("unexpected packet data: %+v", got)
	}
}

func TestDecodeWaypoint_DirectAndReplayed(t *testing.T) {
	codec := replayCodec(t)
	// A replay is a LoRa packet without the RSSI which every reception has.
	replay := &generated.MeshPacket{
		From: replayPeerNum, To: broadcastNodeNum, TransportMechanism: generated.MeshPacket_TRANSPORT_LORA,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: waypointData(t, &generated.Waypoint{Id: 5, Expire: 1})},
	}
	frame := decodePacketFrame(t, codec, replay)
	if got := frame.Waypoint; got == nil || !got.Replayed || got.Latitude != nil || got.LockedTo != "" {
		t.Fatalf("unexpected waypoint: %+v", got)
	}

	direct := &generated.MeshPacket{
		From: replayPeerNum, To: replayLocalNum,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: waypointData(t, &generated.Waypoint{Id: 5})},
	}
	if got := decodePacketFrame(t, codec, direct).Waypoint; got == nil || got.ChatKey != "dm:!00000008" {
		t.Fatalf("unexpected chat: %+v", got)
	}
}

func TestServiceStampsAReceivedWaypointWithTheChatRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{revision: 1, next: 3})
		waypoints := run.bus.Subscribe(bus.TopicWaypoint)
		synctest.Wait()

		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
			From: 2, To: broadcastNodeNum, Channel: 1, Id: 77,
			PayloadVariant: &generated.MeshPacket_Decoded{Decoded: waypointData(t, &generated.Waypoint{Id: 5})},
		}}})

		got, _ := (<-waypoints).(domain.WaypointPacket)
		if got.ChatRevision != 3 || got.ChatKey != "channel:1" {
			t.Fatalf("unexpected packet: %+v", got)
		}
	})
}
