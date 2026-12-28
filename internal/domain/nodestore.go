package domain

import (
	"bytes"
	"context"
	"sort"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
)

// NodeStore keeps the latest node snapshots in memory for the UI.
type NodeStore struct {
	mu      sync.RWMutex
	nodes   map[string]Node
	changes chan struct{}
}

func NewNodeStore() *NodeStore {
	return &NodeStore{
		nodes:   make(map[string]Node),
		changes: make(chan struct{}, 1),
	}
}

func (s *NodeStore) Load(nodes []Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, node := range nodes {
		s.nodes[node.NodeID] = node
	}
	s.notify()
}

func (s *NodeStore) Start(ctx context.Context, b bus.MessageBus) {
	coreSub := b.Subscribe(bus.TopicNodeCore)
	positionSub := b.Subscribe(bus.TopicNodePosition)
	telemetrySub := b.Subscribe(bus.TopicNodeTelemetry)
	go s.publishChanges(ctx, b)
	go func() {
		defer b.Unsubscribe(coreSub, bus.TopicNodeCore)
		defer b.Unsubscribe(positionSub, bus.TopicNodePosition)
		defer b.Unsubscribe(telemetrySub, bus.TopicNodeTelemetry)
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-coreSub:
				if !ok {
					return
				}
				update, ok := msg.(NodeCoreUpdate)
				if !ok {
					continue
				}
				s.applyCoreUpdate(update)
			case msg, ok := <-positionSub:
				if !ok {
					return
				}
				update, ok := msg.(NodePositionUpdate)
				if !ok {
					continue
				}
				s.Upsert(nodeFromPositionUpdate(update))
			case msg, ok := <-telemetrySub:
				if !ok {
					return
				}
				update, ok := msg.(NodeTelemetryUpdate)
				if !ok {
					continue
				}
				s.Upsert(nodeFromTelemetry(update.Telemetry))
			}
		}
	}()
}

func (s *NodeStore) applyCoreUpdate(update NodeCoreUpdate) {
	if update.Type == NodeUpdateTypeSignedPacket {
		s.markSigned(update.Core)

		return
	}
	s.Upsert(nodeFromCore(sanitizeNodeCoreUpdate(update).Core))
}

// markSigned changes a known node only, and only once: every signed packet
// brings such an update.
func (s *NodeStore) markSigned(core NodeCore) {
	s.mu.Lock()
	defer s.mu.Unlock()

	node, ok := s.nodes[core.NodeID]
	if !ok || core.HasXeddsaSigned == nil || !*core.HasXeddsaSigned ||
		(node.HasXeddsaSigned != nil && *node.HasXeddsaSigned) {
		return
	}
	node.HasXeddsaSigned = core.HasXeddsaSigned
	if core.UpdatedAt.After(node.UpdatedAt) {
		node.UpdatedAt = core.UpdatedAt
	}
	s.nodes[core.NodeID] = node
	s.notify()
}

func sanitizeNodeCoreUpdate(update NodeCoreUpdate) NodeCoreUpdate {
	// NODEINFO packet user payload does not provide authoritative favorite state;
	// keep local/store value until a NodeInfoSnapshot arrives.
	if update.Type == NodeUpdateTypeNodeInfoPacket {
		update.Core.IsFavorite = nil
	}

	return update
}

func (s *NodeStore) Upsert(node Node) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.nodes[node.NodeID]
	if ok {
		// Merge sparse updates without wiping cached metadata.
		if node.LongName == "" {
			node.LongName = existing.LongName
		}
		if node.ShortName == "" {
			node.ShortName = existing.ShortName
		}
		// Asked before the known key is filled in below.
		keyChanged := len(node.PublicKey) > 0 && len(existing.PublicKey) > 0 &&
			!bytes.Equal(node.PublicKey, existing.PublicKey)
		if len(node.PublicKey) == 0 {
			node.PublicKey = cloneNodePublicKey(existing.PublicKey)
		}
		if node.Channel == nil {
			node.Channel = existing.Channel
		}
		if node.Latitude == nil {
			node.Latitude = existing.Latitude
		}
		if node.Longitude == nil {
			node.Longitude = existing.Longitude
		}
		if node.Altitude == nil {
			node.Altitude = existing.Altitude
		}
		if node.PositionPrecisionBits == nil {
			node.PositionPrecisionBits = existing.PositionPrecisionBits
		}
		if node.BatteryLevel == nil {
			node.BatteryLevel = existing.BatteryLevel
		}
		if node.Voltage == nil {
			node.Voltage = existing.Voltage
		}
		if node.UptimeSeconds == nil {
			node.UptimeSeconds = existing.UptimeSeconds
		}
		if node.ChannelUtilization == nil {
			node.ChannelUtilization = existing.ChannelUtilization
		}
		if node.AirUtilTx == nil {
			node.AirUtilTx = existing.AirUtilTx
		}
		if node.Temperature == nil {
			node.Temperature = existing.Temperature
		}
		if node.Humidity == nil {
			node.Humidity = existing.Humidity
		}
		if node.Pressure == nil {
			node.Pressure = existing.Pressure
		}
		if node.SoilTemperature == nil {
			node.SoilTemperature = existing.SoilTemperature
		}
		if node.SoilMoisture == nil {
			node.SoilMoisture = existing.SoilMoisture
		}
		if node.AirQualityIndex == nil {
			node.AirQualityIndex = existing.AirQualityIndex
		}
		if node.GasResistance == nil {
			node.GasResistance = existing.GasResistance
		}
		if node.Lux == nil {
			node.Lux = existing.Lux
		}
		if node.UVLux == nil {
			node.UVLux = existing.UVLux
		}
		if node.Radiation == nil {
			node.Radiation = existing.Radiation
		}
		if node.PowerVoltage == nil {
			node.PowerVoltage = existing.PowerVoltage
		}
		if node.PowerCurrent == nil {
			node.PowerCurrent = existing.PowerCurrent
		}
		if node.BoardModel == "" {
			node.BoardModel = existing.BoardModel
		}
		if node.FirmwareVersion == "" {
			node.FirmwareVersion = existing.FirmwareVersion
		}
		if node.Role == "" {
			node.Role = existing.Role
		}
		if node.IsFavorite == nil {
			node.IsFavorite = existing.IsFavorite
		}
		if node.IsUnmessageable == nil {
			node.IsUnmessageable = existing.IsUnmessageable
		}
		// Once seen, a signature stays seen for as long as the key does: it
		// says nothing about another key.
		if node.HasXeddsaSigned == nil || !*node.HasXeddsaSigned {
			node.HasXeddsaSigned = existing.HasXeddsaSigned
			if keyChanged {
				node.HasXeddsaSigned = nil
			}
		}
		if node.RSSI == nil {
			node.RSSI = existing.RSSI
		}
		if node.SNR == nil {
			node.SNR = existing.SNR
		}
		if node.LastHeardAt.IsZero() || existing.LastHeardAt.After(node.LastHeardAt) {
			node.LastHeardAt = existing.LastHeardAt
		}
		// A new place without a time doesn't get the time of the previous one.
		moved := !sameCoordinate(existing.Latitude, node.Latitude) || !sameCoordinate(existing.Longitude, node.Longitude)
		switch {
		case node.PositionUpdatedAt.IsZero():
			if !moved {
				node.PositionUpdatedAt = existing.PositionUpdatedAt
			}
		case existing.PositionUpdatedAt.After(node.PositionUpdatedAt):
			node.PositionUpdatedAt = existing.PositionUpdatedAt
		}
		switch {
		case node.PositionObservedAt.IsZero():
			if !moved {
				node.PositionObservedAt = existing.PositionObservedAt
			}
		case existing.PositionObservedAt.After(node.PositionObservedAt):
			node.PositionObservedAt = existing.PositionObservedAt
		}
		if existing.UpdatedAt.After(node.UpdatedAt) {
			node.UpdatedAt = existing.UpdatedAt
		}
	}
	if node.UpdatedAt.IsZero() {
		node.UpdatedAt = time.Now()
	}
	s.nodes[node.NodeID] = node
	s.notify()
}

func sameCoordinate(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}

func cloneNodePublicKey(key []byte) []byte {
	if len(key) == 0 {
		return nil
	}

	out := make([]byte, len(key))
	copy(out, key)

	return out
}

func nodeFromPositionUpdate(update NodePositionUpdate) Node {
	node := nodeFromPosition(update.Position)
	if update.ReceivedLive {
		node.PositionObservedAt = update.Position.ObservedAt
	}

	return node
}

func nodeFromPosition(position NodePosition) Node {
	return Node{
		NodeID:                position.NodeID,
		Channel:               position.Channel,
		Latitude:              position.Latitude,
		Longitude:             position.Longitude,
		Altitude:              position.Altitude,
		PositionPrecisionBits: position.PositionPrecisionBits,
		PositionUpdatedAt:     position.PositionUpdatedAt,
		UpdatedAt:             position.UpdatedAt,
	}
}

func nodeFromTelemetry(telemetry NodeTelemetry) Node {
	return Node{
		NodeID:             telemetry.NodeID,
		Channel:            telemetry.Channel,
		BatteryLevel:       telemetry.BatteryLevel,
		Voltage:            telemetry.Voltage,
		UptimeSeconds:      telemetry.UptimeSeconds,
		ChannelUtilization: telemetry.ChannelUtilization,
		AirUtilTx:          telemetry.AirUtilTx,
		Temperature:        telemetry.Temperature,
		Humidity:           telemetry.Humidity,
		Pressure:           telemetry.Pressure,
		SoilTemperature:    telemetry.SoilTemperature,
		SoilMoisture:       telemetry.SoilMoisture,
		GasResistance:      telemetry.GasResistance,
		Lux:                telemetry.Lux,
		UVLux:              telemetry.UVLux,
		Radiation:          telemetry.Radiation,
		AirQualityIndex:    telemetry.AirQualityIndex,
		PowerVoltage:       telemetry.PowerVoltage,
		PowerCurrent:       telemetry.PowerCurrent,
		UpdatedAt:          telemetry.UpdatedAt,
	}
}

func (s *NodeStore) SnapshotSorted() []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Node, 0, len(s.nodes))
	for _, node := range s.nodes {
		out = append(out, node)
	}
	// Many nodes have no time of hearing; the ID keeps them in place.
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastHeardAt.Equal(out[j].LastHeardAt) {
			return out[i].LastHeardAt.After(out[j].LastHeardAt)
		}

		return out[i].NodeID < out[j].NodeID
	})

	return out
}

// Visit calls visit for every node, in no particular order. The store is locked
// for reading meanwhile, so visit must not call back into it.
func (s *NodeStore) Visit(visit func(Node)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, node := range s.nodes {
		visit(node)
	}
}

func (s *NodeStore) Get(nodeID string) (Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	node, ok := s.nodes[nodeID]

	return node, ok
}

func (s *NodeStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes = make(map[string]Node)
	s.notify()
}

func (s *NodeStore) notify() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

// publishChanges is the only consumer of the coalescing changes signal. The store
// never publishes from Upsert, Load, Reset or its own bus handler: the bus broker
// blocks while a subscriber buffer is full, so a handler that publishes could
// deadlock the whole bus during a burst. A signal raised before Start stays
// buffered and is published once this goroutine runs.
func (s *NodeStore) publishChanges(ctx context.Context, b bus.MessageBus) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.changes:
			if ctx.Err() != nil {
				return
			}
			b.Publish(bus.TopicNodeStoreChanged, NodeStoreChanged{})
		}
	}
}
