package radio

import (
	"google.golang.org/protobuf/proto"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// OwnPosition is what a frame tells about the place of the node which the app is
// connected to.
type OwnPosition struct {
	// FromNodeInfo marks the node's entry of its own database, which has the exact
	// place. Position is nil if the node has none.
	FromNodeInfo bool
	Position     *generated.Position
	// Time is when the node made the entry or the packet, by its clock in Unix
	// seconds, or 0 if it doesn't say. Firmware puts the time of MyInfo into its own
	// entry, and hands over what has waited for the app after the download.
	Time uint32
}

func ownPositionFromNodeInfo(nodeInfo *generated.NodeInfo, localNode uint32) *OwnPosition {
	if localNode == 0 || nodeInfo.GetNum() != localNode {
		return nil
	}
	position := nodeInfo.GetPosition()
	at := position.GetTime()
	if !hasCoordinates(position) {
		position = nil
	}

	return &OwnPosition{FromNodeInfo: true, Position: position, Time: at}
}

// ownPositionFromPacket takes only what the node itself hands to the app. A
// packet which came over the air or MQTT can name any sender.
func ownPositionFromPacket(packet *generated.MeshPacket, payload []byte, localNode uint32) *OwnPosition {
	if localNode == 0 || packet.GetFrom() != localNode || packet.GetViaMqtt() || packet.GetRxRssi() != 0 {
		return nil
	}
	switch packet.GetTransportMechanism() {
	case generated.MeshPacket_TRANSPORT_INTERNAL, generated.MeshPacket_TRANSPORT_API:
	default:
		return nil
	}
	position := &generated.Position{}
	if err := proto.Unmarshal(payload, position); err != nil || !hasCoordinates(position) {
		return nil
	}

	return &OwnPosition{Position: position, Time: packet.GetRxTime()}
}

func hasCoordinates(position *generated.Position) bool {
	return position != nil && position.LatitudeI != nil && position.LongitudeI != nil
}
