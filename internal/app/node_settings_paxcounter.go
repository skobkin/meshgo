package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadPaxcounterSettings(ctx context.Context, target NodeSettingsTarget) (NodePaxcounterSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_PAXCOUNTER_CONFIG, "get_module_config.paxcounter")
	if err != nil {
		return NodePaxcounterSettings{}, err
	}
	paxcounter := cfg.GetPaxcounter()
	if paxcounter == nil {
		return NodePaxcounterSettings{}, fmt.Errorf("paxcounter module config payload is empty")
	}

	return NodePaxcounterSettings{
		NodeID:             strings.TrimSpace(target.NodeID),
		Enabled:            paxcounter.GetEnabled(),
		UpdateIntervalSecs: paxcounter.GetPaxcounterUpdateInterval(),
		WifiThreshold:      paxcounter.GetWifiThreshold(),
		BLEThreshold:       paxcounter.GetBleThreshold(),
	}, nil
}

func (s *NodeSettingsService) SavePaxcounterSettings(ctx context.Context, target NodeSettingsTarget, settings NodePaxcounterSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.paxcounter", generated.AdminMessage_PAXCOUNTER_CONFIG,
		(*generated.ModuleConfig).GetPaxcounter, func(paxcounter *generated.ModuleConfig_PaxcounterConfig) {
			paxcounter.Enabled = settings.Enabled
			paxcounter.PaxcounterUpdateInterval = settings.UpdateIntervalSecs
			paxcounter.WifiThreshold = settings.WifiThreshold
			paxcounter.BleThreshold = settings.BLEThreshold
		})
}
