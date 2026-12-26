package ui

import (
	"maps"
	"slices"

	"github.com/skobkin/meshgo/internal/domain"
)

// chatNodeNames remembers the node names the chats tab has asked for, so that a
// node store change redraws the tab only when one of them differs. It holds one
// entry per node ID or relay byte that the chats refer to. Use it from the UI
// thread only.
type chatNodeNames struct {
	resolveID     func(string) string
	resolveRelays relayNamesResolver
	localNodeID   func() string

	byID    map[string]string
	byRelay map[uint32]string
	localID string
	// stale records that a label was given a name other than the remembered one.
	// The name may change back before changed() compares them.
	stale bool
}

func newChatNodeNames(
	resolveID func(string) string,
	resolveRelays relayNamesResolver,
	localNodeID func() string,
) *chatNodeNames {
	names := &chatNodeNames{
		resolveID:     resolveID,
		resolveRelays: resolveRelays,
		localNodeID:   localNodeID,
		byID:          make(map[string]string),
		byRelay:       make(map[uint32]string),
	}
	names.localID = names.currentLocalID()

	return names
}

func (n *chatNodeNames) nameByID(nodeID string) string {
	if n.resolveID == nil {
		return ""
	}
	name := n.resolveID(nodeID)
	// Only changed() replaces an entry: other labels may still show the old name.
	if shown, ok := n.byID[nodeID]; !ok {
		n.byID[nodeID] = name
	} else if shown != name {
		n.stale = true
	}

	return name
}

func (n *chatNodeNames) relayNames(relayBytes []uint32) map[uint32]string {
	if n.resolveRelays == nil {
		return nil
	}
	names := n.resolveRelays(relayBytes)
	for _, relayByte := range relayBytes {
		if shown, ok := n.byRelay[relayByte]; !ok {
			n.byRelay[relayByte] = names[relayByte]
		} else if shown != names[relayByte] {
			n.stale = true
		}
	}

	return names
}

// changed reports whether any remembered name, or the local node ID that tells
// which reactions are ours, differs now or a label was given a differing name since the
// last call. It remembers the current values.
func (n *chatNodeNames) changed() bool {
	changed := n.stale
	n.stale = false
	for nodeID, shown := range n.byID {
		if name := n.resolveID(nodeID); name != shown {
			n.byID[nodeID] = name
			changed = true
		}
	}
	if len(n.byRelay) > 0 {
		// One call for all of them: each call reads every node.
		names := n.resolveRelays(slices.Collect(maps.Keys(n.byRelay)))
		for relayByte, shown := range n.byRelay {
			if name := names[relayByte]; name != shown {
				n.byRelay[relayByte] = name
				changed = true
			}
		}
	}
	if localID := n.currentLocalID(); localID != n.localID {
		n.localID = localID
		changed = true
	}

	return changed
}

func (n *chatNodeNames) currentLocalID() string {
	if n.localNodeID == nil {
		return ""
	}

	return domain.NormalizeNodeID(n.localNodeID())
}
