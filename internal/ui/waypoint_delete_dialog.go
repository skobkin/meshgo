package ui

import (
	"context"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

// waypointDeleteDialog asks how a waypoint is to be deleted.
type waypointDeleteDialog struct {
	ui *waypointUI
	id uint32

	text, status        *widget.Label
	everyone, here      *widget.Button
	cancel              *widget.Button
	dialog              *dialog.CustomDialog
	state               waypointSendState
	stopWatching        func()
	editable, forRemote bool
}

// showWaypointDeleteDialog returns nil for a waypoint which is gone.
func showWaypointDeleteDialog(u *waypointUI, id uint32) *waypointDeleteDialog {
	waypoint, ok := u.source.Get(id)
	if !ok {
		return nil
	}
	d := &waypointDeleteDialog{ui: u, id: id}
	d.text = widget.NewLabel("")
	d.text.Wrapping = fyne.TextWrapWord
	d.status = widget.NewLabel("")
	d.status.Wrapping = fyne.TextWrapWord

	d.everyone = widget.NewButton("For everyone", func() { d.delete(true) })
	d.everyone.Importance = widget.DangerImportance
	d.here = widget.NewButton("Only here", func() { d.delete(false) })
	d.dialog = dialog.NewCustomWithoutButtons("Delete waypoint", container.NewVBox(d.text, d.status), u.window)
	d.cancel = widget.NewButton("Cancel", d.dialog.Hide)
	d.ask(waypoint)
	d.stopWatching = u.watch(d.update)
	d.dialog.SetOnClosed(func() {
		d.state.close()
		d.stopWatching()
	})
	d.fit()
	d.update()
	d.dialog.Show()
	// The wrapped text knows its height only once it has the width.
	d.fit()

	return d
}

// ask puts the question which the lock of the waypoint leaves.
func (d *waypointDeleteDialog) ask(waypoint domain.Waypoint) {
	d.editable = waypoint.EditableBy(d.ui.localID())
	explain := "\"For everyone\" asks all nodes on the channel to remove it; " +
		"\"Only here\" hides it in MeshGo until somebody sends it again."
	buttons := []fyne.CanvasObject{d.cancel, d.here, d.everyone}
	if !d.editable {
		explain = "Only " + d.ui.name(waypoint.LockedTo) + " can change it, so it can only be deleted here. " +
			"It comes back if somebody sends it again."
		buttons = buttons[:2]
	}
	d.text.SetText("Delete \"" + truncateRunes(waypointName(waypoint), mapWaypointLabelRunes) + "\"? " + explain)
	d.dialog.SetButtons(buttons)
}

func (d *waypointDeleteDialog) fit() {
	size := d.ui.window.Canvas().Size()
	d.dialog.Resize(fyne.NewSize(min(waypointDialogWidth, size.Width), 0))
}

func (d *waypointDeleteDialog) delete(forEveryone bool) {
	d.forRemote = forEveryone
	d.state.start(d.ui, func(ctx context.Context) error {
		return d.ui.source.Delete(ctx, d.id, forEveryone)
	}, d.update, d.dialog.Hide)
}

func (d *waypointDeleteDialog) update() {
	waypoint, present := d.ui.source.Get(d.id)
	if present && waypoint.EditableBy(d.ui.localID()) != d.editable {
		d.ask(waypoint)
		d.fit()
	}
	blocked := d.ui.sendBlocked()
	// Why it can't go out now goes before why it didn't earlier.
	outdated := d.forRemote && !d.state.busy
	text := d.state.text()
	switch {
	// An own deletion takes it away just before it is reported as done.
	case !present && !d.state.busy:
		text = "The waypoint is gone already."
	case blocked != "" && d.editable && (text == "" || outdated):
		text = blocked + ", so it can only be deleted here."
	}
	d.status.SetText(text)
	setObjectShown(d.status, text != "")
	setDisabled(d.everyone, blocked != "" || d.state.blocked() || !present)
	setDisabled(d.here, d.state.busy || !present)
	setDisabled(d.cancel, d.state.busy)
}
