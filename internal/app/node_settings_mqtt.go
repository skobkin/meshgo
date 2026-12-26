package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadMQTTSettings(ctx context.Context, target NodeSettingsTarget) (NodeMQTTSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_MQTT_CONFIG, "get_module_config.mqtt")
	if err != nil {
		return NodeMQTTSettings{}, err
	}
	mqtt := cfg.GetMqtt()
	if mqtt == nil {
		return NodeMQTTSettings{}, fmt.Errorf("MQTT module config payload is empty")
	}

	settings := NodeMQTTSettings{
		NodeID:               strings.TrimSpace(target.NodeID),
		Enabled:              mqtt.GetEnabled(),
		Address:              mqtt.GetAddress(),
		Username:             mqtt.GetUsername(),
		Password:             mqtt.GetPassword(),
		EncryptionEnabled:    mqtt.GetEncryptionEnabled(),
		JSONEnabled:          mqtt.GetJsonEnabled(), //nolint:staticcheck // Preserve legacy settings from older firmware.
		TLSEnabled:           mqtt.GetTlsEnabled(),
		Root:                 mqtt.GetRoot(),
		ProxyToClientEnabled: mqtt.GetProxyToClientEnabled(),
		MapReportingEnabled:  mqtt.GetMapReportingEnabled(),
	}
	if mapReport := mqtt.GetMapReportSettings(); mapReport != nil {
		settings.MapReportPublishIntervalSecs = mapReport.GetPublishIntervalSecs()
		settings.MapReportPositionPrecision = mapReport.GetPositionPrecision()
		settings.MapReportShouldReportLocation = mapReport.GetShouldReportLocation()
	}

	return settings, nil
}

func (s *NodeSettingsService) SaveMQTTSettings(ctx context.Context, target NodeSettingsTarget, settings NodeMQTTSettings) error {
	return updateModuleConfig(ctx, s, target, "set_module_config.mqtt", generated.AdminMessage_MQTT_CONFIG,
		(*generated.ModuleConfig).GetMqtt, func(mqtt *generated.ModuleConfig_MQTTConfig) {
			mqtt.Enabled = settings.Enabled
			mqtt.Address = settings.Address
			mqtt.Username = settings.Username
			mqtt.Password = settings.Password
			mqtt.EncryptionEnabled = settings.EncryptionEnabled
			mqtt.JsonEnabled = settings.JSONEnabled //nolint:staticcheck // Preserve legacy settings from older firmware.
			mqtt.TlsEnabled = settings.TLSEnabled
			mqtt.Root = settings.Root
			mqtt.ProxyToClientEnabled = settings.ProxyToClientEnabled
			mqtt.MapReportingEnabled = settings.MapReportingEnabled
			if mqtt.MapReportSettings == nil && (settings.MapReportPublishIntervalSecs != 0 ||
				settings.MapReportPositionPrecision != 0 || settings.MapReportShouldReportLocation) {
				mqtt.MapReportSettings = &generated.ModuleConfig_MapReportSettings{}
			}
			if report := mqtt.MapReportSettings; report != nil {
				report.PublishIntervalSecs = settings.MapReportPublishIntervalSecs
				report.PositionPrecision = settings.MapReportPositionPrecision
				report.ShouldReportLocation = settings.MapReportShouldReportLocation
			}
		})
}
