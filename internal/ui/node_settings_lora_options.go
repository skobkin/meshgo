package ui

import (
	"slices"

	"github.com/skobkin/meshgo/internal/app"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

type nodeLoRaEnumOption struct {
	Label string
	Value int32
}

var nodeLoRaRegionOptions = []nodeLoRaEnumOption{
	{Label: "Please set a region", Value: int32(generated.Config_LoRaConfig_UNSET)},
	{Label: "United States", Value: int32(generated.Config_LoRaConfig_US)},
	{Label: "European Union 433MHz", Value: int32(generated.Config_LoRaConfig_EU_433)},
	{Label: "European Union 868MHz", Value: int32(generated.Config_LoRaConfig_EU_868)},
	{Label: "China", Value: int32(generated.Config_LoRaConfig_CN)},
	{Label: "Japan", Value: int32(generated.Config_LoRaConfig_JP)},
	{Label: "Australia / Brazil / New Zealand", Value: int32(generated.Config_LoRaConfig_ANZ)},
	{Label: "Korea", Value: int32(generated.Config_LoRaConfig_KR)},
	{Label: "Taiwan", Value: int32(generated.Config_LoRaConfig_TW)},
	{Label: "Russia", Value: int32(generated.Config_LoRaConfig_RU)},
	{Label: "India", Value: int32(generated.Config_LoRaConfig_IN)},
	{Label: "New Zealand 865MHz", Value: int32(generated.Config_LoRaConfig_NZ_865)},
	{Label: "Thailand", Value: int32(generated.Config_LoRaConfig_TH)},
	{Label: "2.4 GHz", Value: int32(generated.Config_LoRaConfig_LORA_24)},
	{Label: "Ukraine 433MHz", Value: int32(generated.Config_LoRaConfig_UA_433)},
	{Label: "Ukraine 868MHz", Value: int32(generated.Config_LoRaConfig_UA_868)}, //nolint:staticcheck // still valid on firmware before 2.8
	{Label: "Malaysia 433MHz", Value: int32(generated.Config_LoRaConfig_MY_433)},
	{Label: "Malaysia 919MHz", Value: int32(generated.Config_LoRaConfig_MY_919)},
	{Label: "Singapore 923MHz", Value: int32(generated.Config_LoRaConfig_SG_923)},
	{Label: "Philippines 433MHz", Value: int32(generated.Config_LoRaConfig_PH_433)},
	{Label: "Philippines 868MHz", Value: int32(generated.Config_LoRaConfig_PH_868)},
	{Label: "Philippines 915MHz", Value: int32(generated.Config_LoRaConfig_PH_915)},
	{Label: "Australia / New Zealand 433MHz", Value: int32(generated.Config_LoRaConfig_ANZ_433)},
	{Label: "Kazakhstan 433MHz", Value: int32(generated.Config_LoRaConfig_KZ_433)},
	{Label: "Kazakhstan 863MHz", Value: int32(generated.Config_LoRaConfig_KZ_863)},
	{Label: "Nepal 865MHz", Value: int32(generated.Config_LoRaConfig_NP_865)},
	{Label: "Brazil 902MHz", Value: int32(generated.Config_LoRaConfig_BR_902)},
	{Label: "European Union 866MHz", Value: int32(generated.Config_LoRaConfig_EU_866)},
	{Label: "European Union 868MHz (Narrow)", Value: int32(generated.Config_LoRaConfig_EU_N_868)},
	{Label: "European Union 874MHz", Value: int32(generated.Config_LoRaConfig_EU_874)},
	{Label: "European Union 917MHz", Value: int32(generated.Config_LoRaConfig_EU_917)},
	{Label: "ITU Region 1 / Amateur 2m", Value: int32(generated.Config_LoRaConfig_ITU1_2M)},
	{Label: "ITU Region 2 / Amateur 2m", Value: int32(generated.Config_LoRaConfig_ITU2_2M)},
	{Label: "ITU Region 3 / Amateur 2m", Value: int32(generated.Config_LoRaConfig_ITU3_2M)},
	{Label: "ITU Region 2 / Amateur 1.25m", Value: int32(generated.Config_LoRaConfig_ITU2_125CM)},
	{Label: "ITU Region 1 / Amateur 70cm", Value: int32(generated.Config_LoRaConfig_ITU1_70CM)},
	{Label: "ITU Region 2 / Amateur 70cm", Value: int32(generated.Config_LoRaConfig_ITU2_70CM)},
	{Label: "ITU Region 3 / Amateur 70cm", Value: int32(generated.Config_LoRaConfig_ITU3_70CM)},
}

var nodeLoRaModemPresetOptions = []nodeLoRaEnumOption{
	{Label: "Long Range - Fast", Value: app.LoRaModemPresetLongFast},
	{Label: "Long Range - Slow", Value: app.LoRaModemPresetLongSlow},
	{Label: "Very Long Range - Slow", Value: app.LoRaModemPresetVeryLongSlow},
	{Label: "Medium Range - Slow", Value: app.LoRaModemPresetMediumSlow},
	{Label: "Medium Range - Fast", Value: app.LoRaModemPresetMediumFast},
	{Label: "Medium Range - Turbo", Value: int32(generated.Config_LoRaConfig_MEDIUM_TURBO)},
	{Label: "Short Range - Slow", Value: app.LoRaModemPresetShortSlow},
	{Label: "Short Range - Fast", Value: app.LoRaModemPresetShortFast},
	{Label: "Long Range - Moderate", Value: app.LoRaModemPresetLongModerate},
	{Label: "Short Range - Turbo", Value: app.LoRaModemPresetShortTurbo},
	{Label: "Long Range - Turbo", Value: app.LoRaModemPresetLongTurbo},
	{Label: "Lite - Fast", Value: int32(generated.Config_LoRaConfig_LITE_FAST)},
	{Label: "Lite - Slow", Value: int32(generated.Config_LoRaConfig_LITE_SLOW)},
	{Label: "Narrow - Fast", Value: int32(generated.Config_LoRaConfig_NARROW_FAST)},
	{Label: "Narrow - Slow", Value: int32(generated.Config_LoRaConfig_NARROW_SLOW)},
	{Label: "Tiny - Fast", Value: int32(generated.Config_LoRaConfig_TINY_FAST)},
	{Label: "Tiny - Slow", Value: int32(generated.Config_LoRaConfig_TINY_SLOW)},
}

// nodeLoRaRegionChoices lists the regions which the node supports. Fyne can't
// disable single options, so the others are left out, except the current ones.
func nodeLoRaRegionChoices(capabilities app.NodeCapabilities, current ...int32) []string {
	return nodeLoRaChoices(nodeLoRaRegionOptions, current, func(value int32) bool {
		return capabilities.SupportsRegion(generated.Config_LoRaConfig_RegionCode(value)).OK()
	})
}

// nodeLoRaPresetChoices is nodeLoRaRegionChoices for the presets of a region.
func nodeLoRaPresetChoices(
	capabilities app.NodeCapabilities,
	region generated.Config_LoRaConfig_RegionCode,
	current ...int32,
) []string {
	return nodeLoRaChoices(nodeLoRaModemPresetOptions, current, func(value int32) bool {
		preset := generated.Config_LoRaConfig_ModemPreset(value)

		return capabilities.SupportsPreset(preset).OK() && capabilities.AllowsPreset(region, preset)
	})
}

func nodeLoRaChoices(options []nodeLoRaEnumOption, current []int32, offered func(int32) bool) []string {
	out := make([]string, 0, len(options))
	for _, option := range options {
		if offered(option.Value) || slices.Contains(current, option.Value) {
			out = append(out, option.Label)
		}
	}
	for _, value := range current {
		if label := nodeLoRaEnumLabel(value, options); !slices.Contains(out, label) {
			out = append(out, label)
		}
	}

	return out
}

// nodeLoRaChannelName returns the primary channel's own name, from the title
// which the channel list has under the node's config. It is empty for a title
// which comes from the preset, so that the form's preset names the channel.
func nodeLoRaChannelName(title string, node app.NodeLoRaSettings) string {
	if title == app.LoRaPrimaryChannelTitle(node, "") {
		return ""
	}

	return title
}
