package ui

import (
	"errors"
	"sync/atomic"
	"testing"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	waitsForConnectionNote = "These settings load once the node is connected."
	waitsForDownloadNote   = "These settings load after the node's download."
)

// showsText tells whether a visible label has the text.
func showsText(root fyne.CanvasObject, text string) bool {
	return walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		label, ok := object.(interface{ Visible() bool })

		return ok && label.Visible() && hasLabelText(object, text)
	})
}

func TestNodeTabWaitsToLoadAShownTab(t *testing.T) {
	for _, tc := range []struct {
		section, tab string
		loads        func(*nodeSettingsActionSpy) int32
	}{
		{"Radio configuration", "LoRa", func(s *nodeSettingsActionSpy) int32 { return s.loadLoRaCalls.Load() }},
		{"Radio configuration", "Channels", func(s *nodeSettingsActionSpy) int32 { return s.loadChannelsCalls.Load() }},
		{"Radio configuration", "Security", func(s *nodeSettingsActionSpy) int32 { return s.loadSecurityCalls.Load() }},
		{"Device configuration", "Display", func(s *nodeSettingsActionSpy) int32 { return s.loadDisplayCalls.Load() }},
		{"Device configuration", "Network", func(s *nodeSettingsActionSpy) int32 { return s.loadNetworkCalls.Load() }},
		{"Module configuration", "Serial", func(s *nodeSettingsActionSpy) int32 { return s.loadSerialCalls.Load() }},
	} {
		t.Run(tc.tab, func(t *testing.T) {
			f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{})
			var connected atomic.Bool
			f.dep.Data.CurrentConnStatus = func() (busmsg.ConnectionStatus, bool) {
				if connected.Load() {
					return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
				}

				return busmsg.ConnectionStatus{State: busmsg.ConnectionStateDisconnected}, true
			}
			finishDownload := f.downloading()
			tab := f.nodeTab()
			selectTabs(t, tab, tc.section)
			selectTabs(t, tab, tc.tab)
			_, item := mustFindTab(t, tab, tc.tab)
			if !showsText(item.Content, waitsForConnectionNote) {
				t.Fatal("the disconnected tab doesn't say what it waits for")
			}

			connected.Store(true)
			f.bus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
			f.ui.waitFor(t, func() bool { return showsText(item.Content, waitsForDownloadNote) })
			if tc.loads(f.spy) != 0 {
				t.Fatal("loaded in the middle of the download")
			}

			finishDownload()
			f.ui.waitFor(t, func() bool { return tc.loads(f.spy) == 1 })
			f.ui.waitFor(t, func() bool { return !mustFindButtonByText(t, item.Content, "Reload").Disabled() })
			if showsText(item.Content, waitsForDownloadNote) {
				t.Fatal("the loaded tab still waits")
			}
			f.bus.Publish(bus.TopicDownloadStatus, busmsg.DownloadStatusChanged{})
			f.change(firmware("2.8.4"))
			f.ui.run()
			selectTabs(t, tab, "Node overview")
			selectTabs(t, tab, tc.section)
			f.ui.run()
			if loads := tc.loads(f.spy); loads != 1 {
				t.Fatalf("loads: %d", loads)
			}
		})
	}
}

func TestNodeTabDoesNotRepeatAFailedLoad(t *testing.T) {
	f := newCapabilitiesFixture(t, &nodeSettingsActionSpy{serialErr: errors.New("no answer")})
	finishDownload := f.downloading()
	tab := f.nodeTab()
	selectTabs(t, tab, "Module configuration")
	selectTabs(t, tab, "Serial")
	_, item := mustFindTab(t, tab, "Serial")
	finishDownload()
	f.ui.waitFor(t, func() bool { return hasLabelText(item.Content, "Load failed: no answer") })

	finishDownload()
	f.change(firmware("2.8.4"))
	f.ui.run()
	selectTabs(t, tab, "MQTT")
	selectTabs(t, tab, "Serial")
	f.ui.run()
	if loads := f.spy.loadSerialCalls.Load(); loads != 1 {
		t.Fatalf("loads: %d", loads)
	}
}
