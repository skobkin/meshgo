package ui

import (
	"errors"
	"strings"
	"testing"

	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestWaypointDelete_ButtonsFollowTheLockAndTheConnection(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	d := showWaypointDeleteDialog(f.tab.wp.ui, 7)
	t.Cleanup(d.dialog.Hide)
	everyone := func() bool {
		for _, object := range fynetest.LaidOutObjects(f.window.Canvas().Overlays().Top()) {
			if button, ok := object.(*widget.Button); ok && button.Text == "For everyone" && button.Visible() {
				return true
			}
		}

		return false
	}
	if !everyone() || d.everyone.Disabled() {
		t.Fatal("not offered for everyone")
	}
	f.gate.SetConnection(busmsg.ConnectionStatus{})
	if !d.everyone.Disabled() || d.here.Disabled() || !strings.Contains(d.status.Text, "only be deleted here") {
		t.Fatalf("while disconnected: %q", d.status.Text)
	}
	f.change(func(w *domain.Waypoint) { w.LockedTo = "!00000002" })
	if everyone() || !strings.Contains(d.text.Text, "Only !00000002 can change it") || d.status.Visible() {
		t.Fatalf("locked meanwhile: %q, %q", d.text.Text, d.status.Text)
	}
	f.change(func(w *domain.Waypoint) { w.LockedTo = "" })
	if !everyone() {
		t.Fatal("not offered after unlocking")
	}

	f.source.items = nil
	f.tab.reloadWaypoints()
	if d.status.Text != "The waypoint is gone already." || !d.everyone.Disabled() || !d.here.Disabled() {
		t.Fatalf("gone: %q", d.status.Text)
	}
}

func TestWaypointDelete_LostConnectionGoesBeforeAFailureForEveryone(t *testing.T) {
	for _, test := range []struct {
		forEveryone bool
		want        string
	}{
		{forEveryone: true, want: "Not connected to the node, so it can only be deleted here."},
		// Deleting here needs no connection, so its failure stays.
		{forEveryone: false, want: "The disk is full."},
	} {
		f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
		f.source.delErr = errors.New("the disk is full")
		d := showWaypointDeleteDialog(f.tab.wp.ui, 7)
		button := d.here
		if test.forEveryone {
			button = d.everyone
		}
		fynetest.Tap(button)
		if d.status.Text != "The disk is full." {
			t.Fatalf("status %q", d.status.Text)
		}

		f.gate.SetConnection(busmsg.ConnectionStatus{})

		if d.status.Text != test.want {
			t.Fatalf("for everyone %v: status %q, want %q", test.forEveryone, d.status.Text, test.want)
		}
		d.dialog.Hide()
	}
}
