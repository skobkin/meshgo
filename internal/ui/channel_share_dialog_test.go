package ui

import (
	"bytes"
	"cmp"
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
	// slots are where the channels are, by default one after another.
	slots  []int
	loads  int
	during func()
}

func (s *changingShareSettings) LoadChannelSettings(context.Context, meshapp.NodeSettingsTarget) (meshapp.NodeChannelSettingsList, error) {
	s.loads++
	var list meshapp.NodeChannelSettingsList
	for i, name := range s.channels {
		if s.slots != nil {
			i = s.slots[i]
		}
		list.Channels = append(list.Channels, meshapp.NodeChannelSettings{Name: name, PSK: []byte(name)})
		list.Slots = append(list.Slots, meshapp.NodeChannelSlot{Index: i, Primary: i == 0})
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
		slots  []int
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
			loaded: []string{"Beta", "Alpha"}, slots: []int{0, 2}, checked: "2. Alpha", loads: 1,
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
			settings := &changingShareSettings{channels: tc.loaded, slots: tc.slots}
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

func TestSharedChannelIndexTellsChannelsApart(t *testing.T) {
	const longFast, mediumFast = 0, 4
	psk := func(b byte) []byte { return bytes.Repeat([]byte{b}, 16) }
	primary := domain.ChannelConfig{Index: 0, Primary: true, Name: "Main", Key: psk(1)}
	channel := func(slot int, name string, key []byte) domain.ChannelConfig {
		return domain.ChannelConfig{Index: slot, Name: name, Key: key}
	}
	twins := []domain.ChannelConfig{primary, channel(2, "Ops", psk(2)), channel(3, "Ops", psk(3))}
	unnamed := []domain.ChannelConfig{primary, channel(2, "", psk(2)), channel(4, "", psk(3))}
	tests := []struct {
		name string
		// synced is the list the chats follow, nil if there was none yet.
		synced, loaded []domain.ChannelConfig
		preset         int32
		slot           int
		// title is the one of the chat without a synced list.
		title string
		want  int
		ok    bool
	}{
		{name: "first of two with one name", synced: twins, loaded: twins, slot: 2, want: 1, ok: true},
		{name: "second of two with one name", synced: twins, loaded: twins, slot: 3, want: 2, ok: true},
		{
			name:   "swapped with its namesake",
			synced: twins, loaded: []domain.ChannelConfig{primary, channel(2, "Ops", psk(3)), channel(3, "Ops", psk(2))},
			slot: 2,
		},
		{
			name:   "namesake in a slot which was disabled",
			synced: twins, loaded: []domain.ChannelConfig{primary, channel(1, "Ops", psk(3)), channel(3, "Ops", psk(2))},
			slot: 2,
		},
		{
			name:   "same name and key twice",
			synced: []domain.ChannelConfig{primary, channel(2, "Ops", psk(2)), channel(5, "Ops", psk(2))},
			loaded: []domain.ChannelConfig{primary, channel(2, "Ops", psk(2)), channel(5, "Ops", psk(2))},
			slot:   5, want: 2, ok: true,
		},
		{name: "unnamed", synced: unnamed, loaded: unnamed, slot: 2, want: 1, ok: true},
		{name: "another unnamed", synced: unnamed, loaded: unnamed, slot: 4, want: 2, ok: true},
		{name: "unnamed after another preset", synced: unnamed, loaded: unnamed, preset: mediumFast, slot: 2},
		{
			name:   "unnamed with another key",
			synced: unnamed, loaded: []domain.ChannelConfig{primary, channel(2, "", psk(9)), channel(4, "", psk(3))},
			slot: 2,
		},
		{
			name:   "key of a primary which is not first",
			synced: []domain.ChannelConfig{channel(0, "Ops", nil), {Index: 1, Primary: true, Name: "Main", Key: psk(1)}},
			loaded: []domain.ChannelConfig{channel(0, "Ops", nil), {Index: 1, Primary: true, Name: "Main", Key: psk(1)}},
			slot:   0, want: 0, ok: true,
		},
		{name: "not synced", loaded: twins, slot: 3, title: "Ops", want: 2, ok: true},
		{name: "not synced, unnamed", loaded: unnamed, slot: 4, title: "LongFast", want: 2, ok: true},
		{name: "not synced, no title", loaded: unnamed, slot: 4, title: "channel:4", want: 2, ok: true},
		{name: "not synced, another name", loaded: twins, slot: 3, title: "Main"},
		{name: "not synced, disabled", loaded: twins, slot: 1, title: "Ops"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := domain.NewChatStore()
			if tc.synced != nil {
				store.ApplyChannelPlan(domain.PlanChannelMoves(nil, domain.NewChannelSet(tc.synced, "LongFast"), nil))
			}
			var loaded meshapp.NodeChannelSettingsList
			for _, c := range tc.loaded {
				loaded.Channels = append(loaded.Channels, meshapp.NodeChannelSettings{Name: c.Name, PSK: c.Key})
				loaded.Slots = append(loaded.Slots, meshapp.NodeChannelSlot{Index: c.Index, Primary: c.Primary})
			}
			lora := meshapp.NodeLoRaSettings{UsePreset: true, ModemPreset: cmp.Or(tc.preset, longFast)}

			got, ok := sharedChannelIndex(store, loaded, lora, domain.Chat{Key: domain.ChatKeyForChannel(tc.slot), Title: tc.title})

			if ok != tc.ok || (ok && got != tc.want) {
				t.Fatalf("got %d, %v, want %d, %v", got, ok, tc.want, tc.ok)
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
