package ui

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// mapEvents is what has happened since the map was last told. The keys are node
// IDs, and the values of heard and gateways the time of the latest event.
type mapEvents struct {
	heard    map[string]time.Time
	gateways map[string]time.Time
	// messages has the senders of texts. An empty ID is the own node.
	messages map[string]bool
}

func newMapEvents() mapEvents {
	return mapEvents{heard: map[string]time.Time{}, gateways: map[string]time.Time{}, messages: map[string]bool{}}
}

// mapMessageSender tells whose balloon a text asks for. A reaction and the line
// of a waypoint are no text, and one which the node had kept is no news.
func mapMessageSender(message domain.ChatMessage) (nodeID string, ok bool) {
	if _, waypoint := domain.WaypointIDFromMeta(message.MetaJSON); waypoint || message.Delayed || isReactionMessage(message) {
		return "", false
	}
	meta, parsed := parseMessageMeta(message.MetaJSON)
	if !parsed && message.MetaJSON != "" {
		return "", false
	}

	return meta.From, meta.From != "" || message.Direction == domain.MessageDirectionOut
}

// listenMapEvents collects the events for the map, and calls apply on the UI
// thread with all which have arrived since the last call. So a busy mesh makes
// no call per packet, and the bus is never held up.
//
// stop behaves like the one of listenNodeStoreChanges.
func listenMapEvents(messageBus bus.MessageBus, schedule func(func()), apply func(mapEvents)) (stop func()) {
	if messageBus == nil {
		return func() {}
	}

	var (
		mu        sync.Mutex
		pending   = newMapEvents()
		scheduled bool
		stopped   atomic.Bool
	)
	add := func(note func(*mapEvents)) {
		mu.Lock()
		note(&pending)
		waiting := scheduled
		scheduled = true
		mu.Unlock()
		if waiting {
			return
		}
		schedule(func() {
			mu.Lock()
			events := pending
			pending, scheduled = newMapEvents(), false
			mu.Unlock()
			if !stopped.Load() {
				apply(events)
			}
		})
	}
	nodeID := func(num uint32) string { return fmt.Sprintf("!%08x", num) }
	stops := []func(){
		drainTopic(messageBus, bus.TopicPacketHeard, &stopped, func(raw any) {
			if packet, ok := raw.(busmsg.PacketHeard); ok {
				add(func(e *mapEvents) { e.heard[nodeID(packet.From)] = packet.At })
			}
		}),
		drainTopic(messageBus, bus.TopicGatewayPacket, &stopped, func(raw any) {
			if packet, ok := raw.(busmsg.GatewayPacket); ok {
				add(func(e *mapEvents) { e.gateways[nodeID(packet.Gateway)] = packet.At })
			}
		}),
		drainTopic(messageBus, bus.TopicTextMessage, &stopped, func(raw any) {
			message, ok := raw.(domain.ChatMessage)
			if !ok {
				return
			}
			if sender, ok := mapMessageSender(message); ok {
				add(func(e *mapEvents) { e.messages[sender] = true })
			}
		}),
	}

	return func() {
		for _, stop := range stops {
			stop()
		}
	}
}

// showEvents draws what has happened.
func (t *mapTabWidget) showEvents(events mapEvents) {
	for id, at := range events.heard {
		t.showHeard(id, at)
	}
	for id := range events.messages {
		if id == "" {
			id = localNodeIDValue(t.localNodeID)
		}
		t.showMessage(id)
	}
	for id, at := range events.gateways {
		t.showGateway(id, at)
	}
}
