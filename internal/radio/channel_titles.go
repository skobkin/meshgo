package radio

import (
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

// knownPresetTitles lists every name which ModemPresetTitle can return.
func knownPresetTitles() []string {
	return append(slices.Collect(maps.Values(modemPresetTitles)), ModemPresetTitle(false, 0))
}

// channelTitles names channels that have no name of their own. A node sends its
// channels before the LoRa config that the name depends on, so they are renamed
// when the config arrives. It also collects the channel list of a download.
type channelTitles struct {
	mu          sync.Mutex
	presetTitle string
	unnamed     map[int]struct{}
	// channels and loraSeen belong to the download which is being received.
	channels map[int]domain.ChannelConfig
	// slots has every index received, of disabled channels too.
	slots    map[int]struct{}
	loraSeen bool
}

func newChannelTitles() *channelTitles {
	return &channelTitles{
		presetTitle: ModemPresetTitle(true, int32(generated.Config_LoRaConfig_LONG_FAST)),
		unnamed:     make(map[int]struct{}),
		channels:    make(map[int]domain.ChannelConfig),
		slots:       make(map[int]struct{}),
	}
}

// reset forgets the channels, because the node is going to send all of them again.
func (t *channelTitles) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.unnamed)
	t.forgetDownload()
}

func (t *channelTitles) forgetDownload() {
	clear(t.channels)
	clear(t.slots)
	t.loraSeen = false
}

// takeDownload ends the download being received. It returns nil if that had no
// channels or no LoRa config, without which the channels can't be identified, or
// if a slot is missing below the highest one, which would pass for a removed
// channel.
func (t *channelTitles) takeDownload() *ChannelDownload {
	t.mu.Lock()
	defer t.mu.Unlock()
	defer t.forgetDownload()
	if !t.loraSeen || len(t.channels) == 0 || len(t.slots) != slices.Max(slices.Collect(maps.Keys(t.slots)))+1 {
		return nil
	}

	configs := make([]domain.ChannelConfig, 0, len(t.channels))
	for _, index := range slices.Sorted(maps.Keys(t.channels)) {
		configs = append(configs, t.channels[index])
	}

	return &ChannelDownload{Set: domain.NewChannelSet(configs, t.presetTitle, knownPresetTitles()...)}
}

func (t *channelTitles) decode(channel *generated.Channel) (domain.ChannelList, bool) {
	index := int(channel.GetIndex())
	if index < 0 {
		return domain.ChannelList{}, false
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.unnamed, index)
	delete(t.channels, index)
	t.slots[index] = struct{}{}
	if channel.GetRole() == generated.Channel_DISABLED {
		return domain.ChannelList{}, false
	}
	title := strings.TrimSpace(channel.GetSettings().GetName())
	t.channels[index] = domain.ChannelConfig{
		Index:   index,
		Primary: channel.GetRole() == generated.Channel_PRIMARY,
		Name:    title,
		Key:     slices.Clone(channel.GetSettings().GetPsk()),
	}
	named := title != ""
	if !named {
		t.unnamed[index] = struct{}{}
		title = t.unnamedTitle(index)
	}

	return domain.ChannelList{Items: []domain.ChannelInfo{{Index: index, Title: title, Named: named}}}, true
}

// applyLoRa returns the channels whose title has changed with the LoRa config.
func (t *channelTitles) applyLoRa(lora *generated.Config_LoRaConfig) (domain.ChannelList, bool) {
	title := ModemPresetTitle(lora.GetUsePreset(), int32(lora.GetModemPreset()))

	t.mu.Lock()
	defer t.mu.Unlock()
	t.loraSeen = true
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
		return domain.UnknownChannelTitle(index)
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
