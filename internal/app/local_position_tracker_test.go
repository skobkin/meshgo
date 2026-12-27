package app

import (
	"io"
	"log/slog"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// positionFeed takes frames from a node through the codec and the bus to a
// tracker.
type positionFeed struct {
	tracker *LocalPositionTracker
	bus     bus.MessageBus
	codec   *radio.MeshtasticCodec
}

// feedBarrier is closed once the tracker has handled what was sent before it.
type feedBarrier chan struct{}

// forwardingBus hands the tracker its messages one at a time.
type forwardingBus struct{ bus.MessageBus }

func (b forwardingBus) Subscribe(topics ...string) bus.Subscription {
	in := b.MessageBus.Subscribe(topics...)
	out := make(bus.Subscription)
	go func() {
		for raw := range in {
			// The tracker takes this only when it is done with the one before.
			out <- raw
			if barrier, ok := raw.(feedBarrier); ok {
				close(barrier)
			}
		}
	}()

	return out
}

// Unsubscribe does nothing, as the bus of the test is closed at its end.
func (b forwardingBus) Unsubscribe(bus.Subscription, ...string) {}

// newPositionFeed makes its own bus if messageBus is nil.
func newPositionFeed(t *testing.T, messageBus bus.MessageBus) *positionFeed {
	t.Helper()
	if messageBus == nil {
		messageBus = bus.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
		t.Cleanup(messageBus.Close)
	}
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("codec: %v", err)
	}
	tracker := NewLocalPositionTracker()
	tracker.Start(t.Context(), forwardingBus{messageBus})

	return &positionFeed{tracker: tracker, bus: messageBus, codec: codec}
}

func (f *positionFeed) send(t *testing.T, frames ...*generated.FromRadio) {
	t.Helper()
	for _, wire := range frames {
		raw, err := proto.Marshal(wire)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		frame, err := f.codec.DecodeFromRadio(raw)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		f.bus.Publish(bus.TopicRadioFrom, frame)
	}
	barrier := make(feedBarrier)
	f.bus.Publish(bus.TopicRadioFrom, barrier)
	<-barrier
}

func myInfoFrame(num uint32) *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: num}}}
}

// entryTime is the node's clock when it sends its entry.
const entryTime uint32 = 1_800_000_000

func nodeInfoFrame(num uint32, position *generated.Position) *generated.FromRadio {
	if position != nil {
		position = cloneProtoMessage(position)
		position.Time = entryTime
	}

	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
		NodeInfo: &generated.NodeInfo{Num: num, Position: position},
	}}
}

// positionPacket is as the node hands it to the app, a while after its entry,
// unless change says more.
func positionPacket(t *testing.T, from uint32, position *generated.Position, change func(*generated.MeshPacket)) *generated.FromRadio {
	t.Helper()
	payload, err := proto.Marshal(position)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	packet := &generated.MeshPacket{From: from, To: ^uint32(0), RxTime: proto.Uint32(entryTime + 10), PayloadVariant: &generated.MeshPacket_Decoded{
		Decoded: &generated.Data{Portnum: generated.PortNum_POSITION_APP, Payload: payload},
	}}
	if change != nil {
		change(packet)
	}

	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: packet}}
}

// undatedEntry is the entry of a node whose clock isn't set.
func undatedEntry(num uint32, position *generated.Position) *generated.FromRadio {
	frame := nodeInfoFrame(num, position)
	frame.GetNodeInfo().Position.Time = 0

	return frame
}

func rebootedFrame() *generated.FromRadio {
	return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Rebooted{Rebooted: true}}
}

func place(latitude, longitude int32, altitude ...int32) *generated.Position {
	position := &generated.Position{LatitudeI: &latitude, LongitudeI: &longitude}
	if len(altitude) > 0 {
		position.Altitude = &altitude[0]
	}

	return position
}

// sentAt is position as firmware puts it into a packet with the given precision.
func sentAt(position *generated.Position, bits uint32) *generated.Position {
	out := cloneProtoMessage(position)
	latitude, longitude := roundCoordinate(out.GetLatitudeI(), bits), roundCoordinate(out.GetLongitudeI(), bits)
	out.LatitudeI, out.LongitudeI, out.PrecisionBits = &latitude, &longitude, bits

	return out
}

const (
	testLatitude  int32 = -338688197
	testLongitude int32 = 1512092955
)

func TestRoundCoordinate(t *testing.T) {
	// Firmware: (value & (UINT32_MAX << (32 - bits))) + (1 << (31 - bits)).
	for _, tc := range []struct {
		in   int32
		bits uint32
		want int32
	}{
		{515007292, 13, 515112960},
		{-338688197, 13, -338427904},
		{-1246254, 16, -1277952},
		{1512092955, 19, 1512091648},
		{515007292, 32, 515007292},
		{-1246254, 0, -1246254},
	} {
		if got := roundCoordinate(tc.in, tc.bits); got != tc.want {
			t.Errorf("%d at %d bits: got %d, want %d", tc.in, tc.bits, got, tc.want)
		}
	}
}

func TestLocalPositionTracker(t *testing.T) {
	exact := place(testLatitude, testLongitude, 40)
	flat := place(testLatitude, testLongitude)
	elsewhere := place(testLatitude+10_000_000, testLongitude, 40)
	nextDoor := place(testLatitude+1, testLongitude)
	download := func(position *generated.Position) []*generated.FromRadio {
		return []*generated.FromRadio{myInfoFrame(1), nodeInfoFrame(1, position)}
	}
	// after is what follows a download with the exact place.
	after := func(frames ...*generated.FromRadio) []*generated.FromRadio {
		return append(download(exact), frames...)
	}
	own := func(position *generated.Position) *generated.FromRadio { return positionPacket(t, 1, position, nil) }
	// at is a packet which the node has made that many seconds after its entry.
	at := func(seconds int, position *generated.Position) *generated.FromRadio {
		return positionPacket(t, 1, position, func(p *generated.MeshPacket) {
			p.RxTime = proto.Uint32(uint32(int(entryTime) + seconds)) //nolint:gosec // Small offsets.
		})
	}
	undated := func(position *generated.Position) *generated.FromRadio {
		return positionPacket(t, 1, position, func(p *generated.MeshPacket) { p.RxTime = nil })
	}
	foreign := func(change func(*generated.MeshPacket)) []*generated.FromRadio {
		return after(positionPacket(t, 1, sentAt(elsewhere, 32), change))
	}

	for _, tc := range []struct {
		name   string
		frames []*generated.FromRadio
		want   *generated.Position
	}{
		{name: "nothing heard"},
		{name: "the node's entry", frames: download(exact), want: exact},
		{name: "null island", frames: download(place(0, 0)), want: place(0, 0)},
		{name: "no position", frames: download(nil)},
		{name: "a position without coordinates", frames: download(&generated.Position{Time: 1})},
		{name: "coordinates, then none", frames: after(download(nil)...)},
		{name: "a reset", frames: after(append([]*generated.FromRadio{rebootedFrame()}, download(nil)...)...)},
		{name: "a reboot", frames: after(rebootedFrame(), own(sentAt(exact, 32)))},
		{name: "a new connection", frames: after(myInfoFrame(1))},
		{name: "another node", frames: after(myInfoFrame(2), nodeInfoFrame(2, elsewhere))},
		{name: "altitude left out", frames: after(download(flat)...), want: flat},
		{name: "another node's entry", frames: after(nodeInfoFrame(2, elsewhere)), want: exact},
		{name: "another node's packet", frames: after(positionPacket(t, 2, sentAt(elsewhere, 32), nil)), want: exact},
		{name: "over the air in the node's name", frames: foreign(func(p *generated.MeshPacket) {
			p.TransportMechanism = generated.MeshPacket_TRANSPORT_LORA
		}), want: exact},
		{name: "received by older firmware", frames: foreign(func(p *generated.MeshPacket) {
			p.RxRssi = proto.Int32(-90)
		}), want: exact},
		{name: "over MQTT", frames: foreign(func(p *generated.MeshPacket) { p.ViaMqtt = true }), want: exact},
		{name: "a rounded broadcast of the place", frames: after(own(sentAt(exact, 13))), want: exact},
		{name: "a rounded broadcast without altitude", frames: after(own(sentAt(flat, 16))), want: exact},
		{name: "a rounded broadcast of another place", frames: after(own(sentAt(elsewhere, 13)))},
		{name: "a rounded broadcast of another altitude", frames: after(own(sentAt(place(testLatitude, testLongitude, 41), 13)))},
		{name: "the old place after another one", frames: after(own(sentAt(elsewhere, 13)), own(sentAt(exact, 13)))},
		{name: "rounded only", frames: []*generated.FromRadio{myInfoFrame(1), own(sentAt(exact, 13))}},
		{name: "a full packet", frames: after(own(sentAt(elsewhere, 32))), want: elsewhere},
		{name: "a full packet without altitude", frames: after(own(sentAt(flat, 32))), want: exact},
		{name: "a full packet of another place without altitude", frames: after(own(sentAt(nextDoor, 32))), want: nextDoor},
		{name: "no precision, same place", frames: after(own(exact)), want: exact},
		{name: "no precision, another place", frames: after(own(elsewhere))},
		{name: "an older full packet", frames: after(at(-60, sentAt(elsewhere, 32))), want: exact},
		{name: "an older rounded packet", frames: after(at(-60, sentAt(elsewhere, 13))), want: exact},
		{name: "a newer full packet", frames: after(at(1, sentAt(elsewhere, 32))), want: elsewhere},
		{name: "the same second, same place", frames: after(at(0, sentAt(exact, 32))), want: exact},
		{name: "the same second, another place", frames: after(at(0, sentAt(elsewhere, 32)))},
		{name: "no time, same place", frames: after(undated(sentAt(exact, 32))), want: exact},
		{name: "no time, another place", frames: after(undated(sentAt(elsewhere, 32)))},
		{
			name:   "an entry without a time, another place",
			frames: []*generated.FromRadio{myInfoFrame(1), undatedEntry(1, exact), own(sentAt(elsewhere, 32))},
		},
		{name: "no time, and the entry had none", frames: append(download(nil), undated(sentAt(exact, 32)))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPositionFeed(t, nil)
			f.send(t, tc.frames...)

			got, ok := f.tracker.Position(1)

			if ok != (tc.want != nil) || !proto.Equal(got, tc.want) {
				t.Fatalf("got %v (%t), want %v", got, ok, tc.want)
			}
		})
	}
}

func TestLocalPositionTrackerForget(t *testing.T) {
	f := newPositionFeed(t, nil)
	exact := place(testLatitude, testLongitude)
	f.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))

	f.tracker.Forget()
	// What the node sent before it got the change.
	f.send(t, nodeInfoFrame(1, exact), positionPacket(t, 1, sentAt(exact, 32), nil))

	if got, ok := f.tracker.Position(1); ok {
		t.Fatalf("got %v", got)
	}
	f.send(t, myInfoFrame(1), nodeInfoFrame(1, exact))
	if _, ok := f.tracker.Position(1); !ok {
		t.Fatal("the next download didn't fill it")
	}
}
