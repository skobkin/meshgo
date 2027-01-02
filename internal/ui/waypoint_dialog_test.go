package ui

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

type waypointDialogFixture struct {
	*mapFixture
	source *fakeWaypoints
	chats  *domain.ChatStore
	gate   *channelSendGate
}

func newWaypointDialogFixture(t *testing.T, items ...domain.Waypoint) *waypointDialogFixture {
	t.Helper()
	f, source := waypointFixture(t, items...)
	chats := domain.NewChatStore()
	chats.UpsertChat(domain.Chat{Key: "channel:1", Title: "Hikers", Type: domain.ChatTypeChannel})
	chats.UpsertChat(domain.Chat{Key: "channel:0", Title: "LongFast", Type: domain.ChatTypeChannel})
	chats.UpsertChat(domain.Chat{Key: "dm:!00000003", Title: "Friend", Type: domain.ChatTypeDM})
	gate := &channelSendGate{hasRadio: true, connected: true, channelsReady: true}
	dep := RuntimeDependencies{
		Data:    DataDependencies{ChatStore: chats},
		Actions: ActionDependencies{Waypoints: source},
		UIHooks: UIHooks{RunAsync: func(fn func()) { fn() }, RunOnUI: func(fn func()) { fn() }},
	}
	f.tab.wp.ui = newWaypointUI(dep, f.window, gate, func() string { return "!00000001" }, nil)

	return &waypointDialogFixture{mapFixture: f, source: source, chats: chats, gate: gate}
}

func (f *waypointDialogFixture) create() *waypointDialog {
	f.t.Helper()
	d := showWaypointDialog(f.tab.wp.ui, 0, 37.5, -122.25)
	if d == nil {
		f.t.Fatal("no dialog")
	}
	f.t.Cleanup(d.dialog.Hide)

	return d
}

func (f *waypointDialogFixture) edit(id uint32) *waypointDialog {
	f.t.Helper()
	d := showWaypointDialog(f.tab.wp.ui, id, 0, 0)
	if d == nil {
		f.t.Fatal("no dialog")
	}
	f.t.Cleanup(d.dialog.Hide)

	return d
}

func TestWaypointDialog_NewWaypointIsSent(t *testing.T) {
	f := newWaypointDialogFixture(t)
	d := f.create()
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }
	d.name.SetText("Camp")
	d.description.SetText("Bring water")

	if got := d.channel.Selected; got != "LongFast" || len(d.channel.Options) != 2 {
		t.Fatalf("channel %q of %v", got, d.channel.Options)
	}
	fynetest.Tap(d.save)

	if len(f.source.saved) != 1 {
		t.Fatalf("saved %d times", len(f.source.saved))
	}
	got := f.source.saved[0]
	want := domain.WaypointDraft{
		ChatKey: "channel:0", ChatRevision: f.chats.Revision(), LocalNodeID: "!00000001",
		Latitude: 37.5, Longitude: -122.25, Name: "Camp", Description: "Bring water",
		Icon: 0x1F4CD, Expire: now.Add(24 * time.Hour),
	}
	if got != want {
		t.Fatalf("draft %+v", got)
	}
	if f.window.Canvas().Overlays().Top() != nil {
		t.Fatal("the dialog stays open")
	}
}

func TestWaypointDialog_LimitsAreBytes(t *testing.T) {
	d := newWaypointDialogFixture(t).create()

	// 15 letters of 2 bytes.
	d.name.SetText(strings.Repeat("я", 15))
	if !d.save.Disabled() || d.nameCount.Text != "30/29 bytes" || d.status.Text != "The name is too long." {
		t.Fatalf("count %q, status %q", d.nameCount.Text, d.status.Text)
	}
	d.name.SetText("ok")
	d.latitude.SetText("91")
	if !d.save.Disabled() {
		t.Fatal("a place outside the map can be sent")
	}
}

func TestWaypointDialog_KeepsTheContentAfterAnError(t *testing.T) {
	f := newWaypointDialogFixture(t)
	f.source.saveErr = errors.New("the node is busy")
	d := f.create()
	d.name.SetText("Camp")

	fynetest.Tap(d.save)

	if d.status.Text != "The node is busy." || d.name.Text != "Camp" || d.save.Disabled() {
		t.Fatalf("status %q, name %q", d.status.Text, d.name.Text)
	}
}

func TestWaypointDialog_CountsDownTheCooldown(t *testing.T) {
	var ticks []func()
	previous := startMapAgeTimer
	startMapAgeTimer = func(wait time.Duration, done func()) func() {
		if wait == time.Second {
			ticks = append(ticks, done)
		}

		return func() {}
	}
	t.Cleanup(func() { startMapAgeTimer = previous })
	f := newWaypointDialogFixture(t)
	f.source.saveErr = &app.WaypointCooldownError{Remaining: 1500 * time.Millisecond}
	d := f.create()

	fynetest.Tap(d.save)
	if !d.save.Disabled() || d.status.Text != "The next waypoint can be sent in 2 s." {
		t.Fatalf("status %q", d.status.Text)
	}
	ticks[0]()
	ticks[1]()
	if d.save.Disabled() || d.status.Visible() {
		t.Fatalf("still waiting: %q", d.status.Text)
	}
}

func TestWaypointDialog_WaitsForTheNode(t *testing.T) {
	f := newWaypointDialogFixture(t)
	f.gate.connected = false
	d := f.create()
	if !d.save.Disabled() || d.status.Text != "Not connected to the node." {
		t.Fatalf("status %q", d.status.Text)
	}
	f.gate.SetConnection(busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
	if d.save.Disabled() {
		t.Fatal("still blocked after connecting")
	}
	d.dialog.Hide()
	if len(f.gate.watchers) != 0 || len(f.tab.wp.ui.open) != 0 {
		t.Fatal("the closed dialog is still watching")
	}
}

func TestWaypointDialog_EditKeepsChannelAndExpiry(t *testing.T) {
	w := testWaypoint(7, "Camp")
	w.ChatKey, w.Expire = "channel:1", time.Date(2030, 5, 2, 15, 4, 0, 0, time.Local)
	f := newWaypointDialogFixture(t, w)
	d := f.edit(7)

	fynetest.Tap(d.save)

	got := f.source.saved[0]
	if got.ID != 7 || got.ChatKey != "channel:1" || !got.Expire.Equal(w.Expire) || got.Icon != 0x26FA {
		t.Fatalf("draft %+v", got)
	}

	// An untouched place and "never" stay as they were, wherever it is.
	random := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- places of a test, the same in every run.
	// As a received one is made of the integers of the packet.
	degrees := func(limit int) float64 { return float64(random.IntN(2*limit*1e7)-limit*1e7) * 1e-7 }
	for range 200 {
		w := testWaypoint(9, "Camp")
		w.Latitude, w.Longitude = degrees(90), degrees(180)
		f := newWaypointDialogFixture(t, w)
		d := f.edit(9)
		d.name.SetText("Renamed")

		fynetest.Tap(d.save)

		got := f.source.saved[0]
		if got.Latitude != w.Latitude || got.Longitude != w.Longitude {
			t.Fatalf("moved from %v, %v to %v, %v", w.Latitude, w.Longitude, got.Latitude, got.Longitude)
		}
		if !got.Expire.IsZero() {
			t.Fatalf("never became %v", got.Expire)
		}
	}
	if got := waypointCoordinateText(-1.2345678); got != "-1.2345678" {
		t.Fatalf("shown as %q", got)
	}
}

func TestWaypointDialog_DoesNotOverwriteSilently(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	d := f.edit(7)
	d.name.SetText("Mine")

	// Not reported yet.
	f.source.items[0].Name = "Theirs"
	fynetest.Tap(d.save)
	if len(f.source.saved) != 0 || !d.warning.Visible() || d.save.Text != "Send anyway" {
		t.Fatalf("saved %v, warning %q", f.source.saved, d.warning.Text)
	}
	if d.name.Text != "Mine" {
		t.Fatalf("the input was replaced by %q", d.name.Text)
	}
	fynetest.Tap(d.reload)
	if d.name.Text != "Theirs" || d.warning.Visible() {
		t.Fatalf("name %q after loading", d.name.Text)
	}

	f.source.items = nil
	f.tab.reloadWaypoints()
	if !d.save.Disabled() || !d.warning.Visible() {
		t.Fatal("a deleted waypoint can still be sent")
	}
}

func TestWaypointDialog_LockedByAnotherNodeMeanwhile(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	d := f.edit(7)

	f.source.items[0].LockedTo = "!00000002"
	f.tab.reloadWaypoints()

	if !d.save.Disabled() || d.warning.Text != "Only !00000002 can change this waypoint now." {
		t.Fatalf("warning %q", d.warning.Text)
	}
}

func TestWaypointDelete_LockedWaypointOnlyHere(t *testing.T) {
	locked := testWaypoint(7, "Camp")
	locked.LockedTo = "!00000002"
	f := newWaypointDialogFixture(t, locked, testWaypoint(8, "Free"))
	offered := func() bool {
		for _, object := range fynetest.LaidOutObjects(f.window.Canvas().Overlays().Top()) {
			if button, ok := object.(*widget.Button); ok && button.Text == "For everyone" && button.Visible() {
				return true
			}
		}

		return false
	}

	d := showWaypointDeleteDialog(f.tab.wp.ui, 7)
	if offered() {
		t.Fatal("offered for everyone")
	}
	fynetest.Tap(d.here)
	d = showWaypointDeleteDialog(f.tab.wp.ui, 8)
	fynetest.Tap(d.everyone)
	f.badge(8)

	want := []fakeWaypointDelete{{7, false}, {8, true}}
	if len(f.source.deleted) != 2 || f.source.deleted[0] != want[0] || f.source.deleted[1] != want[1] {
		t.Fatalf("deleted %v", f.source.deleted)
	}
}

func TestMapWaypoints_RightClickAndPanelAddAWaypoint(t *testing.T) {
	f := newWaypointDialogFixture(t)

	f.tab.input.TappedSecondary(&fyne.PointEvent{Position: fyne.NewPos(100, 100), AbsolutePosition: fyne.NewPos(100, 100)})
	menu, ok := f.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		t.Fatalf("no menu, top is %T", f.window.Canvas().Overlays().Top())
	}
	row := menu.frame.content.(*popupMenu).rows[0]
	if row.Item.Label != mapAddWaypointText {
		t.Fatalf("entry %q", row.Item.Label)
	}
	f.tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = false })
	row.choose()
	if f.window.Canvas().Overlays().Top() == nil || !f.tab.layers.Waypoints {
		t.Fatal("no dialog, or the layer stayed off")
	}
	f.window.Canvas().Overlays().Remove(f.window.Canvas().Overlays().Top())

	p := f.openMapLayers()
	p.add.Tapped(&fyne.PointEvent{})
	if f.tab.closeLayers != nil || f.window.Canvas().Overlays().Top() == nil {
		t.Fatal("the panel stayed, or there is no dialog")
	}
}

func TestMapWaypoints_CardButtonsFollowTheLock(t *testing.T) {
	f := newWaypointDialogFixture(t, testWaypoint(7, "Camp"))
	f.badge(7).Tapped(nil)
	card := f.waypointCard()
	if !card.edit.Visible() || !card.remove.Visible() {
		t.Fatal("buttons are missing")
	}
	f.source.items[0].LockedTo = "!00000002"
	f.tab.reloadWaypoints()
	if card.edit.Visible() || !card.remove.Visible() {
		t.Fatal("a locked waypoint can be edited")
	}
}

func TestMapWaypoints_NoticeIsNoted(t *testing.T) {
	f := newWaypointDialogFixture(t)

	f.tab.showWaypointNotice(app.WaypointNotice{Waypoint: testWaypoint(7, "Camp"), Deletion: true, Unconfirmed: true})

	if !f.tab.wp.note.Visible() || f.tab.wp.note.text != `"Camp": the deletion may not have reached others` {
		t.Fatalf("note %q", f.tab.wp.note.text)
	}
	f.tab.showWaypointNotice(app.WaypointNotice{Waypoint: testWaypoint(7, "Camp"), Reason: "DUTY_CYCLE_LIMIT"})
	if f.tab.wp.note.text != `"Camp": the edit was refused (DUTY_CYCLE_LIMIT)` {
		t.Fatalf("note %q", f.tab.wp.note.text)
	}
}
