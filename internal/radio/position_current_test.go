package radio

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// How old a position is after what the codec makes of packets and NodeDB
// entries has passed through the store.
func TestPositionCurrentAtThroughCodecAndStore(t *testing.T) {
	t.Parallel()

	now := time.Now().Truncate(time.Second)
	daysAgo := func(days int) time.Time { return now.Add(-time.Duration(days) * 24 * time.Hour) }
	unix := func(at time.Time) uint32 { return uint32(at.Unix()) } //nolint:gosec // recent times fit
	position := func(latitude int32, at time.Time) *generated.Position {
		p := &generated.Position{LatitudeI: proto.Int32(latitude), LongitudeI: proto.Int32(200_000_000)}
		if !at.IsZero() {
			p.Time = unix(at)
		}

		return p
	}
	packet := func(live bool, rxAt time.Time, p *generated.Position) *generated.FromRadio {
		out := replayPacket(replayPeerNum, positionPayload(t, p))
		out.RxTime = proto.Uint32(unix(rxAt))
		if live {
			out.RxRssi = proto.Int32(-90)
		}

		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: out}}
	}
	entry := func(lastHeard time.Time, p *generated.Position) *generated.FromRadio {
		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{
			NodeInfo: &generated.NodeInfo{Num: replayPeerNum, LastHeard: unix(lastHeard), Position: p},
		}}
	}
	const here, there = 100_000_000, 110_000_000

	tests := []struct {
		name   string
		frames []*generated.FromRadio
		want   time.Time
		// received is the expected PositionObservedAt.
		received time.Time
	}{
		{
			name:   "live, the sender's clock 60 days behind",
			frames: []*generated.FromRadio{packet(true, now, position(here, daysAgo(60)))},
			want:   now, received: now,
		},
		{
			name:   "replay of an old position, heard recently",
			frames: []*generated.FromRadio{packet(false, now, position(here, daysAgo(30)))},
			want:   daysAgo(30),
		},
		{
			name:   "NodeDB entry with an old position, heard recently",
			frames: []*generated.FromRadio{entry(now, position(here, daysAgo(30)))},
			want:   daysAgo(30),
		},
		{
			name: "received long ago, then a newer position of the same place from the NodeDB",
			frames: []*generated.FromRadio{
				packet(true, daysAgo(20), position(here, daysAgo(20))),
				entry(now, position(here, daysAgo(1))),
			},
			want: daysAgo(1), received: daysAgo(20),
		},
		{
			name: "moved without a live packet",
			frames: []*generated.FromRadio{
				packet(true, daysAgo(2), position(here, daysAgo(2))),
				packet(false, now, position(there, daysAgo(1))),
			},
			want: daysAgo(1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			messageBus := bus.New(slog.New(slog.DiscardHandler))
			defer messageBus.Close()
			store := domain.NewNodeStore()
			store.Start(ctx, messageBus)

			codec := replayCodec(t)
			for _, frame := range tt.frames {
				decoded := decodeWire(t, codec, frame)
				messageBus.Publish(bus.TopicNodeCore, *decoded.NodeCoreUpdate)
				messageBus.Publish(bus.TopicNodePosition, *decoded.NodePositionUpdate)
			}
			// Each topic keeps its order, so these arrive after the frames.
			messageBus.Publish(bus.TopicNodeCore, domain.NodeCoreUpdate{Core: domain.NodeCore{NodeID: "core done"}})
			messageBus.Publish(bus.TopicNodePosition, domain.NodePositionUpdate{Position: domain.NodePosition{NodeID: "position done"}})
			deadline := time.Now().Add(5 * time.Second)
			for {
				_, core := store.Get("core done")
				_, positioned := store.Get("position done")
				if core && positioned {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the store got nothing")
				}
				time.Sleep(time.Millisecond)
			}

			node, _ := store.Get(formatNodeNum(replayPeerNum))
			if at, ok := node.PositionCurrentAt(now.Add(time.Minute)); !ok || !at.Equal(tt.want) {
				t.Errorf("current at %v, %v, want %v", at, ok, tt.want)
			}
			if !node.PositionObservedAt.Equal(tt.received) {
				t.Errorf("received at %v, want %v", node.PositionObservedAt, tt.received)
			}
		})
	}
}
