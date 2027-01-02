package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// holdSends keeps the sends waiting until the returned function runs them.
func (f *waypointDialogFixture) holdSends() (release func()) {
	var waiting []func()
	f.tab.wp.ui.runAsync = func(fn func()) { waiting = append(waiting, fn) }

	return func() {
		for _, fn := range waiting {
			fn()
		}
		waiting = nil
	}
}

// change has another node alter the first waypoint, and reports it.
func (f *waypointDialogFixture) change(alter func(*domain.Waypoint)) {
	alter(&f.source.items[0])
	f.tab.reloadWaypoints()
}

func TestWaypointDialog_Fields(t *testing.T) {
	d := newWaypointDialogFixture(t).create()

	d.latitude.SetText(" 37,25 ")
	d.longitude.SetText("-122,5")
	d.locked.SetChecked(true)
	draft, problem := d.draft()
	if problem != "" || draft.Latitude != 37.25 || draft.Longitude != -122.5 || !draft.Locked {
		t.Fatalf("draft %+v, problem %q", draft, problem)
	}
	// 50 letters of 2 bytes.
	d.description.SetText(strings.Repeat("я", 50))
	if !d.save.Disabled() || d.status.Text != "The description is too long." || d.descCount.Text != "100/99 bytes" {
		t.Fatalf("count %q, status %q", d.descCount.Text, d.status.Text)
	}
}

func TestWaypointDialog_EachExpiryChoice(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	for label, want := range map[string]time.Time{
		"In 1 hour":  now.Add(time.Hour),
		"In 8 hours": now.Add(8 * time.Hour),
		"In 1 day":   now.Add(24 * time.Hour),
		"In 1 week":  now.Add(7 * 24 * time.Hour),
		"Never":      {},
	} {
		f := newWaypointDialogFixture(t)
		d := f.create()
		d.now = func() time.Time { return now }
		d.expiry.SetSelected(label)
		fynetest.Tap(d.save)
		if len(f.source.saved) != 1 || !f.source.saved[0].Expire.Equal(want) {
			t.Fatalf("%s: %+v", label, f.source.saved)
		}
	}
}

func TestWaypointDialog_Channels(t *testing.T) {
	f := newWaypointDialogFixture(t)
	move := func(from, to int) {
		f.chats.ApplyChannelPlan(domain.ChannelPlan{
			Chats: []domain.ChannelSlot{{Index: 0, Token: "a", Title: "LongFast"}, {Index: to, Token: "b", Title: "Hikers"}},
			Moves: []domain.ChatKeyMove{{From: domain.ChatKeyForChannel(from), To: domain.ChatKeyForChannel(to), Title: "Hikers"}},
		})
	}
	move(1, 2)
	d := f.create()
	d.channel.SetSelected("Hikers")
	if draft, _ := d.draft(); draft.ChatKey != "channel:2" || draft.ChatRevision != 1 {
		t.Fatalf("draft of %q at %d", draft.ChatKey, draft.ChatRevision)
	}
	move(2, 3)
	d.follow()
	fynetest.Tap(d.save)

	got := f.source.saved[0]
	if got.ChatKey != "channel:3" || got.ChatRevision != 2 || len(d.channel.Options) != 2 {
		t.Fatalf("sent to %q at %d of %v", got.ChatKey, got.ChatRevision, d.channel.Options)
	}
}

func TestWaypointDialog_ChannelRenamedUnderTheOpenList(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	d := f.create()
	d.channel.Tapped(nil)
	f.chats.UpsertChat(domain.Chat{Key: "channel:1", Title: "Climbers", Type: domain.ChatTypeChannel})
	d.follow()
	for _, key := range []fyne.KeyName{fyne.KeyDown, fyne.KeyDown, fyne.KeyReturn} {
		f.window.Canvas().Focused().TypedKey(&fyne.KeyEvent{Name: key})
	}
	if d.channel.Selected != "Hikers" {
		t.Fatalf("the open list gave %q", d.channel.Selected)
	}
	if !d.save.Disabled() || !d.status.Visible() {
		t.Fatalf("can be sent to an unknown channel, status %q", d.status.Text)
	}
	// Nor does the next refresh choose one for the user.
	f.change(func(*domain.Waypoint) {})
	if !d.save.Disabled() || d.channel.Selected != "" {
		t.Fatalf("channel %q after a refresh, status %q", d.channel.Selected, d.status.Text)
	}

	d.channel.SetSelected("Climbers")
	fynetest.Tap(d.save)
	if len(f.source.saved) != 1 || f.source.saved[0].ChatKey != "channel:1" {
		t.Fatalf("saved %+v", f.source.saved)
	}
}

func TestWaypointDialog_NothingCanBeChangedWhileSending(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	release := f.holdSends()
	d := f.edit(7)
	f.change(func(w *domain.Waypoint) { w.Name = "Theirs" })

	fynetest.Tap(d.save)

	for i, w := range []interface{ Disabled() bool }{
		d.save, d.cancel, d.reload, d.name, d.description, d.latitude, d.longitude,
		d.iconButton, d.channel, d.expiry, d.locked,
	} {
		if !w.Disabled() {
			t.Fatalf("control %d is enabled while sending", i)
		}
	}
	if !d.warning.Visible() || d.status.Text != "Sending..." {
		t.Fatalf("warning %v, status %q", d.warning.Visible(), d.status.Text)
	}
	release()
	if len(f.source.saved) != 1 || f.window.Canvas().Overlays().Top() != nil {
		t.Fatal("not sent, or the dialog stays")
	}
}

func TestWaypointDialog_LateResultAfterClosing(t *testing.T) {
	timers := 0
	previous := startMapAgeTimer
	startMapAgeTimer = func(wait time.Duration, _ func()) func() {
		if wait == time.Second {
			timers++
		}

		return func() {}
	}
	t.Cleanup(func() { startMapAgeTimer = previous })
	f := newWaypointDialogFixture(t)
	f.source.saveErr = &app.WaypointCooldownError{Remaining: time.Minute}
	release := f.holdSends()
	d := f.create()
	fynetest.Tap(d.save)

	d.dialog.Hide()
	release()

	if timers != 0 {
		t.Fatal("the closed dialog counts down")
	}
}

func TestWaypointDialog_ReasonsOfAFailure(t *testing.T) {
	for err, want := range map[error]string{
		context.DeadlineExceeded:      "The node hasn't answered yet. The waypoint may still be sent.",
		app.ErrWaypointChannelRemoved: "The channel of the waypoint was removed. Choose another one.",
	} {
		f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
		f.source.saveErr = err
		d := f.edit(7)

		fynetest.Tap(d.save)
		// Another node's change doesn't take the reason away.
		f.change(func(w *domain.Waypoint) { w.Name = "Theirs" })

		if d.status.Text != want || !d.warning.Visible() {
			t.Fatalf("status %q, want %q", d.status.Text, want)
		}
		// The user's own changes do.
		d.name.SetText("Mine")
		if d.status.Visible() {
			t.Fatalf("status %q after a new name", d.status.Text)
		}
		fynetest.Tap(d.save)
		d.channel.SetSelected("Hikers")
		if len(f.source.saved) != 2 || d.status.Visible() {
			t.Fatalf("status %q after another channel", d.status.Text)
		}
	}
}

func TestWaypointDialog_BlockedSendingGoesBeforeAFailure(t *testing.T) {
	const unsure = "The node hasn't answered yet. The waypoint may still be sent."
	for _, test := range []struct {
		err          error
		first, after string
	}{
		{err: context.DeadlineExceeded, first: unsure, after: unsure},
		// An ordinary refusal is old news by then.
		{err: errors.New("the node is busy"), first: "The node is busy."},
	} {
		f := newWaypointDialogFixture(t)
		f.source.saveErr = test.err
		d := f.create()
		fynetest.Tap(d.save)
		if d.status.Text != test.first {
			t.Fatalf("status %q, want %q", d.status.Text, test.first)
		}

		f.gate.SetConnection(busmsg.ConnectionStatus{})
		if d.status.Text != "Not connected to the node." || !d.save.Disabled() {
			t.Fatalf("status %q while disconnected", d.status.Text)
		}
		f.gate.SetConnection(busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
		if d.status.Text != test.after || d.status.Visible() != (test.after != "") || d.save.Disabled() {
			t.Fatalf("status %q after reconnecting, want %q", d.status.Text, test.after)
		}
	}
}

func TestWaypointDialog_ShowsWhatHappenedDuringTheSend(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	f.source.saveErr = context.DeadlineExceeded
	release := f.holdSends()
	d := f.edit(7)
	fynetest.Tap(d.save)

	f.source.items = nil
	f.tab.reloadWaypoints()
	release()

	if !d.warning.Visible() || !d.save.Disabled() {
		t.Fatalf("the deletion is not shown, warning %q", d.warning.Text)
	}
}

func TestWaypointDialog_SendsAfterAChangeWasTakenBack(t *testing.T) {
	for _, reported := range []bool{true, false} {
		f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
		d := f.edit(7)
		f.change(func(w *domain.Waypoint) { w.Name = "Theirs" })
		f.source.items[0].Name = "Camp"
		if reported {
			f.tab.reloadWaypoints()
		}

		fynetest.Tap(d.save)

		if len(f.source.saved) != 1 {
			t.Fatalf("reported %v: nothing sent, warning %q", reported, d.warning.Text)
		}
	}
}
