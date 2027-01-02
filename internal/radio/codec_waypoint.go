package radio

import (
	"slices"
	"strconv"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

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
		ID:              waypoint.GetId(),
		From:            formatNodeNum(packet.GetFrom()),
		Name:            waypoint.GetName(),
		Description:     waypoint.GetDescription(),
		Icon:            waypoint.GetIcon(),
		Expire:          waypoint.GetExpire(),
		Payload:         slices.Clone(decoded.GetPayload()),
		ChatKey:         chatKeyForPacket(packet, direction),
		DeviceMessageID: strconv.FormatUint(uint64(packet.GetId()), 10),
		At:              packetTimestamp(packet.GetRxTime(), now),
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
