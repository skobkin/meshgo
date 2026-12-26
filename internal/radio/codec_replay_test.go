package radio

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	replayLocalNum = uint32(7)
	replayPeerNum  = uint32(8)
)

func positionPayload(t *testing.T, position *generated.Position) *generated.Data {
	t.Helper()

	payload, err := proto.Marshal(position)
	if err != nil {
		t.Fatalf("marshal position: %v", err)
	}

	return &generated.Data{Portnum: generated.PortNum_POSITION_APP, Payload: payload}
}

func telemetryPayload(t *testing.T, telemetry *generated.Telemetry) *generated.Data {
	t.Helper()

	payload, err := proto.Marshal(telemetry)
	if err != nil {
		t.Fatalf("marshal telemetry: %v", err)
	}

	return &generated.Data{Portnum: generated.PortNum_TELEMETRY_APP, Payload: payload}
}

// replayPacket is shaped like the ones of PhoneAPI's makeReplay* for a node whose
// last_heard isn't a wall clock time.
func replayPacket(from uint32, data *generated.Data) *generated.MeshPacket {
	return &generated.MeshPacket{
		From:               from,
		To:                 broadcastNodeNum,
		RxSnr:              5,
		TransportMechanism: generated.MeshPacket_TRANSPORT_LORA,
		PayloadVariant:     &generated.MeshPacket_Decoded{Decoded: data},
	}
}

func replayCodec(t *testing.T) *MeshtasticCodec {
	t.Helper()

	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("new codec: %v", err)
	}
	decodeWire(t, codec, myInfoFrame(replayLocalNum))

	return codec
}

func decodePacketFrame(t *testing.T, codec *MeshtasticCodec, packet *generated.MeshPacket) DecodedFrame {
	t.Helper()

	return decodeWire(t, codec, &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: packet}})
}

func TestDecodeFromRadioReceiveTimeOfPackets(t *testing.T) {
	t.Parallel()

	fix := &generated.Position{LatitudeI: proto.Int32(100_000_000), LongitudeI: proto.Int32(200_000_000)}
	rxTime := uint32(1_750_000_000)

	tests := []struct {
		name   string
		change func(packet *generated.MeshPacket)
		// now: the packet counts as just received. Otherwise at is expected.
		now bool
		at  time.Time
		// replayed: a position without its own time gets none.
		replayed bool
	}{
		{name: "replay without a clock", change: func(*generated.MeshPacket) {}, replayed: true},
		{name: "replay of a node heard over MQTT", change: func(p *generated.MeshPacket) { p.ViaMqtt = true }, replayed: true},
		{name: "replay with a clock", change: func(p *generated.MeshPacket) { p.RxTime = &rxTime }, at: time.Unix(int64(rxTime), 0), replayed: true},
		{name: "live without a clock", change: func(p *generated.MeshPacket) { p.RxRssi = proto.Int32(-90) }, now: true},
		{name: "live with a zero RSSI", change: func(p *generated.MeshPacket) { p.RxRssi = proto.Int32(0) }, now: true},
		{name: "MQTT", change: func(p *generated.MeshPacket) { p.TransportMechanism = generated.MeshPacket_TRANSPORT_MQTT }, now: true},
		{name: "UDP", change: func(p *generated.MeshPacket) { p.TransportMechanism = generated.MeshPacket_TRANSPORT_MULTICAST_UDP }, now: true},
		{name: "no transport", change: func(p *generated.MeshPacket) { p.TransportMechanism = generated.MeshPacket_TRANSPORT_INTERNAL }, now: true},
		{name: "own packet", change: func(p *generated.MeshPacket) { p.From = replayLocalNum }, now: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			codec := replayCodec(t)
			check := func(kind string, got time.Time, before time.Time) {
				t.Helper()
				if tc.now {
					if got.Before(before) {
						t.Errorf("%s: got %v, want now", kind, got)
					}
				} else if !got.Equal(tc.at) {
					t.Errorf("%s: got %v, want %v", kind, got, tc.at)
				}
			}
			payloads := map[string]*generated.Data{
				"position": positionPayload(t, fix),
				"telemetry": telemetryPayload(t, &generated.Telemetry{Variant: &generated.Telemetry_DeviceMetrics{
					DeviceMetrics: &generated.DeviceMetrics{BatteryLevel: proto.Uint32(50)},
				}}),
				"environment": telemetryPayload(t, &generated.Telemetry{Variant: &generated.Telemetry_EnvironmentMetrics{
					EnvironmentMetrics: &generated.EnvironmentMetrics{Temperature: proto.Float32(20)},
				}}),
			}
			for kind, data := range payloads {
				before := time.Now()
				packet := replayPacket(replayPeerNum, data)
				tc.change(packet)
				frame := decodePacketFrame(t, codec, packet)
				if frame.NodeCoreUpdate == nil {
					t.Fatalf("%s: no node update", kind)
				}
				check(kind+" last heard", frame.NodeCoreUpdate.Core.LastHeardAt, before)
				if position := frame.NodePositionUpdate; position != nil {
					check(kind+" observed", position.Position.ObservedAt, before)
					if got := position.Position.PositionUpdatedAt; tc.replayed {
						if !got.IsZero() {
							t.Errorf("%s position time: got %v", kind, got)
						}
					} else {
						check(kind+" position time", got, before)
					}
				} else if frame.NodeTelemetryUpdate != nil {
					check(kind+" observed", frame.NodeTelemetryUpdate.Telemetry.ObservedAt, before)
				} else {
					t.Fatalf("%s: no values", kind)
				}
			}
		})
	}
}

func TestDecodeFromRadioReplayKeepsThePositionTime(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		time uint32
		want time.Time
	}{
		{name: "from the position", time: 1_700_000_000, want: time.Unix(1_700_000_000, 0)},
		// A sender without a clock may put its uptime here.
		{name: "not a wall clock", time: 12345},
	} {
		frame := decodePacketFrame(t, replayCodec(t), replayPacket(replayPeerNum, positionPayload(t, &generated.Position{
			LatitudeI: proto.Int32(1), LongitudeI: proto.Int32(1), Time: tc.time,
		})))
		position := frame.NodePositionUpdate.Position
		if !position.PositionUpdatedAt.Equal(tc.want) || !position.ObservedAt.IsZero() {
			t.Errorf("%s: position time %v, observed %v", tc.name, position.PositionUpdatedAt, position.ObservedAt)
		}
	}
}

func TestDecodeFromRadioNodeInfoWithoutLastHeard(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		num       uint32
		lastHeard uint32
		now       bool
		want      time.Time
	}{
		{name: "never heard by a clock", num: replayPeerNum},
		{name: "uptime instead of a time", num: replayPeerNum, lastHeard: 500},
		{name: "heard", num: replayPeerNum, lastHeard: 1_750_000_000, want: time.Unix(1_750_000_000, 0)},
		// The app is talking to it.
		{name: "own node", num: replayLocalNum, now: true},
	} {
		before := time.Now()
		frame := decodeWire(t, replayCodec(t), &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{
				Num:       tc.num,
				LastHeard: tc.lastHeard,
				Position:  &generated.Position{LatitudeI: proto.Int32(1), LongitudeI: proto.Int32(1)},
			},
		}})
		for kind, got := range map[string]time.Time{
			"last heard":    frame.NodeCoreUpdate.Core.LastHeardAt,
			"observed":      frame.NodePositionUpdate.Position.ObservedAt,
			"position time": frame.NodePositionUpdate.Position.PositionUpdatedAt,
		} {
			want := tc.want
			// Only the position itself can date the position of another node.
			if kind == "position time" && tc.num != replayLocalNum {
				want = time.Time{}
			}
			if tc.now && got.Before(before) || !tc.now && !got.Equal(want) {
				t.Errorf("%s: %s = %v", tc.name, kind, got)
			}
		}
	}
}
