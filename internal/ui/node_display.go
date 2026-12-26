package ui

import (
	"fmt"
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

func resolveNodeDisplayName(store *domain.NodeStore) func(string) string {
	if store == nil {
		return nil
	}

	return func(nodeID string) string {
		return domain.NodeDisplayNameByID(store, nodeID)
	}
}

// relayNamesResolver returns the names of several relay nodes, keyed by the values
// passed in. A relay is named only if exactly one node ID ends in its last byte;
// the others are absent from the result.
type relayNamesResolver func(relayNodes []uint32) map[uint32]string

func resolveRelayNodeDisplayNames(store *domain.NodeStore) relayNamesResolver {
	if store == nil {
		return nil
	}

	return func(relayNodes []uint32) map[uint32]string {
		var wanted [256]bool
		for _, relayNode := range relayNodes {
			wanted[relayNode&0xff] = true
		}
		// Zero means the relay is unknown.
		wanted[0] = false

		var (
			matches [256]int
			matched [256]string
		)
		store.Visit(func(node domain.Node) {
			nodeByte, ok := domain.NodeIDLastByte(node.NodeID)
			if !ok || !wanted[nodeByte] {
				return
			}
			matches[nodeByte]++
			matched[nodeByte] = domain.NodeDisplayName(node)
		})

		names := make(map[uint32]string, len(relayNodes))
		for _, relayNode := range relayNodes {
			if relayByte := relayNode & 0xff; matches[relayByte] == 1 {
				names[relayNode] = strings.TrimSpace(matched[relayByte])
			}
		}

		return names
	}
}

// relayHexNames are made once: every message of a chat asks.
var relayHexNames = func() (names [256]string) {
	for i := range names {
		names[i] = fmt.Sprintf("0x%02x", i)
	}

	return names
}()

// relayHex names a relay by its byte alone.
func relayHex(relayByte uint32) string { return relayHexNames[relayByte&0xff] }

func resolveRelayNodeDisplay(
	meta messageMeta,
	hasMeta bool,
	nodeNameByID func(string) string,
	relayNodeNameByLastByte func(uint32) string,
) string {
	if !hasMeta || meta.RelayNode == nil {
		return ""
	}

	relayByte := *meta.RelayNode & 0xff
	if relayByte == 0 {
		return ""
	}
	if from := resolveRelayDisplayFromNodeID(relayByte, meta.From, nodeNameByID); from != "" {
		return from
	}
	if to := resolveRelayDisplayFromNodeID(relayByte, meta.To, nodeNameByID); to != "" {
		return to
	}
	if relayNodeNameByLastByte != nil {
		if relay := strings.TrimSpace(relayNodeNameByLastByte(relayByte)); relay != "" {
			return relay
		}
	}

	return relayHex(relayByte)
}

func resolveRelayDisplayFromNodeID(relayByte uint32, nodeID string, nodeNameByID func(string) string) string {
	nodeID = domain.NormalizeNodeID(nodeID)
	if nodeID == "" {
		return ""
	}
	lastByte, ok := domain.NodeIDLastByte(nodeID)
	if !ok || lastByte != relayByte {
		return ""
	}

	return displaySender(nodeID, nodeNameByID)
}
