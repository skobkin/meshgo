package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/landiscovery"
)

const (
	findLANNodeText     = "Find..."
	lanNodeScanDuration = 10 * time.Second
	noLANNetworkText    = "There is no network to search."
	lanScanFailedText   = "The search failed, see the log for details."
	noLANNodesText      = "No nodes found. Check that the node is on the same network and that " +
		"a firewall doesn't block its replies, or enter its address by hand."
)

// lanNodeList is what the dialog shows. The search updates it from its own
// goroutine.
type lanNodeList struct {
	mu    sync.Mutex
	found []landiscovery.Node
}

func (l *lanNodeList) add(node landiscovery.Node) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i := slices.IndexFunc(l.found, node.SameService); i >= 0 {
		l.found[i] = node

		return
	}
	l.found = append(l.found, node)
}

func (l *lanNodeList) merged() []landiscovery.Node {
	l.mu.Lock()
	defer l.mu.Unlock()

	return landiscovery.Merge(l.found)
}

// lanNodeDialog lets the user choose from nodes in the local network while it
// searches. Use it only on the UI thread.
type lanNodeDialog struct {
	scan     func(ctx context.Context, onNode func(landiscovery.Node)) error
	runAsync func(func())
	runOnUI  func(func())

	// found are the results of the latest search.
	found    *lanNodeList
	scanning bool
	visible  []landiscovery.Node
	// selected is the chosen row, if its address is valid.
	selected landiscovery.Node
	ctx      context.Context
	close    context.CancelFunc

	dialog    *dialog.CustomDialog
	content   *fyne.Container
	actions   *fyne.Container
	list      *widget.List
	status    *widget.Label
	scanAgain *widget.Button
	choose    *widget.Button
}

// showLANNodeDialog starts searching and calls onChoose if the user chooses a
// node.
func showLANNodeDialog(
	window fyne.Window,
	scan func(ctx context.Context, onNode func(landiscovery.Node)) error,
	runAsync, runOnUI func(func()),
	onChoose func(landiscovery.Node),
) *lanNodeDialog {
	d := &lanNodeDialog{scan: scan, runAsync: runAsync, runOnUI: runOnUI}
	d.ctx, d.close = context.WithCancel(context.Background()) //nolint:gosec // Called when the dialog closes.

	d.list = widget.NewList(
		func() int { return len(d.visible) },
		newBluetoothNodeRow,
		func(id widget.ListItemID, row fyne.CanvasObject) {
			if id >= 0 && id < len(d.visible) {
				updateLANNodeRow(row, d.visible[id])
			}
		},
	)
	d.list.OnSelected = func(id widget.ListItemID) {
		if id >= 0 && id < len(d.visible) {
			d.selected = d.visible[id]
			d.updateChoose()
		}
	}
	d.status = widget.NewLabel("")
	d.status.Wrapping = fyne.TextWrapWord
	d.scanAgain = widget.NewButton("Scan again", d.start)
	d.choose = widget.NewButton("Choose", func() {
		node, ok := d.selectedNode()
		if !ok || !canConnectTo(node) {
			return
		}
		d.dialog.Hide()
		onChoose(node)
	})
	d.choose.Importance = widget.HighImportance
	d.choose.Disable()

	d.actions = container.NewHBox(layout.NewSpacer(), d.scanAgain)
	d.content = container.NewBorder(d.status, d.actions, nil, nil, d.list)
	d.dialog = dialog.NewCustomWithoutButtons("Choose a node", d.content, window)
	d.dialog.SetButtons([]fyne.CanvasObject{widget.NewButton("Cancel", d.dialog.Hide), d.choose})
	d.dialog.SetOnClosed(d.close)
	d.dialog.Resize(fyne.NewSize(560, 420))
	d.start()
	d.dialog.Show()

	return d
}

// start searches until the time is over or the dialog is closed.
func (d *lanNodeDialog) start() {
	d.showResult(bluetoothNodeScanningStatus, false)
	// Nodes may have moved or gone since the previous search.
	found := &lanNodeList{}
	d.found, d.scanning = found, true
	ctx, cancel := context.WithTimeout(d.ctx, lanNodeScanDuration)
	d.runAsync(func() {
		defer cancel()
		scanDone := make(chan struct{})
		go func() {
			ticker := time.NewTicker(bluetoothNodeRefreshPeriod)
			defer ticker.Stop()
			for {
				select {
				case <-scanDone:
					return
				case <-ticker.C:
					d.runOnUI(d.refresh)
				}
			}
		}()
		err := d.scan(ctx, found.add)
		close(scanDone)
		d.runOnUI(func() { d.finish(err) })
	})
}

func (d *lanNodeDialog) finish(err error) {
	if d.ctx.Err() != nil {
		return
	}
	d.scanning = false
	d.refresh()
	text := ""
	switch {
	case err != nil && !errors.Is(err, context.Canceled):
		settingsLogger.Warn("network search failed", "error", err)
		text = lanScanFailedText
		if errors.Is(err, landiscovery.ErrNoNetwork) {
			text = noLANNetworkText
		}
	case len(d.visible) == 0:
		text = noLANNodesText
	}
	d.showResult(text, true)
}

// showResult also updates the layout, which Fyne doesn't do for changed children.
func (d *lanNodeDialog) showResult(text string, scanAgain bool) {
	d.status.SetText(text)
	setVisible(text != "", d.status)
	setVisible(scanAgain, d.scanAgain)
	d.actions.Refresh()
	d.content.Refresh()
}

// refresh shows the latest results. The selection stays with the node when the
// order changes. A running search which has found nothing yet leaves the
// previous results on the screen.
func (d *lanNodeDialog) refresh() {
	found := d.found.merged()
	if len(found) == 0 && d.scanning {
		return
	}
	previous := d.selectedIndex()
	d.visible = found
	d.list.Refresh()

	index := d.selectedIndex()
	if index < 0 {
		d.selected = landiscovery.Node{}
		d.list.UnselectAll()
	} else {
		// More may be known about the node by now.
		d.selected = d.visible[index]
		if index != previous {
			d.list.Select(index)
		}
	}
	d.updateChoose()
}

func (d *lanNodeDialog) updateChoose() {
	if node, ok := d.selectedNode(); ok && canConnectTo(node) {
		d.choose.Enable()

		return
	}
	d.choose.Disable()
}

func (d *lanNodeDialog) selectedNode() (landiscovery.Node, bool) {
	index := d.selectedIndex()
	if index < 0 {
		return landiscovery.Node{}, false
	}

	return d.visible[index], true
}

// selectedIndex finds the selected node by its ID, or by address while the ID or
// the port is still unknown. One ID may be listed with two ports.
func (d *lanNodeDialog) selectedIndex() int {
	selected := d.selected
	if !selected.Address.IsValid() {
		return -1
	}
	samePort := func(n landiscovery.Node) bool {
		return n.Port == selected.Port || n.Port == 0 || selected.Port == 0
	}
	if selected.ID != "" {
		if i := slices.IndexFunc(d.visible, func(n landiscovery.Node) bool {
			return n.ID == selected.ID && n.Port == selected.Port
		}); i >= 0 {
			return i
		}
		if i := slices.IndexFunc(d.visible, func(n landiscovery.Node) bool {
			return n.ID == selected.ID && samePort(n)
		}); i >= 0 {
			return i
		}
	}

	return slices.IndexFunc(d.visible, func(n landiscovery.Node) bool {
		return (selected.ID == "" || n.ID == "") && n.Address == selected.Address && samePort(n)
	})
}

// canConnectTo reports whether MeshGo can use the node's port. An unknown one is
// taken for the usual.
func canConnectTo(node landiscovery.Node) bool {
	return node.Port == 0 || node.Port == app.DefaultIPPort
}

func updateLANNodeRow(row fyne.CanvasObject, node landiscovery.Node) {
	name := node.ShortName
	if name == "" {
		name = "(unnamed)"
	}
	address := node.Address.String()
	if !canConnectTo(node) {
		address = fmt.Sprintf("%s, port %d: MeshGo connects only to %d", address, node.Port, app.DefaultIPPort)
	}
	setNodeRow(row, name, node.ID, address)
}
