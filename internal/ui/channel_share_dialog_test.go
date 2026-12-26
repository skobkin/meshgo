package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// changingShareSettings lets something happen while the share dialog is loading.
type changingShareSettings struct {
	NodeSettingsAction
	channels []string
	loads    int
	during   func()
}

func (s *changingShareSettings) LoadChannelSettings(context.Context, meshapp.NodeSettingsTarget) (meshapp.NodeChannelSettingsList, error) {
	s.loads++
	var list meshapp.NodeChannelSettingsList
	for _, name := range s.channels {
		list.Channels = append(list.Channels, meshapp.NodeChannelSettings{Name: name})
	}

	return list, nil
}

func (s *changingShareSettings) LoadLoRaSettings(context.Context, meshapp.NodeSettingsTarget) (meshapp.NodeLoRaSettings, error) {
	if s.during != nil {
		s.during()
	}

	return meshapp.NodeLoRaSettings{}, nil
}

// shareTest is what the share dialog reads of the app.
type shareTest struct {
	store *domain.ChatStore
	known []domain.ChannelSlot
	node  string
	state busmsg.ConnectionState
	ready bool
}

func TestChannelShareFollowsTheDevice(t *testing.T) {
	alpha, beta := testChannel{0, "Alpha"}, testChannel{1, "Beta"}
	tests := []struct {
		name string
		// before happens between opening the menu and choosing the entry.
		before func(*shareTest)
		during func(*shareTest)
		loaded []string
		// checked is the only selected channel, message is shown in its place.
		checked, message string
		loads            int
	}{
		{name: "unchanged", loaded: []string{"Alpha", "Beta"}, checked: "1. Alpha", loads: 1},
		{
			name:   "moved before",
			before: func(s *shareTest) { setChannels(s.store, s.known, testChannel{0, "Beta"}, testChannel{1, "Alpha"}) },
			loaded: []string{"Beta", "Alpha"}, checked: "2. Alpha", loads: 1,
		},
		{
			name:   "disabled slot before it",
			before: func(s *shareTest) { setChannels(s.store, s.known, testChannel{0, "Beta"}, testChannel{2, "Alpha"}) },
			loaded: []string{"Beta", "Alpha"}, checked: "2. Alpha", loads: 1,
		},
		{
			name:    "removed before",
			before:  func(s *shareTest) { setChannels(s.store, s.known, beta) },
			message: removedChannelShareMessage,
		},
		{
			name:    "menu from before a reconnect",
			before:  func(s *shareTest) { s.ready = false },
			message: loadingChannelsShareMessage,
		},
		{
			name:   "moved while loading",
			during: func(s *shareTest) { setChannels(s.store, s.known, testChannel{0, "Beta"}, testChannel{1, "Alpha"}) },
			loaded: []string{"Alpha", "Beta"}, message: changedChannelsShareMessage, loads: 1,
		},
		{
			name:   "removed while loading",
			during: func(s *shareTest) { setChannels(s.store, s.known, beta) },
			loaded: []string{"Alpha", "Beta"}, message: removedChannelShareMessage, loads: 1,
		},
		{
			name:   "another node",
			during: func(s *shareTest) { s.node = otherNode },
			loaded: []string{"Alpha", "Beta"}, message: changedChannelsShareMessage, loads: 1,
		},
		{
			name:   "reconnected and still loading",
			during: func(s *shareTest) { s.ready = false },
			loaded: []string{"Alpha", "Beta"}, message: changedChannelsShareMessage, loads: 1,
		},
		{
			name:   "disconnected",
			during: func(s *shareTest) { s.state = busmsg.ConnectionStateReconnecting },
			loaded: []string{"Alpha", "Beta"}, message: changedChannelsShareMessage, loads: 1,
		},
		{
			name:   "settings of other channels",
			loaded: []string{"Beta", "Gamma"}, message: changedChannelsShareMessage, loads: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if raceDetectorEnabled {
				t.Skip("Fyne GUI interaction tests are not stable under the race detector")
			}
			ui := useQueuedUI(t)
			s := &shareTest{
				store: domain.NewChatStore(), node: "!00000001", state: busmsg.ConnectionStateConnected, ready: true,
			}
			s.known = setChannels(s.store, nil, alpha, beta)
			s.store.AppendMessage(incomingMessage("channel:0", "1", "in alpha", time.Now()))
			window := fynetest.NewTempWindow(t, widget.NewLabel(""))
			window.Resize(fyne.NewSize(900, 600))
			settings := &changingShareSettings{channels: tc.loaded}
			if tc.during != nil {
				settings.during = func() { tc.during(s) }
			}
			dep := RuntimeDependencies{
				Data: DataDependencies{
					ChatStore:   s.store,
					LocalNodeID: func() string { return s.node },
					CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
						return busmsg.ConnectionStatus{State: s.state}, true
					},
					CurrentDownloadStatus: func() busmsg.DownloadStatus {
						return busmsg.DownloadStatus{ChannelsReady: s.ready}
					},
				},
				Actions: ActionDependencies{NodeSettings: settings},
				UIHooks: UIHooks{CurrentWindow: func() fyne.Window { return window }},
			}
			if tc.before != nil {
				tc.before(s)
			}

			handleChannelShareAction(window, dep, domain.Chat{Key: "channel:0", Type: domain.ChatTypeChannel}, 0)

			var checked []string
			var message string
			ui.waitFor(t, func() bool {
				var offered bool
				offered, checked, message = shownShareDialog(window)

				return offered || message != ""
			})
			var want []string
			if tc.checked != "" {
				want = []string{tc.checked}
			}
			if !slices.Equal(checked, want) || message != tc.message || settings.loads != tc.loads {
				t.Fatalf("expected %v or %q after %d loads, got %v, %q and %d",
					want, tc.message, tc.loads, checked, message, settings.loads)
			}
		})
	}
}

// shownShareDialog tells whether channels are offered, which are selected, or
// what is shown in their place.
func shownShareDialog(window fyne.Window) (offered bool, checked []string, message string) {
	say := func(text string) {
		for _, known := range []string{removedChannelShareMessage, loadingChannelsShareMessage, changedChannelsShareMessage} {
			if strings.Contains(text, known) {
				message = known
			}
		}
	}
	for _, overlay := range window.Canvas().Overlays().List() {
		for _, object := range fynetest.LaidOutObjects(overlay) {
			switch o := object.(type) {
			case *widget.Check:
				offered = true
				if o.Checked {
					checked = append(checked, o.Text)
				}
			case *widget.Label:
				say(o.Text)
			case *widget.RichText:
				say(richTextSegmentsText(o.Segments))
			}
		}
	}

	return offered, checked, message
}
