package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadStoreForwardSettings(ctx context.Context, target NodeSettingsTarget) (NodeStoreForwardSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_STOREFORWARD_CONFIG, "get_module_config.store_forward")
	if err != nil {
		return NodeStoreForwardSettings{}, err
	}
	storeForward := cfg.GetStoreForward()
	if storeForward == nil {
		return NodeStoreForwardSettings{}, fmt.Errorf("store forward module config payload is empty")
	}

	return NodeStoreForwardSettings{
		NodeID:              strings.TrimSpace(target.NodeID),
		Enabled:             storeForward.GetEnabled(),
		Heartbeat:           storeForward.GetHeartbeat(),
		Records:             storeForward.GetRecords(),
		HistoryReturnMax:    storeForward.GetHistoryReturnMax(),
		HistoryReturnWindow: storeForward.GetHistoryReturnWindow(),
		IsServer:            storeForward.GetIsServer(),
	}, nil
}

func (s *NodeSettingsService) SaveStoreForwardSettings(ctx context.Context, target NodeSettingsTarget, settings NodeStoreForwardSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.store_forward", generated.AdminMessage_STOREFORWARD_CONFIG,
		(*generated.ModuleConfig).GetStoreForward, func(storeForward *generated.ModuleConfig_StoreForwardConfig) {
			storeForward.Enabled = settings.Enabled
			storeForward.Heartbeat = settings.Heartbeat
			storeForward.Records = settings.Records
			storeForward.HistoryReturnMax = settings.HistoryReturnMax
			storeForward.HistoryReturnWindow = settings.HistoryReturnWindow
			storeForward.IsServer = settings.IsServer
		})
}
