package ui

import (
	"net/url"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

const (
	overviewDialogWidth  = 760
	overviewDialogHeight = 560
	// The dialog's minimum, kept small so that a small window doesn't squeeze it
	// out of shape.
	overviewDialogMinWidth  = 480
	overviewDialogMinHeight = 320
)

// showNodeOverviewModal shows a node in a dialog on top of nav's ones. onClose
// may be nil; it runs once, however the dialog is closed.
func showNodeOverviewModal(
	window fyne.Window,
	dep RuntimeDependencies,
	nodeID string,
	nav nodeNavigation,
	onClose func(),
) {
	if window == nil {
		return
	}
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return
	}

	var modal *widget.PopUp
	var stop, removeEscape func()
	closed := false
	closeOverview := func() {
		if closed {
			return
		}
		closed = true
		stop()
		modal.Hide()
		removeEscape()
		if onClose != nil {
			onClose()
		}
	}
	nav = nav.withDialog(closeOverview)

	content, stopFn := newNodeOverviewContent(nodeOverviewOptions{
		NodeStore:   dep.Data.NodeStore,
		Bus:         dep.Data.Bus,
		NodeID:      func() string { return nodeID },
		LocalNodeID: func() string { return currentLocalNodeID(dep) },
		Allowed: func(id string, action NodeAction) bool {
			return nodeNavActionAvailable(dep, nav, id, action)
		},
		Dispatch: func(id string, action NodeAction) {
			dispatchNodeAction(window, dep, nav, id, action)
		},
		PositionMapURL: func(target domain.Node) *url.URL { return overviewNodePositionURL(dep, target) },
		OnClose:        closeOverview,
	})
	stop = stopFn
	modal = widget.NewModalPopUp(content, window.Canvas())
	modal.Resize(fyne.NewSize(overviewDialogWidth, overviewDialogHeight))
	if view, ok := content.(*nodeOverview); ok {
		view.clickGuard.start()
	}
	modal.Show()
	removeEscape = addOverviewEscape(window.Canvas(), window.Canvas().Overlays().Top(), closeOverview)
}
