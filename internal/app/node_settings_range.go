package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadRangeTestSettings(ctx context.Context, target NodeSettingsTarget) (NodeRangeTestSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_RANGETEST_CONFIG, "get_module_config.range_test") //nolint:staticcheck // firmware before 2.8 still runs Range Test
	if err != nil {
		return NodeRangeTestSettings{}, err
	}
	rangeTest := cfg.GetRangeTest() //nolint:staticcheck // firmware before 2.8 still runs Range Test
	if rangeTest == nil {
		return NodeRangeTestSettings{}, fmt.Errorf("range test module config payload is empty")
	}

	return NodeRangeTestSettings{
		NodeID:        strings.TrimSpace(target.NodeID),
		Enabled:       rangeTest.GetEnabled(),
		Sender:        rangeTest.GetSender(),
		Save:          rangeTest.GetSave(),
		ClearOnReboot: rangeTest.GetClearOnReboot(),
	}, nil
}

//nolint:staticcheck // firmware before 2.8 still runs Range Test
func (s *NodeSettingsService) SaveRangeTestSettings(ctx context.Context, target NodeSettingsTarget, settings NodeRangeTestSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.range_test", generated.AdminMessage_RANGETEST_CONFIG,
		(*generated.ModuleConfig).GetRangeTest, func(rangeTest *generated.ModuleConfig_RangeTestConfig) {
			rangeTest.Enabled = settings.Enabled
			rangeTest.Sender = settings.Sender
			rangeTest.Save = settings.Save
			rangeTest.ClearOnReboot = settings.ClearOnReboot
		})
}
