package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadDeviceSettings(ctx context.Context, target NodeSettingsTarget) (NodeDeviceSettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_DEVICE_CONFIG, "get_config.device")
	if err != nil {
		return NodeDeviceSettings{}, err
	}
	device := cfg.GetDevice()
	if device == nil {
		return NodeDeviceSettings{}, fmt.Errorf("device config payload is empty")
	}

	return NodeDeviceSettings{
		NodeID:                 strings.TrimSpace(target.NodeID),
		Role:                   int32(device.GetRole()),
		ButtonGPIO:             device.GetButtonGpio(),
		BuzzerGPIO:             device.GetBuzzerGpio(),
		RebroadcastMode:        int32(device.GetRebroadcastMode()),
		NodeInfoBroadcastSecs:  device.GetNodeInfoBroadcastSecs(),
		DoubleTapAsButtonPress: device.GetDoubleTapAsButtonPress(),
		DisableTripleClick:     device.GetDisableTripleClick(),
		Tzdef:                  strings.TrimSpace(device.GetTzdef()),
		LedHeartbeatDisabled:   device.GetLedHeartbeatDisabled(),
		BuzzerMode:             int32(device.GetBuzzerMode()),
	}, nil
}

func (s *NodeSettingsService) SaveDeviceSettings(ctx context.Context, target NodeSettingsTarget, settings NodeDeviceSettings) error {
	err := updateConfig(ctx, s, target, "set_config.device", generated.AdminMessage_DEVICE_CONFIG,
		(*generated.Config).GetDevice, func(device *generated.Config_DeviceConfig) {
			device.Role = generated.Config_DeviceConfig_Role(settings.Role)
			device.ButtonGpio = settings.ButtonGPIO
			device.BuzzerGpio = settings.BuzzerGPIO
			device.RebroadcastMode = generated.Config_DeviceConfig_RebroadcastMode(settings.RebroadcastMode)
			device.NodeInfoBroadcastSecs = settings.NodeInfoBroadcastSecs
			device.DoubleTapAsButtonPress = settings.DoubleTapAsButtonPress
			device.DisableTripleClick = settings.DisableTripleClick
			device.Tzdef = strings.TrimSpace(settings.Tzdef)
			device.LedHeartbeatDisabled = settings.LedHeartbeatDisabled
			device.BuzzerMode = generated.Config_DeviceConfig_BuzzerMode(settings.BuzzerMode)
		})
	if err == nil {
		s.capabilities.RecordDeviceRole(target.NodeID, generated.Config_DeviceConfig_Role(settings.Role))
	}

	return err
}
