package ui

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
)

const (
	nodeLoRaCodingRateHint    = "Adds error correction, which makes packets longer on air."
	nodeLoRaCodingRateMaxHint = "This preset already uses the highest coding rate."
	nodeLoRaCodingRateLowHint = "The node uses less error correction than the preset. Choose the default to correct it."
	nodeLoRaPresetDefaultRate = "Preset default"
)

// nodeLoRaCodingRateOverride is the form row which raises a preset's coding
// rate. The stored value stays in the entry of the custom modem settings.
type nodeLoRaCodingRateOverride struct {
	form   *widget.Form
	item   *widget.FormItem
	choice *widget.Select
}

func newNodeLoRaCodingRateOverride(stored *widget.Entry) *nodeLoRaCodingRateOverride {
	choice := widget.NewSelect(nil, func(label string) {
		stored.SetText(strconv.FormatUint(uint64(parseNodeLoRaCodingRateLabel(label)), 10))
	})
	item := widget.NewFormItem("Coding rate override", choice)
	item.HintText = nodeLoRaCodingRateHint

	return &nodeLoRaCodingRateOverride{form: widget.NewForm(item), item: item, choice: choice}
}

// show offers the rates above the preset's own, and the override in effect.
func (o *nodeLoRaCodingRateOverride) show(preset int32, override uint32) {
	own, ok := app.LoRaPresetCodingRate(preset)
	if !ok {
		return
	}
	// Set directly: showing the stored value must not change it.
	o.choice.Options = nodeLoRaCodingRateChoices(own, override)
	o.choice.Selected = nodeLoRaCodingRateLabel(own, override)
	o.choice.Refresh()

	hint := nodeLoRaCodingRateHint
	switch {
	case override != 0 && override < own:
		hint = nodeLoRaCodingRateLowHint
	case own >= app.LoRaMaxCodingRate:
		hint = nodeLoRaCodingRateMaxHint
	}
	if o.item.HintText != hint {
		o.item.HintText = hint
		o.form.Refresh()
	}
}

func nodeLoRaCodingRateChoices(own, current uint32) []string {
	out := []string{nodeLoRaCodingRateLabel(own, 0)}
	if current != 0 && current < own {
		out = append(out, nodeLoRaCodingRateLabel(own, current))
	}
	for rate := own + 1; rate <= app.LoRaMaxCodingRate; rate++ {
		out = append(out, nodeLoRaCodingRateLabel(own, rate))
	}

	return out
}

// nodeLoRaCodingRateLabel names an override; zero is the preset's own rate.
func nodeLoRaCodingRateLabel(own, override uint32) string {
	if override == 0 {
		return fmt.Sprintf("%s (4/%d)", nodeLoRaPresetDefaultRate, own)
	}

	return fmt.Sprintf("4/%d", override)
}

func parseNodeLoRaCodingRateLabel(label string) uint32 {
	value, err := strconv.ParseUint(strings.TrimPrefix(label, "4/"), 10, 32)
	if err != nil {
		return 0
	}

	return uint32(value)
}

func nodeLoRaCodingRateAtMax(preset int32) bool {
	own, ok := app.LoRaPresetCodingRate(preset)

	return ok && own >= app.LoRaMaxCodingRate
}
