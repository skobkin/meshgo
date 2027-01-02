package mqttproxy

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// wantedByNode reports whether the node has a use for a message from the broker.
// Others would only take up its connection, because firmware drops them.
// It also returns the envelope of one which is wanted.
func wantedByNode(payload []byte, nodeNum uint32) (*generated.ServiceEnvelope, bool) {
	var envelope generated.ServiceEnvelope
	if err := proto.Unmarshal(payload, &envelope); err != nil || envelope.GetPacket() == nil {
		return nil, false
	}
	packet := envelope.GetPacket()
	fromNode := packet.GetFrom() == nodeNum || packet.GetFrom() == 0
	viaNode := envelope.GetGatewayId() == fmt.Sprintf("!%08x", nodeNum)
	if fromNode && viaNode {
		// Firmware takes the return of its own message for a delivery confirmation.
		return &envelope, true
	}
	if fromNode || viaNode {
		return nil, false
	}

	return &envelope, packet.GetDecoded() != nil || packet.GetEncrypted() != nil
}
