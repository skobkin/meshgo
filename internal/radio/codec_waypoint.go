package radio

import (
	"fmt"
	"math"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// EncodeWaypoint makes a packet with the waypoint for the chat. Fields of waypoint.Payload
// which the app doesn't set are kept.
func (c *MeshtasticCodec) EncodeWaypoint(chatKey string, waypoint domain.WaypointPacket) (EncodedWaypoint, error) {
	to, channel, err := parseChatTarget(chatKey)
	if err != nil {
		return EncodedWaypoint{}, err
	}
	message := &generated.Waypoint{}
	if len(waypoint.Payload) > 0 {
		if err := proto.Unmarshal(waypoint.Payload, message); err != nil {
			return EncodedWaypoint{}, fmt.Errorf("decode stored waypoint: %w", err)
		}
	}
	message.Id = waypoint.ID
	message.Name = waypoint.Name
	message.Description = waypoint.Description
	message.Icon = waypoint.Icon
	message.Expire = waypoint.Expire
	message.LockedTo = 0
	if waypoint.LockedTo != "" {
		if message.LockedTo, err = parseNodeNum(waypoint.LockedTo); err != nil {
			return EncodedWaypoint{}, fmt.Errorf("invalid lock of a waypoint: %w", err)
		}
	}
	message.LatitudeI, message.LongitudeI = nil, nil
	if waypoint.Latitude != nil && waypoint.Longitude != nil {
		message.LatitudeI = proto.Int32(int32(math.Round(*waypoint.Latitude / meshtasticPositionScale)))
		message.LongitudeI = proto.Int32(int32(math.Round(*waypoint.Longitude / meshtasticPositionScale)))
	}
	// Of a waypoint which is never transmitted.
	message.LocalOnly, message.InsidePositionPrecision = false, nil

	payload, err := proto.Marshal(message)
	if err != nil {
		return EncodedWaypoint{}, fmt.Errorf("marshal waypoint: %w", err)
	}
	packetID := c.nextNonZeroID()
	packet := &generated.MeshPacket{
		To:      to,
		Channel: channel,
		Id:      packetID,
		WantAck: true,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: generated.PortNum_WAYPOINT_APP,
			Payload: payload,
		}},
	}
	frame, err := proto.Marshal(&generated.ToRadio{PayloadVariant: &generated.ToRadio_Packet{Packet: packet}})
	if err != nil {
		return EncodedWaypoint{}, fmt.Errorf("marshal waypoint packet: %w", err)
	}

	return EncodedWaypoint{
		EncodedText: EncodedText{
			Payload:         frame,
			DeviceMessageID: formatPacketID(packetID),
			WantAck:         true,
			TargetNodeNum:   to,
		},
		WaypointPayload: payload,
	}, nil
}

func decodeWaypoint(packet *generated.MeshPacket, decoded *generated.Data, localNode uint32, now time.Time) (domain.WaypointPacket, bool) {
	if packet.GetFrom() == 0 {
		return domain.WaypointPacket{}, false
	}
	var waypoint generated.Waypoint
	if err := proto.Unmarshal(decoded.GetPayload(), &waypoint); err != nil {
		return domain.WaypointPacket{}, false
	}

	direction := domain.MessageDirectionIn
	if localNode != 0 && packet.GetFrom() == localNode {
		direction = domain.MessageDirectionOut
	}
	out := domain.WaypointPacket{
		Own:             direction == domain.MessageDirectionOut,
		ID:              waypoint.GetId(),
		From:            formatNodeNum(packet.GetFrom()),
		Name:            waypoint.GetName(),
		Description:     waypoint.GetDescription(),
		Icon:            waypoint.GetIcon(),
		Expire:          waypoint.GetExpire(),
		Payload:         slices.Clone(decoded.GetPayload()),
		ChatKey:         chatKeyForPacket(packet, direction),
		DeviceMessageID: formatPacketID(packet.GetId()),
		WantAck:         packet.GetWantAck(),
		At:              packetTimestamp(packet.GetRxTime(), now),
		ReceivedAt:      now,
		MetaJSON:        packetMetaJSON(decoded.GetPortnum(), packet),
		Replayed:        isReplayShaped(packet, localNode),
	}
	if lockedTo := waypoint.GetLockedTo(); lockedTo != 0 {
		out.LockedTo = formatNodeNum(lockedTo)
	}
	if waypoint.LatitudeI != nil && waypoint.LongitudeI != nil {
		latitude := float64(waypoint.GetLatitudeI()) * meshtasticPositionScale
		longitude := float64(waypoint.GetLongitudeI()) * meshtasticPositionScale
		out.Latitude, out.Longitude = &latitude, &longitude
	}

	return out, true
}
