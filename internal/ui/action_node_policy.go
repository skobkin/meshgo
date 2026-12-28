package ui

import (
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

// nodeLocality says how a node relates to the one the app is connected to.
type nodeLocality int

const (
	nodeRemote nodeLocality = iota
	nodeLocal
	// nodeLocalityUnknown means that the local node ID isn't known yet.
	nodeLocalityUnknown
)

func nodeLocalityOf(nodeID, localID string) nodeLocality {
	switch {
	case strings.TrimSpace(localID) == "":
		return nodeLocalityUnknown
	case strings.TrimSpace(nodeID) == strings.TrimSpace(localID):
		return nodeLocal
	default:
		return nodeRemote
	}
}

// nodeActionAllowed reports whether an action makes sense for a stored node.
// A node without a record has no actions at all.
func nodeActionAllowed(action NodeAction, locality nodeLocality) bool {
	switch action {
	case NodeActionInfo, NodeActionShare,
		NodeActionTelemetryLog, NodeActionPositionLog, NodeActionIdentityLog:
		return true
	case NodeActionDirectMessage, NodeActionTraceroute, NodeActionFavorite, NodeActionUnfavorite,
		NodeActionRequestDeviceMetrics, NodeActionRequestPower,
		NodeActionRequestEnvironment, NodeActionRequestAirQuality:
		return locality != nodeLocal
	case NodeActionRequestUserInfo:
		// The request carries our own identity.
		return locality == nodeRemote
	case NodeActionSettings:
		return locality == nodeLocal
	default:
		return false
	}
}

// nodeAllows is nodeActionAllowed for a node's record, which the place on the
// map also depends on.
func nodeAllows(action NodeAction, node domain.Node, localID string) bool {
	if action == NodeActionShowOnMap {
		_, ok := nodeCoordinate(node)

		return ok
	}

	return nodeActionAllowed(action, nodeLocalityOf(node.NodeID, localID))
}

// currentLocalNodeID is the ID of the connected node, empty while unknown. It
// changes when the app connects to another radio, so don't keep it.
func currentLocalNodeID(dep RuntimeDependencies) string {
	return localNodeSnapshot(dep).ID
}

func nodeActionRecord(dep RuntimeDependencies, nodeID string) (domain.Node, bool) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" || dep.Data.NodeStore == nil {
		return domain.Node{}, false
	}

	return dep.Data.NodeStore.Get(nodeID)
}

// nodeActionTarget returns the node's current record if the action is allowed
// for it now.
func nodeActionTarget(dep RuntimeDependencies, nodeID string, action NodeAction) (domain.Node, bool) {
	node, ok := nodeActionRecord(dep, nodeID)
	if !ok || !nodeAllows(action, node, currentLocalNodeID(dep)) {
		return domain.Node{}, false
	}

	return node, true
}

// nodeNavActionAvailable also leaves out "Show on map" where nav can't do it.
func nodeNavActionAvailable(dep RuntimeDependencies, nav nodeNavigation, nodeID string, action NodeAction) bool {
	if action == NodeActionShowOnMap && nav.showOnMap == nil {
		return false
	}

	return nodeActionAvailable(dep, nodeID, action)
}

// nodeActionAvailable is nodeActionTarget for enabling and hiding controls.
func nodeActionAvailable(dep RuntimeDependencies, nodeID string, action NodeAction) bool {
	_, ok := nodeActionTarget(dep, nodeID, action)

	return ok
}
