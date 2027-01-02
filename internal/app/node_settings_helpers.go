package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"google.golang.org/protobuf/proto"
)

func (s *NodeSettingsService) loadConfig(
	ctx context.Context,
	target NodeSettingsTarget,
	configType generated.AdminMessage_ConfigType,
	action string,
) (*generated.Config, error) {
	if s == nil || s.bus == nil || s.radio == nil {
		return nil, fmt.Errorf("node settings service is not initialized")
	}
	nodeNum, parseErr := parseNodeID(target.NodeID)
	if parseErr != nil {
		return nil, parseErr
	}
	node := s.openLink(ctx, target, nodeNum)
	defer node.close()

	return s.readConfig(ctx, node, configType, action)
}

func (s *NodeSettingsService) readConfig(
	ctx context.Context,
	node *nodeLink,
	configType generated.AdminMessage_ConfigType,
	action string,
) (*generated.Config, error) {
	s.logger.Info("requesting node config", "action", action, "node_num", node.num)

	loadCtx, cancel := context.WithTimeout(ctx, nodeSettingsOpTimeout)
	defer cancel()

	var (
		resp *generated.AdminMessage
		err  error
	)
	for attempt := 0; attempt <= nodeSettingsReadRetry; attempt++ {
		resp, err = s.sendAdminAndWaitResponse(loadCtx, node, action, &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetConfigRequest{GetConfigRequest: configType},
		})
		if err == nil {
			break
		}
		if attempt >= nodeSettingsReadRetry || !isRetriableReadError(err) {
			return nil, err
		}
	}

	cfg := resp.GetGetConfigResponse()
	if cfg == nil {
		return nil, fmt.Errorf("%s response is empty", action)
	}

	return cfg, nil
}

func (s *NodeSettingsService) loadModuleConfig(
	ctx context.Context,
	target NodeSettingsTarget,
	configType generated.AdminMessage_ModuleConfigType,
	action string,
) (*generated.ModuleConfig, error) {
	if s == nil || s.bus == nil || s.radio == nil {
		return nil, fmt.Errorf("node settings service is not initialized")
	}
	nodeNum, parseErr := parseNodeID(target.NodeID)
	if parseErr != nil {
		return nil, parseErr
	}
	node := s.openLink(ctx, target, nodeNum)
	defer node.close()

	return s.readModuleConfig(ctx, node, configType, action)
}

func (s *NodeSettingsService) readModuleConfig(
	ctx context.Context,
	node *nodeLink,
	configType generated.AdminMessage_ModuleConfigType,
	action string,
) (*generated.ModuleConfig, error) {
	s.logger.Info("requesting node module config", "action", action, "node_num", node.num)

	loadCtx, cancel := context.WithTimeout(ctx, nodeSettingsOpTimeout)
	defer cancel()

	var (
		resp *generated.AdminMessage
		err  error
	)
	for attempt := 0; attempt <= nodeSettingsReadRetry; attempt++ {
		resp, err = s.sendAdminAndWaitResponse(loadCtx, node, action, &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetModuleConfigRequest{
				GetModuleConfigRequest: configType,
			},
		})
		if err == nil {
			break
		}
		if attempt >= nodeSettingsReadRetry || !isRetriableReadError(err) {
			return nil, err
		}
	}

	cfg := resp.GetGetModuleConfigResponse()
	if cfg == nil {
		return nil, fmt.Errorf("%s response is empty", action)
	}

	return cfg, nil
}

// Firmware stores a section as it is sent, so a save starts from what the node
// has and changes only what MeshGo knows. Anything else, like the fields of a
// newer firmware, would be reset. A nil message means that the node didn't send
// the section.

func configUpdate[S comparable](
	ctx context.Context,
	s *NodeSettingsService,
	node *nodeLink,
	action string,
	configType generated.AdminMessage_ConfigType,
	section func(*generated.Config) S,
	apply func(S),
) (*generated.AdminMessage, error) {
	current, err := s.readConfig(ctx, node, configType, "get_config before "+action)
	if err != nil {
		return nil, fmt.Errorf("read current settings: %w", err)
	}
	config := cloneProtoMessage(current)
	var missing S
	if section(config) == missing {
		return nil, fmt.Errorf("%s: the node didn't send the current settings", action)
	}
	apply(section(config))

	return &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: config}}, nil
}

func moduleConfigUpdate[S comparable](
	ctx context.Context,
	s *NodeSettingsService,
	node *nodeLink,
	action string,
	configType generated.AdminMessage_ModuleConfigType,
	section func(*generated.ModuleConfig) S,
	apply func(S),
) (*generated.AdminMessage, error) {
	current, err := s.readModuleConfig(ctx, node, configType, "get_module_config before "+action)
	if err != nil {
		return nil, fmt.Errorf("read current settings: %w", err)
	}
	config := cloneProtoMessage(current)
	var missing S
	if section(config) == missing {
		return nil, fmt.Errorf("%s: the node didn't send the current settings", action)
	}
	apply(section(config))

	return &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_SetModuleConfig{SetModuleConfig: config}}, nil
}

// updateConfig saves one section, with the fields which MeshGo knows set by apply.
func updateConfig[S comparable](
	ctx context.Context,
	s *NodeSettingsService,
	target NodeSettingsTarget,
	action string,
	configType generated.AdminMessage_ConfigType,
	section func(*generated.Config) S,
	apply func(S),
) error {
	return s.saveRead(ctx, target, action, func(readCtx context.Context, node *nodeLink) (*generated.AdminMessage, error) {
		return configUpdate(readCtx, s, node, action, configType, section, apply)
	})
}

func updateModuleConfig[S comparable](
	ctx context.Context,
	s *NodeSettingsService,
	target NodeSettingsTarget,
	action string,
	configType generated.AdminMessage_ModuleConfigType,
	section func(*generated.ModuleConfig) S,
	apply func(S),
) error {
	read := func(readCtx context.Context, node *nodeLink) (*generated.AdminMessage, error) {
		return moduleConfigUpdate(readCtx, s, node, action, configType, section, apply)
	}
	switch configType {
	case generated.AdminMessage_MQTT_CONFIG, generated.AdminMessage_SERIAL_CONFIG:
		if s != nil && s.sessionCutsBluetooth(target) {
			return s.saveWithoutSession(ctx, target, action, read)
		}
	}

	return s.saveRead(ctx, target, action, read)
}

// saveRead writes the one message which read makes.
func (s *NodeSettingsService) saveRead(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	read func(context.Context, *nodeLink) (*generated.AdminMessage, error),
) error {
	var message *generated.AdminMessage

	return s.editSettings(ctx, target, action, nodeSettingsOpTimeout,
		func(readCtx context.Context, node *nodeLink) (err error) {
			message, err = read(readCtx, node)

			return err
		},
		func(saveCtx context.Context, node *nodeLink) error {
			return s.sendAdminAndWaitStatus(saveCtx, node, action, message)
		},
	)
}

func (s *NodeSettingsService) runEditSettingsWrite(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	write func(context.Context, *nodeLink) error,
) error {
	return s.editSettings(ctx, target, action, nodeSettingsOpTimeout, nil, write)
}

// editSettings runs an edit transaction. read, if there is one, gets what write
// needs from the node; it runs before the transaction is opened, so that nothing
// is left open if it fails. The timeout is for the transaction alone.
func (s *NodeSettingsService) editSettings(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	timeout time.Duration,
	read func(context.Context, *nodeLink) error,
	write func(context.Context, *nodeLink) error,
) error {
	if s == nil || s.bus == nil || s.radio == nil {
		return fmt.Errorf("node settings service is not initialized")
	}
	if !s.isConnected() {
		return fmt.Errorf("device is not connected")
	}

	nodeNum, err := parseNodeID(target.NodeID)
	if err != nil {
		return err
	}
	s.logger.Info(
		"starting node settings edit transaction",
		"action", action,
		"node_id", strings.TrimSpace(target.NodeID),
		"node_num", nodeNum,
		"timeout", timeout,
	)

	release, err := s.beginSave()
	if err != nil {
		return err
	}
	defer release()

	node := s.openLink(ctx, target, nodeNum)
	defer s.closeSaveLink(node)

	if read != nil {
		if err := read(ctx, node); err != nil {
			return err
		}
	}

	saveCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := s.sendAdminAndWaitStatus(saveCtx, node, "begin_edit_settings", &generated.AdminMessage{
		PayloadVariant: &generated.AdminMessage_BeginEditSettings{BeginEditSettings: true},
	}); err != nil {
		return fmt.Errorf("begin edit settings: %w", err)
	}

	if err := write(saveCtx, node); err != nil {
		return err
	}

	if err := s.commitEditSettings(saveCtx, target, node); err != nil {
		return fmt.Errorf("commit edit settings: %w", err)
	}

	return nil
}

// ErrSaveUnconfirmed tells of a save which was sent, or may have been, and which
// the node has not confirmed.
var ErrSaveUnconfirmed = errors.New("the node has not confirmed the save")

// commitEditSettings ends an edit transaction.
func (s *NodeSettingsService) commitEditSettings(ctx context.Context, target NodeSettingsTarget, node *nodeLink) error {
	answered := len(node.requests)
	err := s.sendAdminAndWaitStatus(ctx, node, "commit_edit_settings", &generated.AdminMessage{
		PayloadVariant: &generated.AdminMessage_CommitEditSettings{CommitEditSettings: true},
	})
	if err == nil {
		return nil
	}

	return s.unconfirmedSave(ctx, target, "commit_edit_settings", len(node.requests) > answered, err)
}

// unconfirmedSave marks err as ErrSaveUnconfirmed if the node may have acted on
// the message which it ends. The node restarts after such a message, so its
// confirmation can get lost. written tells whether a copy has gone out, and ctx
// is the one which the message was sent with.
func (s *NodeSettingsService) unconfirmedSave(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	written bool,
	err error,
) error {
	// Once a copy is out, a refusal to send another one tells nothing about it.
	lostAfterwards := written && (errors.Is(err, errLinkLost) || ctx.Err() != nil ||
		errors.Is(err, radio.ErrNotConnected) || errors.Is(err, radio.ErrNodeChanged) ||
		errors.Is(err, radio.ErrNodeUnknown))
	unconfirmed := lostAfterwards || errors.Is(err, radio.ErrWriteFailed) || errors.Is(err, radio.ErrWriteInterrupted)
	// A reported failure says more than the time which may be up by now. Over the
	// mesh the acknowledgement alone can be lost, so only that is no refusal.
	var delivery *deliveryError
	if errors.As(err, &delivery) {
		unconfirmed = !target.IsLocal && delivery.unacknowledged()
	}
	if !unconfirmed {
		return err
	}
	s.logger.Warn("node settings save is not confirmed", "action", action, "written", written, "error", err)

	return fmt.Errorf("%w: %w", ErrSaveUnconfirmed, err)
}

// closeSaveLink ends the link of a save, and asks for the channels if the save
// has made that necessary.
func (s *NodeSettingsService) closeSaveLink(node *nodeLink) {
	node.close()
	if node.reload {
		s.reloadChannels()
	}
}

func (s *NodeSettingsService) loadAdminString(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	request *generated.AdminMessage,
	extract func(*generated.AdminMessage) string,
) (string, error) {
	if s == nil || s.bus == nil || s.radio == nil {
		return "", fmt.Errorf("node settings service is not initialized")
	}
	nodeNum, parseErr := parseNodeID(target.NodeID)
	if parseErr != nil {
		return "", parseErr
	}

	node := s.openLink(ctx, target, nodeNum)
	defer node.close()

	loadCtx, cancel := context.WithTimeout(ctx, nodeSettingsOpTimeout)
	defer cancel()

	resp, err := s.sendAdminAndWaitResponse(loadCtx, node, action, request)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(extract(resp)), nil
}

// optionalAdminString turns the result of loadAdminString into a profile field,
// which is left out if the firmware doesn't have the value.
func optionalAdminString(value string, err error) (*string, error) {
	if errors.Is(err, errAdminUnanswered) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &value, nil
}

func (s *NodeSettingsService) saveAdminString(
	ctx context.Context,
	target NodeSettingsTarget,
	action string,
	writeMessage func(string) *generated.AdminMessage,
	value string,
) error {
	return s.runEditSettingsWrite(ctx, target, action, func(saveCtx context.Context, node *nodeLink) error {
		return s.sendAdminAndWaitStatus(saveCtx, node, action, writeMessage(value))
	})
}

func (s *NodeSettingsService) loadOwner(ctx context.Context, target NodeSettingsTarget) (*generated.User, error) {
	if s == nil || s.bus == nil || s.radio == nil {
		return nil, fmt.Errorf("node settings service is not initialized")
	}
	nodeNum, parseErr := parseNodeID(target.NodeID)
	if parseErr != nil {
		return nil, parseErr
	}
	node := s.openLink(ctx, target, nodeNum)
	defer node.close()

	return s.readOwner(ctx, node)
}

func (s *NodeSettingsService) readOwner(ctx context.Context, node *nodeLink) (*generated.User, error) {
	s.logger.Info("requesting node owner settings", "action", "get_owner", "node_num", node.num)

	loadCtx, cancel := context.WithTimeout(ctx, nodeSettingsOpTimeout)
	defer cancel()

	var (
		resp *generated.AdminMessage
		err  error
	)
	for attempt := 0; attempt <= nodeSettingsReadRetry; attempt++ {
		resp, err = s.sendAdminAndWaitResponse(loadCtx, node, "get_owner", &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetOwnerRequest{GetOwnerRequest: true},
		})
		if err == nil {
			break
		}
		if attempt >= nodeSettingsReadRetry || !isRetriableReadError(err) {
			return nil, err
		}
	}

	owner := resp.GetGetOwnerResponse()
	if owner == nil {
		return nil, fmt.Errorf("owner response is empty")
	}

	return owner, nil
}

func cloneProtoMessage[T proto.Message](in T) T {
	if any(in) == nil {
		var zero T

		return zero
	}

	return proto.Clone(in).(T)
}

func cloneUint32Slice(values []uint32) []uint32 {
	if len(values) == 0 {
		return nil
	}

	out := make([]uint32, len(values))
	copy(out, values)

	return out
}
