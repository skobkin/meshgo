package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadPowerSettings(ctx context.Context, target NodeSettingsTarget) (NodePowerSettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_POWER_CONFIG, "get_config.power")
	if err != nil {
		return NodePowerSettings{}, err
	}
	power := cfg.GetPower()
	if power == nil {
		return NodePowerSettings{}, fmt.Errorf("power config payload is empty")
	}

	return NodePowerSettings{
		NodeID:                     strings.TrimSpace(target.NodeID),
		IsPowerSaving:              power.GetIsPowerSaving(),
		OnBatteryShutdownAfterSecs: power.GetOnBatteryShutdownAfterSecs(),
		AdcMultiplierOverride:      power.GetAdcMultiplierOverride(),
		WaitBluetoothSecs:          power.GetWaitBluetoothSecs(),
		SdsSecs:                    power.GetSdsSecs(),
		LsSecs:                     power.GetLsSecs(),
		MinWakeSecs:                power.GetMinWakeSecs(),
		DeviceBatteryInaAddress:    power.GetDeviceBatteryInaAddress(),
		PowermonEnables:            power.GetPowermonEnables(),
	}, nil
}

func (s *NodeSettingsService) SavePowerSettings(ctx context.Context, target NodeSettingsTarget, settings NodePowerSettings) error {
	return updateConfig(ctx, s, target, "set_config.power", generated.AdminMessage_POWER_CONFIG,
		(*generated.Config).GetPower, func(power *generated.Config_PowerConfig) {
			power.IsPowerSaving = settings.IsPowerSaving
			power.OnBatteryShutdownAfterSecs = settings.OnBatteryShutdownAfterSecs
			power.AdcMultiplierOverride = settings.AdcMultiplierOverride
			power.WaitBluetoothSecs = settings.WaitBluetoothSecs
			power.SdsSecs = settings.SdsSecs
			power.LsSecs = settings.LsSecs
			power.MinWakeSecs = settings.MinWakeSecs
			power.DeviceBatteryInaAddress = settings.DeviceBatteryInaAddress
			power.PowermonEnables = settings.PowermonEnables
		})
}
