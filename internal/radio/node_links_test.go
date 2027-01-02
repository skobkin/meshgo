package radio

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const linkTestEpoch = 1_800_000_000

var linkTestNow = time.Unix(linkTestEpoch, 0)

// linkStrings describes links as "from>to:snr/source".
func linkStrings(links []domain.NodeLink) []string {
	var out []string
	for _, link := range links {
		snr := "?"
		if link.SNR != nil {
			snr = fmt.Sprint(*link.SNR)
		}
		out = append(out, fmt.Sprintf("%s>%s:%s/%s",
			strings.TrimLeft(link.From, "!0"), strings.TrimLeft(link.To, "!0"), snr, link.Source))
	}

	return out
}

func linkPacket(to uint32, data *generated.Data) *generated.MeshPacket {
	rssi := int32(-80)
	packet := &generated.MeshPacket{
		From: replayPeerNum, To: to, RxRssi: &rssi, RxSnr: 5, HopStart: 3, HopLimit: 1,
		TransportMechanism: generated.MeshPacket_TRANSPORT_LORA,
	}
	if data != nil {
		packet.PayloadVariant = &generated.MeshPacket_Decoded{Decoded: data}
	}

	return packet
}

func TestDecodeNodeLinksOfDirectReception(t *testing.T) {
	const direct = "8>7:5/direct"
	bitfield := uint32(0)
	tests := []struct {
		name   string
		change func(p *generated.MeshPacket)
		want   string
	}{
		{name: "equal hop counts", change: func(p *generated.MeshPacket) { p.HopLimit = 3 }, want: direct},
		{name: "0 dB is a signal", change: func(p *generated.MeshPacket) { p.HopLimit, p.RxSnr = 3, 0 }, want: "8>7:0/direct"},
		{name: "no hops allowed", change: func(p *generated.MeshPacket) {
			p.HopStart, p.HopLimit = 0, 0
			p.PayloadVariant = &generated.MeshPacket_Decoded{Decoded: &generated.Data{Bitfield: &bitfield}}
		}, want: direct},
		{name: "hop count of old firmware", change: func(p *generated.MeshPacket) { p.HopStart, p.HopLimit = 0, 0 }},
		{name: "relayed", change: func(*generated.MeshPacket) {}},
		{name: "hop limit above the start", change: func(p *generated.MeshPacket) { p.HopStart, p.HopLimit = 1, 3 }},
		{name: "relayed without using a hop", change: func(p *generated.MeshPacket) { p.HopLimit, p.RelayNode = 3, 9 }},
		{name: "relay byte of the sender", change: func(p *generated.MeshPacket) { p.HopLimit, p.RelayNode = 3, 8 }, want: direct},
		{name: "through MQTT", change: func(p *generated.MeshPacket) { p.HopLimit, p.ViaMqtt = 3, true }},
		{name: "MQTT transport", change: func(p *generated.MeshPacket) {
			p.HopLimit, p.TransportMechanism = 3, generated.MeshPacket_TRANSPORT_MQTT
		}},
		{name: "firmware without the transport field", change: func(p *generated.MeshPacket) {
			p.HopLimit, p.TransportMechanism = 3, generated.MeshPacket_TRANSPORT_INTERNAL
		}, want: direct},
		{name: "replay", change: func(p *generated.MeshPacket) { p.HopLimit, p.RxRssi = 3, nil }},
		{name: "no signal", change: func(p *generated.MeshPacket) {
			p.HopLimit, p.RxRssi, p.TransportMechanism = 3, nil, generated.MeshPacket_TRANSPORT_INTERNAL
		}},
		{name: "own packet", change: func(p *generated.MeshPacket) { p.HopLimit, p.From = 3, replayLocalNum }},
		{name: "node 0", change: func(p *generated.MeshPacket) { p.HopLimit, p.From = 3, 0 }},
		{name: "broadcast as sender", change: func(p *generated.MeshPacket) { p.HopLimit, p.From = 3, broadcastNodeNum }},
		{name: "SNR which is no number", change: func(p *generated.MeshPacket) {
			p.HopLimit, p.RxSnr = 3, float32(math.NaN())
		}, want: "8>7:?/direct"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Undecryptable, as a signal doesn't need the content.
			packet := linkPacket(broadcastNodeNum, nil)
			tt.change(packet)
			var want []string
			if tt.want != "" {
				want = []string{tt.want}
			}
			if got := linkStrings(decodeNodeLinks(packet, replayLocalNum, linkTestNow)); !slices.Equal(got, want) {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestDecodeNodeLinksWithoutLocalNode(t *testing.T) {
	packet := linkPacket(broadcastNodeNum, nil)
	packet.HopLimit = 3
	if got := decodeNodeLinks(packet, 0, linkTestNow); got != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestDecodeNodeLinksTime(t *testing.T) {
	tests := map[string]struct {
		rxTime uint32
		want   time.Time
	}{
		"none":       {want: linkTestNow},
		"recent":     {rxTime: linkTestEpoch - 600, want: linkTestNow.Add(-10 * time.Minute)},
		"an uptime":  {rxTime: 100, want: linkTestNow},
		"oldest":     {rxTime: linkTestEpoch - 72*3600, want: linkTestNow.Add(-domain.NodeLinkMaxAge)},
		"the future": {rxTime: linkTestEpoch + 600, want: linkTestNow},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			packet := linkPacket(broadcastNodeNum, nil)
			packet.HopLimit = 3
			if tt.rxTime != 0 {
				packet.RxTime = &tt.rxTime
			}
			got := decodeNodeLinks(packet, replayLocalNum, linkTestNow)
			if len(got) != 1 || !got[0].HeardAt.Equal(tt.want) {
				t.Fatalf("got %+v, want %v", got, tt.want)
			}
		})
	}
}

// A packet which has waited too long tells nothing about links of today.
func TestDecodeNodeLinksOfAVeryOldPacket(t *testing.T) {
	rxTime := uint32(linkTestEpoch - 30*86400)
	packet := linkPacket(broadcastNodeNum, nil)
	packet.HopLimit, packet.RxTime = 3, &rxTime
	if got := decodeNodeLinks(packet, replayLocalNum, linkTestNow); got != nil {
		t.Fatalf("got %+v", got)
	}
}

// Suspending stops the monotonic clock, so ages are told by the wall clock.
func TestDecodeNodeLinksKeepsNoMonotonicTime(t *testing.T) {
	packet := linkPacket(broadcastNodeNum, nil)
	packet.HopLimit = 3
	got := decodeNodeLinks(packet, replayLocalNum, time.Now())
	if len(got) != 1 || got[0].HeardAt != got[0].HeardAt.Round(0) {
		t.Fatalf("got %+v", got)
	}
}

func neighborData(t *testing.T, info *generated.NeighborInfo) *generated.Data {
	t.Helper()
	payload, err := proto.Marshal(info)
	if err != nil {
		t.Fatalf("marshal neighbor info: %v", err)
	}

	return &generated.Data{Portnum: generated.PortNum_NEIGHBORINFO_APP, Payload: payload}
}

func TestDecodeNodeLinksOfNeighborInfo(t *testing.T) {
	neighbor := func(id uint32, snr float32) *generated.Neighbor { return &generated.Neighbor{NodeId: id, Snr: snr} }
	tests := []struct {
		name   string
		info   *generated.NeighborInfo
		change func(p *generated.MeshPacket)
		want   []string
	}{
		{
			name: "neighbour is heard by the reporter",
			info: &generated.NeighborInfo{NodeId: 2, Neighbors: []*generated.Neighbor{neighbor(3, -6.5), neighbor(4, 0)}},
			want: []string{"3>2:-6.5/neighbor_info", "4>2:0/neighbor_info"},
		},
		{
			name: "no reporter ID",
			info: &generated.NeighborInfo{Neighbors: []*generated.Neighbor{neighbor(3, 1)}},
			want: []string{"3>8:1/neighbor_info"},
		},
		{
			name: "dummy report",
			info: &generated.NeighborInfo{NodeId: 2, Neighbors: []*generated.Neighbor{neighbor(0, 0)}},
		},
		{
			name: "invalid neighbours and bad signals",
			info: &generated.NeighborInfo{NodeId: 2, Neighbors: []*generated.Neighbor{
				neighbor(0, 4), neighbor(broadcastNodeNum, 4), neighbor(2, 4),
				neighbor(3, float32(math.NaN())), neighbor(4, float32(math.Inf(-1))),
			}},
			want: []string{"3>2:?/neighbor_info", "4>2:?/neighbor_info"},
		},
		{
			name: "broadcast as reporter",
			info: &generated.NeighborInfo{NodeId: broadcastNodeNum, Neighbors: []*generated.Neighbor{neighbor(3, 1)}},
		},
		{
			name:   "through MQTT",
			info:   &generated.NeighborInfo{NodeId: 2, Neighbors: []*generated.Neighbor{neighbor(3, 1)}},
			change: func(p *generated.MeshPacket) { p.ViaMqtt = true },
			want:   []string{"3>2:1/neighbor_info"},
		},
		{
			name:   "replay",
			info:   &generated.NeighborInfo{NodeId: 2, Neighbors: []*generated.Neighbor{neighbor(3, 1)}},
			change: func(p *generated.MeshPacket) { p.RxRssi = nil },
		},
		{
			name: "own report",
			info: &generated.NeighborInfo{NodeId: replayLocalNum, Neighbors: []*generated.Neighbor{neighbor(3, 1)}},
			change: func(p *generated.MeshPacket) {
				p.From, p.To, p.RxRssi, p.TransportMechanism = replayLocalNum, 1, nil, generated.MeshPacket_TRANSPORT_INTERNAL
			},
			want: []string{"3>7:1/neighbor_info"},
		},
		{
			name:   "and heard directly",
			info:   &generated.NeighborInfo{NodeId: replayPeerNum, Neighbors: []*generated.Neighbor{neighbor(3, 1)}},
			change: func(p *generated.MeshPacket) { p.HopLimit = 3 },
			want:   []string{"8>7:5/direct", "3>8:1/neighbor_info"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			packet := linkPacket(broadcastNodeNum, neighborData(t, tt.info))
			if tt.change != nil {
				tt.change(packet)
			}
			if got := linkStrings(decodeNodeLinks(packet, replayLocalNum, linkTestNow)); !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func routeData(t *testing.T, route *generated.RouteDiscovery, wantResponse bool) *generated.Data {
	t.Helper()
	payload, err := proto.Marshal(route)
	if err != nil {
		t.Fatalf("marshal route: %v", err)
	}

	return &generated.Data{Portnum: generated.PortNum_TRACEROUTE_APP, Payload: payload, WantResponse: wantResponse}
}

func TestDecodeNodeLinksOfTraceroute(t *testing.T) {
	const unknownHop = ^uint32(0)
	tests := []struct {
		name    string
		route   *generated.RouteDiscovery
		request bool
		change  func(p *generated.MeshPacket)
		want    []string
	}{
		{
			name: "reply to us, both ways",
			route: &generated.RouteDiscovery{
				Route: []uint32{2, 3}, SnrTowards: []int32{4, 8, -128},
				RouteBack: []uint32{4}, SnrBack: []int32{0, -30},
			},
			want: []string{
				"7>2:1/traceroute", "2>3:2/traceroute", "3>8:?/traceroute",
				"8>4:0/traceroute", "4>7:-7.5/traceroute",
			},
		},
		{
			name:  "no hops",
			route: &generated.RouteDiscovery{SnrTowards: []int32{4}, SnrBack: []int32{8}},
			want:  []string{"7>8:1/traceroute", "8>7:2/traceroute"},
		},
		{
			name:  "way back missing",
			route: &generated.RouteDiscovery{Route: []uint32{2}, SnrTowards: []int32{4, 8}, RouteBack: []uint32{4}},
			want:  []string{"7>2:1/traceroute", "2>8:2/traceroute"},
		},
		{
			name:   "way back without a hop count",
			route:  &generated.RouteDiscovery{SnrTowards: []int32{4}, SnrBack: []int32{8}},
			change: func(p *generated.MeshPacket) { p.HopStart, p.HopLimit = 0, 0 },
			want:   []string{"7>8:1/traceroute"},
		},
		{
			name: "wrong SNR counts",
			route: &generated.RouteDiscovery{
				Route: []uint32{2}, SnrTowards: []int32{4}, RouteBack: []uint32{4}, SnrBack: []int32{4, 8, 12},
			},
			want: []string{"7>2:?/traceroute", "2>8:?/traceroute", "8>4:?/traceroute", "4>7:?/traceroute"},
		},
		{
			name:  "unknown relay at the start",
			route: &generated.RouteDiscovery{Route: []uint32{unknownHop, 2}, SnrTowards: []int32{4, 8, 12}},
			want:  []string{"2>8:3/traceroute"},
		},
		{
			name:  "unknown relay in the middle",
			route: &generated.RouteDiscovery{Route: []uint32{2, unknownHop, 3}, SnrTowards: []int32{4, 8, 12, 16}},
			want:  []string{"7>2:1/traceroute", "3>8:4/traceroute"},
		},
		{
			name:  "unknown relay at the end",
			route: &generated.RouteDiscovery{Route: []uint32{2, unknownHop}, SnrTowards: []int32{4, 8, 12}},
			want:  []string{"7>2:1/traceroute"},
		},
		{
			name:  "node 0, repeats and itself",
			route: &generated.RouteDiscovery{Route: []uint32{2, 2, 0, 3, 2, 3}, SnrTowards: []int32{1, 2, 3, 4, 5, 6, 7}},
			want:  []string{"7>2:0.25/traceroute", "3>2:1.25/traceroute", "2>3:1.5/traceroute", "3>8:1.75/traceroute"},
		},
		{
			name:    "request addressed to us",
			request: true,
			route:   &generated.RouteDiscovery{Route: []uint32{2}, SnrTowards: []int32{4, 8}},
			change:  func(p *generated.MeshPacket) { p.To = replayLocalNum },
			want:    []string{"8>2:1/traceroute", "2>7:2/traceroute"},
		},
		{
			name:    "request to another node",
			request: true,
			route:   &generated.RouteDiscovery{Route: []uint32{2}, SnrTowards: []int32{4, 8}},
			change:  func(p *generated.MeshPacket) { p.To = 9 },
		},
		{
			name:    "broadcast request",
			request: true,
			route:   &generated.RouteDiscovery{SnrTowards: []int32{4}},
			change:  func(p *generated.MeshPacket) { p.To = broadcastNodeNum },
		},
		{
			name:   "reply to another node has no complete way back",
			route:  &generated.RouteDiscovery{SnrTowards: []int32{4}, SnrBack: []int32{8}},
			change: func(p *generated.MeshPacket) { p.To = 9 },
			want:   []string{"9>8:1/traceroute"},
		},
		{
			name:   "replay",
			route:  &generated.RouteDiscovery{SnrTowards: []int32{4}},
			change: func(p *generated.MeshPacket) { p.RxRssi = nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			packet := linkPacket(replayLocalNum, routeData(t, tt.route, tt.request))
			if tt.change != nil {
				tt.change(packet)
			}
			if got := linkStrings(decodeNodeLinks(packet, replayLocalNum, linkTestNow)); !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// Hops over MQTT or UDP have no radio signal, and the firmware notes 0 dB for
// them.
func TestDecodeNodeLinksOfTracerouteOverOtherTransports(t *testing.T) {
	const (
		lora     = generated.MeshPacket_TRANSPORT_LORA
		internal = generated.MeshPacket_TRANSPORT_INTERNAL
		mqtt     = generated.MeshPacket_TRANSPORT_MQTT
		udp      = generated.MeshPacket_TRANSPORT_MULTICAST_UDP
	)
	request := &generated.RouteDiscovery{Route: []uint32{2, 3}, SnrTowards: []int32{4, 8, 0}}
	reply := &generated.RouteDiscovery{
		Route: []uint32{2}, SnrTowards: []int32{4, 8}, RouteBack: []uint32{3}, SnrBack: []int32{0, 12},
	}
	tests := []struct {
		name      string
		request   bool
		viaMQTT   bool
		transport generated.MeshPacket_TransportMechanism
		to        uint32
		relay     uint32
		noRSSI    bool
		want      []string
	}{
		{
			name: "request over MQTT", request: true, viaMQTT: true, transport: mqtt,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute"},
		},
		{
			name: "request which a gateway rebroadcast", request: true, viaMQTT: true, transport: lora,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute", "3>7:0/traceroute"},
		},
		{
			name: "request over MQTT, old firmware", request: true, viaMQTT: true, transport: internal, noRSSI: true,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute"},
		},
		{
			name: "old firmware, rebroadcast by a gateway", request: true, viaMQTT: true, transport: internal,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute", "3>7:0/traceroute"},
		},
		{
			name: "no signal of the last hop", request: true, transport: internal, noRSSI: true,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute"},
		},
		{
			name: "request over UDP", request: true, transport: udp,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute"},
		},
		{
			name: "request over LoRa", request: true, transport: lora,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute", "3>7:0/traceroute"},
		},
		{
			name: "reply over MQTT", viaMQTT: true, transport: mqtt,
			want: []string{"7>2:1/traceroute", "2>8:2/traceroute"},
		},
		{
			name: "reply which a gateway rebroadcast", viaMQTT: true, transport: lora,
			want: []string{"7>2:1/traceroute", "2>8:2/traceroute", "3>7:3/traceroute"},
		},
		{
			name: "reply to another node over MQTT", viaMQTT: true, transport: lora, to: 9,
			want: []string{"9>2:1/traceroute", "2>8:2/traceroute"},
		},
		{
			name: "last relay of the way back", transport: lora, relay: 3,
			want: []string{"7>2:1/traceroute", "2>8:2/traceroute", "8>3:0/traceroute", "3>7:3/traceroute"},
		},
		{
			name: "another relay than the way back names", transport: lora, relay: 9,
			want: []string{"7>2:1/traceroute", "2>8:2/traceroute", "8>3:0/traceroute"},
		},
		{
			name: "another relay than the request names", request: true, transport: lora, relay: 9,
			want: []string{"8>2:1/traceroute", "2>3:2/traceroute"},
		},
		{
			name: "reply over UDP", transport: udp,
			want: []string{"7>2:1/traceroute", "2>8:2/traceroute", "8>3:0/traceroute"},
		},
		{
			name: "reply over old firmware", transport: internal,
			want: []string{"7>2:1/traceroute", "2>8:2/traceroute", "8>3:0/traceroute", "3>7:3/traceroute"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			route, to := reply, replayLocalNum
			if tt.request {
				route = request
			}
			if tt.to != 0 {
				to = tt.to
			}
			packet := linkPacket(to, routeData(t, route, tt.request))
			packet.ViaMqtt, packet.TransportMechanism, packet.RelayNode = tt.viaMQTT, tt.transport, tt.relay
			if tt.noRSSI {
				packet.RxRssi = nil
			}
			if got := linkStrings(decodeNodeLinks(packet, replayLocalNum, linkTestNow)); !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// Hops over MQTT or UDP are always noted as 0, so any other signal is from a
// radio.
func TestDecodeNodeLinksKeepsRadioHopsOfARouteOverMQTT(t *testing.T) {
	route := &generated.RouteDiscovery{
		Route: []uint32{2, 3, 4}, SnrTowards: []int32{5, 0, -3, 4},
		RouteBack: []uint32{5, 6}, SnrBack: []int32{4, 0, 6},
	}
	packet := linkPacket(replayLocalNum, routeData(t, route, false))
	packet.ViaMqtt = true
	want := []string{
		"7>2:1.25/traceroute", "3>4:-0.75/traceroute", "4>8:1/traceroute",
		"8>5:1/traceroute", "6>7:1.5/traceroute",
	}
	if got := linkStrings(decodeNodeLinks(packet, replayLocalNum, linkTestNow)); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// With a wrong count no signal is known, so only the last hop is certain.
	route.SnrTowards, route.SnrBack = []int32{5}, []int32{4}
	packet = linkPacket(replayLocalNum, routeData(t, route, false))
	packet.ViaMqtt = true
	want = []string{"6>7:?/traceroute"}
	if got := linkStrings(decodeNodeLinks(packet, replayLocalNum, linkTestNow)); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDecodeFromRadioNodeLinks(t *testing.T) {
	codec := replayCodec(t)
	packet := linkPacket(broadcastNodeNum, nil)
	packet.HopLimit = 3

	frame := decodePacketFrame(t, codec, packet)
	if frame.NodeLinks == nil || len(frame.NodeLinks.Links) != 1 || frame.NodeLinks.ReceivedAt.IsZero() {
		t.Fatalf("unexpected links: %+v", frame.NodeLinks)
	}

	packet.HopLimit = 1
	if frame := decodePacketFrame(t, codec, packet); frame.NodeLinks != nil {
		t.Fatalf("expected no report, got %+v", frame.NodeLinks)
	}
}

// A node whose clock is far behind still has links, once it can't be handing over
// what it has kept.
func TestDecodeFromRadioNodeLinksOfAClockFarBehind(t *testing.T) {
	tests := []struct {
		name       string
		downloaded time.Duration
		want       bool
	}{
		{"right after the download", time.Second, false},
		{"later", backlogWindow + time.Second, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			codec := replayCodec(t)
			before := time.Now()
			codec.downloadedAt.Store(before.Add(-tt.downloaded).UnixNano())
			rxTime := uint32(before.Add(-2 * domain.NodeLinkMaxAge).Unix()) //nolint:gosec // A time of this century.
			packet := linkPacket(broadcastNodeNum, nil)
			packet.HopLimit, packet.RxTime = 3, &rxTime

			frame := decodePacketFrame(t, codec, packet)
			if (frame.NodeLinks != nil) != tt.want {
				t.Fatalf("got %+v", frame.NodeLinks)
			}
			if tt.want && frame.NodeLinks.Links[0].HeardAt.Before(before.Round(0)) {
				t.Fatalf("heard at %v, before %v", frame.NodeLinks.Links[0].HeardAt, before)
			}
		})
	}
}
