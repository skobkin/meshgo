package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadTelemetrySettings(ctx context.Context, target NodeSettingsTarget) (NodeTelemetrySettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_TELEMETRY_CONFIG, "get_module_config.telemetry")
	if err != nil {
		return NodeTelemetrySettings{}, err
	}
	telemetry := cfg.GetTelemetry()
	if telemetry == nil {
		return NodeTelemetrySettings{}, fmt.Errorf("telemetry module config payload is empty")
	}

	return NodeTelemetrySettings{
		NodeID:                        strings.TrimSpace(target.NodeID),
		DeviceUpdateInterval:          telemetry.GetDeviceUpdateInterval(),
		EnvironmentUpdateInterval:     telemetry.GetEnvironmentUpdateInterval(),
		EnvironmentMeasurementEnabled: telemetry.GetEnvironmentMeasurementEnabled(),
		EnvironmentScreenEnabled:      telemetry.GetEnvironmentScreenEnabled(),
		EnvironmentDisplayFahrenheit:  telemetry.GetEnvironmentDisplayFahrenheit(),
		AirQualityEnabled:             telemetry.GetAirQualityEnabled(),
		AirQualityInterval:            telemetry.GetAirQualityInterval(),
		PowerMeasurementEnabled:       telemetry.GetPowerMeasurementEnabled(),
		PowerUpdateInterval:           telemetry.GetPowerUpdateInterval(),
		PowerScreenEnabled:            telemetry.GetPowerScreenEnabled(),
		HealthMeasurementEnabled:      telemetry.GetHealthMeasurementEnabled(),
		HealthUpdateInterval:          telemetry.GetHealthUpdateInterval(),
		HealthScreenEnabled:           telemetry.GetHealthScreenEnabled(),
		DeviceTelemetryEnabled:        telemetry.GetDeviceTelemetryEnabled(),
		AirQualityScreenEnabled:       telemetry.GetAirQualityScreenEnabled(),
	}, nil
}

func (s *NodeSettingsService) SaveTelemetrySettings(ctx context.Context, target NodeSettingsTarget, settings NodeTelemetrySettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.telemetry", generated.AdminMessage_TELEMETRY_CONFIG,
		(*generated.ModuleConfig).GetTelemetry, func(telemetry *generated.ModuleConfig_TelemetryConfig) {
			telemetry.DeviceUpdateInterval = settings.DeviceUpdateInterval
			telemetry.EnvironmentUpdateInterval = settings.EnvironmentUpdateInterval
			telemetry.EnvironmentMeasurementEnabled = settings.EnvironmentMeasurementEnabled
			telemetry.EnvironmentScreenEnabled = settings.EnvironmentScreenEnabled
			telemetry.EnvironmentDisplayFahrenheit = settings.EnvironmentDisplayFahrenheit
			telemetry.AirQualityEnabled = settings.AirQualityEnabled
			telemetry.AirQualityInterval = settings.AirQualityInterval
			telemetry.PowerMeasurementEnabled = settings.PowerMeasurementEnabled
			telemetry.PowerUpdateInterval = settings.PowerUpdateInterval
			telemetry.PowerScreenEnabled = settings.PowerScreenEnabled
			telemetry.HealthMeasurementEnabled = settings.HealthMeasurementEnabled
			telemetry.HealthUpdateInterval = settings.HealthUpdateInterval
			telemetry.HealthScreenEnabled = settings.HealthScreenEnabled
			telemetry.DeviceTelemetryEnabled = settings.DeviceTelemetryEnabled
			telemetry.AirQualityScreenEnabled = settings.AirQualityScreenEnabled
		})
}
