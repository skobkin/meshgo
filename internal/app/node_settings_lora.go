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
	var (
		message *generated.AdminMessage
		// newRegion is set when the save changes the region.
		newRegion generated.Config_LoRaConfig_RegionCode
	)

	return s.editSettings(ctx, target, "set_config.lora", nodeSettingsOpTimeout,
		func(readCtx context.Context, node *nodeLink) (err error) {
			message, err = configUpdate(readCtx, s, node, "set_config.lora", generated.AdminMessage_LORA_CONFIG,
				(*generated.Config).GetLora, func(lora *generated.Config_LoRaConfig) {
					lora.UsePreset = settings.UsePreset
					lora.ModemPreset = generated.Config_LoRaConfig_ModemPreset(settings.ModemPreset)
					lora.Bandwidth = settings.Bandwidth
					lora.SpreadFactor = settings.SpreadFactor
					lora.CodingRate = settings.CodingRate
					lora.FrequencyOffset = settings.FrequencyOffset
					if region := generated.Config_LoRaConfig_RegionCode(settings.Region); region != lora.Region {
						newRegion = region
					}
					lora.Region = generated.Config_LoRaConfig_RegionCode(settings.Region)
					lora.HopLimit = settings.HopLimit
					lora.TxEnabled = settings.TxEnabled
					lora.TxPower = settings.TxPower
					lora.ChannelNum = settings.ChannelNum
					lora.OverrideDutyCycle = settings.OverrideDutyCycle
					lora.Sx126XRxBoostedGain = settings.Sx126XRxBoostedGain
					lora.OverrideFrequency = settings.OverrideFrequency
					lora.PaFanDisabled = settings.PaFanDisabled
					lora.IgnoreIncoming = cloneUint32Slice(settings.IgnoreIncoming)
					lora.IgnoreMqtt = settings.IgnoreMqtt
					lora.ConfigOkToMqtt = settings.ConfigOkToMqtt
					lora.FemLnaMode = generated.Config_LoRaConfig_FEM_LNA_Mode(settings.FemLnaMode)
					lora.SerialHalOnly = settings.SerialHalOnly
				})

			return err
		},
		func(saveCtx context.Context, node *nodeLink) error {
			// The modem preset names the unnamed channels, and newer firmware
			// applies a new one without a reboot.
			node.reload = true
			applied := s.regionApplied(node, newRegion)

			return s.sendAdminUnlessApplied(saveCtx, node, "set_config.lora", message, applied)
		},
	)
}

// regionApplied tells whether the node has taken a new region. Firmware 2.8
// changes its number while it applies the first one and doesn't acknowledge the
// message. It also turns transmission on then, which a second copy would undo.
// It returns nil if there is no new region to look for.
func (s *NodeSettingsService) regionApplied(node *nodeLink, region generated.Config_LoRaConfig_RegionCode) func(context.Context) (bool, error) {
	if region == generated.Config_LoRaConfig_UNSET {
		return nil
	}

	return func(ctx context.Context) (bool, error) {
		cfg, err := s.readConfig(ctx, node, generated.AdminMessage_LORA_CONFIG, "get_config.lora after set_config.lora")
		if err != nil {
			return false, err
		}

		return cfg.GetLora().GetRegion() == region, nil
	}
}
