package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// channelLayout writes the channels of a node or of a list as "A0 C2".
func channelLayout(channels []*generated.Channel) string {
	var out []string
	for _, channel := range channels {
		if channel.GetRole() == generated.Channel_DISABLED {
			continue
		}
		out = append(out, fmt.Sprintf("%s%d", channel.GetSettings().GetName(), channel.GetIndex()))
	}

	return strings.Join(out, " ")
}

// setChannelLayout gives the node the channels of a layout such as "A0 C2".
func setChannelLayout(node *settingsNode, layout string) {
	for _, item := range strings.Fields(layout) {
		index := int(item[len(item)-1] - '0')
		role := generated.Channel_SECONDARY
		if index == 0 {
			role = generated.Channel_PRIMARY
		}
		node.channels[index] = &generated.Channel{
			Index:    int32(index), //nolint:gosec // a slot number
			Role:     role,
			Settings: &generated.ChannelSettings{Name: item[:len(item)-1]},
		}
	}
}

// editChannelList returns the list of names, taking loaded channels by their
// name. "C=X" is channel C renamed to X, and "+D" is a new channel.
func editChannelList(loaded []NodeChannelSettings, names string) []NodeChannelSettings {
	var out []NodeChannelSettings
	for _, name := range strings.Fields(names) {
		if added, ok := strings.CutPrefix(name, "+"); ok {
			out = append(out, NodeChannelSettings{Name: added})

			continue
		}
		name, renamed, _ := strings.Cut(name, "=")
		index := slices.IndexFunc(loaded, func(c NodeChannelSettings) bool { return c.Name == name })
		channel := loaded[index]
		if renamed != "" {
			channel.Name = renamed
		}
		out = append(out, channel)
	}

	return out
}

func channelNames(channels []NodeChannelSettings) string {
	names := make([]string, 0, len(channels))
	for _, channel := range channels {
		names = append(names, channel.Name)
	}

	return strings.Join(names, " ")
}

func TestSaveChannelSettingsKeepsChannelsInTheirSlots(t *testing.T) {
	const full = "A0 C2 E3 F4 G5 H6 I7"
	tests := []struct {
		name   string
		node   string
		list   string
		want   string
		page   string
		writes int
	}{
		{name: "change after a gap", node: "A0 C2", list: "A C=X", want: "A0 X2", page: "A X", writes: 1},
		{name: "delete after a gap", node: "A0 C2", list: "A", want: "A0", page: "A", writes: 1},
		{name: "add after a gap", node: "A0 C2", list: "A C +D", want: "A0 C2 D3", page: "A C D", writes: 1},
		{name: "add into a gap", node: "A0 C2", list: "A +D C", want: "A0 D1 C2", page: "A D C", writes: 1},
		{name: "swap", node: "A0 C2", list: "C A", want: "C0 A2", page: "C A", writes: 2},
		{name: "reorder", node: "A0 B1 C4", list: "A C B", want: "A0 C1 B4", page: "A C B", writes: 2},
		{name: "delete in the middle", node: "A0 B1 C2", list: "A C", want: "A0 C2", page: "A C", writes: 1},
		{name: "delete the primary", node: "A0 B1 C2", list: "B C", want: "B0 C2", page: "B C", writes: 2},
		{name: "new primary", node: "A0 C2", list: "+D A C", want: "D0 A1 C2", page: "D A C", writes: 2},
		{name: "no gap to add into", node: "A0 B1 C2", list: "A +D B C", want: "A0 D1 B2 C3", page: "A D B C", writes: 3},
		{name: "add at the end of a full tail", node: full, list: "A C E F G H I +D", want: "A0 D1 C2 E3 F4 G5 H6 I7", page: "A D C E F G H I", writes: 1},
		{name: "clear and add", node: "A0 B1 C4", list: "+D", want: "D0", page: "D", writes: 3},
		{name: "full list reordered", node: "A0 B1 C2 D3 E4 F5 G6 H7", list: "H A B C D E F G", want: "H0 A1 B2 C3 D4 E5 F6 G7", page: "H A B C D E F G", writes: 8},
		{name: "clear", node: "A0 C2", list: "", want: "", page: "", writes: 2},
		{name: "unchanged", node: "A0 C2", list: "A C", want: "A0 C2", page: "A C", writes: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.storeWrites = true
			setChannelLayout(node, tc.node)
			loaded, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			list := loaded
			list.Channels = editChannelList(loaded.Channels, tc.list)
			if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
				t.Fatalf("save: %v", err)
			}
			if got := channelLayout(node.channels); got != tc.want {
				t.Fatalf("node: %q, want %q", got, tc.want)
			}
			if got := countSetChannels(node.written()); got != tc.writes {
				t.Fatalf("%d channels written, want %d", got, tc.writes)
			}

			// The page goes on with the placed list.
			list.Channels = PlaceNodeChannels(list.Channels, list.MaxSlots)
			if got := channelNames(list.Channels); got != tc.page {
				t.Fatalf("page: %q, want %q", got, tc.page)
			}
			node.sent = nil
			if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
				t.Fatalf("save again: %v", err)
			}
			if got := countSetChannels(node.written()); got != 0 {
				t.Fatalf("%d channels written again", got)
			}
			if len(list.Channels) == 0 {
				return
			}
			renamed := slices.IndexFunc(list.Channels, func(c NodeChannelSettings) bool { return c.Name == "C" })
			if renamed < 0 {
				renamed = len(list.Channels) - 1
			}
			list.Channels[renamed].Name = "Z"
			if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
				t.Fatalf("save a rename: %v", err)
			}
			if got := countSetChannels(node.written()); got != 1 {
				t.Fatalf("a rename wrote %d channels", got)
			}
		})
	}
}

// The edit dialog makes a new value, which takes the slot over with the rest.
func TestEditedChannelStaysInItsSlot(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	setChannelLayout(node, "A0 C2")
	list, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	list.Channels[1] = NodeChannelSettings{Name: "X"}.WithHiddenFieldsOf(list.Channels[1])
	if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := channelLayout(node.channels); got != "A0 X2" || countSetChannels(node.written()) != 1 {
		t.Fatalf("node %q after %d writes", got, countSetChannels(node.written()))
	}
}

func countSetChannels(written []sentAdmin) int {
	count := 0
	for _, sent := range written {
		if sent.message.GetSetChannel() != nil {
			count++
		}
	}

	return count
}

func TestSaveChannelSettingsRepeatedAfterAPartialFailure(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	setChannelLayout(node, "A0 B1 C2")
	loaded, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	list := loaded
	list.Channels = editChannelList(loaded.Channels, "A +D B C")
	// The page hasn't loaded anew, so the check sees what the save has written.
	list.Loaded, list.CheckLoaded = loaded.Channels, true
	writes := 0
	node.hook = func(sent sentAdmin) bool {
		if sent.message.GetSetChannel() == nil {
			return false
		}
		writes++
		if writes < 2 {
			return false
		}
		node.status(sent.id, domain.MessageStatusFailed)

		return true
	}
	if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err == nil {
		t.Fatal("the save must fail")
	}
	node.hook = nil
	if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
		t.Fatalf("save again: %v", err)
	}
	if got, want := channelLayout(node.channels), "A0 D1 B2 C3"; got != want {
		t.Fatalf("node: %q, want %q", got, want)
	}
}

func TestSaveChannelSettingsChecksForChangesMadeElsewhere(t *testing.T) {
	channel := func(index int32, name string, key ...byte) *generated.Channel {
		return &generated.Channel{
			Index: index, Role: generated.Channel_SECONDARY,
			Settings: &generated.ChannelSettings{Name: name, Psk: key},
		}
	}
	tests := []struct {
		name string
		node string
		// elsewhere changes the node after the list was loaded.
		elsewhere func(*settingsNode)
		list      string
		unchecked bool
		refused   bool
		want      string
	}{
		{
			name: "added", node: "A0 B1", list: "A=Z B", refused: true, want: "A0 B1 C2",
			elsewhere: func(n *settingsNode) { n.channels[2] = channel(2, "C") },
		},
		{
			name: "renamed", node: "A0 B1", list: "A=Z B", refused: true, want: "A0 C1",
			elsewhere: func(n *settingsNode) { n.channels[1] = channel(1, "C") },
		},
		{
			name: "new key", node: "A0 B1", list: "A=Z B", refused: true, want: "A0 B1",
			elsewhere: func(n *settingsNode) { n.channels[1] = channel(1, "B", 2) },
		},
		{
			name: "deleted", node: "A0 B1", list: "A=Z B", refused: true, want: "A0",
			elsewhere: func(n *settingsNode) { n.channels[1] = &generated.Channel{Index: 1} },
		},
		{
			name: "added to a node without channels", node: "", list: "+D", refused: true, want: "C1",
			elsewhere: func(n *settingsNode) { n.channels[1] = channel(1, "C") },
		},
		{
			name: "the same change on both sides", node: "A0 B1", list: "A=Z B=C", want: "Z0 C1",
			elsewhere: func(n *settingsNode) { n.channels[1] = channel(1, "C") },
		},
		{
			name: "a name which the node has blanked", node: "A0 Default1", list: "A=Z Default", want: "Z0 Default1",
			elsewhere: func(n *settingsNode) { n.channels[1] = channel(1, "") },
		},
		{name: "nothing changed", node: "A0 B1", list: "A=Z B", want: "Z0 B1"},
		{name: "a node without channels", node: "", list: "+D", want: "D0"},
		{
			name: "a list without the check", node: "A0 B1", list: "A=Z B", unchecked: true, want: "Z0 B1",
			elsewhere: func(n *settingsNode) { n.channels[2] = channel(2, "C") },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, node := newSettingsNode(t)
			node.storeWrites = true
			setChannelLayout(node, tc.node)
			loaded, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			list := loaded
			list.Channels = editChannelList(loaded.Channels, tc.list)
			list.Loaded, list.CheckLoaded = loaded.Channels, !tc.unchecked
			if tc.elsewhere != nil {
				tc.elsewhere(node)
			}
			node.sent = nil

			err = service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list)
			if tc.refused {
				if !errors.Is(err, ErrNodeChannelsChanged) {
					t.Fatalf("expected a refusal, got %v", err)
				}
				// Not even begin_edit_settings.
				if written := node.written(); len(written) != 0 {
					t.Fatalf("%d messages written", len(written))
				}
			} else if err != nil {
				t.Fatalf("save: %v", err)
			}
			if got := channelLayout(node.channels); got != tc.want {
				t.Fatalf("node: %q, want %q", got, tc.want)
			}
		})
	}
}

// A licensed node drops the keys which it is sent, and disables an admin channel.
func TestSaveChannelSettingsAgainAfterALicensedNodeDroppedTheKeys(t *testing.T) {
	for _, tc := range []struct {
		name     string
		licensed bool
		refused  bool
	}{
		{name: "licensed", licensed: true},
		// Here only another client can have done it.
		{name: "not licensed", refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, node, tracker := newTrackedSettingsNode(t)
			tracker.RecordOwner("!00000001", tc.licensed)
			node.storeWrites = true
			setChannelLayout(node, "A0")
			loaded, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			save := func(from []NodeChannelSettings, added ...NodeChannelSettings) ([]NodeChannelSettings, error) {
				list := loaded
				list.Channels = append(slices.Clone(from), added...)
				list.Loaded, list.CheckLoaded = from, true

				return PlaceNodeChannels(list.Channels, list.MaxSlots),
					service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list)
			}
			placed, err := save(loaded.Channels, NodeChannelSettings{Name: "D", PSK: []byte{1}}, NodeChannelSettings{Name: "Admin", PSK: []byte{1}})
			if err != nil {
				t.Fatalf("first save: %v", err)
			}
			node.channels[1].Settings.Psk = nil
			node.channels[2] = &generated.Channel{Index: 2}

			// The page has not been refreshed yet.
			_, err = save(placed, NodeChannelSettings{Name: "E"})
			if errors.Is(err, ErrNodeChannelsChanged) != tc.refused || !tc.refused && err != nil {
				t.Fatalf("second save: %v", err)
			}
		})
	}
}

func TestSaveChannelSettingsCorrectsTheRole(t *testing.T) {
	service, node := newSettingsNode(t)
	node.storeWrites = true
	setChannelLayout(node, "A0 B1")
	node.channels[0].Role = generated.Channel_SECONDARY
	node.channels[1].Role = generated.Channel_PRIMARY
	list, err := service.LoadChannelSettings(t.Context(), mustLocalNodeTarget())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := service.SaveChannelSettings(t.Context(), mustLocalNodeTarget(), list); err != nil {
		t.Fatalf("save: %v", err)
	}
	if node.channels[0].GetRole() != generated.Channel_PRIMARY || node.channels[1].GetRole() != generated.Channel_SECONDARY {
		t.Fatalf("roles: %v %v", node.channels[0].GetRole(), node.channels[1].GetRole())
	}
}

func TestPlaceNodeChannelsStaysWithinTheSlots(t *testing.T) {
	list := []NodeChannelSettings{{Name: "A"}, {Name: "B"}, {Name: "C"}}
	if got := channelNames(PlaceNodeChannels(list, 2)); got != "A B" {
		t.Fatalf("placed: %q", got)
	}
}
