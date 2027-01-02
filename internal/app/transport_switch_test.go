package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/logging"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
	"github.com/skobkin/meshgo/internal/transport"
)

// closingTransport calls onClose while it is being replaced, as the last data of
// a connection arrives then.
type closingTransport struct {
	transport.Transport
	onClose func()
}

func (t closingTransport) Close() error {
	t.onClose()

	return nil
}

func TestRuntimeSaveAndApplyConfig_TransportSwitchDropsWhatTheOldConnectionStillDelivers(t *testing.T) {
	f := newChannelFixture(t, 64)
	quiet := slog.New(slog.DiscardHandler)
	waypointRepo := persistence.NewWaypointRepo(f.db)
	linkRepo := persistence.NewNodeLinkRepo(f.db)
	nodes := domain.NewNodeStore()
	nodes.Start(f.ctx, f.bus)
	f.rt.Domain.NodeStore = nodes
	f.rt.Domain.WaypointStore = domain.NewWaypointStore()
	f.rt.Domain.NodeLinkStore = domain.NewNodeLinkStore()
	f.rt.Connectivity.Waypoints = NewWaypointService(quiet, f.bus, f.rt.Domain.WaypointStore, waypointRepo, f.queue,
		f.rt.Domain.ChatStore, &fakeWaypointRadio{node: "!00000001"})
	f.rt.Connectivity.Waypoints.Start(f.ctx)
	links := NewNodeLinkService(quiet, f.bus, f.rt.Domain.NodeLinkStore, linkRepo, f.queue)
	links.Start(f.ctx)
	f.rt.Connectivity.Links = links
	f.rt.Core.LogManager = logging.NewManager()
	t.Cleanup(func() { _ = f.rt.Core.LogManager.Close() })

	// deliver brings one of each kind from the node n and waits until it is kept.
	deliver := func(n uint32) {
		t.Helper()
		nodeID := fmt.Sprintf("!%08d", n)
		lat, lon := 55.5, 37.5
		f.bus.Publish(bus.TopicNodeCore, domain.NodeCoreUpdate{
			Core: domain.NodeCore{NodeID: nodeID, UpdatedAt: time.Now()}, FromPacket: true,
		})
		f.bus.Publish(bus.TopicTextMessage, domain.ChatMessage{
			ChatKey: "dm:" + nodeID, Direction: domain.MessageDirectionIn, Body: nodeID,
			Status: domain.MessageStatusSent, At: time.Now(), ChatRevision: f.rt.Domain.ChatStore.Revision(),
		})
		f.bus.Publish(bus.TopicWaypoint, domain.WaypointPacket{
			ID: n, From: nodeID, Latitude: &lat, Longitude: &lon,
			ChatKey: "dm:" + nodeID, ChatRevision: f.rt.Domain.ChatStore.Revision(),
			// Without a line in the chat.
			Replayed: true,
		})
		f.bus.Publish(bus.TopicNodeLinks, linkReport(time.Now(), nodeID))
		want := []string{nodeID}
		f.eventually("want the data in memory and in the database", func() (bool, string) {
			links.Flush(context.Background())
			memory := keptData(nodes, f.rt.Domain.ChatStore, f.rt.Domain.WaypointStore, f.rt.Domain.NodeLinkStore)
			disk := savedData(t, f)

			return slices.Contains(memory.waypoints, nodeID) && slices.Contains(memory.links, nodeID) &&
					slices.Contains(memory.nodes, nodeID) && slices.Contains(memory.messages, nodeID) &&
					slices.Equal(disk.waypoints, want) && slices.Equal(disk.links, want) &&
					slices.Equal(disk.nodes, want) && slices.Equal(disk.messages, want),
				fmt.Sprintf("memory %+v, database %+v", memory, disk)
		})
	}

	f.rt.Connectivity.ConnectionTransport = &SwitchableTransport{
		cfg: f.rt.Core.Config.Connection, transport: closingTransport{onClose: func() { deliver(2) }},
	}
	next := f.rt.CurrentConfig()
	next.Connection.Transport = config.TransportSerial
	next.Connection.SerialPort = "/dev/ttyUSB0"
	if err := f.rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}

	empty := func(what string, got dataSet) {
		t.Helper()
		if len(got.waypoints)+len(got.links)+len(got.nodes)+len(got.messages) != 0 {
			t.Fatalf("%s still has %+v", what, got)
		}
	}
	empty("memory", keptData(nodes, f.rt.Domain.ChatStore, f.rt.Domain.WaypointStore, f.rt.Domain.NodeLinkStore))
	links.Flush(context.Background())
	empty("the database", savedData(t, f))

	// What the new connection brings stays, also after a restart.
	deliver(3)
	links.Close()
	got := savedData(t, f)
	want := []string{"!00000003"}
	if !slices.Equal(got.waypoints, want) || !slices.Equal(got.links, want) ||
		!slices.Equal(got.nodes, want) || !slices.Equal(got.messages, want) {
		t.Fatalf("after a restart: %+v", got)
	}
}

// dataSet names what there is of each kind by the node it came from.
type dataSet struct{ waypoints, links, nodes, messages []string }

func keptData(
	nodes *domain.NodeStore,
	chats *domain.ChatStore,
	waypoints *domain.WaypointStore,
	links *domain.NodeLinkStore,
) dataSet {
	var out dataSet
	for _, w := range waypoints.Snapshot() {
		out.waypoints = append(out.waypoints, w.From)
	}
	for _, pair := range links.Snapshot(time.Now()) {
		out.links = append(out.links, pair.B)
	}
	for _, node := range nodes.SnapshotSorted() {
		out.nodes = append(out.nodes, node.NodeID)
	}
	for _, chat := range chats.ChatListSorted() {
		for _, message := range chats.Messages(chat.Key) {
			out.messages = append(out.messages, message.Body)
		}
	}

	return out
}

// savedData loads the database as the app does at its start.
func savedData(t *testing.T, f *channelFixture) dataSet {
	t.Helper()
	nodes := domain.NewNodeStore()
	chats := domain.NewChatStore()
	waypoints := domain.NewWaypointStore()
	links := domain.NewNodeLinkStore()
	// On the writer, as the loading prunes and must not meet another write.
	err := f.queue.EnqueueAndWait(f.ctx, "load", func(ctx context.Context) error {
		if err := domain.LoadStoresFromRepositories(ctx, nodes, chats,
			persistence.NewNodeCoreRepo(f.db), persistence.NewNodePositionRepo(f.db), persistence.NewNodeTelemetryRepo(f.db),
			f.rt.Persistence.ChatRepo, f.rt.Persistence.MessageRepo); err != nil {
			return err
		}
		if err := LoadWaypoints(ctx, waypoints, persistence.NewWaypointRepo(f.db)); err != nil {
			return err
		}

		return LoadNodeLinks(ctx, links, persistence.NewNodeLinkRepo(f.db))
	})
	if err != nil {
		t.Fatalf("load the database: %v", err)
	}

	return keptData(nodes, chats, waypoints, links)
}

// replacedAttempt is the radio's view of a switch while it connects to the old
// address: that attempt fails as replaced, and the next one reaches the new node.
type replacedAttempt struct {
	*radiotest.Node
	dialing  chan struct{}
	replaced chan struct{}
	attempts atomic.Int32
}

func (t *replacedAttempt) Connect(ctx context.Context) error {
	if t.attempts.Add(1) > 1 {
		return nil
	}
	close(t.dialing)
	select {
	case <-t.replaced:
		return transport.ErrReplaced
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRuntimeSaveAndApplyConfig_TransportSwitchKeepsTheNodeListOfAnEarlyConnection(t *testing.T) {
	f := newChannelFixture(t, 64)
	nodes := domain.NewNodeStore()
	nodes.Start(f.ctx, f.bus)
	f.rt.Domain.NodeStore = nodes
	f.rt.Core.LogManager = logging.NewManager()
	t.Cleanup(func() { _ = f.rt.Core.LogManager.Close() })

	node := radiotest.NewNode("LongFast")
	node.SetNodes(4, 10, 11, 12)
	radioSide := &replacedAttempt{Node: node, dialing: make(chan struct{}), replaced: make(chan struct{})}
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	service := radio.NewService(slog.New(slog.DiscardHandler), f.bus, radioSide, codec, radio.WithChannelSync(f.sync))
	f.rt.Connectivity.Radio = service
	service.Start(f.ctx)
	<-radioSide.dialing

	f.rt.Connectivity.ConnectionTransport = &SwitchableTransport{
		cfg: f.rt.Core.Config.Connection,
		transport: closingTransport{onClose: func() {
			// The writer is busy until the new node has told all it knows, so
			// the second clear and the reset of the stores come after that.
			f.queue.Enqueue("busy", func(context.Context) error {
				for deadline := time.Now().Add(3 * time.Second); len(nodes.SnapshotSorted()) < 4 &&
					time.Now().Before(deadline); {
					time.Sleep(time.Millisecond)
				}

				return nil
			})
			close(radioSide.replaced)
		}},
	}
	next := f.rt.CurrentConfig()
	next.Connection.Transport = config.TransportSerial
	next.Connection.SerialPort = "/dev/ttyUSB0"
	if err := f.rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}

	f.eventually("want the whole node list of the new node", func() (bool, string) {
		got := nodes.SnapshotSorted()

		return len(got) == 4, fmt.Sprintf("%d nodes", len(got))
	})
}
