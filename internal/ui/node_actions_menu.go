package ui

import (
	"strings"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
)

// NodeAction identifies a node-level action.
type NodeAction string

const (
	NodeActionDirectMessage        NodeAction = "direct_message"
	NodeActionShare                NodeAction = "share"
	NodeActionFavorite             NodeAction = "favorite"
	NodeActionUnfavorite           NodeAction = "unfavorite"
	NodeActionTraceroute           NodeAction = "traceroute"
	NodeActionInfo                 NodeAction = "info"
	NodeActionShowOnMap            NodeAction = "show_on_map"
	NodeActionSettings             NodeAction = "settings"
	NodeActionTelemetryLog         NodeAction = "telemetry_log"
	NodeActionPositionLog          NodeAction = "position_log"
	NodeActionIdentityLog          NodeAction = "identity_log"
	NodeActionRequestUserInfo      NodeAction = "request_user_info"
	NodeActionRequestDeviceMetrics NodeAction = "request_device_metrics"
	NodeActionRequestPower         NodeAction = "request_power"
	NodeActionRequestEnvironment   NodeAction = "request_environment"
	NodeActionRequestAirQuality    NodeAction = "request_air_quality"
)

// NodeActionHandler handles selected node action menu item.
type NodeActionHandler func(nodeID string, action NodeAction)

// newNodeContextMenu builds the menu of a node. onMap leaves "Show on map" out
// where there is a map to show it on already, or none at all.
func newNodeContextMenu(node domain.Node, localID string, onMap bool, onAction NodeActionHandler) *fyne.Menu {
	menuTitle := strings.TrimSpace(nodeDetailedName(node))
	if menuTitle == "" {
		menuTitle = "Node"
	}

	locality := nodeLocalityOf(node.NodeID, localID)
	actions := []NodeAction{
		NodeActionDirectMessage, NodeActionShare, nodeFavoriteAction(node), NodeActionTraceroute, NodeActionInfo,
		NodeActionShowOnMap,
	}
	if locality == nodeLocal {
		actions = []NodeAction{NodeActionInfo, NodeActionShowOnMap, NodeActionSettings, NodeActionShare}
	}

	items := make([]*fyne.MenuItem, 0, len(actions))
	for _, action := range actions {
		if !nodeAllows(action, node, localID) || onMap && action == NodeActionShowOnMap {
			continue
		}
		items = append(items, fyne.NewMenuItem(nodeActionMenuLabel(action), func() {
			if onAction != nil {
				onAction(node.NodeID, action)
			}
		}))
	}

	return fyne.NewMenu(menuTitle, items...)
}

// showNodeContextMenu opens the menu of a stored node at a canvas position.
func showNodeContextMenu(
	window fyne.Window,
	dep RuntimeDependencies,
	nav nodeNavigation,
	nodeID string,
	position fyne.Position,
) {
	showNodeMenu(window, dep, nav, nodeID, position, nav.showOnMap == nil)
}

// showNodeMenu is showNodeContextMenu; see newNodeContextMenu for onMap.
func showNodeMenu(
	window fyne.Window,
	dep RuntimeDependencies,
	nav nodeNavigation,
	nodeID string,
	position fyne.Position,
	onMap bool,
) {
	if window == nil {
		return
	}
	node, ok := nodeActionRecord(dep, nodeID)
	if !ok {
		appLogger.Debug("node menu ignored: node is unknown", "node_id", nodeID)

		return
	}
	menu := newNodeContextMenu(node, currentLocalNodeID(dep), onMap, func(targetID string, action NodeAction) {
		dispatchNodeAction(window, dep, nav, targetID, action)
	})
	showPopupMenu(window.Canvas(), menu, chatAnchor{Position: position}, nil)
}

func nodeActionMenuLabel(action NodeAction) string {
	switch action {
	case NodeActionDirectMessage:
		return "Direct message"
	case NodeActionShare:
		return "Share"
	case NodeActionFavorite:
		return "Favorite"
	case NodeActionUnfavorite:
		return "Unfavorite"
	case NodeActionTraceroute:
		return "Traceroute"
	case NodeActionInfo:
		return "Node info"
	case NodeActionSettings:
		return "Node settings"
	case NodeActionShowOnMap:
		return "Show on map"
	default:
		return string(action)
	}
}

// nodeFavoriteAction is the favorite action which changes the node's state.
func nodeFavoriteAction(node domain.Node) NodeAction {
	if node.IsFavorite != nil && *node.IsFavorite {
		return NodeActionUnfavorite
	}

	return NodeActionFavorite
}
