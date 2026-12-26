package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadExternalNotificationSettings(ctx context.Context, target NodeSettingsTarget) (NodeExternalNotificationSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_EXTNOTIF_CONFIG, "get_module_config.external_notification")
	if err != nil {
		return NodeExternalNotificationSettings{}, err
	}
	notification := cfg.GetExternalNotification()
	if notification == nil {
		return NodeExternalNotificationSettings{}, fmt.Errorf("external notification module config payload is empty")
	}
	ringtone, err := s.LoadRingtone(ctx, target)
	ringtoneUnsupported := errors.Is(err, errAdminUnanswered)
	if err != nil && !ringtoneUnsupported {
		return NodeExternalNotificationSettings{}, err
	}

	return NodeExternalNotificationSettings{
		NodeID:              strings.TrimSpace(target.NodeID),
		Enabled:             notification.GetEnabled(),
		OutputMS:            notification.GetOutputMs(),
		OutputGPIO:          notification.GetOutput(),
		OutputVibraGPIO:     notification.GetOutputVibra(),
		OutputBuzzerGPIO:    notification.GetOutputBuzzer(),
		OutputActiveHigh:    notification.GetActive(),
		AlertMessageLED:     notification.GetAlertMessage(),
		AlertMessageVibra:   notification.GetAlertMessageVibra(),
		AlertMessageBuzzer:  notification.GetAlertMessageBuzzer(),
		AlertBellLED:        notification.GetAlertBell(),
		AlertBellVibra:      notification.GetAlertBellVibra(),
		AlertBellBuzzer:     notification.GetAlertBellBuzzer(),
		UsePWMBuzzer:        notification.GetUsePwm(),
		NagTimeoutSecs:      notification.GetNagTimeout(),
		Ringtone:            ringtone,
		RingtoneUnsupported: ringtoneUnsupported,
		UseI2SAsBuzzer:      notification.GetUseI2SAsBuzzer(),
	}, nil
}

func (s *NodeSettingsService) SaveExternalNotificationSettings(ctx context.Context, target NodeSettingsTarget, settings NodeExternalNotificationSettings) error {
	var config *generated.AdminMessage

	return s.editSettings(ctx, target, "set_module_config.external_notification", nodeSettingsOpTimeout,
		func(readCtx context.Context, node *nodeLink) (err error) {
			config, err = moduleConfigUpdate(readCtx, s, node, "set_module_config.external_notification", generated.AdminMessage_EXTNOTIF_CONFIG,
				(*generated.ModuleConfig).GetExternalNotification, func(notification *generated.ModuleConfig_ExternalNotificationConfig) {
					notification.Enabled = settings.Enabled
					notification.OutputMs = settings.OutputMS
					notification.Output = settings.OutputGPIO
					notification.OutputVibra = settings.OutputVibraGPIO
					notification.OutputBuzzer = settings.OutputBuzzerGPIO
					notification.Active = settings.OutputActiveHigh
					notification.AlertMessage = settings.AlertMessageLED
					notification.AlertMessageVibra = settings.AlertMessageVibra
					notification.AlertMessageBuzzer = settings.AlertMessageBuzzer
					notification.AlertBell = settings.AlertBellLED
					notification.AlertBellVibra = settings.AlertBellVibra
					notification.AlertBellBuzzer = settings.AlertBellBuzzer
					notification.UsePwm = settings.UsePWMBuzzer
					notification.NagTimeout = settings.NagTimeoutSecs
					notification.UseI2SAsBuzzer = settings.UseI2SAsBuzzer
				})

			return err
		},
		func(saveCtx context.Context, node *nodeLink) error {
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_module_config.external_notification", config); err != nil {
				return fmt.Errorf("set external notification module config: %w", err)
			}

			if settings.RingtoneUnsupported {
				return nil
			}
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_ringtone_message", &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetRingtoneMessage{SetRingtoneMessage: settings.Ringtone},
			}); err != nil {
				return fmt.Errorf("set ringtone message: %w", err)
			}

			return nil
		},
	)
}
