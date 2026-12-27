package radio

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"google.golang.org/protobuf/proto"
)

func mustNewMeshtasticCodec(t *testing.T) *MeshtasticCodec {
	t.Helper()

	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("initialize codec: %v", err)
	}

	return codec
}

func TestMeshtasticCodec_EncodeTextIncludesDeviceMessageID(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	encoded, err := codec.EncodeText("dm:!1234abcd", "hello", TextSendOptions{})
	if err != nil {
		t.Fatalf("encode text: %v", err)
	}
	if encoded.DeviceMessageID == "" {
		t.Fatalf("expected non-empty device message id")
	}
	if len(encoded.Payload) == 0 {
		t.Fatalf("expected non-empty payload")
	}
	if !encoded.WantAck {
		t.Fatalf("expected want_ack for direct message")
	}
}

func TestMeshtasticCodec_EncodeTextBroadcastRequestsAck(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	encoded, err := codec.EncodeText("channel:1", "hello channel", TextSendOptions{})
	if err != nil {
		t.Fatalf("encode broadcast text: %v", err)
	}
	if !encoded.WantAck {
		t.Fatalf("expected want_ack for channel message")
	}
	if encoded.TargetNodeNum != broadcastNodeNum {
		t.Fatalf("unexpected target node: %d", encoded.TargetNodeNum)
	}
}

func TestMeshtasticCodec_EncodeTextIncludesReplyAndEmoji(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	encoded, err := codec.EncodeText(
		"channel:1",
		"👍",
		TextSendOptions{
			ReplyToDeviceMessageID: "123",
			Emoji:                  1,
		},
	)
	if err != nil {
		t.Fatalf("encode text: %v", err)
	}

	var wire generated.ToRadio
	if err := proto.Unmarshal(encoded.Payload, &wire); err != nil {
		t.Fatalf("unmarshal toRadio: %v", err)
	}
	packet := wire.GetPacket()
	if packet == nil {
		t.Fatalf("expected packet payload")
	}
	decoded := packet.GetDecoded()
	if decoded == nil {
		t.Fatalf("expected decoded payload")
	}
	if decoded.GetReplyId() != 123 {
		t.Fatalf("expected reply_id 123, got %d", decoded.GetReplyId())
	}
	if decoded.GetEmoji() != 1 {
		t.Fatalf("expected emoji=1, got %d", decoded.GetEmoji())
	}
}

func TestMeshtasticCodec_EncodeReactionForCuratedEmojis(t *testing.T) {
	// Locks the wire format for the curated picker list (issue #51).
	// Encoding a reaction for each of the 10 emojis must produce a
	// non-empty payload, set the Emoji flag, and point ReplyId at the
	// target device message id. Any drift here would break the picker
	// silently because the chatstore would no longer dedupe.
	codec := mustNewMeshtasticCodec(t)
	emojis := []string{
		"😀", "😂", "😢", "😡", "❤️",
		"👍", "👎", "🔥", "🫡", "🤷‍♂️",
	}
	const target = "987654321"

	for _, emoji := range emojis {
		emoji := emoji
		t.Run(emoji, func(t *testing.T) {
			encoded, err := codec.EncodeText(
				"channel:0",
				emoji,
				TextSendOptions{
					ReplyToDeviceMessageID: target,
					Emoji:                  1,
				},
			)
			if err != nil {
				t.Fatalf("encode reaction %q: %v", emoji, err)
			}
			if len(encoded.Payload) == 0 {
				t.Fatalf("reaction %q: expected non-empty payload", emoji)
			}

			var wire generated.ToRadio
			if err := proto.Unmarshal(encoded.Payload, &wire); err != nil {
				t.Fatalf("unmarshal toRadio for %q: %v", emoji, err)
			}
			packet := wire.GetPacket()
			if packet == nil {
				t.Fatalf("reaction %q: expected packet payload", emoji)
			}
			decoded := packet.GetDecoded()
			if decoded == nil {
				t.Fatalf("reaction %q: expected decoded payload", emoji)
			}
			if decoded.GetEmoji() != 1 {
				t.Fatalf("reaction %q: expected emoji=1, got %d", emoji, decoded.GetEmoji())
			}
			if got := strconv.FormatUint(uint64(decoded.GetReplyId()), 10); got != target {
				t.Fatalf("reaction %q: expected reply_id=%s, got %s", emoji, target, got)
			}
			if string(decoded.GetPayload()) != emoji {
				t.Fatalf("reaction %q: payload mismatch, got %q", emoji, string(decoded.GetPayload()))
			}
		})
	}
}

func TestMeshtasticCodec_EncodeTraceroutePacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	encoded, err := codec.EncodeTraceroute(0x1234abcd, 3)
	if err != nil {
		t.Fatalf("encode traceroute: %v", err)
	}
	if encoded.DeviceMessageID == "" {
		t.Fatalf("expected non-empty device message id")
	}

	var wire generated.ToRadio
	if err := proto.Unmarshal(encoded.Payload, &wire); err != nil {
		t.Fatalf("unmarshal toradio: %v", err)
	}
	packet := wire.GetPacket()
	if packet == nil {
		t.Fatalf("expected packet payload variant")
	}
	if packet.GetTo() != 0x1234abcd {
		t.Fatalf("unexpected destination: %d", packet.GetTo())
	}
	if packet.GetChannel() != 3 {
		t.Fatalf("unexpected channel: %d", packet.GetChannel())
	}
	if !packet.GetWantAck() {
		t.Fatalf("expected want_ack=true")
	}
	decoded := packet.GetDecoded()
	if decoded == nil {
		t.Fatalf("expected decoded data")
	}
	if decoded.GetPortnum() != generated.PortNum_TRACEROUTE_APP {
		t.Fatalf("unexpected portnum: %s", decoded.GetPortnum())
	}
	if !decoded.GetWantResponse() {
		t.Fatalf("expected want_response=true")
	}
}

func TestMeshtasticCodec_EncodeNodeInfoRequestPacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	requester := &generated.User{
		LongName:  "Requester",
		ShortName: "REQ",
	}
	encoded, err := codec.EncodeNodeInfoRequest(0x1234abcd, 3, requester)
	if err != nil {
		t.Fatalf("encode node info request: %v", err)
	}
	if encoded.DeviceMessageID == "" {
		t.Fatalf("expected non-empty device message id")
	}

	var wire generated.ToRadio
	if err := proto.Unmarshal(encoded.Payload, &wire); err != nil {
		t.Fatalf("unmarshal toradio: %v", err)
	}
	packet := wire.GetPacket()
	if packet == nil {
		t.Fatalf("expected packet payload variant")
	}
	if packet.GetTo() != 0x1234abcd {
		t.Fatalf("unexpected destination: %d", packet.GetTo())
	}
	if packet.GetChannel() != 3 {
		t.Fatalf("unexpected channel: %d", packet.GetChannel())
	}
	decoded := packet.GetDecoded()
	if decoded == nil {
		t.Fatalf("expected decoded data")
	}
	if decoded.GetPortnum() != generated.PortNum_NODEINFO_APP {
		t.Fatalf("unexpected portnum: %s", decoded.GetPortnum())
	}
	if !decoded.GetWantResponse() {
		t.Fatalf("expected want_response=true")
	}
	var gotRequester generated.User
	if err := proto.Unmarshal(decoded.GetPayload(), &gotRequester); err != nil {
		t.Fatalf("unmarshal requester payload: %v", err)
	}
	if gotRequester.GetLongName() != requester.GetLongName() {
		t.Fatalf("unexpected requester long name: %q", gotRequester.GetLongName())
	}
	if gotRequester.GetShortName() != requester.GetShortName() {
		t.Fatalf("unexpected requester short name: %q", gotRequester.GetShortName())
	}
}

func TestMeshtasticCodec_EncodeTelemetryRequestPacket(t *testing.T) {
	tests := []struct {
		name      string
		kind      TelemetryRequestKind
		assertReq func(t *testing.T, telemetry *generated.Telemetry)
	}{
		{
			name: "device",
			kind: TelemetryRequestDevice,
			assertReq: func(t *testing.T, telemetry *generated.Telemetry) {
				t.Helper()
				if telemetry.GetDeviceMetrics() == nil {
					t.Fatalf("expected device_metrics payload")
				}
				if telemetry.GetEnvironmentMetrics() != nil || telemetry.GetAirQualityMetrics() != nil || telemetry.GetPowerMetrics() != nil {
					t.Fatalf("expected only device_metrics payload")
				}
			},
		},
		{
			name: "environment",
			kind: TelemetryRequestEnvironment,
			assertReq: func(t *testing.T, telemetry *generated.Telemetry) {
				t.Helper()
				if telemetry.GetEnvironmentMetrics() == nil {
					t.Fatalf("expected environment_metrics payload")
				}
				if telemetry.GetDeviceMetrics() != nil || telemetry.GetAirQualityMetrics() != nil || telemetry.GetPowerMetrics() != nil {
					t.Fatalf("expected only environment_metrics payload")
				}
			},
		},
		{
			name: "air_quality",
			kind: TelemetryRequestAirQuality,
			assertReq: func(t *testing.T, telemetry *generated.Telemetry) {
				t.Helper()
				if telemetry.GetAirQualityMetrics() == nil {
					t.Fatalf("expected air_quality_metrics payload")
				}
				if telemetry.GetDeviceMetrics() != nil || telemetry.GetEnvironmentMetrics() != nil || telemetry.GetPowerMetrics() != nil {
					t.Fatalf("expected only air_quality_metrics payload")
				}
			},
		},
		{
			name: "power",
			kind: TelemetryRequestPower,
			assertReq: func(t *testing.T, telemetry *generated.Telemetry) {
				t.Helper()
				if telemetry.GetPowerMetrics() == nil {
					t.Fatalf("expected power_metrics payload")
				}
				if telemetry.GetDeviceMetrics() != nil || telemetry.GetEnvironmentMetrics() != nil || telemetry.GetAirQualityMetrics() != nil {
					t.Fatalf("expected only power_metrics payload")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			codec := mustNewMeshtasticCodec(t)
			encoded, err := codec.EncodeTelemetryRequest(0x1234abcd, 3, tt.kind)
			if err != nil {
				t.Fatalf("encode telemetry request: %v", err)
			}
			if encoded.DeviceMessageID == "" {
				t.Fatalf("expected non-empty device message id")
			}

			var wire generated.ToRadio
			if err := proto.Unmarshal(encoded.Payload, &wire); err != nil {
				t.Fatalf("unmarshal toradio: %v", err)
			}
			packet := wire.GetPacket()
			if packet == nil {
				t.Fatalf("expected packet payload variant")
			}
			if packet.GetTo() != 0x1234abcd {
				t.Fatalf("unexpected destination: %d", packet.GetTo())
			}
			if packet.GetChannel() != 3 {
				t.Fatalf("unexpected channel: %d", packet.GetChannel())
			}
			decoded := packet.GetDecoded()
			if decoded == nil {
				t.Fatalf("expected decoded data")
			}
			if decoded.GetPortnum() != generated.PortNum_TELEMETRY_APP {
				t.Fatalf("unexpected portnum: %s", decoded.GetPortnum())
			}
			if !decoded.GetWantResponse() {
				t.Fatalf("expected want_response=true")
			}
			var telemetry generated.Telemetry
			if err := proto.Unmarshal(decoded.GetPayload(), &telemetry); err != nil {
				t.Fatalf("unmarshal telemetry payload: %v", err)
			}
			tt.assertReq(t, &telemetry)
		})
	}
}

func TestMeshtasticCodec_DecodeFromRadioTraceroutePacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	routePayload, err := proto.Marshal(&generated.RouteDiscovery{
		Route:      []uint32{0x33333333},
		SnrTowards: []int32{18, 22},
		RouteBack:  []uint32{0x44444444},
		SnrBack:    []int32{14},
	})
	if err != nil {
		t.Fatalf("marshal route discovery: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From:     0x11111111,
				To:       0x22222222,
				HopStart: 3,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum:      generated.PortNum_TRACEROUTE_APP,
						Payload:      routePayload,
						RequestId:    77,
						WantResponse: false,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode traceroute packet: %v", err)
	}
	if frame.Traceroute == nil {
		t.Fatalf("expected traceroute event")
	}
	if frame.Traceroute.RequestID != 77 {
		t.Fatalf("unexpected request id: %d", frame.Traceroute.RequestID)
	}
	if !frame.Traceroute.IsComplete {
		t.Fatalf("expected complete traceroute")
	}
	if len(frame.Traceroute.Route) != 3 {
		t.Fatalf("unexpected forward route length: %d", len(frame.Traceroute.Route))
	}
	if frame.Traceroute.Route[0] != 0x22222222 || frame.Traceroute.Route[2] != 0x11111111 {
		t.Fatalf("unexpected forward route endpoints: %x", frame.Traceroute.Route)
	}
	if len(frame.Traceroute.RouteBack) != 3 {
		t.Fatalf("unexpected return route length: %d", len(frame.Traceroute.RouteBack))
	}
	if frame.Traceroute.RouteBack[0] != 0x11111111 || frame.Traceroute.RouteBack[2] != 0x22222222 {
		t.Fatalf("unexpected return route endpoints: %x", frame.Traceroute.RouteBack)
	}
}

func TestMeshtasticCodec_DecodeFromRadioTextIncludesReplyAndEmoji(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From: 0x1234abcd,
				To:   broadcastNodeNum,
				Id:   456,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_TEXT_MESSAGE_APP,
						Payload: []byte("🔥"),
						ReplyId: 321,
						Emoji:   1,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode fromradio: %v", err)
	}
	if frame.TextMessage == nil {
		t.Fatalf("expected text message")
	}
	if frame.TextMessage.ReplyToDeviceMessageID != "321" {
		t.Fatalf("expected reply id 321, got %q", frame.TextMessage.ReplyToDeviceMessageID)
	}
	if frame.TextMessage.Emoji != 1 {
		t.Fatalf("expected emoji 1, got %d", frame.TextMessage.Emoji)
	}
}

func TestMeshtasticCodec_DecodeFromRadioTelemetryEnvironmentPacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	telemetryPayload, err := proto.Marshal(&generated.Telemetry{
		Variant: &generated.Telemetry_EnvironmentMetrics{
			EnvironmentMetrics: &generated.EnvironmentMetrics{
				Temperature:        proto.Float32(22.7),
				RelativeHumidity:   proto.Float32(47.3),
				BarometricPressure: proto.Float32(1008.6),
				SoilTemperature:    proto.Float32(19.5),
				SoilMoisture:       proto.Uint32(34),
				GasResistance:      proto.Float32(0.87),
				Lux:                proto.Float32(123.0),
				UvLux:              proto.Float32(456.0),
				Radiation:          proto.Float32(0.15),
				Iaq:                proto.Uint32(92),
				Voltage:            proto.Float32(4.12),
				Current:            proto.Float32(0.137),
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal telemetry: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From:   0x1234abcd,
				RxTime: proto.Uint32(1_735_123_456),
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_TELEMETRY_APP,
						Payload: telemetryPayload,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode telemetry packet: %v", err)
	}
	if frame.NodeTelemetryUpdate == nil {
		t.Fatalf("expected telemetry update")
	}
	if frame.NodeTelemetryUpdate.Type != domain.NodeUpdateTypeTelemetryPacket {
		t.Fatalf("unexpected node update type: %q", frame.NodeTelemetryUpdate.Type)
	}
	node := frame.NodeTelemetryUpdate.Telemetry
	if node.NodeID != "!1234abcd" {
		t.Fatalf("unexpected node id: %q", node.NodeID)
	}
	if node.Channel == nil || *node.Channel != 0 {
		t.Fatalf("expected telemetry channel to be captured")
	}
	assertFloatPtr(t, node.Temperature, 22.7, "temperature")
	assertFloatPtr(t, node.Humidity, 47.3, "humidity")
	assertFloatPtr(t, node.Pressure, 1008.6, "pressure")
	assertFloatPtr(t, node.SoilTemperature, 19.5, "soil temperature")
	assertUint32Ptr(t, node.SoilMoisture, 34, "soil moisture")
	assertFloatPtr(t, node.GasResistance, 0.87, "gas resistance")
	assertFloatPtr(t, node.Lux, 123.0, "lux")
	assertFloatPtr(t, node.UVLux, 456.0, "uv lux")
	assertFloatPtr(t, node.Radiation, 0.15, "radiation")
	assertFloatPtr(t, node.AirQualityIndex, 92.0, "air quality index")
	assertFloatPtr(t, node.PowerVoltage, 4.12, "power voltage")
	assertFloatPtr(t, node.PowerCurrent, 0.137, "power current")
}

func TestMeshtasticCodec_DecodeFromRadioTelemetryPowerPacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	telemetryPayload, err := proto.Marshal(&generated.Telemetry{
		Variant: &generated.Telemetry_PowerMetrics{
			PowerMetrics: &generated.PowerMetrics{
				Ch1Voltage: proto.Float32(12.34),
				Ch1Current: proto.Float32(1.25),
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal telemetry: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From: 0x7654dcba,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_TELEMETRY_APP,
						Payload: telemetryPayload,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode telemetry packet: %v", err)
	}
	if frame.NodeTelemetryUpdate == nil {
		t.Fatalf("expected telemetry update")
	}
	node := frame.NodeTelemetryUpdate.Telemetry
	assertFloatPtr(t, node.PowerVoltage, 12.34, "power voltage")
	assertFloatPtr(t, node.PowerCurrent, 1.25, "power current")
	assertFloatPtr(t, node.Voltage, 12.34, "voltage")
}

func TestMeshtasticCodec_DecodeFromRadioTelemetryDeviceMetricsPacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	telemetryPayload, err := proto.Marshal(&generated.Telemetry{
		Variant: &generated.Telemetry_DeviceMetrics{
			DeviceMetrics: &generated.DeviceMetrics{
				BatteryLevel:       proto.Uint32(77),
				Voltage:            proto.Float32(4.01),
				UptimeSeconds:      proto.Uint32(98_765),
				ChannelUtilization: proto.Float32(31.25),
				AirUtilTx:          proto.Float32(6.5),
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal telemetry: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From: 0x7654dcba,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_TELEMETRY_APP,
						Payload: telemetryPayload,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode telemetry packet: %v", err)
	}
	if frame.NodeTelemetryUpdate == nil {
		t.Fatalf("expected telemetry update")
	}
	node := frame.NodeTelemetryUpdate.Telemetry
	assertUint32Ptr(t, node.BatteryLevel, 77, "battery level")
	assertFloatPtr(t, node.Voltage, 4.01, "voltage")
	assertUint32Ptr(t, node.UptimeSeconds, 98_765, "uptime seconds")
	assertFloatPtr(t, node.ChannelUtilization, 31.25, "channel utilization")
	assertFloatPtr(t, node.AirUtilTx, 6.5, "air util tx")
}

func TestMeshtasticCodec_DecodeFromRadioPositionPacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	positionPayload, err := proto.Marshal(&generated.Position{
		LatitudeI:     proto.Int32(37_774_9000),
		LongitudeI:    proto.Int32(-122_419_4000),
		Altitude:      proto.Int32(123),
		PrecisionBits: 15,
	})
	if err != nil {
		t.Fatalf("marshal position: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From:   0x1234abcd,
				RxTime: proto.Uint32(1_735_123_456),
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_POSITION_APP,
						Payload: positionPayload,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode position packet: %v", err)
	}
	if frame.NodePositionUpdate == nil {
		t.Fatalf("expected position update")
	}
	if frame.NodePositionUpdate.Type != domain.NodeUpdateTypePositionPacket {
		t.Fatalf("unexpected node update type: %q", frame.NodePositionUpdate.Type)
	}
	assertFloatPtr(t, frame.NodePositionUpdate.Position.Latitude, 37.7749, "latitude")
	assertFloatPtr(t, frame.NodePositionUpdate.Position.Longitude, -122.4194, "longitude")
	assertInt32Ptr(t, frame.NodePositionUpdate.Position.Altitude, 123, "altitude")
	assertUint32Ptr(t, frame.NodePositionUpdate.Position.PositionPrecisionBits, 15, "precision bits")
	if frame.NodePositionUpdate.Position.PositionUpdatedAt.IsZero() {
		t.Fatalf("expected position updated timestamp")
	}
}

func TestMeshtasticCodec_DecodeFromRadioPositionPacketInvalidCoordinatesIgnored(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	positionPayload, err := proto.Marshal(&generated.Position{
		LatitudeI:  proto.Int32(910_000_000),
		LongitudeI: proto.Int32(0),
	})
	if err != nil {
		t.Fatalf("marshal position: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From: 0x1234abcd,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_POSITION_APP,
						Payload: positionPayload,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode position packet: %v", err)
	}
	if frame.NodePositionUpdate != nil {
		t.Fatalf("expected no node position update for invalid coordinates")
	}
	if frame.NodeCoreUpdate != nil {
		t.Fatalf("expected no node core update for invalid coordinates")
	}
}

func TestMeshtasticCodec_DecodeFromRadioNodeInfoIncludesStaticPosition(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{
				Num:        0x1234abcd,
				LastHeard:  1_735_123_456,
				IsFavorite: true,
				User: &generated.User{
					LongName:  "Alpha",
					ShortName: "ALPH",
				},
				Position: &generated.Position{
					LatitudeI:     proto.Int32(37_774_9000),
					LongitudeI:    proto.Int32(-122_419_4000),
					Altitude:      proto.Int32(123),
					PrecisionBits: 16,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode node info frame: %v", err)
	}
	if frame.NodeCoreUpdate == nil {
		t.Fatalf("expected node core update")
	}
	if frame.NodeCoreUpdate.Type != domain.NodeUpdateTypeNodeInfoSnapshot {
		t.Fatalf("unexpected node update type: %q", frame.NodeCoreUpdate.Type)
	}
	if frame.NodeCoreUpdate.Core.IsFavorite == nil || !*frame.NodeCoreUpdate.Core.IsFavorite {
		t.Fatalf("expected favorite flag in node core update, got %v", frame.NodeCoreUpdate.Core.IsFavorite)
	}
	if frame.NodePositionUpdate == nil {
		t.Fatalf("expected node position update")
	}
	assertFloatPtr(t, frame.NodePositionUpdate.Position.Latitude, 37.7749, "latitude")
	assertFloatPtr(t, frame.NodePositionUpdate.Position.Longitude, -122.4194, "longitude")
	assertInt32Ptr(t, frame.NodePositionUpdate.Position.Altitude, 123, "altitude")
	assertUint32Ptr(t, frame.NodePositionUpdate.Position.PositionPrecisionBits, 16, "precision bits")
	// The position has no time, and the node's last_heard is no substitute.
	if at := frame.NodePositionUpdate.Position.PositionUpdatedAt; !at.IsZero() {
		t.Fatalf("unexpected position updated timestamp: %v", at)
	}
}

func TestMeshtasticCodec_DecodeFromRadioMetadataUsesLocalNodeID(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	myInfoRaw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_MyInfo{
			MyInfo: &generated.MyNodeInfo{MyNodeNum: 0x1234abcd},
		},
	})
	if err != nil {
		t.Fatalf("marshal my_info: %v", err)
	}
	if _, err := codec.DecodeFromRadio(myInfoRaw); err != nil {
		t.Fatalf("decode my_info: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Metadata{
			Metadata: &generated.DeviceMetadata{
				FirmwareVersion: "2.5.1.99999",
				HwModel:         generated.HardwareModel_TBEAM,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode metadata frame: %v", err)
	}
	if frame.NodeCoreUpdate == nil {
		t.Fatalf("expected node core update")
	}
	if frame.NodeCoreUpdate.Type != domain.NodeUpdateTypeMetadata {
		t.Fatalf("unexpected node update type: %q", frame.NodeCoreUpdate.Type)
	}
	if frame.NodeCoreUpdate.Core.NodeID != "!1234abcd" {
		t.Fatalf("unexpected node id: %q", frame.NodeCoreUpdate.Core.NodeID)
	}
	if frame.NodeCoreUpdate.Core.FirmwareVersion != "2.5.1.99999" {
		t.Fatalf("unexpected firmware version: %q", frame.NodeCoreUpdate.Core.FirmwareVersion)
	}
	if frame.NodeCoreUpdate.Core.BoardModel != generated.HardwareModel_TBEAM.String() {
		t.Fatalf("unexpected board model: %q", frame.NodeCoreUpdate.Core.BoardModel)
	}
}

func TestMeshtasticCodec_DecodeFromRadioNodeInfoPacketUsesNodeInfoType(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	userPayload, err := proto.Marshal(&generated.User{
		LongName:  "Alpha",
		ShortName: "ALPH",
	})
	if err != nil {
		t.Fatalf("marshal user: %v", err)
	}

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From: 0x1234abcd,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_NODEINFO_APP,
						Payload: userPayload,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode fromradio: %v", err)
	}
	if frame.NodeCoreUpdate == nil {
		t.Fatalf("expected node core update")
	}
	if frame.NodeCoreUpdate.Type != domain.NodeUpdateTypeNodeInfoPacket {
		t.Fatalf("unexpected node update type: %q", frame.NodeCoreUpdate.Type)
	}
}

func TestMeshtasticCodec_DecodeFromRadioNodeInfoWithoutUserDoesNotPanic(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	raw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{
				Num:       0x1234abcd,
				LastHeard: 1_735_123_456,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode node info frame: %v", err)
	}
	if frame.NodeCoreUpdate == nil {
		t.Fatalf("expected node core update")
	}
	if frame.NodeCoreUpdate.Core.NodeID != "!1234abcd" {
		t.Fatalf("unexpected node id: %q", frame.NodeCoreUpdate.Core.NodeID)
	}
	if frame.NodePositionUpdate != nil {
		t.Fatalf("expected no split node position update without coordinates")
	}
}

func TestPacketMetaJSON_IncludesRelayNode(t *testing.T) {
	raw := packetMetaJSON(
		generated.PortNum_TEXT_MESSAGE_APP,
		&generated.MeshPacket{
			From:      0x1234abcd,
			To:        0x5678ef90,
			HopStart:  4,
			HopLimit:  1,
			RelayNode: 0xcd,
			ViaMqtt:   true,
		},
	)
	if raw == "" {
		t.Fatalf("expected non-empty meta json")
	}

	var meta map[string]any
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		t.Fatalf("unmarshal meta json: %v", err)
	}

	relayNode, ok := meta["relay_node"].(float64)
	if !ok {
		t.Fatalf("expected relay_node field in meta json")
	}
	if uint32(relayNode) != 0xcd {
		t.Fatalf("unexpected relay node value: %v", relayNode)
	}
}

func assertFloatPtr(t *testing.T, got *float64, want float64, field string) {
	t.Helper()
	if got == nil {
		t.Fatalf("expected %s", field)
	}
	if math.Abs(*got-want) > 0.0001 {
		t.Fatalf("unexpected %s value: got %v want %v", field, *got, want)
	}
}

func assertInt32Ptr(t *testing.T, got *int32, want int32, field string) {
	t.Helper()
	if got == nil {
		t.Fatalf("expected %s", field)
	}
	if *got != want {
		t.Fatalf("unexpected %s value: got %v want %v", field, *got, want)
	}
}

func assertUint32Ptr(t *testing.T, got *uint32, want uint32, field string) {
	t.Helper()
	if got == nil {
		t.Fatalf("expected %s", field)
	}
	if *got != want {
		t.Fatalf("unexpected %s value: got %v want %v", field, *got, want)
	}
}

func TestMeshtasticCodec_DecodeFromRadioQueueStatusSuccess(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	wire := &generated.FromRadio{
		PayloadVariant: &generated.FromRadio_QueueStatus{
			QueueStatus: &generated.QueueStatus{
				MeshPacketId: 42,
				Res:          int32(generated.Routing_NONE),
			},
		},
	}
	raw, err := proto.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode fromradio: %v", err)
	}
	if frame.MessageStatus != nil {
		t.Fatalf("expected no message status update on successful queue enqueue")
	}
}

func TestMeshtasticCodec_DecodeFromRadioQueueStatusFailure(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	wire := &generated.FromRadio{
		PayloadVariant: &generated.FromRadio_QueueStatus{
			QueueStatus: &generated.QueueStatus{
				MeshPacketId: 42,
				Res:          int32(generated.Routing_NO_ROUTE),
			},
		},
	}
	raw, err := proto.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode fromradio: %v", err)
	}
	if frame.MessageStatus == nil {
		t.Fatalf("expected message status update")
	}
	if frame.MessageStatus.DeviceMessageID != "42" {
		t.Fatalf("unexpected device id: %q", frame.MessageStatus.DeviceMessageID)
	}
	if frame.MessageStatus.Status != domain.MessageStatusFailed {
		t.Fatalf("unexpected status: %v", frame.MessageStatus.Status)
	}
	if frame.MessageStatus.Reason != "NO_ROUTE" {
		t.Fatalf("unexpected reason: %q", frame.MessageStatus.Reason)
	}
}

func TestMeshtasticCodec_DecodeFromRadioAckPacket(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	wire := &generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From:     0x1234abcd,
				Priority: generated.MeshPacket_ACK,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum:   generated.PortNum_TEXT_MESSAGE_APP,
						RequestId: 777,
					},
				},
			},
		},
	}
	raw, err := proto.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode fromradio: %v", err)
	}
	if frame.MessageStatus == nil {
		t.Fatalf("expected message status update")
	}
	if frame.MessageStatus.DeviceMessageID != "777" {
		t.Fatalf("unexpected device id: %q", frame.MessageStatus.DeviceMessageID)
	}
	if frame.MessageStatus.Status != domain.MessageStatusAcked {
		t.Fatalf("unexpected status: %v", frame.MessageStatus.Status)
	}
	if frame.MessageStatus.FromNodeNum != 0x1234abcd {
		t.Fatalf("unexpected from node: %x", frame.MessageStatus.FromNodeNum)
	}
}

func TestMeshtasticCodec_DecodeFromRadioRoutingError(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	routingPayload, err := proto.Marshal(&generated.Routing{
		Variant: &generated.Routing_ErrorReason{ErrorReason: generated.Routing_NO_ROUTE},
	})
	if err != nil {
		t.Fatalf("marshal routing: %v", err)
	}

	wire := &generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum:   generated.PortNum_ROUTING_APP,
						RequestId: 9001,
						Payload:   routingPayload,
					},
				},
			},
		},
	}
	raw, err := proto.Marshal(wire)
	if err != nil {
		t.Fatalf("marshal fromradio: %v", err)
	}

	frame, err := codec.DecodeFromRadio(raw)
	if err != nil {
		t.Fatalf("decode fromradio: %v", err)
	}
	if frame.MessageStatus == nil {
		t.Fatalf("expected message status update")
	}
	if frame.MessageStatus.DeviceMessageID != "9001" {
		t.Fatalf("unexpected device id: %q", frame.MessageStatus.DeviceMessageID)
	}
	if frame.MessageStatus.Status != domain.MessageStatusFailed {
		t.Fatalf("unexpected status: %v", frame.MessageStatus.Status)
	}
	if frame.MessageStatus.Reason != "NO_ROUTE" {
		t.Fatalf("unexpected reason: %q", frame.MessageStatus.Reason)
	}
}

func TestMeshtasticCodec_DecodeFromRadioLocalEchoIsPendingWhenWantAck(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)

	myInfoRaw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_MyInfo{
			MyInfo: &generated.MyNodeInfo{MyNodeNum: 123},
		},
	})
	if err != nil {
		t.Fatalf("marshal myinfo: %v", err)
	}
	if _, err := codec.DecodeFromRadio(myInfoRaw); err != nil {
		t.Fatalf("decode myinfo: %v", err)
	}

	packetRaw, err := proto.Marshal(&generated.FromRadio{
		PayloadVariant: &generated.FromRadio_Packet{
			Packet: &generated.MeshPacket{
				From:    123,
				To:      456,
				WantAck: true,
				PayloadVariant: &generated.MeshPacket_Decoded{
					Decoded: &generated.Data{
						Portnum: generated.PortNum_TEXT_MESSAGE_APP,
						Payload: []byte("hello"),
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal packet: %v", err)
	}

	frame, err := codec.DecodeFromRadio(packetRaw)
	if err != nil {
		t.Fatalf("decode packet: %v", err)
	}
	if frame.TextMessage == nil {
		t.Fatalf("expected text message")
	}
	if frame.TextMessage.Direction != domain.MessageDirectionOut {
		t.Fatalf("expected outgoing direction, got %v", frame.TextMessage.Direction)
	}
	if frame.TextMessage.Status != domain.MessageStatusPending {
		t.Fatalf("expected pending status, got %v", frame.TextMessage.Status)
	}
}

func TestMeshtasticCodec_NamesUnnamedChannelsAfterPreset(t *testing.T) {
	const (
		longFast   = generated.Config_LoRaConfig_LONG_FAST
		mediumFast = generated.Config_LoRaConfig_MEDIUM_FAST
		liteFast   = generated.Config_LoRaConfig_LITE_FAST
	)
	myInfo := &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 1}}}
	lora := func(usePreset bool, preset generated.Config_LoRaConfig_ModemPreset) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Config{Config: &generated.Config{
			PayloadVariant: &generated.Config_Lora{Lora: &generated.Config_LoRaConfig{UsePreset: usePreset, ModemPreset: preset}},
		}}}
	}
	channel := func(index int32, role generated.Channel_Role, name string) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Channel{Channel: &generated.Channel{
			Index: index, Role: role, Settings: &generated.ChannelSettings{Name: name},
		}}}
	}
	primary, secondary, disabled := generated.Channel_PRIMARY, generated.Channel_SECONDARY, generated.Channel_DISABLED

	for _, tc := range []struct {
		name   string
		frames []*generated.FromRadio
		want   map[int]string
		// silentEnd means that the last frame must not publish any channels.
		silentEnd bool
	}{
		{
			// The order in which the firmware sends them.
			name:   "config after channels",
			frames: []*generated.FromRadio{myInfo, channel(0, primary, ""), channel(1, secondary, "Ops"), channel(2, secondary, ""), lora(true, mediumFast)},
			want:   map[int]string{0: "MediumFast", 1: "Ops", 2: "MediumFast"},
		},
		{
			name:   "config before channels",
			frames: []*generated.FromRadio{lora(true, mediumFast), channel(0, primary, "")},
			want:   map[int]string{0: "MediumFast"},
		},
		{
			name:   "no preset",
			frames: []*generated.FromRadio{channel(0, primary, ""), lora(false, longFast)},
			want:   map[int]string{0: "Custom"},
		},
		{
			name:   "new preset",
			frames: []*generated.FromRadio{channel(0, primary, ""), lora(true, liteFast)},
			want:   map[int]string{0: "LiteFast"},
		},
		{
			name:   "unknown preset",
			frames: []*generated.FromRadio{channel(0, primary, ""), lora(true, 1000)},
			want:   map[int]string{0: "Unknown (channel 0)"},
		},
		{
			name:      "unchanged names",
			frames:    []*generated.FromRadio{channel(0, primary, ""), lora(true, longFast)},
			want:      map[int]string{0: "LongFast"},
			silentEnd: true,
		},
		{
			name:      "channel named later",
			frames:    []*generated.FromRadio{channel(0, primary, ""), channel(0, primary, "Ops"), lora(true, mediumFast)},
			want:      map[int]string{0: "Ops"},
			silentEnd: true,
		},
		{
			name:      "channel disabled later",
			frames:    []*generated.FromRadio{channel(1, secondary, ""), channel(1, disabled, ""), lora(true, mediumFast)},
			want:      map[int]string{1: "LongFast"},
			silentEnd: true,
		},
		{
			name:      "channels of another node",
			frames:    []*generated.FromRadio{channel(5, secondary, ""), myInfo, lora(true, mediumFast)},
			want:      map[int]string{5: "LongFast"},
			silentEnd: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codec := mustNewMeshtasticCodec(t)
			got := make(map[int]string)
			var last DecodedFrame
			for _, wire := range tc.frames {
				raw, err := proto.Marshal(wire)
				if err != nil {
					t.Fatalf("marshal frame: %v", err)
				}
				if last, err = codec.DecodeFromRadio(raw); err != nil {
					t.Fatalf("decode frame: %v", err)
				}
				if last.Channels != nil {
					for _, item := range last.Channels.Items {
						got[item.Index] = item.Title
					}
				}
			}
			if !maps.Equal(got, tc.want) {
				t.Fatalf("got titles %v, want %v", got, tc.want)
			}
			if tc.silentEnd && last.Channels != nil {
				t.Fatalf("channels were published again: %v", last.Channels.Items)
			}
		})
	}
}

func TestMeshtasticCodec_EncodeHeartbeatNeverRepeats(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	// Start near the overflow, so that the skipped values are covered as well.
	codec.heartbeatID.Store(^uint32(0) - 1)

	var previous []byte
	for i := range 5 {
		payload, err := codec.EncodeHeartbeat()
		if err != nil {
			t.Fatalf("encode heartbeat: %v", err)
		}
		if bytes.Equal(payload, previous) {
			t.Fatalf("heartbeat %d is identical to the previous one", i)
		}
		previous = payload

		var wire generated.ToRadio
		if err := proto.Unmarshal(payload, &wire); err != nil {
			t.Fatalf("decode heartbeat: %v", err)
		}
		if nonce := wire.GetHeartbeat().GetNonce(); nonce < 2 {
			t.Fatalf("heartbeat %d has reserved nonce %d", i, nonce)
		}
	}
}

func TestMeshtasticCodec_WantConfigOnlyAndStaleCompletions(t *testing.T) {
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	request := func(encode func() ([]byte, uint32, error)) uint32 {
		t.Helper()
		payload, _, err := encode()
		if err != nil {
			t.Fatalf("encode want config: %v", err)
		}
		var wire generated.ToRadio
		if err := proto.Unmarshal(payload, &wire); err != nil {
			t.Fatalf("decode want config: %v", err)
		}

		return wire.GetWantConfigId()
	}
	ready := func(id uint32) bool {
		t.Helper()
		payload, err := proto.Marshal(&generated.FromRadio{
			PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: id},
		})
		if err != nil {
			t.Fatalf("encode config complete: %v", err)
		}
		frame, err := codec.DecodeFromRadio(payload)
		if err != nil {
			t.Fatalf("decode config complete: %v", err)
		}

		return frame.WantConfigReady
	}

	if id := request(codec.EncodeWantConfigOnly); id != 69420 || !ready(id) {
		t.Fatalf("config-only request: id %d", id)
	}
	full := request(codec.EncodeWantConfig)
	if ready(69420) {
		t.Fatal("a late config-only completion must not complete a full request")
	}
	if !ready(full) {
		t.Fatal("the full request is not completed")
	}

	// Firmware reads these two ids as requests for a part of the data.
	codec.packetID.Store(69419)
	if id := request(codec.EncodeWantConfig); id == 69420 || id == 69421 {
		t.Fatalf("full request uses the reserved id %d", id)
	}
}

func TestMeshtasticCodec_DecodeRebooted(t *testing.T) {
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	payload, err := proto.Marshal(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Rebooted{Rebooted: true}})
	if err != nil {
		t.Fatalf("encode rebooted: %v", err)
	}
	frame, err := codec.DecodeFromRadio(payload)
	if err != nil || !frame.Rebooted {
		t.Fatalf("got rebooted %t, error %v", frame.Rebooted, err)
	}
}

func TestMeshtasticCodec_MarksDownloadFrames(t *testing.T) {
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	tests := []struct {
		name string
		wire *generated.FromRadio
		want bool
	}{
		{name: "my info", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{}}}},
		{name: "node info", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{NodeInfo: &generated.NodeInfo{}}}},
		{name: "metadata", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_Metadata{Metadata: &generated.DeviceMetadata{}}}},
		{name: "channel", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_Channel{Channel: &generated.Channel{}}}},
		{name: "config", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_Config{Config: &generated.Config{}}}},
		{name: "module config", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_ModuleConfig{ModuleConfig: &generated.ModuleConfig{}}}},
		{name: "device UI config", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_DeviceuiConfig{DeviceuiConfig: &generated.DeviceUIConfig{}}}},
		{name: "file info", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_FileInfo{FileInfo: &generated.FileInfo{}}}},
		{name: "config complete", want: true, wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: 1}}},
		{name: "queue status", wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_QueueStatus{QueueStatus: &generated.QueueStatus{}}}},
		{name: "log record", wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_LogRecord{LogRecord: &generated.LogRecord{}}}},
		{name: "packet", wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{}}}},
	}
	for _, tc := range tests {
		payload, err := proto.Marshal(tc.wire)
		if err != nil {
			t.Fatalf("%s: encode: %v", tc.name, err)
		}
		frame, err := codec.DecodeFromRadio(payload)
		if err != nil || frame.DownloadFrame != tc.want {
			t.Fatalf("%s: got download frame %t, error %v", tc.name, frame.DownloadFrame, err)
		}
	}
}

func TestMeshtasticCodec_TellsHowADownloadProgresses(t *testing.T) {
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	nodeInfo := func(num uint32) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{NodeInfo: &generated.NodeInfo{Num: num}}}
	}
	myInfo := func(nodes uint32) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 7, NodedbCount: nodes}}}
	}
	// In order: MyInfo tells which entry is the node's own.
	tests := []struct {
		name  string
		wire  *generated.FromRadio
		start *DownloadStart
		entry NodeInfoOwner
	}{
		{name: "my info", wire: myInfo(120), start: &DownloadStart{NodeID: "!00000007", NodesTotal: 120}},
		{name: "my info without a count", wire: myInfo(0), start: &DownloadStart{NodeID: "!00000007"}},
		{name: "my info without a number", wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{
			MyInfo: &generated.MyNodeInfo{},
		}}, start: &DownloadStart{}},
		{name: "own node info", wire: nodeInfo(7), entry: NodeInfoOwnerLocal},
		{name: "another node info", wire: nodeInfo(8), entry: NodeInfoOwnerOther},
		{name: "metadata", wire: &generated.FromRadio{PayloadVariant: &generated.FromRadio_Metadata{Metadata: &generated.DeviceMetadata{}}}},
	}
	for _, tc := range tests {
		frame := decodeWire(t, codec, tc.wire)
		if !reflect.DeepEqual(frame.DownloadStart, tc.start) || frame.NodeInfo != tc.entry {
			t.Fatalf("%s: got start %+v and node info %d", tc.name, frame.DownloadStart, frame.NodeInfo)
		}
	}
}

func TestMeshtasticCodecDecodesNodeNumberAndClientNotification(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	decode := func(wire *generated.FromRadio) DecodedFrame {
		t.Helper()
		payload, err := proto.Marshal(wire)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		frame, err := codec.DecodeFromRadio(payload)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}

		return frame
	}

	frame := decode(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 7}}})
	if frame.LocalNode == nil || frame.LocalNode.NodeNum != 7 {
		t.Fatalf("local node: %+v", frame.LocalNode)
	}

	frame = decode(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ClientNotification{ClientNotification: &generated.ClientNotification{
		Level: generated.LogRecord_WARNING, Message: "rejected", ReplyId: proto.Uint32(42),
	}}})
	if got := frame.ClientNotification; got == nil || got.Level != generated.LogRecord_WARNING || got.Message != "rejected" || got.ReplyID != 42 {
		t.Fatalf("notification: %+v", got)
	}
	if frame.DownloadFrame {
		t.Fatal("a notification is not a part of a download")
	}

	notice := &generated.ClientNotification{
		Type: generated.ClientNotification_DUPLICATED_PUBLIC_KEY, Time: 1700000000, Message: "duplicate",
		PayloadVariant: &generated.ClientNotification_DuplicatedPublicKey{DuplicatedPublicKey: &generated.DuplicatedPublicKey{}},
	}
	got := decode(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ClientNotification{ClientNotification: notice}}).ClientNotification
	if got == nil || got.Type != notice.Type || got.Time != 1700000000 || !got.KeyProblem {
		t.Fatalf("typed notification: %+v", got)
	}
	notice.PayloadVariant = &generated.ClientNotification_LowEntropyKey{LowEntropyKey: &generated.LowEntropyKey{}}
	got = decode(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ClientNotification{ClientNotification: notice}}).ClientNotification
	if got == nil || !got.KeyProblem {
		t.Fatalf("low entropy key: %+v", got)
	}
}

// Only the firmware's own flags count. It never tells "not signed" apart from
// "too old to know", so only true is passed on.
func TestMeshtasticCodec_DecodeFromRadioNodeInfoSigned(t *testing.T) {
	codec := mustNewMeshtasticCodec(t)
	for _, signed := range []bool{true, false} {
		raw, err := proto.Marshal(&generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{Num: 0x1234abcd, HasXeddsaSigned: signed},
		}})
		if err != nil {
			t.Fatalf("marshal fromradio: %v", err)
		}
		frame, err := codec.DecodeFromRadio(raw)
		if err != nil || frame.NodeCoreUpdate == nil {
			t.Fatalf("decode node info: %v", err)
		}
		got := frame.NodeCoreUpdate.Core.HasXeddsaSigned
		if signed && (got == nil || !*got) || !signed && got != nil {
			t.Fatalf("signed %v: unexpected flag %v", signed, got)
		}
	}
}

func TestPacketMetaJSON_Signed(t *testing.T) {
	for name, c := range map[string]struct {
		packet *generated.MeshPacket
		want   bool
	}{
		"checked by the firmware": {&generated.MeshPacket{XeddsaSigned: true}, true},
		"not checked":             {&generated.MeshPacket{}, false},
		// A signature which nothing has verified proves nothing.
		"signature only": {&generated.MeshPacket{PayloadVariant: &generated.MeshPacket_Decoded{
			Decoded: &generated.Data{XeddsaSignature: []byte("signature")},
		}}, false},
	} {
		var meta map[string]any
		if err := json.Unmarshal([]byte(packetMetaJSON(generated.PortNum_TEXT_MESSAGE_APP, c.packet)), &meta); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, ok := meta["xeddsa_signed"]; ok != c.want || c.want && got != true {
			t.Errorf("%s: xeddsa_signed %v", name, got)
		}
	}
}

// A live packet which the firmware verified tells that its sender signs.
func TestMeshtasticCodec_DecodeFromRadioSignedPacketMarksSender(t *testing.T) {
	const local, sender = 0x11111111, 0x1234abcd
	codec := mustNewMeshtasticCodec(t)
	decode := func(packet *generated.MeshPacket) DecodedFrame {
		t.Helper()
		raw, err := proto.Marshal(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: packet}})
		if err != nil {
			t.Fatalf("marshal fromradio: %v", err)
		}
		frame, err := codec.DecodeFromRadio(raw)
		if err != nil {
			t.Fatalf("decode packet: %v", err)
		}

		return frame
	}
	myInfo, err := proto.Marshal(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{
		MyInfo: &generated.MyNodeInfo{MyNodeNum: local},
	}})
	if err != nil {
		t.Fatalf("marshal my info: %v", err)
	}
	if _, err := codec.DecodeFromRadio(myInfo); err != nil {
		t.Fatalf("decode my info: %v", err)
	}
	user, err := proto.Marshal(&generated.User{LongName: "Alpha"})
	if err != nil {
		t.Fatalf("marshal user: %v", err)
	}
	packet := func(from uint32, port generated.PortNum, payload []byte, signed bool) *generated.MeshPacket {
		return &generated.MeshPacket{
			From: from, To: broadcastNodeNum, Id: 7, XeddsaSigned: signed,
			PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{Portnum: port, Payload: payload}},
		}
	}

	text := decode(packet(sender, generated.PortNum_TEXT_MESSAGE_APP, []byte("hi"), true))
	if text.TextMessage == nil || text.NodeCoreUpdate == nil {
		t.Fatalf("signed text: message %v, node %v", text.TextMessage, text.NodeCoreUpdate)
	}
	core := text.NodeCoreUpdate.Core
	if core.HasXeddsaSigned == nil || !*core.HasXeddsaSigned || core.UpdatedAt.IsZero() {
		t.Fatalf("signed text: unexpected node %+v", core)
	}
	// Nothing else of the node is touched.
	core.HasXeddsaSigned, core.UpdatedAt = nil, time.Time{}
	if !reflect.DeepEqual(core, domain.NodeCore{NodeID: "!1234abcd"}) ||
		text.NodeCoreUpdate.Type != domain.NodeUpdateTypeSignedPacket {
		t.Fatalf("signed text: more than the flag: %q %+v", text.NodeCoreUpdate.Type, core)
	}

	info := decode(packet(sender, generated.PortNum_NODEINFO_APP, user, true))
	if info.NodeCoreUpdate == nil || info.NodeCoreUpdate.Type != domain.NodeUpdateTypeNodeInfoPacket ||
		info.NodeCoreUpdate.Core.LongName != "Alpha" || info.NodeCoreUpdate.Core.HasXeddsaSigned == nil {
		t.Fatalf("signed node info: %+v", info.NodeCoreUpdate)
	}

	replayed := packet(sender, generated.PortNum_NODEINFO_APP, user, true)
	replayed.TransportMechanism = generated.MeshPacket_TRANSPORT_LORA
	for name, p := range map[string]*generated.MeshPacket{
		"local text":         packet(local, generated.PortNum_TEXT_MESSAGE_APP, []byte("hi"), true),
		"local node info":    packet(local, generated.PortNum_NODEINFO_APP, user, true),
		"unsigned text":      packet(sender, generated.PortNum_TEXT_MESSAGE_APP, []byte("hi"), false),
		"unsigned node info": packet(sender, generated.PortNum_NODEINFO_APP, user, false),
		"replayed node info": replayed,
		"no sender":          packet(0, generated.PortNum_TEXT_MESSAGE_APP, []byte("hi"), true),
	} {
		if got := decode(p).NodeCoreUpdate; got != nil && got.Core.HasXeddsaSigned != nil {
			t.Errorf("%s: unexpected flag on %+v", name, got.Core)
		}
	}
}
