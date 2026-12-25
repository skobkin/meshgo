package app

import (
	"context"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadLoRaSettings(ctx context.Context, target NodeSettingsTarget) (NodeLoRaSettings, error) {
	cfg, err := s.loadConfig(ctx, target, generated.AdminMessage_LORA_CONFIG, "get_config.lora")
	if err != nil {
		return NodeLoRaSettings{}, err
	}

	return nodeLoRaSettingsFromProto(target, cfg.GetLora())
}

func nodeLoRaSettingsFromProto(target NodeSettingsTarget, lora *generated.Config_LoRaConfig) (NodeLoRaSettings, error) {
	if lora == nil {
		return NodeLoRaSettings{}, fmt.Errorf("LoRa config payload is empty")
	}

	return NodeLoRaSettings{
		NodeID:              strings.TrimSpace(target.NodeID),
		UsePreset:           lora.GetUsePreset(),
		ModemPreset:         int32(lora.GetModemPreset()),
		Bandwidth:           lora.GetBandwidth(),
		SpreadFactor:        lora.GetSpreadFactor(),
		CodingRate:          lora.GetCodingRate(),
		FrequencyOffset:     lora.GetFrequencyOffset(),
		Region:              int32(lora.GetRegion()),
		HopLimit:            lora.GetHopLimit(),
		TxEnabled:           lora.GetTxEnabled(),
		TxPower:             lora.GetTxPower(),
		ChannelNum:          lora.GetChannelNum(),
		OverrideDutyCycle:   lora.GetOverrideDutyCycle(),
		Sx126XRxBoostedGain: lora.GetSx126XRxBoostedGain(),
		OverrideFrequency:   lora.GetOverrideFrequency(),
		PaFanDisabled:       lora.GetPaFanDisabled(),
		IgnoreIncoming:      cloneUint32Slice(lora.GetIgnoreIncoming()),
		IgnoreMqtt:          lora.GetIgnoreMqtt(),
		ConfigOkToMqtt:      lora.GetConfigOkToMqtt(),
		FemLnaMode:          int32(lora.GetFemLnaMode()),
		SerialHalOnly:       lora.GetSerialHalOnly(),
	}, nil
}

func (s *NodeSettingsService) SaveLoRaSettings(ctx context.Context, target NodeSettingsTarget, settings NodeLoRaSettings) error {
	config := &generated.Config{
		PayloadVariant: &generated.Config_Lora{
			Lora: &generated.Config_LoRaConfig{
				UsePreset:           settings.UsePreset,
				ModemPreset:         generated.Config_LoRaConfig_ModemPreset(settings.ModemPreset),
				Bandwidth:           settings.Bandwidth,
				SpreadFactor:        settings.SpreadFactor,
				CodingRate:          settings.CodingRate,
				FrequencyOffset:     settings.FrequencyOffset,
				Region:              generated.Config_LoRaConfig_RegionCode(settings.Region),
				HopLimit:            settings.HopLimit,
				TxEnabled:           settings.TxEnabled,
				TxPower:             settings.TxPower,
				ChannelNum:          settings.ChannelNum,
				OverrideDutyCycle:   settings.OverrideDutyCycle,
				Sx126XRxBoostedGain: settings.Sx126XRxBoostedGain,
				OverrideFrequency:   settings.OverrideFrequency,
				PaFanDisabled:       settings.PaFanDisabled,
				IgnoreIncoming:      cloneUint32Slice(settings.IgnoreIncoming),
				IgnoreMqtt:          settings.IgnoreMqtt,
				ConfigOkToMqtt:      settings.ConfigOkToMqtt,
				FemLnaMode:          generated.Config_LoRaConfig_FEM_LNA_Mode(settings.FemLnaMode),
				SerialHalOnly:       settings.SerialHalOnly,
			},
		},
	}

	// The modem preset names the unnamed channels, and newer firmware applies a
	// new one without a reboot.
	sent := false
	defer func() {
		if sent {
			s.reloadChannels()
		}
	}()

	return s.runEditSettingsWrite(ctx, target, "set_config.lora", func(saveCtx context.Context, nodeNum uint32) error {
		sent = true

		return s.sendAdminAndWaitStatus(saveCtx, nodeNum, "set_config.lora", &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: config},
		})
	})
}
