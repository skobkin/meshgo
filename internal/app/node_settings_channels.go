package app

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"google.golang.org/protobuf/proto"
)

const (
	// NodeChannelMaxSlots is the currently supported channel slot count.
	// Keep this as a single constant so raising channel limits is a small update.
	NodeChannelMaxSlots = 8

	nodeSettingsChannelsReadTimeout = nodeSettingsOpTimeout + 8*time.Second
	nodeSettingsChannelsSaveTimeout = nodeSettingsOpTimeout + 20*time.Second
)

func (s *NodeSettingsService) LoadChannelSettings(ctx context.Context, target NodeSettingsTarget) (NodeChannelSettingsList, error) {
	if s == nil || s.bus == nil || s.radio == nil {
		return NodeChannelSettingsList{}, fmt.Errorf("node settings service is not initialized")
	}

	nodeNum, parseErr := parseNodeID(target.NodeID)
	if parseErr != nil {
		return NodeChannelSettingsList{}, parseErr
	}
	node := s.openLink(ctx, target, nodeNum)
	defer node.close()

	return s.readChannelSettings(ctx, target, node)
}

func (s *NodeSettingsService) readChannelSettings(
	ctx context.Context,
	target NodeSettingsTarget,
	node *nodeLink,
) (NodeChannelSettingsList, error) {
	s.logger.Info("requesting node channel settings", "node_id", strings.TrimSpace(target.NodeID), "node_num", node.num)

	loadCtx, cancel := context.WithTimeout(ctx, nodeSettingsChannelsReadTimeout)
	defer cancel()

	slots := make([]*NodeChannelSettings, NodeChannelMaxSlots)
	primary := make([]bool, NodeChannelMaxSlots)
	for requestIndex := uint32(1); requestIndex <= uint32(NodeChannelMaxSlots); requestIndex++ {
		action := fmt.Sprintf("get_channel.%d", requestIndex)

		var (
			resp *generated.AdminMessage
			err  error
		)
		for attempt := 0; attempt <= nodeSettingsReadRetry; attempt++ {
			resp, err = s.sendAdminAndWaitResponse(loadCtx, node, action, &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_GetChannelRequest{GetChannelRequest: requestIndex},
			})
			if err == nil {
				break
			}
			if attempt >= nodeSettingsReadRetry || !isRetriableReadError(err) {
				s.logger.Warn(
					"requesting node channel settings failed",
					"node_id", strings.TrimSpace(target.NodeID),
					"request_index", requestIndex,
					"error", err,
				)

				return NodeChannelSettingsList{}, fmt.Errorf("load channel %d: %w", requestIndex, err)
			}
			s.logger.Warn(
				"requesting node channel settings timed out, retrying",
				"node_id", strings.TrimSpace(target.NodeID),
				"request_index", requestIndex,
				"attempt", attempt+1,
				"max_attempts", nodeSettingsReadRetry+1,
				"error", err,
			)
		}

		channel := resp.GetGetChannelResponse()
		if channel == nil {
			s.logger.Warn(
				"requesting node channel settings returned empty channel payload",
				"node_id", strings.TrimSpace(target.NodeID),
				"request_index", requestIndex,
			)

			return NodeChannelSettingsList{}, fmt.Errorf("channel %d response is empty", requestIndex)
		}

		index := int(channel.GetIndex())
		if index < 0 || index >= NodeChannelMaxSlots {
			s.logger.Warn(
				"requesting node channel settings returned out-of-range index",
				"node_id", strings.TrimSpace(target.NodeID),
				"request_index", requestIndex,
				"index", index,
			)

			continue
		}
		if channel.GetRole() == generated.Channel_DISABLED {
			slots[index] = nil

			continue
		}

		settings := NodeChannelSettingsFromProto(channel.GetSettings())
		slots[index] = &settings
		primary[index] = channel.GetRole() == generated.Channel_PRIMARY
	}

	loaded := NodeChannelSettingsList{
		NodeID:   strings.TrimSpace(target.NodeID),
		MaxSlots: NodeChannelMaxSlots,
		Channels: make([]NodeChannelSettings, 0, NodeChannelMaxSlots),
	}
	for index := 0; index < NodeChannelMaxSlots; index++ {
		if slots[index] == nil {
			continue
		}
		loaded.Channels = append(loaded.Channels, cloneNodeChannelSettings(*slots[index]))
		loaded.Slots = append(loaded.Slots, NodeChannelSlot{Index: index, Primary: primary[index]})
	}

	s.logger.Info(
		"received node channel settings response",
		"node_id", strings.TrimSpace(target.NodeID),
		"channel_count", len(loaded.Channels),
		"max_slots", loaded.MaxSlots,
	)

	return loaded, nil
}

func (s *NodeSettingsService) SaveChannelSettings(ctx context.Context, target NodeSettingsTarget, settings NodeChannelSettingsList) error {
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
	s.logger.Info("saving node channel settings", "node_id", strings.TrimSpace(target.NodeID), "node_num", nodeNum)

	release, err := s.beginSave()
	if err != nil {
		return err
	}
	defer release()

	saveCtx, cancel := context.WithTimeout(ctx, nodeSettingsChannelsSaveTimeout)
	defer cancel()

	node := s.openLink(saveCtx, target, nodeNum)
	defer s.closeSaveLink(node)

	current, err := s.readChannelSettings(saveCtx, target, node)
	if err != nil {
		s.logger.Warn("loading current channel settings before save failed", "node_id", strings.TrimSpace(target.NodeID), "error", err)

		return fmt.Errorf("load current channels: %w", err)
	}

	targetMaxSlots := settings.MaxSlots
	if targetMaxSlots <= 0 {
		targetMaxSlots = NodeChannelMaxSlots
	}
	if targetMaxSlots > NodeChannelMaxSlots {
		targetMaxSlots = NodeChannelMaxSlots
	}

	changes := diffNodeChannels(current.Channels, settings.Channels, targetMaxSlots)
	if len(changes) == 0 {
		s.logger.Info("saving node channel settings skipped: no changes detected", "node_id", strings.TrimSpace(target.NodeID))

		return nil
	}

	if err := s.sendAdminAndWaitStatus(saveCtx, node, "begin_edit_settings", &generated.AdminMessage{
		PayloadVariant: &generated.AdminMessage_BeginEditSettings{BeginEditSettings: true},
	}); err != nil {
		s.logger.Warn("begin edit settings failed", "node_id", strings.TrimSpace(target.NodeID), "error", err)

		return fmt.Errorf("begin edit settings: %w", err)
	}

	// Also after a failure: the channels sent until then may have changed.
	node.reload = true
	for index, change := range changes {
		action := fmt.Sprintf("set_channel.%d", change.GetIndex())
		if err := s.sendAdminAndWaitStatus(saveCtx, node, action, &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_SetChannel{SetChannel: change},
		}); err != nil {
			s.logger.Warn(
				"set channel failed",
				"node_id", strings.TrimSpace(target.NodeID),
				"channel_index", change.GetIndex(),
				"change", index+1,
				"change_total", len(changes),
				"error", err,
			)

			return fmt.Errorf(
				"set channel %d/%d (index %d): %w",
				index+1,
				len(changes),
				change.GetIndex(),
				err,
			)
		}
	}

	if err := s.sendAdminAndWaitStatus(saveCtx, node, "commit_edit_settings", &generated.AdminMessage{
		PayloadVariant: &generated.AdminMessage_CommitEditSettings{CommitEditSettings: true},
	}); err != nil {
		s.logger.Warn("commit edit settings failed", "node_id", strings.TrimSpace(target.NodeID), "error", err)

		return fmt.Errorf("commit edit settings: %w", err)
	}

	s.logger.Info(
		"saved node channel settings",
		"node_id", strings.TrimSpace(target.NodeID),
		"change_count", len(changes),
	)

	return nil
}

func diffNodeChannels(current []NodeChannelSettings, desired []NodeChannelSettings, maxSlots int) []*generated.Channel {
	if maxSlots <= 0 {
		maxSlots = NodeChannelMaxSlots
	}
	if maxSlots > NodeChannelMaxSlots {
		maxSlots = NodeChannelMaxSlots
	}
	maxSlots32, ok := safeIntToInt32(maxSlots)
	if !ok {
		maxSlots32 = int32(NodeChannelMaxSlots)
	}

	changes := make([]*generated.Channel, 0, maxSlots)
	for index := int32(0); index < maxSlots32; index++ {
		slot := int(index)
		currentSettings, hasCurrent := nodeChannelAt(current, slot)
		desiredSettings, hasDesired := nodeChannelAt(desired, slot)
		if hasCurrent == hasDesired && (!hasCurrent || currentSettings.Equal(desiredSettings)) {
			continue
		}

		channel := &generated.Channel{Index: index}
		if hasDesired {
			if slot == 0 {
				channel.Role = generated.Channel_PRIMARY
			} else {
				channel.Role = generated.Channel_SECONDARY
			}
			channel.Settings = desiredSettings.Proto()
		} else {
			channel.Role = generated.Channel_DISABLED
			channel.Settings = &generated.ChannelSettings{}
		}
		changes = append(changes, channel)
	}

	return changes
}

func nodeChannelAt(channels []NodeChannelSettings, index int) (NodeChannelSettings, bool) {
	if index < 0 || index >= len(channels) {
		return NodeChannelSettings{}, false
	}

	return cloneNodeChannelSettings(channels[index]), true
}

// NodeChannelSettingsFromProto reads a channel as the node has it.
func NodeChannelSettingsFromProto(settings *generated.ChannelSettings) NodeChannelSettings {
	if settings == nil {
		return NodeChannelSettings{}
	}

	module := settings.GetModuleSettings()

	return NodeChannelSettings{
		Name:              strings.TrimSpace(settings.GetName()),
		PSK:               cloneBytes(settings.GetPsk()),
		ID:                settings.GetId(),
		UplinkEnabled:     settings.GetUplinkEnabled(),
		DownlinkEnabled:   settings.GetDownlinkEnabled(),
		PositionPrecision: module.GetPositionPrecision(),
		Muted:             module.GetIsMuted(),
		source:            cloneProtoMessage(settings),
	}
}

// WithHiddenFieldsOf returns s as an edit of the channel which other describes:
// it keeps what the node holds for that one and MeshGo doesn't show.
func (s NodeChannelSettings) WithHiddenFieldsOf(other NodeChannelSettings) NodeChannelSettings {
	s.source = other.source

	return s
}

// Proto returns the channel as it is sent to a node.
func (s NodeChannelSettings) Proto() *generated.ChannelSettings {
	out := &generated.ChannelSettings{}
	if s.source != nil {
		out = cloneProtoMessage(s.source)
	}
	out.Psk = cloneBytes(s.PSK)
	out.Name = strings.TrimSpace(s.Name)
	out.Id = s.ID
	out.UplinkEnabled = s.UplinkEnabled
	out.DownlinkEnabled = s.DownlinkEnabled
	if out.ModuleSettings == nil {
		out.ModuleSettings = &generated.ModuleSettings{}
	}
	out.ModuleSettings.PositionPrecision = s.PositionPrecision
	out.ModuleSettings.IsMuted = s.Muted

	return out
}

// Equal reports whether both channels would be sent to a node alike.
func (s NodeChannelSettings) Equal(other NodeChannelSettings) bool {
	return proto.Equal(s.Proto(), other.Proto())
}

func cloneNodeChannelSettings(value NodeChannelSettings) NodeChannelSettings {
	// The message from the node is never changed, so the copies can share it.
	out := value
	out.Name = strings.TrimSpace(value.Name)
	out.PSK = cloneBytes(value.PSK)

	return out
}

func safeIntToInt32(value int) (int32, bool) {
	if value > math.MaxInt32 || value < math.MinInt32 {
		return 0, false
	}

	return int32(value), true
}
