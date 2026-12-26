package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadTAKSettings(ctx context.Context, target NodeSettingsTarget) (NodeTAKSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_TAK_CONFIG, "get_module_config.tak")
	if err != nil {
		return NodeTAKSettings{}, err
	}
	tak := cfg.GetTak()
	if tak == nil {
		return NodeTAKSettings{}, fmt.Errorf("TAK config payload is empty")
	}

	return NodeTAKSettings{
		NodeID: strings.TrimSpace(target.NodeID),
		Team:   int32(tak.GetTeam()),
		Role:   int32(tak.GetRole()),
	}, nil
}

func (s *NodeSettingsService) SaveTAKSettings(ctx context.Context, target NodeSettingsTarget, settings NodeTAKSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.tak", generated.AdminMessage_TAK_CONFIG,
		(*generated.ModuleConfig).GetTak, func(tak *generated.ModuleConfig_TAKConfig) {
			tak.Team = generated.Team(settings.Team)
			tak.Role = generated.MemberRole(settings.Role)
		})
}
