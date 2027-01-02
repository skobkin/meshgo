package mqttproxy

import (
	"testing"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	testNodeNum uint32 = 0x0000abcd
	testNodeID         = "!0000abcd"
	otherNodeID        = "!11111111"
)

// envelope makes the payload which a gateway publishes.
func envelope(from uint32, gateway string) []byte {
	return marshalEnvelope(&generated.ServiceEnvelope{
		Packet: &generated.MeshPacket{
			From: from, Id: 7, PayloadVariant: &generated.MeshPacket_Encrypted{Encrypted: []byte{1, 2}},
		},
		ChannelId: "LongFast", GatewayId: gateway,
	})
}

func marshalEnvelope(message *generated.ServiceEnvelope) []byte {
	payload, err := proto.Marshal(message)
	if err != nil {
		panic(err)
	}

	return payload
}

func TestWantedByNode(t *testing.T) {
	decoded := marshalEnvelope(&generated.ServiceEnvelope{
		Packet: &generated.MeshPacket{From: 2, PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{}}},
	})
	tests := map[string]struct {
		payload []byte
		want    bool
	}{
		"another node by another gateway": {envelope(2, otherNodeID), true},
		"not encrypted":                   {decoded, true},
		// The node takes it for the delivery confirmation of its message.
		"own message by the node itself": {envelope(testNodeNum, testNodeID), true},
		"own message without a sender":   {envelope(0, testNodeID), true},
		"own message by another gateway": {envelope(testNodeNum, otherNodeID), false},
		"another node by the node":       {envelope(2, testNodeID), false},
		"no content": {
			marshalEnvelope(&generated.ServiceEnvelope{Packet: &generated.MeshPacket{From: 2}, GatewayId: otherNodeID}), false,
		},
		"no packet":   {marshalEnvelope(&generated.ServiceEnvelope{GatewayId: otherNodeID}), false},
		"not a frame": {[]byte("{\"from\":1}"), false},
		"empty":       {nil, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, got := wantedByNode(tt.payload, testNodeNum); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
