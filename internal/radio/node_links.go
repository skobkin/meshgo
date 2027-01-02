package radio

import (
	"math"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// unknownRouteSNR stands in a route for a signal which nobody noted.
const unknownRouteSNR = math.MinInt8

// decodeNodeLinks returns what a packet which has waited for the app tells about
// who hears whom.
func decodeNodeLinks(packet *generated.MeshPacket, localNode uint32, now time.Time) []domain.NodeLink {
	heardAt, ok := nodeLinkTime(packet, now)
	if !ok {
		return nil
	}

	return nodeLinksHeardAt(packet, localNode, heardAt)
}

// nodeLinksHeardAt is decodeNodeLinks for a packet whose time is known.
func nodeLinksHeardAt(packet *generated.MeshPacket, localNode uint32, heardAt time.Time) []domain.NodeLink {
	// A replay is no reception, and can be any age.
	if isReplayShaped(packet, localNode) {
		return nil
	}
	links := &nodeLinks{heardAt: heardAt}
	if isHeardDirectly(packet, localNode) {
		snr := float64(packet.GetRxSnr())
		links.add(packet.GetFrom(), localNode, &snr, domain.NodeLinkDirect)
	}
	switch packet.GetDecoded().GetPortnum() {
	case generated.PortNum_NEIGHBORINFO_APP:
		links.addNeighbors(packet)
	case generated.PortNum_TRACEROUTE_APP:
		links.addRoutes(packet, localNode)
	}

	return links.out
}

// isHeardDirectly tells whether the packet came over the radio straight from its
// sender, which needs no content.
func isHeardDirectly(packet *generated.MeshPacket, localNode uint32) bool {
	from := packet.GetFrom()
	if localNode == 0 || from == localNode || packet.GetViaMqtt() || packet.RxRssi == nil {
		return false
	}
	// Firmware without the transport field leaves it internal.
	switch packet.GetTransportMechanism() {
	case generated.MeshPacket_TRANSPORT_LORA, generated.MeshPacket_TRANSPORT_INTERNAL:
	default:
		return false
	}
	// Some relays don't use up a hop.
	if !sentLastBy(packet, from) {
		return false
	}
	if packet.GetHopStart() != packet.GetHopLimit() {
		return false
	}

	// Old firmware leaves out the hop start, and only newer firmware has the
	// bitfield.
	return packet.GetHopStart() != 0 || (packet.GetDecoded() != nil && packet.GetDecoded().Bitfield != nil)
}

// sentLastBy tells whether the node can be the one whose transmission of the
// packet was received. Relays name themselves by their last byte, and one of zero
// is sent as 0xff.
func sentLastBy(packet *generated.MeshPacket, node uint32) bool {
	lastByte := node & 0xff
	if lastByte == 0 {
		lastByte = 0xff
	}
	relay := packet.GetRelayNode()

	return relay == 0 || relay == lastByte
}

// nodeLinkTime is the receive time of the node, as the packet may have waited
// for the app, and now if the node has no clock or one which is ahead. A packet
// which has waited too long has no time. The result has no monotonic clock,
// which stops while the computer sleeps.
func nodeLinkTime(packet *generated.MeshPacket, now time.Time) (time.Time, bool) {
	now = now.Round(0)
	at := time.Unix(int64(packet.GetRxTime()), 0)
	if packet.GetRxTime() < minWallClock || at.After(now) {
		return now, true
	}

	return at, now.Sub(at) <= domain.NodeLinkMaxAge
}

type nodeLinks struct {
	heardAt time.Time
	out     []domain.NodeLink
}

// add notes that to has heard from. It never links a node to itself or to no node.
func (l *nodeLinks) add(from, to uint32, snr *float64, source domain.NodeLinkSource) {
	if from == to || from == 0 || from == broadcastNodeNum || to == 0 || to == broadcastNodeNum {
		return
	}
	if snr != nil && (math.IsNaN(*snr) || math.IsInf(*snr, 0)) {
		snr = nil
	}
	l.out = append(l.out, domain.NodeLink{
		From: formatNodeNum(from), To: formatNodeNum(to), SNR: snr, Source: source, HeardAt: l.heardAt,
	})
}

func (l *nodeLinks) addNeighbors(packet *generated.MeshPacket) {
	var info generated.NeighborInfo
	if err := proto.Unmarshal(packet.GetDecoded().GetPayload(), &info); err != nil {
		return
	}
	reporter := info.GetNodeId()
	if reporter == 0 {
		reporter = packet.GetFrom()
	}
	// The dummy report has one neighbour 0, which add refuses like any other.
	for _, neighbor := range info.GetNeighbors() {
		snr := float64(neighbor.GetSnr())
		l.add(neighbor.GetNodeId(), reporter, &snr, domain.NodeLinkNeighborInfo)
	}
}

// addRoutes reads a traceroute reply, or a request which is addressed to us.
func (l *nodeLinks) addRoutes(packet *generated.MeshPacket, localNode uint32) {
	decoded := packet.GetDecoded()
	request := decoded.GetWantResponse()
	if request && (localNode == 0 || packet.GetTo() != localNode) {
		return
	}
	var route generated.RouteDiscovery
	if err := proto.Unmarshal(decoded.GetPayload(), &route); err != nil {
		return
	}
	// A request goes from the sender to us, a reply goes back to the origin.
	origin, destination := packet.GetFrom(), packet.GetTo()
	if !request {
		origin, destination = destination, origin
		if dest := decoded.GetDest(); dest != 0 {
			origin = dest
		}
		if source := decoded.GetSource(); source != 0 {
			destination = source
		}
	}
	// The firmware notes a signal for every hop, and 0 for one over MQTT or UDP,
	// which can't be told from a real 0 dB. via_mqtt marks that any hop of the
	// packet may have used MQTT, so only other signals are certainly of a radio.
	// The last hop is this reception. Not recognized: an earlier hop over UDP, and
	// a request which crossed MQTT while its reply used the radio alone.
	viaMQTT := packet.GetViaMqtt()
	byRadio := false
	switch packet.GetTransportMechanism() {
	// Firmware without the transport field leaves it internal.
	case generated.MeshPacket_TRANSPORT_LORA, generated.MeshPacket_TRANSPORT_INTERNAL:
		byRadio = packet.RxRssi != nil
	default:
	}
	lastHop := func(sender uint32) bool { return byRadio && sentLastBy(packet, sender) }
	// The way there of a reply did not end with this reception.
	var thereLastHop func(uint32) bool
	if request {
		thereLastHop = lastHop
	}
	l.addPath(origin, route.GetRoute(), destination, route.GetSnrTowards(), viaMQTT, thereLastHop)

	// The way back is complete only when the reply has reached us.
	if request || localNode == 0 || origin != localNode || len(route.GetSnrBack()) == 0 ||
		(packet.GetHopStart() == 0 && decoded.GetBitfield() == 0) {
		return
	}
	l.addPath(destination, route.GetRouteBack(), origin, route.GetSnrBack(), viaMQTT, lastHop)
}

// addPath adds a link for each hop of a route. snrs has the signal at the end of
// each hop, in quarters of a dB. lastHop, if set, tells whether the last hop is
// the reception of the packet, by what its sender was.
func (l *nodeLinks) addPath(
	start uint32, relays []uint32, end uint32, snrs []int32, viaMQTT bool, lastHop func(sender uint32) bool,
) {
	path := append(append([]uint32{start}, relays...), end)
	// With another count it is not known which hop a signal belongs to.
	known := len(snrs) == len(path)-1
	for i := 0; i+1 < len(path); i++ {
		var snr *float64
		if known && snrs[i] != unknownRouteSNR {
			value := float64(snrs[i]) / 4
			snr = &value
		}
		if i+2 == len(path) && lastHop != nil {
			if !lastHop(path[i]) {
				continue
			}
		} else if viaMQTT && (snr == nil || *snr == 0) {
			continue
		}
		// A relay which didn't add itself stands as broadcast, so nothing is
		// joined across it.
		l.add(path[i], path[i+1], snr, domain.NodeLinkTraceroute)
	}
}
