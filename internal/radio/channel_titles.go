package radio

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// modemPresetTitles must match getModemPresetDisplayName in the firmware, because
// the default frequency slot is a hash of the name.
var modemPresetTitles = map[int32]string{
	0:  "LongFast",
	1:  "LongSlow",
	2:  "VLongSlow",
	3:  "MediumSlow",
	4:  "MediumFast",
	5:  "ShortSlow",
	6:  "ShortFast",
	7:  "LongMod",
	8:  "ShortTurbo",
	9:  "LongTurbo",
	10: "LiteFast",
	11: "LiteSlow",
	12: "NarrowFast",
	13: "NarrowSlow",
	14: "TinyFast",
	15: "TinySlow",
	16: "MediumTurbo",
}

// ModemPresetTitle returns the name that the firmware gives to a channel without
// its own name, or an empty string for an unknown preset.
func ModemPresetTitle(usePreset bool, preset int32) string {
	if !usePreset {
		return "Custom"
	}

	return modemPresetTitles[preset]
}

// channelTitles names channels that have no name of their own. A node sends its
// channels before the LoRa config that the name depends on, so they are renamed
// when the config arrives.
type channelTitles struct {
	mu          sync.Mutex
	presetTitle string
	unnamed     map[int]struct{}
}

func newChannelTitles() *channelTitles {
	return &channelTitles{
		presetTitle: ModemPresetTitle(true, int32(generated.Config_LoRaConfig_LONG_FAST)),
		unnamed:     make(map[int]struct{}),
	}
}

// reset forgets the channels, because the node is going to send all of them again.
func (t *channelTitles) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.unnamed)
}

func (t *channelTitles) decode(channel *generated.Channel) (domain.ChannelList, bool) {
	index := int(channel.GetIndex())
	if index < 0 {
		return domain.ChannelList{}, false
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.unnamed, index)
	if channel.GetRole() == generated.Channel_DISABLED {
		return domain.ChannelList{}, false
	}
	title := strings.TrimSpace(channel.GetSettings().GetName())
	if title == "" {
		t.unnamed[index] = struct{}{}
		title = t.unnamedTitle(index)
	}

	return domain.ChannelList{Items: []domain.ChannelInfo{{Index: index, Title: title}}}, true
}

// applyLoRa returns the channels whose title has changed with the LoRa config.
func (t *channelTitles) applyLoRa(lora *generated.Config_LoRaConfig) (domain.ChannelList, bool) {
	title := ModemPresetTitle(lora.GetUsePreset(), int32(lora.GetModemPreset()))

	t.mu.Lock()
	defer t.mu.Unlock()
	if title == t.presetTitle {
		return domain.ChannelList{}, false
	}
	t.presetTitle = title

	var list domain.ChannelList
	for _, index := range slices.Sorted(maps.Keys(t.unnamed)) {
		list.Items = append(list.Items, domain.ChannelInfo{Index: index, Title: t.unnamedTitle(index)})
	}

	return list, len(list.Items) > 0
}

func (t *channelTitles) unnamedTitle(index int) string {
	if t.presetTitle == "" {
		return fmt.Sprintf("Channel %d", index)
	}

	return t.presetTitle
}

func (f *DecodedFrame) setChannels(list domain.ChannelList) {
	snapshot := busmsg.ConfigSnapshot{ChannelTitles: make([]string, 0, len(list.Items))}
	for _, item := range list.Items {
		snapshot.ChannelTitles = append(snapshot.ChannelTitles, item.Title)
	}
	f.Channels = &list
	f.ConfigSnapshot = &snapshot
}
