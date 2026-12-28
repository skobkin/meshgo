package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type saveGuardFixture struct {
	*capabilitiesFixture
	ready    atomic.Bool
	identity atomic.Uint64
	localID  atomic.Pointer[string]
	window   fyne.Window
}

func newSaveGuardFixture(t *testing.T) *saveGuardFixture {
	t.Helper()
	f := &saveGuardFixture{capabilitiesFixture: newCapabilitiesFixture(t, &nodeSettingsActionSpy{})}
	f.renumber("!00000001")
	f.dep.Data.LocalNodeID = func() string { return *f.localID.Load() }
	f.dep.Data.CurrentNodeIdentity = f.identity.Load
	f.dep.Data.CurrentDownloadStatus = func() busmsg.DownloadStatus {
		return busmsg.DownloadStatus{ChannelsReady: f.ready.Load()}
	}
	f.dep.UIHooks.CurrentWindow = func() fyne.Window { return f.window }
	source := firmware("2.8.4")
	role := generated.Config_DeviceConfig_TAK
	source.Role = &role
	f.set(source)

	return f
}

func (f *saveGuardFixture) renumber(id string) { f.localID.Store(&id) }

func (f *saveGuardFixture) download(ready bool) {
	f.ready.Store(ready)
	f.bus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
}

func (f *saveGuardFixture) holdLoads() (release func()) {
	hold := make(chan struct{})
	f.spy.holdLoads.Store(&hold)

	return func() {
		f.spy.holdLoads.Store(nil)
		close(hold)
	}
}

// settingsTabs lists the tabs of the sections which hold settings pages, so that
// a new page is covered without being named here.
func settingsTabs(t *testing.T, root fyne.CanvasObject) [][2]string {
	t.Helper()
	var tabs [][2]string
	for _, section := range []string{"Radio configuration", "Device configuration", "Module configuration"} {
		_, item := mustFindTab(t, root, section)
		pages, ok := item.Content.(*container.AppTabs)
		if !ok {
			t.Fatalf("%q has no tabs", section)
		}
		for _, page := range pages.Items {
			tabs = append(tabs, [2]string{section, page.Text})
		}
	}

	return tabs
}

// editPage makes one change to the form, whichever widgets the page has.
func (f *saveGuardFixture) editPage(title string, page fyne.CanvasObject) {
	f.t.Helper()
	if title == "Channels" {
		fynetest.Tap(mustFindButtonByText(f.t, page, "Add channel"))
		fynetest.Tap(mustFindLaidOutButton(f.t, f.window.Canvas().Overlays().Top(), "Save"))

		return
	}
	edit := []func(fyne.CanvasObject) bool{
		func(object fyne.CanvasObject) bool {
			check, ok := object.(*widget.Check)
			if !ok || check.Disabled() {
				return false
			}
			check.SetChecked(!check.Checked)

			return true
		},
		func(object fyne.CanvasObject) bool {
			entry, ok := object.(*widget.Entry)
			if !ok || entry.Disabled() {
				return false
			}
			entry.SetText(entry.Text + "1")

			return true
		},
		func(object fyne.CanvasObject) bool {
			selector, ok := object.(*widget.Select)
			if !ok || selector.Disabled() {
				return false
			}
			next := slices.IndexFunc(selector.Options, func(option string) bool { return option != selector.Selected })
			if next < 0 {
				return false
			}
			selector.SetSelected(selector.Options[next])

			return true
		},
	}
	for _, change := range edit {
		if walkCanvasObjects(page, change) {
			return
		}
	}
	// While a load or save runs, a page may have nothing to change.
}

func TestNodeSettingsPagesSaveOnlyWhatTheyLoaded(t *testing.T) {
	probe := newSaveGuardFixture(t)
	for _, tab := range settingsTabs(t, probe.nodeTab()) {
		section, title := tab[0], tab[1]
		t.Run(title, func(t *testing.T) {
			f := newSaveGuardFixture(t)
			root := f.nodeTab()
			f.window = fynetest.NewTempWindow(t, root)
			f.window.Resize(fyne.NewSize(1200, 900))
			selectTabs(t, root, section)
			selectTabs(t, root, title)
			_, item := mustFindTab(t, root, title)
			page := item.Content
			save := mustFindButtonByText(t, page, "Save")
			cancel := mustFindButtonByText(t, page, "Cancel")
			reload := mustFindButtonByText(t, page, "Reload")
			dirty := func() {
				f.editPage(title, page)
				if cancel.Disabled() {
					f.editPage(title, page)
				}
			}
			blocked := func(when string) {
				t.Helper()
				if !save.Disabled() {
					t.Errorf("%s: Save is enabled", when)
				}
				before := f.spy.saves.Load()
				save.OnTapped()
				f.ui.run()
				if f.spy.saves.Load() != before {
					t.Fatalf("%s: saved", when)
				}
			}
			waitFailed := func() {
				f.ui.waitFor(t, func() bool {
					return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
						label, ok := object.(*widget.Label)

						return ok && strings.Contains(label.Text, "failed")
					})
				})
			}
			saveable := func(when string) {
				t.Helper()
				f.ui.waitFor(t, func() bool {
					if save.Disabled() {
						dirty()
					}

					return !save.Disabled()
				})
				if t.Failed() {
					t.Log(when)
				}
			}

			f.editPage(title, page)
			blocked("before loading")

			release := f.holdLoads()
			noAnswer := errors.New("no answer")
			f.spy.loadErr.Store(&noAnswer)
			f.download(true)
			f.ui.waitFor(t, func() bool { return !showsText(page, waitsForDownloadNote) })
			f.editPage(title, page)
			blocked("during the first load")
			release()
			waitFailed()
			dirty()
			blocked("after a failed first load")

			f.spy.loadErr.Store(nil)
			fynetest.Tap(reload)
			saveable("after a load")

			release = f.holdLoads()
			f.spy.loadErr.Store(&noAnswer)
			fynetest.Tap(reload)
			blocked("during a reload")
			release()
			// A failed reload keeps the loaded values.
			waitFailed()
			saveable("after a failed reload")
			f.spy.loadErr.Store(nil)

			f.renumber("!00000002")
			saveable("after a change of the node's number")

			f.download(false)
			f.ui.waitFor(t, func() bool { return save.Disabled() })
			f.download(true)
			f.ui.waitFor(t, func() bool { return !save.Disabled() })

			f.identity.Add(1)
			f.bus.Publish(bus.TopicLocalNode, busmsg.LocalNodeInfo{})
			f.ui.waitFor(t, func() bool { return save.Disabled() })
			dirty()
			blocked("on another node")
			if !showsText(page, loadedElsewhereStatus) {
				t.Error("on another node: the status doesn't ask for a reload")
			}
			fynetest.Tap(reload)
			saveable("after a reload from the other node")

			release = f.holdLoads()
			fynetest.Tap(reload)
			f.identity.Add(1)
			release()
			f.ui.waitFor(t, func() bool {
				return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
					label, ok := object.(*widget.Label)

					return ok && strings.Contains(label.Text, "loaded")
				})
			})
			dirty()
			blocked("after a load which spans a node switch")
		})
	}
}

func TestNodeUserSettingsPageDropsEditsOfAnotherNodeOnItsOwnLoad(t *testing.T) {
	spy := &nodeSettingsActionSpy{user: licensedNode()}
	f := newUserPageFixture(t, spy)
	var identity atomic.Uint64
	f.dep.Data.CurrentNodeIdentity = identity.Load
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	f.downloading.Store(true)
	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
	f.longName().SetText("For the first node")
	identity.Store(1)
	f.downloading.Store(false)
	f.announceDownload()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })

	if got := f.longName().Text; got != "Alpha" || !f.button("Save").Disabled() {
		t.Fatalf("name %q of the other node's form", got)
	}
	if !showsText(f.page, droppedEditsStatus) {
		t.Fatal("the dropped edit isn't mentioned")
	}
}

func TestNodeChannelsSettingsPageKeepsADraftOnlyForItsNode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		switched bool
		want     string
	}{
		{"same node", false, "2 of 8 channels configured"},
		{"another node", true, "1 of 8 channels configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSaveGuardFixture(t)
			f.spy.channels = []app.NodeChannelSettings{{Name: "Alpha"}}
			f.spy.saveChannels = func() error {
				if tc.switched {
					f.identity.Add(1)
				}

				return errors.New("no answer")
			}
			f.ready.Store(true)
			page, open := newNodeChannelsSettingsPage(f.dep, &nodeSettingsSaveGate{})
			f.window = fynetest.NewTempWindow(t, page)
			f.window.Resize(fyne.NewSize(900, 900))
			open()
			f.ui.waitFor(t, func() bool { return showsText(page, "Reloaded channel settings from device.") })
			f.editPage("Channels", page)
			loads := f.spy.loadChannelsCalls.Load()

			fynetest.Tap(mustFindButtonByText(t, page, "Save"))
			// The reload which follows the failed save.
			f.ui.waitFor(t, func() bool {
				return f.spy.loadChannelsCalls.Load() > loads && !mustFindButtonByText(t, page, "Reload").Disabled()
			})
			f.ui.waitFor(t, func() bool { return showsText(page, tc.want) })
		})
	}
}

func TestNodeUserSettingsPageKeepsALicenseEditOverAReconnect(t *testing.T) {
	for _, tc := range []struct {
		name     string
		switched bool
	}{{"same node", false}, {"another node", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUserPageFixture(t, &nodeSettingsActionSpy{user: app.NodeUserSettings{LongName: "Alpha"}})
			var identity atomic.Uint64
			f.dep.Data.CurrentNodeIdentity = identity.Load
			f.build()
			f.open()
			f.ui.waitFor(t, func() bool { return !f.ham().Disabled() })
			f.ham().SetChecked(true)

			f.downloading.Store(true)
			// Twice, as the connection goes through several states.
			for range 2 {
				f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
				// Each event has to be handled here: one which comes after the
				// new load would undo it. The box is disabled after the first.
				f.ui.runNext(t)
				if !f.ham().Disabled() {
					t.Fatal("the licensed setting can be edited without a connection")
				}
			}
			if tc.switched {
				identity.Store(1)
			}
			f.downloading.Store(false)
			f.announceDownload()
			f.ui.waitFor(t, func() bool { return !f.ham().Disabled() })

			kept := !tc.switched
			if f.ham().Checked != kept || f.button("Save").Disabled() == kept {
				t.Fatalf("checked %t, save disabled %t", f.ham().Checked, f.button("Save").Disabled())
			}
			if showsText(f.page, droppedEditsStatus) != tc.switched {
				t.Fatal("wrong status about dropped edits")
			}
		})
	}
}

type failingUserSave struct{ *nodeSettingsActionSpy }

func (f failingUserSave) SaveUserSettings(ctx context.Context, target app.NodeSettingsTarget, settings app.NodeUserSettings) error {
	_ = f.nodeSettingsActionSpy.SaveUserSettings(ctx, target, settings)

	return errors.New("connection lost")
}

func TestNodeUserSettingsPageKeepsTheFailureOfACutOffSave(t *testing.T) {
	// The loss may be noticed before the save gives up, or after.
	for _, lossFirst := range []bool{true, false} {
		spy := &nodeSettingsActionSpy{user: licensedNode(), userSaves: make(chan struct{})}
		t.Run(fmt.Sprintf("loss first %t", lossFirst), func(t *testing.T) {
			f := newUserPageFixture(t, spy)
			f.dep.Actions.NodeSettings = failingUserSave{spy}
			f.build()
			f.open()
			f.ui.waitFor(t, func() bool { return f.ham().Checked })
			f.longName().SetText("Bravo")
			fynetest.Tap(f.button("Save"))
			const failed = "Save failed: connection lost"
			lose := func() {
				f.downloading.Store(true)
				f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
				f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
			}
			if lossFirst {
				lose()
			}
			spy.userSaves <- struct{}{}
			f.ui.waitFor(t, func() bool { return showsText(f.page, failed) })
			if !lossFirst {
				lose()
			}

			f.downloading.Store(false)
			f.announceDownload()
			f.ui.waitFor(t, func() bool { return f.ham().Checked && !f.ham().Disabled() })
			if !showsText(f.page, failed) {
				t.Fatal("the failure is gone")
			}
		})
	}
}

func TestNodeUserSettingsPageReportsALoadFromAnotherNodeOverAWarning(t *testing.T) {
	spy := &nodeSettingsActionSpy{user: licensedNode()}
	f := newUserPageFixture(t, spy)
	var identity atomic.Uint64
	f.dep.Data.CurrentNodeIdentity = identity.Load
	f.dep.Actions.NodeSettings = warningSaves{spy, app.NewNodeSettingsService(f.bus, &warningNode{bus: f.bus},
		f.dep.Data.CurrentConnStatus, slog.New(slog.NewTextHandler(io.Discard, nil)))}
	f.build()
	f.open()
	f.ui.waitFor(t, func() bool { return f.ham().Checked })
	f.longName().SetText("Bravo")
	fynetest.Tap(f.button("Save"))
	f.ui.waitFor(t, func() bool {
		return showsText(f.page, "Saved user settings. Node warning: Name was shortened")
	})

	f.downloading.Store(true)
	f.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	f.ui.waitFor(t, func() bool { return f.ham().Disabled() })
	identity.Store(1)
	f.announceDownload()
	f.ui.waitFor(t, func() bool { return showsText(f.page, loadedElsewhereStatus) })

	f.downloading.Store(false)
	f.announceDownload()
	f.ui.waitFor(t, func() bool { return !f.button("Reload").Disabled() && f.ham().Checked })
	if !showsText(f.page, "Reloaded user settings from device.") {
		t.Fatal("the status still asks for a reload")
	}
}
