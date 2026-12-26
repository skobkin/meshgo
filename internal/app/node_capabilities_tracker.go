package app

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// NodeCapabilitiesChanged tells that the tracker has a new NodeCapabilities. It
// carries no value, because events may be merged or arrive late.
type NodeCapabilitiesChanged struct{}

// NodeCapabilitiesTracker follows what the connected node tells about itself.
//
// Everything is kept across reconnects, so that pages don't flicker, and dropped
// when another node connects. A download replaces what it brings, and drops at
// its end the metadata and the preset map which it didn't bring: firmware may
// have been changed in between.
//
// A node which changes its number is only recognised by its device_id. Without
// one, what was known is dropped, so a page takes its snapshot before a save.
type NodeCapabilitiesTracker struct {
	changes chan struct{}

	mu       sync.RWMutex
	current  NodeCapabilities
	nodeNum  uint32
	deviceID []byte
	// formerNums are the numbers which this device had before.
	formerNums []uint32
	// identity counts the nodes which have been connected one after another.
	identity uint64

	downloading  bool
	seenMetadata bool
	seenPresets  bool
}

func NewNodeCapabilitiesTracker() *NodeCapabilitiesTracker {
	return &NodeCapabilitiesTracker{changes: make(chan struct{}, 1)}
}

// Current returns what is known now. bus.TopicNodeCapabilities tells when to read
// it again. A nil tracker knows nothing.
func (t *NodeCapabilitiesTracker) Current() NodeCapabilities {
	if t == nil {
		return NodeCapabilities{}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.current
}

// NodeIdentity changes when another node is connected, but not on a reconnect or
// a new number of the same one. A node without a device_id is only known to be
// the same if the number stays, or changes on a live connection.
// bus.TopicNodeCapabilities tells when to read it again.
func (t *NodeCapabilitiesTracker) NodeIdentity() uint64 {
	if t == nil {
		return 0
	}
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.identity
}

// Start follows the frames on the bus. It has subscribed when it returns.
func (t *NodeCapabilitiesTracker) Start(ctx context.Context, messageBus bus.MessageBus) {
	// One topic, so that the data of a node can't overtake its MyInfo.
	sub := messageBus.Subscribe(bus.TopicRadioFrom)
	// Publishing from the handler below could deadlock the bus, see NodeStore.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.changes:
				if ctx.Err() != nil {
					return
				}
				messageBus.Publish(bus.TopicNodeCapabilities, NodeCapabilitiesChanged{})
			}
		}
	}()
	go func() {
		defer messageBus.Unsubscribe(sub, bus.TopicRadioFrom)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				if frame, ok := raw.(radio.DecodedFrame); ok {
					t.handleFrame(frame)
				}
			}
		}
	}()
}

// RecordOwner takes over the license flag of a saved owner. nodeID is the node
// which was saved; a number which it had before counts too.
func (t *NodeCapabilitiesTracker) RecordOwner(nodeID string, licensed bool) {
	t.record(nodeID, func(source *NodeCapabilitiesSource) { source.Licensed = &licensed })
}

// RecordDeviceRole is RecordOwner for a saved device role.
func (t *NodeCapabilitiesTracker) RecordDeviceRole(nodeID string, role generated.Config_DeviceConfig_Role) {
	t.record(nodeID, func(source *NodeCapabilitiesSource) { source.Role = &role })
}

// record is safe on a nil tracker, for services which are used without one.
func (t *NodeCapabilitiesTracker) record(nodeID string, change func(source *NodeCapabilitiesSource)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	nodeID = strings.TrimSpace(nodeID)
	named := func(num uint32) bool { return num != 0 && fmt.Sprintf("!%08x", num) == nodeID }
	if !named(t.nodeNum) && !slices.ContainsFunc(t.formerNums, named) {
		return
	}
	source := t.current.source
	change(&source)
	t.replace(source)
}

func (t *NodeCapabilitiesTracker) handleFrame(frame radio.DecodedFrame) {
	// Most frames are mesh packets, which tell nothing about the node.
	if frame.MyInfo == nil && frame.DeviceMetadata == nil && frame.RegionPresets == nil &&
		frame.LocalUser == nil && frame.AdminMessage == nil && frame.ConfigCompleteID == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if frame.MyInfo != nil {
		var previousNum uint32
		if frame.LocalNode != nil {
			previousNum = frame.LocalNode.PreviousNum
		}
		t.handleMyInfo(*frame.MyInfo, previousNum)
	}
	source := t.current.source
	if frame.DeviceMetadata != nil {
		t.seenMetadata = true
		source.Metadata = frame.DeviceMetadata
		// Blank metadata says nothing about the role either.
		if frame.DeviceMetadata.GetFirmwareVersion() != "" {
			role := frame.DeviceMetadata.GetRole()
			source.Role = &role
		}
	}
	if frame.RegionPresets != nil {
		t.seenPresets = true
		source.RegionPresets = frame.RegionPresets
	}
	if frame.LocalUser != nil {
		licensed, role := frame.LocalUser.GetIsLicensed(), frame.LocalUser.GetRole()
		source.Licensed, source.Role = &licensed, &role
	}
	if admin := frame.AdminMessage; admin != nil && admin.From == t.nodeNum && admin.From != 0 {
		if owner := admin.Message.GetGetOwnerResponse(); owner != nil {
			licensed := owner.GetIsLicensed()
			source.Licensed = &licensed
		}
		if device := admin.Message.GetGetConfigResponse().GetDevice(); device != nil {
			role := device.GetRole()
			source.Role = &role
		}
	}
	if frame.ConfigCompleteID != 0 && t.downloading {
		t.downloading = false
		if !t.seenMetadata {
			source.Metadata = nil
		}
		if !t.seenPresets {
			source.RegionPresets = nil
		}
	}
	t.replace(source)
}

// handleMyInfo starts a download, or announces a new number outside one.
func (t *NodeCapabilitiesTracker) handleMyInfo(info radio.MyInfo, previousNum uint32) {
	sameDevice := info.NodeNum == t.nodeNum
	if len(t.deviceID) > 0 && len(info.DeviceID) > 0 {
		sameDevice = bytes.Equal(t.deviceID, info.DeviceID)
	}
	renumbered := previousNum != 0 && previousNum == t.nodeNum
	bothIdentified := len(t.deviceID) > 0 && len(info.DeviceID) > 0
	if !sameDevice && t.nodeNum != 0 && (bothIdentified || !renumbered) {
		t.identity++
		t.announce()
	}
	if !sameDevice {
		t.formerNums, t.deviceID = nil, nil
		t.replace(NodeCapabilitiesSource{})
	} else if info.NodeNum != t.nodeNum && !slices.Contains(t.formerNums, t.nodeNum) {
		t.formerNums = append(t.formerNums, t.nodeNum)
	}
	t.nodeNum = info.NodeNum
	if len(info.DeviceID) > 0 {
		t.deviceID = bytes.Clone(info.DeviceID)
	}
	t.downloading, t.seenMetadata, t.seenPresets = true, false, false
}

// replace takes over source and announces it if it differs. The lock is held.
func (t *NodeCapabilitiesTracker) replace(source NodeCapabilitiesSource) {
	next := NewNodeCapabilities(source)
	if equalCapabilities(t.current.source, next.source) {
		return
	}
	t.current = next
	t.announce()
}

func (t *NodeCapabilitiesTracker) announce() {
	select {
	case t.changes <- struct{}{}:
	default:
	}
}

func equalCapabilities(a, b NodeCapabilitiesSource) bool {
	return proto.Equal(a.Metadata, b.Metadata) &&
		proto.Equal(a.RegionPresets, b.RegionPresets) &&
		equalPointed(a.Licensed, b.Licensed) &&
		equalPointed(a.Role, b.Role)
}

func equalPointed[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}
