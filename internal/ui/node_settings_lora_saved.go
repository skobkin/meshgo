package ui

import (
	"context"
	"reflect"
	"slices"

	"github.com/skobkin/meshgo/internal/app"
)

// nodeLoRaSaveOutcome is what the node holds after a save, and what to tell the
// user about it.
type nodeLoRaSaveOutcome struct {
	settings app.NodeLoRaSettings
	status   string
}

// readNodeLoRaSaveOutcome reads the config back, as firmware may correct it
// after accepting it. The read has the values of ctx, to collect
// the node's warnings, but its own time. A failed read doesn't undo the save.
func readNodeLoRaSaveOutcome(
	ctx context.Context,
	dep RuntimeDependencies,
	capabilities app.NodeCapabilities,
	target app.NodeSettingsTarget,
	sent app.NodeLoRaSettings,
) nodeLoRaSaveOutcome {
	outcome := nodeLoRaSaveOutcome{settings: sent, status: "Saved LoRa settings."}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nodeSettingsOpTimeout)
	defer cancel()
	kept, err := dep.Actions.NodeSettings.LoadLoRaSettings(readCtx, target)
	if err != nil {
		nodeSettingsTabLogger.Warn("reading back saved node LoRa settings failed", "node_id", target.NodeID, "error", err)
		outcome.status += " Couldn't read them back: reload before changing them again."

		return outcome
	}
	if nodeLoRaAdjusted(capabilities, sent, kept) {
		outcome.status += " The node adjusted them."
	}
	outcome.settings = kept

	return outcome
}

// nodeLoRaAdjusted reports whether the node holds something else than was sent.
func nodeLoRaAdjusted(capabilities app.NodeCapabilities, sent, kept app.NodeLoRaSettings) bool {
	if !slices.Equal(sent.IgnoreIncoming, kept.IgnoreIncoming) {
		return true
	}
	sent.NodeID, kept.NodeID = "", ""
	sent.IgnoreIncoming, kept.IgnoreIncoming = nil, nil
	// Firmware fills in what a preset doesn't use.
	if sent.UsePreset && kept.UsePreset {
		sent.SpreadFactor, kept.SpreadFactor = 0, 0
		sent.Bandwidth, kept.Bandwidth = 0, 0
		inEffect := func(settings app.NodeLoRaSettings) uint32 {
			own, ok := app.LoRaPresetCodingRate(settings.ModemPreset)
			switch override := capabilities.NodeCodingRateOverride(settings.ModemPreset, settings.CodingRate); {
			case !capabilities.SupportsCodingRateOverride():
				return 0
			case !ok:
				return settings.CodingRate
			case override != 0:
				return override
			default:
				return own
			}
		}
		sent.CodingRate, kept.CodingRate = inEffect(sent), inEffect(kept)
	}
	// Zero asks for the highest legal power, which firmware writes back.
	if sent.TxPower == 0 {
		kept.TxPower = 0
	}

	return !reflect.DeepEqual(sent, kept)
}
