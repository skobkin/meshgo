package domain

import (
	"fmt"
	"strings"
)

func NodeDisplayName(node Node) string {
	if value := strings.TrimSpace(node.LongName); value != "" {
		return value
	}
	if value := strings.TrimSpace(node.ShortName); value != "" {
		return value
	}

	return strings.TrimSpace(node.NodeID)
}

// NodeTaggedName is the name with the short one as a tag in front, such as
// "[ABCD] Alpha", for places with room to tell nodes apart.
func NodeTaggedName(node Node) string {
	short := strings.TrimSpace(node.ShortName)
	long := strings.TrimSpace(node.LongName)
	switch {
	case short != "" && long != "":
		return fmt.Sprintf("[%s] %s", short, long)
	case short != "":
		return fmt.Sprintf("[%s]", short)
	default:
		return NodeDisplayName(node)
	}
}

func NodeDisplayNameByID(store *NodeStore, nodeID string) string {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return ""
	}
	if store == nil {
		return nodeID
	}
	node, ok := store.Get(nodeID)
	if !ok {
		return nodeID
	}
	if display := strings.TrimSpace(NodeDisplayName(node)); display != "" {
		return display
	}

	return nodeID
}
