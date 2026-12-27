package mqttproxy

import (
	"fmt"

	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// wantedByNode reports whether the node has a use for a message from the broker.
// Others would only take up its connection, because firmware drops them.
func wantedByNode(payload []byte, nodeNum uint32) bool {
	var envelope generated.ServiceEnvelope
	if err := proto.Unmarshal(payload, &envelope); err != nil || envelope.GetPacket() == nil {
		return false
	}
	packet := envelope.GetPacket()
	fromNode := packet.GetFrom() == nodeNum || packet.GetFrom() == 0
	viaNode := envelope.GetGatewayId() == fmt.Sprintf("!%08x", nodeNum)
	if fromNode && viaNode {
		// Firmware takes the return of its own message for a delivery confirmation.
		return true
	}
	if fromNode || viaNode {
		return false
	}

	return packet.GetDecoded() != nil || packet.GetEncrypted() != nil
}
