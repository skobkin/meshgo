package persistence

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// A position without its own time must not become new with each sync, although
// the node's last_heard grows with any packet.
func TestNodeReposResyncsKeepThePositionTime(t *testing.T) {
	const (
		localNum  = uint32(7)
		peerNum   = uint32(8)
		firstTime = uint32(1_750_000_000)
	)
	position := &generated.Position{LatitudeI: proto.Int32(100_000_000), LongitudeI: proto.Int32(200_000_000)}
	payload, err := proto.Marshal(position)
	if err != nil {
		t.Fatalf("marshal position: %v", err)
	}
	packet := func(rxTime uint32, rssi *int32) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
			From: peerNum, To: 0xffffffff, RxTime: &rxTime, RxRssi: rssi,
			TransportMechanism: generated.MeshPacket_TRANSPORT_LORA,
			PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
				Portnum: generated.PortNum_POSITION_APP, Payload: payload,
			}},
		}}}
	}
	entry := func(lastHeard uint32) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{Num: peerNum, LastHeard: lastHeard, Position: position},
		}}
	}

	for _, tc := range []struct {
		name string
		// resync is what a later sync sends about the node.
		resync func(lastHeard uint32) *generated.FromRadio
		// positionTime of the live packet which the resyncs follow.
		positionTime time.Time
		live         bool
	}{
		{name: "replay with a clock", live: true, positionTime: time.Unix(int64(firstTime), 0),
			resync: func(lastHeard uint32) *generated.FromRadio { return packet(lastHeard, nil) }},
		{name: "node database entry", live: true, positionTime: time.Unix(int64(firstTime), 0), resync: entry},
		{name: "node database entries only", resync: entry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUndatedFixture(t)
			codec, err := radio.NewMeshtasticCodec()
			if err != nil {
				t.Fatalf("new codec: %v", err)
			}
			receive := func(wire *generated.FromRadio) {
				t.Helper()
				raw, err := proto.Marshal(wire)
				if err != nil {
					t.Fatalf("marshal frame: %v", err)
				}
				frame, err := codec.DecodeFromRadio(raw)
				if err != nil {
					t.Fatalf("decode frame: %v", err)
				}
				if frame.NodePositionUpdate == nil {
					return
				}
				if err := f.position.Upsert(f.ctx, *frame.NodePositionUpdate, 10); err != nil {
					t.Fatalf("upsert position: %v", err)
				}
			}
			receive(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{
				MyInfo: &generated.MyNodeInfo{MyNodeNum: localNum},
			}})
			if tc.live {
				receive(packet(firstTime, proto.Int32(-90)))
			}
			for i := range uint32(3) {
				receive(tc.resync(firstTime + 3600*(i+1)))
			}

			latest, _, err := f.position.GetLatestByNodeID(f.ctx, undatedNodeID)
			if err != nil {
				t.Fatalf("get position: %v", err)
			}
			if !latest.PositionUpdatedAt.Equal(tc.positionTime) {
				t.Errorf("position time = %v, want %v", latest.PositionUpdatedAt, tc.positionTime)
			}
			history, err := f.position.ListHistoryByNodeID(f.ctx, domain.NodeHistoryQuery{NodeID: undatedNodeID})
			if err != nil {
				t.Fatalf("position history: %v", err)
			}
			if len(history) != 1 {
				t.Errorf("history rows = %d", len(history))
			}
		})
	}
}
