package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func (s *NodeSettingsService) LoadCannedMessageSettings(ctx context.Context, target NodeSettingsTarget) (NodeCannedMessageSettings, error) {
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_CANNEDMSG_CONFIG, "get_module_config.canned_message")
	if err != nil {
		return NodeCannedMessageSettings{}, err
	}
	canned := cfg.GetCannedMessage()
	if canned == nil {
		return NodeCannedMessageSettings{}, fmt.Errorf("canned message module config payload is empty")
	}
	enabled := canned.GetEnabled()                   //nolint:staticcheck // device protocol still exposes deprecated fields
	allowInputSource := canned.GetAllowInputSource() //nolint:staticcheck // device protocol still exposes deprecated fields
	// Firmware for a device without a screen leaves the messages out.
	messages, err := s.LoadCannedMessages(ctx, target)
	messagesUnsupported := errors.Is(err, errAdminUnanswered)
	if err != nil && !messagesUnsupported {
		return NodeCannedMessageSettings{}, err
	}

	return NodeCannedMessageSettings{
		NodeID:                strings.TrimSpace(target.NodeID),
		Rotary1Enabled:        canned.GetRotary1Enabled(),
		InputBrokerPinA:       canned.GetInputbrokerPinA(),
		InputBrokerPinB:       canned.GetInputbrokerPinB(),
		InputBrokerPinPress:   canned.GetInputbrokerPinPress(),
		InputBrokerEventCW:    int32(canned.GetInputbrokerEventCw()),
		InputBrokerEventCCW:   int32(canned.GetInputbrokerEventCcw()),
		InputBrokerEventPress: int32(canned.GetInputbrokerEventPress()),
		UpDown1Enabled:        canned.GetUpdown1Enabled(),
		Enabled:               enabled,
		AllowInputSource:      allowInputSource,
		SendBell:              canned.GetSendBell(),
		Messages:              messages,
		MessagesUnsupported:   messagesUnsupported,
	}, nil
}

func (s *NodeSettingsService) SaveCannedMessageSettings(ctx context.Context, target NodeSettingsTarget, settings NodeCannedMessageSettings) error {
	var config *generated.AdminMessage

	return s.editSettings(ctx, target, "set_module_config.canned_message", nodeSettingsOpTimeout,
		func(readCtx context.Context, node *nodeLink) (err error) {
			config, err = moduleConfigUpdate(readCtx, s, node, "set_module_config.canned_message", generated.AdminMessage_CANNEDMSG_CONFIG,
				(*generated.ModuleConfig).GetCannedMessage, func(canned *generated.ModuleConfig_CannedMessageConfig) {
					canned.Rotary1Enabled = settings.Rotary1Enabled
					canned.InputbrokerPinA = settings.InputBrokerPinA
					canned.InputbrokerPinB = settings.InputBrokerPinB
					canned.InputbrokerPinPress = settings.InputBrokerPinPress
					canned.InputbrokerEventCw = generated.ModuleConfig_CannedMessageConfig_InputEventChar(settings.InputBrokerEventCW)
					canned.InputbrokerEventCcw = generated.ModuleConfig_CannedMessageConfig_InputEventChar(settings.InputBrokerEventCCW)
					canned.InputbrokerEventPress = generated.ModuleConfig_CannedMessageConfig_InputEventChar(settings.InputBrokerEventPress)
					canned.Updown1Enabled = settings.UpDown1Enabled
					canned.Enabled = settings.Enabled                   //nolint:staticcheck // device protocol still exposes deprecated fields
					canned.AllowInputSource = settings.AllowInputSource //nolint:staticcheck // device protocol still exposes deprecated fields
					canned.SendBell = settings.SendBell
				})

			return err
		},
		func(saveCtx context.Context, node *nodeLink) error {
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_module_config.canned_message", config); err != nil {
				return fmt.Errorf("set canned message module config: %w", err)
			}

			if settings.MessagesUnsupported {
				return nil
			}
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_canned_message_module_messages", &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetCannedMessageModuleMessages{SetCannedMessageModuleMessages: settings.Messages},
			}); err != nil {
				return fmt.Errorf("set canned messages: %w", err)
			}

			return nil
		},
	)
}
