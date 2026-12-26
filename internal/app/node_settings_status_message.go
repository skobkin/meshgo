package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadStatusMessageSettings(ctx context.Context, target NodeSettingsTarget) (NodeStatusMessageSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_STATUSMESSAGE_CONFIG, "get_module_config.status_message")
	if err != nil {
		return NodeStatusMessageSettings{}, err
	}
	status := cfg.GetStatusmessage()
	if status == nil {
		return NodeStatusMessageSettings{}, fmt.Errorf("status message module config payload is empty")
	}

	return NodeStatusMessageSettings{
		NodeID:     strings.TrimSpace(target.NodeID),
		NodeStatus: status.GetNodeStatus(),
	}, nil
}

func (s *NodeSettingsService) SaveStatusMessageSettings(ctx context.Context, target NodeSettingsTarget, settings NodeStatusMessageSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.status_message", generated.AdminMessage_STATUSMESSAGE_CONFIG,
		(*generated.ModuleConfig).GetStatusmessage, func(status *generated.ModuleConfig_StatusMessageConfig) {
			status.NodeStatus = settings.NodeStatus
		})
}
