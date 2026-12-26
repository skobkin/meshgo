package ui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// warningSaves loads from the spy and saves through the real service, against a
// node which warns.
type warningSaves struct {
	*nodeSettingsActionSpy
	service *app.NodeSettingsService
}

func (w warningSaves) SaveUserSettings(ctx context.Context, target app.NodeSettingsTarget, settings app.NodeUserSettings) error {
	return w.service.SaveUserSettings(ctx, target, settings)
}

// loseConnection returns once the page has handled the loss.
func (f *userPageFixture) loseConnection(handled func() bool) {
	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(f.t, handled)
}

// The node reboots after every commit, so loads follow a save by themselves.
func TestNodeUserSettingsPageKeepsTheSaveWarningOverAutomaticLoads(t *testing.T) {
	spy := &nodeSettingsActionSpy{user: licensedNode()}
	f := newUserPageFixture(t, spy)
	f.dep.Actions.NodeSettings = warningSaves{spy, app.NewNodeSettingsService(f.bus, &warningNode{bus: f.bus},
		f.dep.Data.CurrentConnStatus, slog.New(slog.NewTextHandler(io.Discard, nil)))}
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })
	f.longName().SetText("Bravo")
	fynetest.Tap(f.button("Save"))
	const warned = "Saved user settings. Node warning: Name was shortened"
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, warned) })

	lost := func() bool { return f.ham().Disabled() }
	check := func(when string) {
		t.Helper()
		if !hasLabelText(f.page, warned) {
			t.Fatalf("%s: the warning is gone", when)
		}
	}
	f.loseConnection(lost)
	f.downloading.Store(true)
	f.announceDownload()
	check("download")

	f.downloading.Store(false)
	spy.userLoads = make(chan app.NodeUserSettings)
	f.announceDownload()
	f.ui.waitFor(t, func() bool { return f.button("Reload").Disabled() })
	check("load started")
	// Events which are still on their way must not start another load.
	f.downloading.Store(true)
	f.loseConnection(func() bool { return !f.button("Reload").Disabled() })
	check("load interrupted")
	spy.userLoads <- licensedNode()

	f.downloading.Store(false)
	f.announceDownload()
	spy.userLoads <- licensedNode()
	f.ui.waitFor(t, func() bool { return !f.ham().Disabled() })
	check("load done")

	// What the user asks for is always reported.
	fynetest.Tap(f.button("Reload"))
	spy.userLoads <- licensedNode()
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, "Reloaded user settings from device.") })
}

func TestNodeUserSettingsPageKeepsTheSaveResultOverAnInterruptedQuietLoad(t *testing.T) {
	spy := &nodeSettingsActionSpy{
		user: licensedNode(), userSaves: make(chan struct{}), userLoads: make(chan app.NodeUserSettings),
	}
	f := newUserPageFixture(t, spy)
	f.build()
	f.open()
	spy.userLoads <- licensedNode()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })
	f.longName().SetText("Bravo")
	fynetest.Tap(f.button("Save"))
	// Lost during the save, so a quiet load follows it.
	f.loseConnection(func() bool { return f.ham().Disabled() })
	spy.userSaves <- struct{}{}
	f.ui.waitFor(t, func() bool { return hasLabelText(f.page, "Saved user settings.") })

	f.loseConnection(func() bool { return !f.button("Reload").Disabled() })
	if !hasLabelText(f.page, "Saved user settings.") {
		t.Fatal("the save result is gone")
	}
	spy.userLoads <- licensedNode()
}

func TestNodeUserSettingsPageSaysThatTheDownloadHoldsTheLicenseSettingUp(t *testing.T) {
	f := newUserPageFixture(t, &nodeSettingsActionSpy{user: licensedNode()})
	f.downloading.Store(true)
	f.build()
	const note = "The licensed setting waits for the node's download."

	f.open()
	if !hasLabelText(f.page, note) {
		t.Fatal("no note")
	}
	f.store.Upsert(domain.Node{NodeID: "!00000001", LongName: "Changed"})
	f.bus.Publish(bus.TopicNodeStoreChanged, nil)
	f.ui.waitFor(t, func() bool { return f.longName().Text == "Changed" })
	if !hasLabelText(f.page, "Loaded local node user settings. "+note) {
		t.Fatal("no note after a node update")
	}
}

func TestNodeUserSettingsPageSaysThatTheLicenseSettingNeedsAReload(t *testing.T) {
	spy := &nodeSettingsActionSpy{user: licensedNode(), userErr: errors.New("boom")}
	f := newUserPageFixture(t, spy)
	f.build()

	f.open()

	f.ui.waitFor(t, func() bool {
		return hasLabelText(f.page, "Reload failed: boom. The licensed setting needs a successful reload.")
	})
}
