package ui

import (
	"context"
	"testing"

	"github.com/skobkin/meshgo/internal/app"
)

type loRaReadbackNode struct {
	*nodeSettingsActionSpy
	read func(context.Context)
}

func (n loRaReadbackNode) LoadLoRaSettings(ctx context.Context, _ app.NodeSettingsTarget) (app.NodeLoRaSettings, error) {
	n.read(ctx)

	return app.NodeLoRaSettings{}, ctx.Err()
}

// The read back has its own time, but collects for the report of the save.
func TestReadNodeLoRaSaveOutcomeKeepsTheSaveReport(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	ctx, report := app.WithSaveReport(parent)
	cancel()
	node := loRaReadbackNode{nodeSettingsActionSpy: &nodeSettingsActionSpy{}, read: func(readCtx context.Context) {
		if readCtx.Err() != nil {
			t.Errorf("read context: %v", readCtx.Err())
		}
		app.ReportSkipped(readCtx, app.NodeProfileSkip{Section: app.NodeProfileSectionLicensed})
	}}
	dep := newNodeSettingsRuntimeDeps(node.nodeSettingsActionSpy)
	dep.Actions.NodeSettings = node

	readNodeLoRaSaveOutcome(ctx, dep, app.NodeCapabilities{}, app.NodeSettingsTarget{}, app.NodeLoRaSettings{})

	if len(report.Skipped()) != 1 {
		t.Errorf("the read back did not report to the save")
	}
}

func TestNodeLoRaAdjusted(t *testing.T) {
	preset := app.NodeLoRaSettings{UsePreset: true, ModemPreset: app.LoRaModemPresetLongModerate, CodingRate: 8, TxPower: 30}
	with := func(change func(*app.NodeLoRaSettings)) app.NodeLoRaSettings {
		out := preset
		change(&out)

		return out
	}
	// Firmware fills in what a preset doesn't use.
	filled := with(func(s *app.NodeLoRaSettings) { s.SpreadFactor, s.Bandwidth = 11, 250 })
	lower := with(func(s *app.NodeLoRaSettings) { s.CodingRate = 5 })
	for name, tc := range map[string]struct {
		version    string
		sent, kept app.NodeLoRaSettings
		want       bool
	}{
		"filled in":          {"2.7.26", preset, filled, false},
		"lower rate kept":    {"2.7.26", preset, lower, true},
		"rate is ignored":    {"2.7.17", preset, lower, false},
		"highest power":      {"2.7.26", with(func(s *app.NodeLoRaSettings) { s.TxPower = 0 }), preset, false},
		"power limited":      {"2.7.26", with(func(s *app.NodeLoRaSettings) { s.TxPower = 33 }), preset, true},
		"preset replaced":    {"2.7.26", preset, with(func(s *app.NodeLoRaSettings) { s.ModemPreset = 0 }), true},
		"unknown, same rate": {"", preset, preset, false},
	} {
		capabilities := loRaTestCapabilities(tc.version, nil, nil)
		if got := nodeLoRaAdjusted(capabilities, tc.sent, tc.kept); got != tc.want {
			t.Errorf("%s: adjusted %v, want %v", name, got, tc.want)
		}
	}
}
