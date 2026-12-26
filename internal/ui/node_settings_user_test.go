package ui

import (
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

type userPageFixture struct {
	t     *testing.T
	ui    *uiQueue
	bus   bus.MessageBus
	store *domain.NodeStore
	spy   *nodeSettingsActionSpy
	dep   RuntimeDependencies
	// num is the last digit of the local node's ID.
	num atomic.Int32
	// downloading and offline are what the radio and the connection report.
	downloading atomic.Bool
	offline     atomic.Bool
	page        fyne.CanvasObject
	open        func()
}

func newUserPageFixture(t *testing.T, spy *nodeSettingsActionSpy) *userPageFixture {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := &userPageFixture{t: t, ui: useQueuedUI(t), bus: newListenerTestBus(), store: domain.NewNodeStore(), spy: spy}
	t.Cleanup(f.bus.Close)
	f.num.Store(1)
	f.store.Upsert(domain.Node{NodeID: "!00000001", LongName: "Alpha"})
	f.dep = newNodeSettingsRuntimeDeps(spy)
	f.dep.Data.Bus = f.bus
	f.dep.Data.NodeStore = f.store
	f.dep.Data.LocalNodeID = func() string { return []string{"", "!00000001", "!00000002"}[f.num.Load()] }

	f.dep.Data.CurrentDownloadStatus = func() busmsg.DownloadStatus {
		return busmsg.DownloadStatus{ChannelsReady: !f.downloading.Load()}
	}
	connected := f.dep.Data.CurrentConnStatus
	f.dep.Data.CurrentConnStatus = func() (busmsg.ConnectionStatus, bool) {
		if f.offline.Load() {
			return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting}, true
		}

		return connected()
	}

	return f
}

// announceDownload publishes past the subscriber buffer, so that the page has
// taken events off it and queued its callback when this returns.
func (f *userPageFixture) announceDownload() {
	for range 200 {
		f.bus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
	}
	f.ui.run()
}

func (f *userPageFixture) build() {
	f.page, f.open = newNodeUserSettingsPage(f.dep, nil)
	_ = fynetest.NewTempWindow(f.t, f.page)
}

func (f *userPageFixture) ham() *widget.Check {
	f.t.Helper()
	check, ok := mustFindFormItem(f.t, f.page, "Licensed amateur radio (HAM)").Widget.(*widget.Check)
	if !ok {
		f.t.Fatal("expected HAM checkbox")
	}

	return check
}

// save changes the long name and saves.
func (f *userPageFixture) save() app.NodeUserSettings {
	f.t.Helper()
	f.spy.savedUser.Store(nil)
	mustFindFormEntry(f.t, f.page, "Long Name").SetText("Bravo")
	fynetest.Tap(mustFindButtonByText(f.t, f.page, "Save"))
	f.ui.waitFor(f.t, func() bool { return hasLabelText(f.page, "Saved user settings.") })

	return *f.spy.savedUser.Load()
}

func TestNodeUserSettingsPageSavesTheLicenseFlagOfTheNode(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: app.NodeUserSettings{LongName: "Alpha", HamLicensed: true}})
	f.build()

	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	if saved := f.save(); !saved.HamLicensed || saved.HamLicensedUnknown {
		t.Fatalf("saved %+v", saved)
	}
}

func TestNodeUserSettingsPageLeavesTheLicenseFlagAloneUntilLoaded(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{userErr: errors.New("no answer")})
	f.build()

	f.open()
	f.ui.waitFor(t, func() bool {
		return hasLabelText(f.page, "Reload failed: no answer. The licensed setting needs a successful reload.")
	})

	if !f.ham().Disabled() {
		t.Fatal("want the checkbox disabled")
	}
	f.longName().SetText("Bravo")
	if !f.button("Save").Disabled() {
		t.Fatal("want no save of a form which wasn't loaded")
	}
}

func TestNodeUserSettingsPageKeepsLoadedValuesAcrossANumberChange(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: app.NodeUserSettings{LongName: "Alpha", ShortName: "A", HamLicensed: true}})
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	// The node is not in the store under its new number.
	f.num.Store(2)
	publishNodeStoreChanged(f.bus, 1)
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, "!00000002") })

	if !f.ham().Checked || f.ham().Disabled() || !hasEntryText(f.page, "Alpha") || !hasEntryText(f.page, "A") {
		t.Fatal("want the loaded values kept")
	}
	if saved := f.save(); !saved.HamLicensed || saved.ShortName != "A" {
		t.Fatalf("saved %+v", saved)
	}
}

// The next connection may be to another node.
func TestNodeUserSettingsPageForgetsTheLicenseFlagWithTheConnection(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: app.NodeUserSettings{LongName: "Alpha", HamLicensed: true}})
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })

	if saved := f.save(); !saved.HamLicensedUnknown || saved.HamLicensed {
		t.Fatalf("saved %+v", saved)
	}

	// Opening the tab again loads it again.
	f.open()
	f.ui.waitFor(t, func() bool { return !f.ham().Disabled() && f.ham().Checked })
}

func TestNodeUserSettingsPageKeepsTheWarningOverNodeUpdates(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{})
	f.dep.Actions.NodeSettings = app.NewNodeSettingsService(f.bus, &warningNode{bus: f.bus}, f.dep.Data.CurrentConnStatus,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.build()
	const status = "Saved user settings. Node warning: Name was shortened"
	f.open()
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, "Reloaded user settings from device.") })
	mustFindFormEntry(t, f.page, "Long Name").SetText("Bravo")
	fynetest.Tap(mustFindButtonByText(t, f.page, "Save"))
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, status) })

	f.store.Upsert(domain.Node{NodeID: "!00000001", LongName: "Brav"})
	publishNodeStoreChanged(f.bus, 1)
	f.ui.waitFor(t, func() bool { return hasEntryText(f.page, "Brav") })

	if !hasLabelText(f.page, status) {
		t.Fatal("want the warning kept")
	}
}

func (f *userPageFixture) button(text string) *widget.Button {
	f.t.Helper()

	return mustFindButtonByText(f.t, f.page, text)
}

func (f *userPageFixture) longName() *widget.Entry {
	f.t.Helper()

	return mustFindFormEntry(f.t, f.page, "Long Name")
}

func licensedNode() app.NodeUserSettings {
	return app.NodeUserSettings{LongName: "Alpha", HamLicensed: true}
}

// Save waits for a load, which would otherwise be undone by it or undo it. The
// edits made while waiting stay.
func TestNodeUserSettingsPageDoesNotSaveWhileLoading(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{userLoads: make(chan app.NodeUserSettings)})
	f.build()
	f.open()
	f.longName().SetText("Bravo")

	if !f.button("Save").Disabled() || !f.button("Reload").Disabled() {
		t.Fatal("want Save and Reload disabled")
	}
	f.spy.userLoads <- licensedNode()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	if f.longName().Text != "Bravo" || f.button("Save").Disabled() {
		t.Fatalf("unsaved edit lost: %q", f.longName().Text)
	}
	if saved := f.save(); saved.LongName != "Bravo" || !saved.HamLicensed || saved.HamLicensedUnknown {
		t.Fatalf("saved %+v", saved)
	}
}

func TestNodeUserSettingsPageDoesNotLoadWhileSaving(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{userSaves: make(chan struct{})})
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return !f.ham().Disabled() })
	// The connection is lost, so the tab has to be loaded again.
	f.downloading.Store(true)
	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
	f.downloading.Store(false)
	f.longName().SetText("Bravo")
	fynetest.Tap(f.button("Save"))

	f.open()

	// A load would disable Reload as soon as it starts, and the save keeps it
	// disabled, so look at the calls after giving one time to be made.
	time.Sleep(20 * time.Millisecond)
	if got := f.spy.userLoadCalls.Load(); got != 1 {
		t.Fatalf("loads %d", got)
	}
	f.spy.userSaves <- struct{}{}
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, "Saved user settings.") })
}

// What a load from an earlier connection says may be about another node.
func TestNodeUserSettingsPageDropsALoadOfAnEarlierConnection(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{userLoads: make(chan app.NodeUserSettings)})
	f.build()
	f.open()

	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return !f.button("Reload").Disabled() })
	f.spy.userLoads <- licensedNode()
	f.ui.runNext(t)

	if !f.ham().Disabled() || f.ham().Checked {
		t.Fatal("want the flag unknown")
	}
	f.longName().SetText("Bravo")
	if !f.button("Save").Disabled() {
		t.Fatal("want no save of a form which wasn't loaded")
	}
}

func TestNodeUserSettingsPageLoadsAgainAfterAReconnect(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode()})
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
	if f.ham().Checked {
		t.Fatal("want the forgotten flag unchecked")
	}

	// The download which follows the reconnect completes.
	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
	f.announceDownload()

	f.ui.waitFor(t, func() bool { return f.ham().Checked && !f.ham().Disabled() })
}

func TestNodeUserSettingsPageStaysUnloadedUntilOpened(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode()})
	f.build()

	f.announceDownload()

	// A load disables Reload as soon as it starts.
	if f.button("Reload").Disabled() || f.spy.userLoadCalls.Load() != 0 {
		t.Fatal("want no load")
	}
}

// A save which outlives its connection must not bring the flag back.
func TestNodeUserSettingsPageForgetsTheFlagOfASaveOfAnEarlierConnection(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode(), userSaves: make(chan struct{})})
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })
	f.longName().SetText("Bravo")
	fynetest.Tap(f.button("Save"))

	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
	f.spy.userSaves <- struct{}{}
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, "Saved user settings.") })

	// An edit which is taken back leaves nothing to save.
	f.longName().SetText("x")
	f.longName().SetText("Bravo")
	if !f.button("Save").Disabled() {
		t.Fatal("want no unsaved changes")
	}
}

// Firmware 2.8 answers only after the whole download, so a load which starts
// during it can time out.
func TestNodeUserSettingsPageLoadsOnceTheDownloadIsOver(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode()})
	f.downloading.Store(true)
	f.offline.Store(true)
	f.build()

	f.open()
	f.announceDownload()
	if f.button("Reload").Disabled() || f.spy.userLoadCalls.Load() != 0 {
		t.Fatal("want no load during the download")
	}

	// The connection status is stored by another goroutine, which may lag.
	f.downloading.Store(false)
	f.announceDownload()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })
	f.announceDownload()
	f.open()

	if got := f.spy.userLoadCalls.Load(); got != 1 {
		t.Fatalf("loads %d", got)
	}
}

func TestNodeUserSettingsPageLoadsWithoutADownloadStatus(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode()})
	f.dep.Data.CurrentDownloadStatus = nil
	f.build()

	f.open()

	f.ui.waitFor(t, func() bool { return f.ham().Checked })
}

func TestNodeUserSettingsPageLoadsAfterASaveWhichHeldTheLoadUp(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode(), userSaves: make(chan struct{})})
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })
	f.downloading.Store(true)
	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
	f.downloading.Store(false)
	f.longName().SetText("Bravo")
	fynetest.Tap(f.button("Save"))
	f.open()

	f.spy.userSaves <- struct{}{}
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	// The load must not replace what the save has said.
	if !hasLabelText(f.page, "Saved user settings.") {
		t.Fatal("want the status of the save kept")
	}
}
