package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
)

var tracerouteShowErrorDialog = dialog.ShowError
var tracerouteShowModal = showTracerouteModal

// handleNodeTracerouteAction starts a trace and shows its dialog. onStarted may
// be nil; it runs once the request is accepted, before the dialog shows.
func handleNodeTracerouteAction(
	window fyne.Window,
	dep RuntimeDependencies,
	node domain.Node,
	nav nodeNavigation,
	onStarted func(),
) {
	if window == nil {
		return
	}
	if dep.Actions.Traceroute == nil {
		tracerouteShowErrorDialog(fmt.Errorf("traceroute is unavailable: radio service is not configured"), window)

		return
	}

	initial, err := dep.Actions.Traceroute.StartTraceroute(context.Background(), app.TracerouteTarget{
		NodeID:      node.NodeID,
		LocalNodeID: currentLocalNodeID(dep),
	})
	if err != nil {
		var cooldownErr *app.TracerouteCooldownError
		if errors.As(err, &cooldownErr) {
			remaining := cooldownErr.Remaining.Round(time.Second)
			if remaining < time.Second {
				remaining = time.Second
			}
			tracerouteShowErrorDialog(fmt.Errorf("traceroute is locked, try again in %s", remaining), window)

			return
		}
		tracerouteShowErrorDialog(err, window)

		return
	}

	if onStarted != nil {
		onStarted()
	}

	// The dialog gets this as a callback: naming the overview there would make
	// tracerouteShowModal part of its own initialization.
	overviewOpen := false
	openOverview := func(target domain.Node, closeTrace func()) {
		// A second activation must not stack another overview.
		if overviewOpen {
			return
		}
		overviewOpen = true
		showNodeOverviewModal(window, dep, target.NodeID, nav.withTrace(closeTrace), func() { overviewOpen = false })
	}
	tracerouteShowModal(
		window, dep.Data.Bus, dep.Data.NodeStore, currentLocalNodeID(dep), node, initial, openOverview,
	)
}
