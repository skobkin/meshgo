package ui

import (
	"slices"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/radio"
)

// nodeNavigation is how a node's dialogs lead to the rest of the app. It is a
// value: each dialog passes on an extended copy to what it opens.
type nodeNavigation struct {
	switchToChats    func()
	openDMChat       func(chatKey string)
	openNodeSettings func()
	// showOnMap shows the node on the Map tab; nil if there is none.
	showOnMap func(nodeID string)

	// closers close the open node dialogs, the bottom one first.
	closers []func()
	// overTrace is set over a trace; closers[traceAt] is the one of that trace.
	overTrace bool
	traceAt   int
}

// withDialog adds a dialog on top. closeDialog must be safe to call twice.
func (n nodeNavigation) withDialog(closeDialog func()) nodeNavigation {
	n.closers = append(slices.Clip(n.closers), closeDialog)

	return n
}

// withTrace is withDialog for a trace, which a new trace replaces.
func (n nodeNavigation) withTrace(closeTrace func()) nodeNavigation {
	n.overTrace, n.traceAt = true, len(n.closers)

	return n.withDialog(closeTrace)
}

// leaveDialogs closes every node dialog. Fyne drops an overlay together with
// all above it without their cleanup, so each one is closed from the top down.
func (n nodeNavigation) leaveDialogs() {
	for _, closeDialog := range slices.Backward(n.closers) {
		closeDialog()
	}
}

// forNewTrace returns the navigation for a trace started from here, and what to
// call once it is accepted. That closes the trace we are over, if any, along
// with what is above it.
func (n nodeNavigation) forNewTrace() (nodeNavigation, func()) {
	if !n.overTrace {
		return n, nil
	}
	replaced := nodeNavigation{closers: n.closers[n.traceAt:]}
	n.closers = n.closers[:n.traceAt]
	n.overTrace, n.traceAt = false, 0

	return n, replaced.leaveDialogs
}

// dispatchNodeAction runs an action on the node as it is now. Menus and dialogs
// can outlive the record or the connection they were built for, so both are
// checked again here. A nil window means the app's current one.
func dispatchNodeAction(
	window fyne.Window,
	dep RuntimeDependencies,
	nav nodeNavigation,
	nodeID string,
	action NodeAction,
) {
	node, ok := nodeActionTarget(dep, nodeID, action)
	if !ok {
		appLogger.Debug("node action ignored: not available", "action", action, "node_id", nodeID)

		return
	}
	if window == nil {
		window = currentRuntimeWindow(dep)
	}

	switch action {
	case NodeActionDirectMessage:
		// Closed before the switch: under a dialog the tab being left can't take
		// the focus off its buttons.
		handleNodeDirectMessageAction(dep, func() {
			nav.leaveDialogs()
			if nav.switchToChats != nil {
				nav.switchToChats()
			}
		}, nav.openDMChat, node)
	case NodeActionShare:
		handleNodeShareContactAction(window, dep, node)
	case NodeActionFavorite, NodeActionUnfavorite:
		handleNodeFavoriteAction(window, dep, node, action == NodeActionFavorite)
	case NodeActionTraceroute:
		below, onStarted := nav.forNewTrace()
		handleNodeTracerouteAction(window, dep, node, below, onStarted)
	case NodeActionInfo:
		showNodeOverviewModal(window, dep, node.NodeID, nav, nil)
	case NodeActionSettings:
		if nav.openNodeSettings == nil {
			appLogger.Warn("node settings action ignored: no way to open them", "node_id", node.NodeID)

			return
		}
		// Closed first: opening the settings drops the focus, which with an
		// overlay up would only reach the overlay.
		nav.leaveDialogs()
		nav.openNodeSettings()
	case NodeActionShowOnMap:
		if nav.showOnMap == nil {
			appLogger.Warn("show on map ignored: there is no map", "node_id", node.NodeID)

			return
		}
		// Closed first, or the dialogs would cover the map.
		nav.leaveDialogs()
		nav.showOnMap(node.NodeID)
	case NodeActionTelemetryLog:
		handleNodeTelemetryLogAction(window, dep, node)
	case NodeActionPositionLog:
		handleNodePositionLogAction(window, dep, node)
	case NodeActionIdentityLog:
		handleNodeIdentityLogAction(window, dep, node)
	case NodeActionRequestUserInfo:
		handleNodeRequestUserInfoAction(dep, node)
	case NodeActionRequestDeviceMetrics:
		handleNodeRequestTelemetryAction(dep, node, radio.TelemetryRequestDevice)
	case NodeActionRequestPower:
		handleNodeRequestTelemetryAction(dep, node, radio.TelemetryRequestPower)
	case NodeActionRequestEnvironment:
		handleNodeRequestTelemetryAction(dep, node, radio.TelemetryRequestEnvironment)
	case NodeActionRequestAirQuality:
		handleNodeRequestTelemetryAction(dep, node, radio.TelemetryRequestAirQuality)
	}
}
