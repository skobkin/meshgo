package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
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
// Which node is connected is decided by the radio service, see
// radio.Service.NodeIdentity. Another node may connect during a save, so a page
// takes its snapshot before one.
type NodeCapabilitiesTracker struct {
	changes chan struct{}

	mu       sync.RWMutex
	current  NodeCapabilities
	nodeNum  uint32
	identity uint64
	// formerNums are the numbers which this node had before.
	formerNums []uint32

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
	if frame.LocalNode == nil && frame.DeviceMetadata == nil && frame.RegionPresets == nil &&
		frame.LocalUser == nil && frame.AdminMessage == nil && frame.ConfigCompleteID == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if frame.LocalNode != nil {
		t.handleLocalNode(*frame.LocalNode)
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

// handleLocalNode drops what was known of another node. A node tells who it is at
// the start of each download, but also when it only gets a new number.
func (t *NodeCapabilitiesTracker) handleLocalNode(node busmsg.LocalNodeInfo) {
	if node.Identity != t.identity {
		t.formerNums = nil
		t.replace(NodeCapabilitiesSource{})
	} else if node.NodeNum != t.nodeNum && !slices.Contains(t.formerNums, t.nodeNum) {
		t.formerNums = append(t.formerNums, t.nodeNum)
	}
	t.nodeNum, t.identity = node.NodeNum, node.Identity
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
