package ui

import (
	"errors"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// newDownload has the node download again, as after a save or an import.
func (p *channelSlotsPage) newDownload() {
	p.t.Helper()
	for _, ready := range []bool{false, true} {
		p.setReady(ready)
		// The page listens to the download twice.
		p.f.ui.runWhenQueued(p.t, 2)
	}
}

func (p *channelSlotsPage) disabled(button string) bool {
	p.t.Helper()

	return mustFindButtonByText(p.t, p.page, button).Disabled()
}

func (p *channelSlotsPage) assertNothingUnsaved() {
	p.t.Helper()
	if !p.disabled("Save") || !p.disabled("Cancel") {
		p.t.Fatal("the page has unsaved edits")
	}
}

func (p *channelSlotsPage) waitForText(text string) {
	p.t.Helper()
	p.f.ui.waitFor(p.t, func() bool { return showsText(p.page, text) })
}

func (p *channelSlotsPage) waitForLoads(count int32) {
	p.t.Helper()
	p.f.ui.waitFor(p.t, func() bool { return p.node.loadChannelsCalls.Load() == count })
}

func (p *channelSlotsPage) assertLoads(count int32) {
	p.t.Helper()
	// A load which should not have started would be counted by now.
	p.f.ui.settle(p.t)
	if got := p.node.loadChannelsCalls.Load(); got != count {
		p.t.Fatalf("%d loads, want %d", got, count)
	}
}

func TestNodeChannelsPageRefusesToUndoChangesMadeElsewhere(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A", 1: "B"})
	p.add("D")
	p.node.setChannel(2, "C")

	// Saving again is refused again.
	for range 2 {
		p.save(nodeChannelsChangedStatus)
		if got, want := p.node.layout(), "A0 B1 C2"; got != want {
			t.Fatalf("node %q, want %q", got, want)
		}
		if !showsText(p.page, "3 of 8 channels configured") || p.disabled("Save") {
			t.Fatal("the edit is gone")
		}
	}
	p.assertLoads(1)
	if p.errorDialogs != 0 {
		t.Fatal("an error dialog was shown")
	}

	fynetest.Tap(mustFindButtonByText(t, p.page, "Reload"))
	p.waitForText("Reloaded channel settings from device.")
	p.add("D")
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "A0 B1 C2 D3"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageKeepsAForeignChangeAfterAFailedSave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A", 1: "B"})
	p.add("D")
	p.node.loseCommit = true
	p.node.onLostCommit = func() {
		p.node.channels[5].Role = p.node.channels[1].Role
		p.node.channels[5].Settings = p.node.channels[1].Settings
	}
	p.save("Save failed: commit edit settings: device reported settings failure. " + nodeChannelsChangedHint)

	p.save(nodeChannelsChangedStatus)
	if got, want := p.node.layout(), "A0 B1 D2 B5"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageRefreshesAnUntouchedList(t *testing.T) {
	for _, tc := range []struct {
		name     string
		switched bool
	}{{"same node", false}, {"another node", true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := openChannelSlotsPage(t, map[int]string{0: "A"})
			p.node.setChannel(1, "B")
			if tc.switched {
				p.identity.Store(1)
			}
			p.newDownload()
			if showsText(p.page, loadedElsewhereStatus) != tc.switched {
				t.Fatal("wrong status about the other node")
			}
			p.open()
			p.waitForText("2 of 8 channels configured")
			p.assertNothingUnsaved()
			p.waitForText("Reloaded channel settings from device.")

			p.add("C")
			p.save("Saved channel settings.")
		})
	}
}

func TestNodeChannelsPageDoesNotRefreshOverUnsavedEdits(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.setChannel(1, "B")
	p.newDownload()
	p.open()
	// A started load would have disabled Save.
	if p.disabled("Save") {
		t.Fatal("a load has started")
	}
	p.assertLoads(1)

	fynetest.Tap(mustFindButtonByText(t, p.page, "Cancel"))
	p.waitForText("2 of 8 channels configured")
	p.assertNothingUnsaved()
}

func TestNodeChannelsPageRefreshesAfterASave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.holdSave = make(chan struct{})
	fynetest.Tap(mustFindButtonByText(t, p.page, "Save"))
	// The download ends before the save does.
	p.newDownload()
	p.open()
	p.assertLoads(1)

	release := holdChannelLoads(p)
	close(p.node.holdSave)
	p.waitForText("Saved channel settings.")
	p.waitForLoads(2)
	// The refresh brings something to see.
	p.node.setChannel(5, "F")
	release()
	p.waitForText("3 of 8 channels configured")
	// The save's status is still true after the refresh.
	p.waitForText("Saved channel settings.")
}

func TestNodeChannelsPageRefreshesAfterAnotherLoad(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	release := holdChannelLoads(p)
	fynetest.Tap(mustFindButtonByText(t, p.page, "Reload"))
	p.waitForLoads(2)
	p.newDownload()
	p.open()
	p.assertLoads(2)

	release()
	p.waitForLoads(3)
}

func holdChannelLoads(p *channelSlotsPage) (release func()) {
	hold := make(chan struct{})
	p.node.holdLoads.Store(&hold)

	return func() {
		p.node.holdLoads.Store(nil)
		close(hold)
	}
}

func TestNodeChannelsPageDropsARefreshWhichAnEditHasOvertaken(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A", 1: "B"})
	release := holdChannelLoads(p)
	p.newDownload()
	p.open()
	p.waitForLoads(2)
	fynetest.Tap(p.rowButton(theme.MoveUpIcon(), 1))
	p.node.setChannel(2, "C")
	release()
	p.f.ui.waitFor(t, func() bool { return !p.disabled("Save") })

	if !showsText(p.page, "2 of 8 channels configured") {
		t.Fatal("the edited list was replaced")
	}
	p.save(nodeChannelsChangedStatus)
	if got, want := p.node.layout(), "A0 B1 C2"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageRefreshUnderAnOpenDialog(t *testing.T) {
	const dropped = "The channel list was reloaded, so the edit was dropped. Edit the channel again."
	for _, tc := range []struct {
		name    string
		changed bool
		change  func(*channelSlotsNode)
	}{
		{"nothing new", false, func(*channelSlotsNode) {}},
		{"another channel", true, func(n *channelSlotsNode) { n.setChannel(2, "C") }},
		{"a channel in another slot", true, func(n *channelSlotsNode) {
			n.removeChannel(1)
			n.setChannel(2, "B")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := openChannelSlotsPage(t, map[int]string{0: "A", 1: "B"})
			fynetest.Tap(p.rowButton(theme.DocumentCreateIcon(), 1))
			p.nameEntry().SetText("X")
			tc.change(p.node)
			release := holdChannelLoads(p)
			p.newDownload()
			p.open()
			p.waitForLoads(2)
			release()
			// The result of the refresh.
			p.f.ui.runNext(t)
			fynetest.Tap(p.dialogButton("Save"))

			if showsText(p.page, dropped) != tc.changed || p.disabled("Save") != tc.changed {
				t.Fatalf("dropped %t, save disabled %t", showsText(p.page, dropped), p.disabled("Save"))
			}
		})
	}
}

// hasRowTitle tells whether a channel row has the title.
func hasRowTitle(page fyne.CanvasObject, title string) bool {
	return walkCanvasObjects(page, func(object fyne.CanvasObject) bool {
		text, ok := object.(*widget.RichText)

		return ok && text.String() == title
	})
}

func TestNodeChannelsPageSavesAgainAfterTheNodeChangedAName(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.node.blankDefault = true
	p.add("Default")
	p.save("Saved channel settings.")
	if !hasRowTitle(p.page, "2. Default") {
		t.Fatal("no row with the added name")
	}
	p.newDownload()
	p.open()
	// The name is gone once the page is refreshed.
	p.f.ui.waitFor(t, func() bool { return !hasRowTitle(p.page, "2. Default") })

	p.add("B")
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "A0 1 B2"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageShowsChangesMadeWhileHidden(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
	setReady := f.downloads()
	setReady(true)
	node := newChannelSlotsNode(t, f, map[int]string{0: "A"})
	tab := f.nodeTab()
	selectTabs(t, tab, "Radio configuration", "Channels")
	_, item := mustFindTab(t, tab, "Channels")
	f.ui.waitFor(t, func() bool { return showsText(item.Content, "1 of 8 channels configured") })
	selectTabs(t, tab, "Node overview")

	node.setChannel(1, "B")
	for _, ready := range []bool{false, true} {
		setReady(ready)
		// Nothing shows that a hidden page has noticed, so let everything run.
		for range 2 {
			f.ui.settle(t)
			f.ui.run()
		}
	}
	if loads := node.loadChannelsCalls.Load(); loads != 1 {
		t.Fatalf("loads while hidden: %d", loads)
	}

	selectTabs(t, tab, "Radio configuration")
	f.ui.waitFor(t, func() bool { return showsText(item.Content, "2 of 8 channels configured") })
}

func TestNodeChannelsPageKeepsADroppedRefreshInMind(t *testing.T) {
	for _, tc := range []struct {
		name     string
		switched bool
	}{{"same node", false}, {"another node", true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := openChannelSlotsPage(t, map[int]string{0: "A"})
			release := holdChannelLoads(p)
			if tc.switched {
				p.identity.Store(1)
			}
			p.node.setChannel(1, "B")
			p.node.setChannel(2, "C")
			p.newDownload()
			p.open()
			p.waitForLoads(2)
			p.add("D")
			release()
			// The result of the refresh.
			p.f.ui.runNext(t)

			// What is shown is still the old list, which another node must not get.
			if !showsText(p.page, "2 of 8 channels configured") || p.disabled("Save") != tc.switched {
				t.Fatalf("save disabled %t", p.disabled("Save"))
			}
			fynetest.Tap(mustFindButtonByText(t, p.page, "Cancel"))
			p.waitForText("3 of 8 channels configured")
			p.assertNothingUnsaved()
			p.assertLoads(3)
		})
	}
}

func TestNodeChannelsPageLoadsAfterCancelOfARefusedSave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.setChannel(1, "B")
	p.node.setChannel(2, "C")
	p.save(nodeChannelsChangedStatus)

	fynetest.Tap(mustFindButtonByText(t, p.page, "Cancel"))
	p.waitForText("3 of 8 channels configured")
	// The refresh leaves the later status alone.
	p.waitForText("Local edits reverted.")
}

func TestNodeChannelsPageLoadsAfterEditsAreUndoneByHand(t *testing.T) {
	for _, tc := range []struct {
		name string
		// fail has the save of the added channel fail, and returns its status.
		fail func(*channelSlotsNode) string
	}{
		{"refused save", func(n *channelSlotsNode) string {
			n.setChannel(1, "B")

			return nodeChannelsChangedStatus
		}},
		{"failed save", func(n *channelSlotsNode) string {
			n.loseCommit = true
			n.onLostCommit = func() {
				n.channels[5] = &generated.Channel{Index: 5, Role: generated.Channel_SECONDARY, Settings: &generated.ChannelSettings{Name: "F"}}
			}

			return "Save failed: commit edit settings: device reported settings failure. " + nodeChannelsChangedHint
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := openChannelSlotsPage(t, map[int]string{0: "A"})
			p.add("D")
			p.save(tc.fail(p.node))
			loads := p.node.loadChannelsCalls.Load()

			fynetest.Tap(p.rowButton(theme.DeleteIcon(), 1))
			p.waitForText("Reloaded channel settings from device.")
			p.waitForLoads(loads + 1)
			p.assertNothingUnsaved()
		})
	}
}

func TestNodeChannelsPageReplacesAFailedReloadStatus(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	fynetest.Tap(mustFindButtonByText(t, p.page, "Reload"))
	p.waitForText("Reload failed: no answer")
	p.node.loadErr.Store(nil)

	p.newDownload()
	p.open()
	p.waitForText("Reloaded channel settings from device.")
}

func TestNodeChannelsPageReplacesTheStatusOfAReloadWhileDisconnected(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.offline.Store(true)
	fynetest.Tap(mustFindButtonByText(t, p.page, "Reload"))
	p.waitForText("Reload from device is unavailable while disconnected.")

	p.offline.Store(false)
	p.newDownload()
	p.open()
	p.waitForText("Reloaded channel settings from device.")
}

func TestNodeChannelsPageDoesNotRefreshDuringADownload(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.setReady(false)
	p.f.ui.runWhenQueued(t, 2)
	p.open()
	p.assertLoads(1)

	p.setReady(true)
	p.f.ui.runWhenQueued(t, 2)
	p.open()
	p.waitForLoads(2)
}

func TestNodeChannelsPageTriesAFailedRefreshAgain(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.node.setChannel(1, "B")
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.newDownload()
	p.open()
	p.waitForLoads(2)
	release()
	// The failure. It doesn't start another load by itself.
	p.f.ui.runNext(t)
	p.assertLoads(2)

	p.node.loadErr.Store(nil)
	p.open()
	p.waitForText("2 of 8 channels configured")
	p.assertNothingUnsaved()
}

// The save has written the channel, but neither it nor the load which follows
// learns that, as when the connection is lost.
func TestNodeChannelsPageSavesALaterEditAfterAFailedSaveAndLoad(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.loseCommit = true
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.save("Save failed: commit edit settings: device reported settings failure")
	p.waitForLoads(2)
	release()
	// The failure of the load.
	p.f.ui.runNext(t)
	p.node.loadErr.Store(nil)

	fynetest.Tap(p.rowButton(theme.MoveUpIcon(), 1))
	p.newDownload()
	p.open()
	p.waitForLoads(3)
	p.f.ui.waitFor(t, func() bool { return !p.disabled("Save") })
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "D0 A1"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

// An edit made before the page is refreshed keeps the name which was saved.
func TestNodeChannelsPageSavesAnEditMadeBeforeTheChangedNameIsLoaded(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.node.blankDefault = true
	p.add("Default")
	p.save("Saved channel settings.")

	p.add("B")
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "A0 1 B2"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

// The refused save sees the page's own earlier write, not another client's.
func TestNodeChannelsPageKeepsTheDraftOfASaveRefusedForItsOwnWrite(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.loseCommit = true
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.save("Save failed: commit edit settings: device reported settings failure")
	p.waitForLoads(2)
	release()
	// The failure of the load.
	p.f.ui.runNext(t)

	// The edit starts another load, which fails too.
	release = holdChannelLoads(p)
	fynetest.Tap(p.rowButton(theme.MoveUpIcon(), 1))
	p.waitForLoads(3)
	release()
	p.f.ui.runNext(t)
	p.node.loadErr.Store(nil)

	p.save("Reloaded channel settings from device.")
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "D0 A1"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageRepeatsAFailedSaveOnALicensedNode(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	licensed := true
	p.f.set(app.NodeCapabilitiesSource{Licensed: &licensed})
	p.add("D")
	p.node.dropKeys, p.node.loseCommit = true, true
	release := holdChannelLoads(p)
	const failed = "Save failed: commit edit settings: device reported settings failure"
	p.save(failed)
	p.waitForLoads(2)
	release()
	// The result of the load.
	p.f.ui.runNext(t)
	if !showsText(p.page, failed) {
		t.Fatal("the dropped key passes for a change made elsewhere")
	}

	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "A0 D1"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

func TestNodeChannelsPageCancelDuringTheLoadAfterAFailedSave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.loseCommit = true
	release := holdChannelLoads(p)
	p.save("Save failed: commit edit settings: device reported settings failure")
	p.waitForLoads(2)
	fynetest.Tap(mustFindButtonByText(t, p.page, "Cancel"))
	release()

	// The node has the channel, and there are no edits to keep over it.
	p.waitForText("2 of 8 channels configured")
	p.assertNothingUnsaved()
}

// The second save fails before it writes anything, so the node still has what
// the first one has written.
func TestNodeChannelsPageKnowsTheWritesOfSeveralFailedSaves(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.loseCommit = true
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.save("Save failed: commit edit settings: device reported settings failure")
	p.waitForLoads(2)
	release()
	// The failure of the load.
	p.f.ui.runNext(t)

	// The edit starts another load, which fails too.
	release = holdChannelLoads(p)
	fynetest.Tap(p.rowButton(theme.MoveUpIcon(), 1))
	p.waitForLoads(3)
	release()
	p.f.ui.runNext(t)
	p.node.loadErr.Store(nil)

	release = holdChannelLoads(p)
	p.node.saveErr = noAnswer
	p.save("Save failed: no answer")
	p.node.saveErr = nil
	p.waitForLoads(4)
	release()
	// The result of the load.
	p.f.ui.runNext(t)
	if !showsText(p.page, "Save failed: no answer") {
		t.Fatal("the page's own write passes for a change made elsewhere")
	}

	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "D0 A1"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

// The node restarts on the commit, so the page is offline when the save ends.
func TestNodeChannelsPageAfterAnUnconfirmedSave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.cutCommit = true
	p.node.onLostCommit = func() { p.offline.Store(true) }
	p.save(nodeSettingsUnconfirmedStatus)
	if p.errorDialogs != 0 {
		t.Fatalf("%d error dialogs", p.errorDialogs)
	}

	p.offline.Store(false)
	p.newDownload()
	p.open()
	p.waitForText("Reloaded channel settings from device.")
	p.assertNothingUnsaved()
}

// The load which follows the unconfirmed save fails, and the draft is edited
// before a later one shows what the node has. The next save must not take the
// page's own write for a change made elsewhere.
func TestNodeChannelsPageSavesAgainAfterAnUnconfirmedSave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.cutCommit = true
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.save(nodeSettingsUnconfirmedStatus)
	p.waitForLoads(2)
	release()
	// The failure of the load.
	p.f.ui.runNext(t)
	p.node.loadErr.Store(nil)

	fynetest.Tap(p.rowButton(theme.MoveUpIcon(), 1))
	p.newDownload()
	p.open()
	p.waitForLoads(3)
	p.f.ui.waitFor(t, func() bool { return !p.disabled("Save") })
	p.save("Saved channel settings.")
	if got, want := p.node.layout(), "D0 A1"; got != want {
		t.Fatalf("node %q, want %q", got, want)
	}
}

// Both saves end with the same text, and the load which follows the second one
// must not take it for the first one's.
func TestNodeChannelsPageKeepsTheNoticeOfASecondUnconfirmedSave(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.cutCommit = true
	p.node.onLostCommit = func() { p.offline.Store(true) }
	p.save(nodeSettingsUnconfirmedStatus)
	p.offline.Store(false)
	p.newDownload()
	p.open()
	p.waitForText("Reloaded channel settings from device.")

	p.add("E")
	p.node.cutCommit, p.node.onLostCommit = true, nil
	release := holdChannelLoads(p)
	p.save(nodeSettingsUnconfirmedStatus)
	p.waitForLoads(3)
	release()
	// The result of the load.
	p.f.ui.runNext(t)
	p.assertNothingUnsaved()
	if !showsText(p.page, nodeSettingsUnconfirmedStatus) {
		t.Fatal("the notice is gone")
	}
}

// The node restarts under the load which follows the save.
func TestNodeChannelsPageReplacesTheNoticeAfterAFailedLoad(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.cutCommit = true
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.save(nodeSettingsUnconfirmedStatus)
	p.waitForLoads(2)
	release()
	// The failure of the load.
	p.f.ui.runNext(t)
	p.node.loadErr.Store(nil)

	p.newDownload()
	p.open()
	p.waitForText("Reloaded channel settings from device.")
}

// A load which fails while the page shows another status must not have the
// next one leave that status in place.
func TestNodeChannelsPageReplacesARefusalAfterAFailedLoad(t *testing.T) {
	p := openChannelSlotsPage(t, map[int]string{0: "A"})
	p.add("D")
	p.node.cutCommit = true
	noAnswer := errors.New("no answer")
	p.node.loadErr.Store(&noAnswer)
	release := holdChannelLoads(p)
	p.save(nodeSettingsUnconfirmedStatus)
	p.waitForLoads(2)
	release()
	// The failure of the load.
	p.f.ui.runNext(t)

	p.node.setChannel(2, "X")
	release = holdChannelLoads(p)
	p.save(nodeChannelsChangedStatus)
	p.waitForLoads(3)
	release()
	p.f.ui.runNext(t)
	p.node.loadErr.Store(nil)

	p.node.removeChannel(2)
	p.newDownload()
	p.open()
	p.waitForText("Reloaded channel settings from device.")
}
