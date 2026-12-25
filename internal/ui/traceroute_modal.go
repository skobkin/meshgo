package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	tracerouteDialogWidth  = 740
	tracerouteDialogHeight = 520

	tracerouteTitleText        = "Traceroute"
	tracerouteCopyText         = "Copy results"
	tracerouteCloseText        = "Close"
	tracerouteWaitingReplyText = "Waiting for a reply…"
	tracerouteNoRouteText      = "No route received"
)

// tracerouteTickInterval is how often the running time is redrawn. Tests shorten it.
var tracerouteTickInterval = time.Second

// tracerouteErrorExplanations explains the routing errors a user can act on.
var tracerouteErrorExplanations = map[string]string{
	"NO_ROUTE":            "Your node has no route to the destination",
	"MAX_RETRANSMIT":      "No acknowledgement after all retries",
	"NO_CHANNEL":          "No shared channel with this node, check the channel settings",
	"NO_RESPONSE":         "The node got the request but doesn't answer traceroutes",
	"DUTY_CYCLE_LIMIT":    "Duty cycle limit reached, your node can't send right now",
	"RATE_LIMIT_EXCEEDED": "Too many requests, wait a while before trying again",
}

func showTracerouteModal(
	window fyne.Window,
	messageBus bus.MessageBus,
	nodeStore *domain.NodeStore,
	localNodeID string,
	targetNode domain.Node,
	initial busmsg.TracerouteUpdate,
	openOverview func(node domain.Node, closeTrace func()),
) {
	if window == nil {
		return
	}

	var modal *widget.PopUp
	dialog := newTracerouteDialog(messageBus, nodeStore, localNodeID, targetNode, initial, time.Now, func() {
		modal.Hide()
	})
	dialog.openOverview = openOverview
	modal = widget.NewModalPopUp(dialog.frame, window.Canvas())
	modal.Resize(fyne.NewSize(tracerouteDialogWidth, tracerouteDialogHeight))
	modal.Show()
}

// tracerouteDialog is the state of one open Traceroute dialog. All its methods
// run on the UI thread.
type tracerouteDialog struct {
	nodeStore   *domain.NodeStore
	localNodeID string
	target      domain.Node
	now         func() time.Time
	onClose     func()
	// openOverview shows a node over this dialog; nil leaves the cards without
	// an action.
	openOverview func(node domain.Node, closeTrace func())

	update busmsg.TracerouteUpdate
	closed bool
	// centered is set once a diagram wider than its area was scrolled to the
	// middle; from then on the scroll position is the user's.
	centered bool
	// done ends the ticker goroutine, which closes tickerDone on its way out.
	done, tickerDone chan struct{}
	stopListeners    []func()

	frame   *tracerouteDialogFrame
	diagram *tracerouteDiagram
	scroll  *container.Scroll
	tracerouteDialogParts
}

// newTracerouteDialog subscribes to updates and builds the content, which is
// dialog.frame. onClose is called once, when the dialog closes.
func newTracerouteDialog(
	messageBus bus.MessageBus,
	nodeStore *domain.NodeStore,
	localNodeID string,
	targetNode domain.Node,
	initial busmsg.TracerouteUpdate,
	now func() time.Time,
	onClose func(),
) *tracerouteDialog {
	d := &tracerouteDialog{
		nodeStore:   nodeStore,
		localNodeID: localNodeID,
		target:      targetNode,
		now:         now,
		onClose:     onClose,
		update:      initial,
		done:        make(chan struct{}),
		tickerDone:  make(chan struct{}),
	}
	d.stopListeners = []func(){
		listenTracerouteUpdates(messageBus, initial.RequestID, d.applyUpdate),
		listenNodeStoreChanges(messageBus, d.refreshNodes),
	}

	d.diagram = newTracerouteDiagram(nodeStore, d.showNode, d.scrollToCard)
	d.scroll = container.NewScroll(d.diagram)
	d.tracerouteDialogParts = newTracerouteDialogParts(d.copyResults, d.close)
	d.frame = newTracerouteDialogFrame(d)
	d.showGraph()
	d.showState()

	schedule, interval := scheduleOnUI, tracerouteTickInterval
	go func() {
		defer close(d.tickerDone)
		d.runTicker(interval, schedule)
	}()

	return d
}

// runTicker schedules a tick at every interval until the dialog closes.
func (d *tracerouteDialog) runTicker(interval time.Duration, schedule func(func())) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-d.done:
			return
		case <-ticker.C:
			schedule(d.tick)
		}
	}
}

// tick advances the clock of a running trace and touches nothing else.
func (d *tracerouteDialog) tick() {
	if d.closed || isTracerouteFinished(d.update.Status) {
		return
	}
	d.elapsed.Text = tracerouteElapsedText(d.update, d.now())
	d.elapsed.Refresh()
}

// applyUpdate shows a newer state of the trace. A finished one is final.
func (d *tracerouteDialog) applyUpdate(update busmsg.TracerouteUpdate) {
	if d.closed || update.RequestID != d.update.RequestID || isTracerouteFinished(d.update.Status) {
		return
	}
	routesChanged := !sameTracerouteRoutes(d.update, update)
	d.update = update
	if routesChanged {
		d.showGraph()
	}
	d.showState()
}

func (d *tracerouteDialog) refreshNodes() {
	if d.closed {
		return
	}
	d.diagram.RefreshNodes()
	if d.targetName() != d.shownTarget {
		d.showState()
	}
}

func (d *tracerouteDialog) showNode(node domain.Node) {
	if d.openOverview != nil {
		d.openOverview(node, d.close)
	}
}

// showGraph rebuilds the diagram. The scroll position stays, as far as the new
// content allows.
func (d *tracerouteDialog) showGraph() {
	d.diagram.SetGraph(buildTracerouteGraph(d.update, d.localNodeID))
	d.scroll.Refresh()
}

// showState brings everything around the diagram up to date.
func (d *tracerouteDialog) showState() {
	finished := isTracerouteFinished(d.update.Status)
	hasRoute := len(d.update.ForwardRoute) > 0 || len(d.update.ReturnRoute) > 0

	d.shownTarget = d.targetName()
	d.status.Text = tracerouteStatusText(d.update.Status)
	d.elapsed.Text = tracerouteElapsedText(d.update, d.now())
	setTracerouteVisible(d.statusIcon, d.update.Status == busmsg.TracerouteStatusCompleted)

	if finished {
		d.spinner.Stop()
		d.copyButton.Enable()
	} else {
		d.spinner.Start()
		d.copyButton.Disable()
	}
	setTracerouteVisible(d.spinner, !finished)

	message := tracerouteErrorText(d.update.Error)
	d.errorLabel.SetText(message)
	setTracerouteVisible(d.errorScroll, message != "")

	for direction := range d.legend {
		route := d.update.ForwardRoute
		if tracerouteDirection(direction) == tracerouteReturn {
			route = d.update.ReturnRoute
		}
		d.legend[direction].show(tracerouteDirection(direction), route, hasRoute, finished)
	}

	setTracerouteVisible(d.scroll, hasRoute)
	setTracerouteVisible(d.messageTitle, !hasRoute)
	setTracerouteVisible(d.messageDetail, !hasRoute && !finished)
	d.messageTitle.Text = tracerouteWaitingReplyText
	if finished {
		d.messageTitle.Text = tracerouteNoRouteText
	}

	d.frame.Refresh()
}

func (d *tracerouteDialog) targetName() string {
	if d.nodeStore != nil {
		if node, ok := d.nodeStore.Get(d.target.NodeID); ok {
			return nodeDisplayName(node)
		}
	}

	return nodeDisplayName(d.target)
}

// centerDiagram shows the middle of a diagram that is wider than its area, the
// first time there is one. A diagram that fits has no position to keep.
func (d *tracerouteDialog) centerDiagram() {
	width := d.scroll.Size().Width
	overflow := d.diagram.MinSize().Width - width
	if d.centered || width <= 0 || overflow <= 0 {
		return
	}
	d.centered = true
	d.scroll.ScrollToOffset(fyne.NewPos(overflow/2, d.scroll.Offset.Y))
}

// scrollToCard scrolls as little as needed to show a card of the diagram.
func (d *tracerouteDialog) scrollToCard(position fyne.Position, size fyne.Size) {
	view := d.scroll.Size()
	d.scroll.ScrollToOffset(fyne.NewPos(
		scrollTracerouteAxis(d.scroll.Offset.X, position.X, size.Width, view.Width),
		scrollTracerouteAxis(d.scroll.Offset.Y, position.Y, size.Height, view.Height),
	))
}

func scrollTracerouteAxis(offset, start, length, view float32) float32 {
	// Keeps the card's border off the edge.
	margin := theme.Padding()

	return max(min(offset, start-margin), start+length+margin-view, 0)
}

func (d *tracerouteDialog) copyResults() {
	if err := copyTextToClipboard(formatTracerouteResults(d.update, d.nodeStore)); err != nil {
		appLogger.Warn("failed to copy traceroute results", "request_id", d.update.RequestID, "error", err)
	}
}

// close releases the timer, the subscriptions and the animation.
func (d *tracerouteDialog) close() {
	if d.closed {
		return
	}
	d.closed = true
	close(d.done)
	for _, stop := range d.stopListeners {
		stop()
	}
	d.spinner.Stop()
	if d.onClose != nil {
		d.onClose()
	}
}

func setTracerouteVisible(object fyne.CanvasObject, visible bool) {
	if visible {
		object.Show()
	} else {
		object.Hide()
	}
}

func sameTracerouteRoutes(a, b busmsg.TracerouteUpdate) bool {
	return slices.Equal(a.ForwardRoute, b.ForwardRoute) && slices.Equal(a.ForwardSNR, b.ForwardSNR) &&
		slices.Equal(a.ReturnRoute, b.ReturnRoute) && slices.Equal(a.ReturnSNR, b.ReturnSNR)
}

func isTracerouteFinished(status busmsg.TracerouteStatus) bool {
	return status == busmsg.TracerouteStatusCompleted ||
		status == busmsg.TracerouteStatusFailed ||
		status == busmsg.TracerouteStatusTimedOut
}

func tracerouteStatusText(status busmsg.TracerouteStatus) string {
	switch status {
	case busmsg.TracerouteStatusCompleted:
		return "Complete"
	case busmsg.TracerouteStatusFailed:
		return "Failed"
	case busmsg.TracerouteStatusTimedOut:
		return "Timed out"
	default:
		return "Waiting"
	}
}

// tracerouteElapsedText shows the time against the timeout while running, and the
// final duration afterwards.
func tracerouteElapsedText(update busmsg.TracerouteUpdate, now time.Time) string {
	if isTracerouteFinished(update.Status) {
		return fmt.Sprintf("%.1f s", max(update.UpdatedAt.Sub(update.StartedAt), 0).Seconds())
	}
	elapsed := min(max(now.Sub(update.StartedAt), 0), app.DefaultTracerouteRequestTimeout)

	return fmt.Sprintf("%d / %d s", int(elapsed.Seconds()), int(app.DefaultTracerouteRequestTimeout.Seconds()))
}

// tracerouteErrorText is empty when there is nothing to add to the status.
func tracerouteErrorText(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == app.TracerouteTimeoutMessage {
		return ""
	}
	if explanation, ok := tracerouteErrorExplanations[reason]; ok {
		return fmt.Sprintf("%s (%s)", explanation, reason)
	}

	return reason
}
