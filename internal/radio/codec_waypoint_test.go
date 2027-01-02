package radio

import (
	"bytes"
	"errors"
	"math"
	"testing"
	"testing/synctest"

	"google.golang.org/protobuf/encoding/protowire"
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

func TestEncodeWaypoint(t *testing.T) {
	codec := replayCodec(t)
	// An earlier version with fields which the app doesn't set, and one which it
	// doesn't know.
	earlier, err := proto.Marshal(&generated.Waypoint{Id: 5, Name: "Old", GeofenceRadius: 100, LocalOnly: true})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	unknown := protowire.AppendVarint(protowire.AppendTag(nil, 200, protowire.VarintType), 42)
	latitude, longitude := 55.5, -37.5

	encoded, err := codec.EncodeWaypoint("channel:2", domain.WaypointPacket{
		ID: 5, Latitude: &latitude, Longitude: &longitude, Name: "New", LockedTo: "!00000007", Expire: 1,
		Payload: append(earlier, unknown...),
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	var wire generated.ToRadio
	if err := proto.Unmarshal(encoded.Payload, &wire); err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	packet := wire.GetPacket()
	if packet.GetTo() != broadcastNodeNum || packet.GetChannel() != 2 || !packet.GetWantAck() ||
		packet.GetDecoded().GetPortnum() != generated.PortNum_WAYPOINT_APP {
		t.Fatalf("unexpected packet: %v", packet)
	}
	var got generated.Waypoint
	if err := proto.Unmarshal(packet.GetDecoded().GetPayload(), &got); err != nil {
		t.Fatalf("decode waypoint: %v", err)
	}
	if got.GetName() != "New" || got.GetLockedTo() != 7 || got.GetExpire() != 1 || got.GetLatitudeI() != 555000000 ||
		got.GetLongitudeI() != -375000000 || got.GetGeofenceRadius() != 100 || got.GetLocalOnly() {
		t.Fatalf("unexpected waypoint: %v", &got)
	}
	if !bytes.Equal(got.ProtoReflect().GetUnknown(), unknown) {
		t.Fatalf("lost the unknown field: %x", got.ProtoReflect().GetUnknown())
	}
}

func TestServicePublishesASentWaypoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, nil)
		waypoints := run.bus.Subscribe(bus.TopicWaypoint)
		synctest.Wait()
		local := run.svc.LocalNodeID()
		latitude, longitude := 55.5, 37.5
		packet := domain.WaypointPacket{ID: 5, From: local, Latitude: &latitude, Longitude: &longitude, ChatKey: "channel:0"}

		if got := <-run.svc.SendWaypoint(domain.WaypointPacket{ChatKey: "channel:0"}, WaypointSendOptions{}); !errors.Is(got.Err, ErrNodeUnknown) {
			t.Fatalf("without a sender: %v", got.Err)
		}
		other := packet
		other.From = "!000000ff"
		if got := <-run.svc.SendWaypoint(other, WaypointSendOptions{}); !errors.Is(got.Err, ErrNodeChanged) {
			t.Fatalf("through another node: %v", got.Err)
		}

		got := <-run.svc.SendWaypoint(packet, WaypointSendOptions{Edit: true})
		if got.Err != nil {
			t.Fatalf("send: %v", got.Err)
		}
		published, _ := (<-waypoints).(domain.WaypointPacket)
		if !published.Own || !published.Edit || !published.WantAck || published.DeviceMessageID == "" || len(published.Payload) == 0 ||
			published.MetaJSON != `{"from":"`+local+`"}` || published.DeviceMessageID != got.Waypoint.DeviceMessageID {
			t.Fatalf("unexpected packet: %+v", published)
		}
		if state, tracked := run.svc.ackTrackStateFor(published.DeviceMessageID); !tracked || state.targetNodeNum != broadcastNodeNum {
			t.Fatal("expected the packet to be tracked as a broadcast")
		}

		node.mu.Lock()
		node.packetErr = errors.New("unplugged")
		node.mu.Unlock()
		if got := <-run.svc.SendWaypoint(packet, WaypointSendOptions{}); got.Err == nil {
			t.Fatal("expected the write to fail")
		}
		synctest.Wait()
		if len(waypoints) != 0 {
			t.Fatal("expected nothing to be published")
		}
	})
}

func TestServiceStampsAReceivedWaypointWithTheChatRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{revision: 1, next: 3})
		waypoints := run.bus.Subscribe(bus.TopicWaypoint)
		synctest.Wait()

		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
			From: 2, To: broadcastNodeNum, Channel: 1, Id: 77, WantAck: true,
			PayloadVariant: &generated.MeshPacket_Decoded{Decoded: waypointData(t, &generated.Waypoint{Id: 5})},
		}}})

		got, _ := (<-waypoints).(domain.WaypointPacket)
		if got.ChatRevision != 3 || got.ChatKey != "channel:1" || !got.WantAck {
			t.Fatalf("unexpected packet: %+v", got)
		}
	})
}
