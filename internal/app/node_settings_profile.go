package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const nodeSettingsProfileImportTimeout = 45 * time.Second

func (s *NodeSettingsService) LoadRingtone(ctx context.Context, target NodeSettingsTarget) (string, error) {
	return s.loadAdminString(
		ctx,
		target,
		"get_ringtone",
		&generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetRingtoneRequest{GetRingtoneRequest: true},
		},
		func(message *generated.AdminMessage) string { return message.GetGetRingtoneResponse() },
	)
}

func (s *NodeSettingsService) SaveRingtone(ctx context.Context, target NodeSettingsTarget, ringtone string) error {
	return s.saveAdminString(ctx, target, "set_ringtone_message", func(value string) *generated.AdminMessage {
		return &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_SetRingtoneMessage{SetRingtoneMessage: value},
		}
	}, ringtone)
}

func (s *NodeSettingsService) LoadCannedMessages(ctx context.Context, target NodeSettingsTarget) (string, error) {
	return s.loadAdminString(
		ctx,
		target,
		"get_canned_message_module_messages",
		&generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_GetCannedMessageModuleMessagesRequest{
				GetCannedMessageModuleMessagesRequest: true,
			},
		},
		func(message *generated.AdminMessage) string {
			return message.GetGetCannedMessageModuleMessagesResponse()
		},
	)
}

func (s *NodeSettingsService) SaveCannedMessages(ctx context.Context, target NodeSettingsTarget, messages string) error {
	return s.saveAdminString(ctx, target, "set_canned_message_module_messages", func(value string) *generated.AdminMessage {
		return &generated.AdminMessage{
			PayloadVariant: &generated.AdminMessage_SetCannedMessageModuleMessages{
				SetCannedMessageModuleMessages: value,
			},
		}
	}, messages)
}

func (s *NodeSettingsService) ExportProfile(ctx context.Context, target NodeSettingsTarget) (*generated.DeviceProfile, error) {
	owner, err := s.loadOwner(ctx, target)
	if err != nil {
		return nil, err
	}
	loraCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_LORA_CONFIG, "get_config.lora")
	if err != nil {
		return nil, err
	}
	if loraCfg.GetLora() == nil {
		return nil, fmt.Errorf("LoRa config payload is empty")
	}
	channels, err := s.LoadChannelSettings(ctx, target)
	if err != nil {
		return nil, err
	}
	deviceCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_DEVICE_CONFIG, "get_config.device")
	if err != nil {
		return nil, err
	}
	positionCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_POSITION_CONFIG, "get_config.position")
	if err != nil {
		return nil, err
	}
	powerCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_POWER_CONFIG, "get_config.power")
	if err != nil {
		return nil, err
	}
	networkCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_NETWORK_CONFIG, "get_config.network")
	if err != nil {
		return nil, err
	}
	displayCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_DISPLAY_CONFIG, "get_config.display")
	if err != nil {
		return nil, err
	}
	bluetoothCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_BLUETOOTH_CONFIG, "get_config.bluetooth")
	if err != nil {
		return nil, err
	}
	securityCfg, err := s.loadConfig(ctx, target, generated.AdminMessage_SECURITY_CONFIG, "get_config.security")
	if err != nil {
		return nil, err
	}

	mqttCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_MQTT_CONFIG, "get_module_config.mqtt")
	if err != nil {
		return nil, err
	}
	serialCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_SERIAL_CONFIG, "get_module_config.serial")
	if err != nil {
		return nil, err
	}
	externalNotificationCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_EXTNOTIF_CONFIG, "get_module_config.external_notification")
	if err != nil {
		return nil, err
	}
	storeForwardCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_STOREFORWARD_CONFIG, "get_module_config.store_forward")
	if err != nil {
		return nil, err
	}
	rangeTestCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_RANGETEST_CONFIG, "get_module_config.range_test") //nolint:staticcheck // firmware before 2.8 still runs Range Test
	if err != nil {
		return nil, err
	}
	telemetryCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_TELEMETRY_CONFIG, "get_module_config.telemetry")
	if err != nil {
		return nil, err
	}
	cannedCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_CANNEDMSG_CONFIG, "get_module_config.canned_message")
	if err != nil {
		return nil, err
	}
	audioCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_AUDIO_CONFIG, "get_module_config.audio")
	if err != nil {
		return nil, err
	}
	remoteHardwareCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_REMOTEHARDWARE_CONFIG, "get_module_config.remote_hardware")
	if err != nil {
		return nil, err
	}
	neighborInfoCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_NEIGHBORINFO_CONFIG, "get_module_config.neighbor_info")
	if err != nil {
		return nil, err
	}
	ambientLightingCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_AMBIENTLIGHTING_CONFIG, "get_module_config.ambient_lighting")
	if err != nil {
		return nil, err
	}
	detectionSensorCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_DETECTIONSENSOR_CONFIG, "get_module_config.detection_sensor")
	if err != nil {
		return nil, err
	}
	paxcounterCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_PAXCOUNTER_CONFIG, "get_module_config.paxcounter")
	if err != nil {
		return nil, err
	}
	statusMessageCfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_STATUSMESSAGE_CONFIG, "get_module_config.status_message")
	if err != nil {
		return nil, err
	}
	tak, err := s.exportTAK(ctx, target)
	if err != nil {
		return nil, err
	}
	ringtone, err := optionalAdminString(s.LoadRingtone(ctx, target))
	if err != nil {
		return nil, err
	}
	cannedMessages, err := optionalAdminString(s.LoadCannedMessages(ctx, target))
	if err != nil {
		return nil, err
	}
	if ringtone == nil {
		ReportSkipped(ctx, NodeProfileSkip{Section: NodeProfileSectionRingtone})
	}
	if cannedMessages == nil {
		ReportSkipped(ctx, NodeProfileSkip{Section: NodeProfileSectionCannedMessages})
	}

	s.noteMeshBeacon(ctx, target)

	var channelURL string
	if len(channels.Channels) > 0 {
		channelURL, err = profileChannelURL(channels.Channels, loraCfg.GetLora())
		if err != nil {
			return nil, err
		}
	}

	profile := &generated.DeviceProfile{
		FixedPosition: s.exportFixedPosition(ctx, target, positionCfg.GetPosition()),

		LongName:  strPtr(owner.GetLongName()),
		ShortName: strPtr(owner.GetShortName()),
		// Nil stays nil, so that an import doesn't make up a value.
		IsUnmessagable: owner.IsUnmessagable,
		IsLicensed:     boolPtr(owner.GetIsLicensed()),
		Config: &generated.LocalConfig{
			Device:    cloneProtoMessage(deviceCfg.GetDevice()),
			Position:  cloneProtoMessage(positionCfg.GetPosition()),
			Power:     cloneProtoMessage(powerCfg.GetPower()),
			Network:   cloneProtoMessage(networkCfg.GetNetwork()),
			Display:   cloneProtoMessage(displayCfg.GetDisplay()),
			Lora:      cloneProtoMessage(loraCfg.GetLora()),
			Bluetooth: cloneProtoMessage(bluetoothCfg.GetBluetooth()),
			Security:  cloneProtoMessage(securityCfg.GetSecurity()),
		},
		ModuleConfig: &generated.LocalModuleConfig{
			Mqtt:                 cloneProtoMessage(mqttCfg.GetMqtt()),
			Serial:               cloneProtoMessage(serialCfg.GetSerial()),
			ExternalNotification: cloneProtoMessage(externalNotificationCfg.GetExternalNotification()),
			StoreForward:         cloneProtoMessage(storeForwardCfg.GetStoreForward()),
			RangeTest:            cloneProtoMessage(rangeTestCfg.GetRangeTest()), //nolint:staticcheck // firmware before 2.8 still runs Range Test
			Telemetry:            cloneProtoMessage(telemetryCfg.GetTelemetry()),
			CannedMessage:        cloneProtoMessage(cannedCfg.GetCannedMessage()),
			Audio:                cloneProtoMessage(audioCfg.GetAudio()),
			RemoteHardware:       cloneProtoMessage(remoteHardwareCfg.GetRemoteHardware()),
			NeighborInfo:         cloneProtoMessage(neighborInfoCfg.GetNeighborInfo()),
			AmbientLighting:      cloneProtoMessage(ambientLightingCfg.GetAmbientLighting()),
			DetectionSensor:      cloneProtoMessage(detectionSensorCfg.GetDetectionSensor()),
			Paxcounter:           cloneProtoMessage(paxcounterCfg.GetPaxcounter()),
			Statusmessage:        cloneProtoMessage(statusMessageCfg.GetStatusmessage()),
			Tak:                  tak,
		},
		Ringtone:       ringtone,
		CannedMessages: cannedMessages,
	}
	if channelURL != "" {
		profile.ChannelUrl = strPtr(channelURL)
	}

	return profile, nil
}

func (s *NodeSettingsService) ImportProfile(
	ctx context.Context,
	target NodeSettingsTarget,
	profile *generated.DeviceProfile,
	options NodeProfileImportOptions,
) error {
	if profile == nil {
		return fmt.Errorf("device profile is empty")
	}

	var channelSet *generated.ChannelSet
	if !options.KeepExistingChannels && strings.TrimSpace(profile.GetChannelUrl()) != "" {
		var err error
		channelSet, err = ParseChannelShareURL(profile.GetChannelUrl())
		if err != nil {
			return fmt.Errorf("parse profile channel URL: %w", err)
		}
	}

	// urlLoRa is set if the LoRa config of the channel URL is used and not the
	// profile's own one.
	var urlLoRa *generated.Config_LoRaConfig
	if channelSet != nil {
		channelSet.Settings = withoutBlankSecondaries(channelSet.GetSettings())
		if config := profile.GetConfig().GetLora(); isShareFormOf(channelSet.GetLoraConfig(), config) {
			channelSet.LoraConfig = cloneProtoMessage(config)
		} else {
			urlLoRa = channelSet.GetLoraConfig()
		}
	}

	// Read before the save, which can make the tracker forget the node.
	capabilities := s.targetCapabilities(target)
	writeOwner := profile.LongName != nil || profile.ShortName != nil || profile.IsUnmessagable != nil
	var currentOwner *generated.User
	// The owner also tells whether the node is licensed already.
	if writeOwner || profile.GetIsLicensed() {
		var err error
		currentOwner, err = s.loadOwner(ctx, target)
		if err != nil && writeOwner {
			return fmt.Errorf("load user settings for profile import: %w", err)
		}
	}

	// The LoRa config which will be written, if any.
	lora := profile.GetConfig().GetLora()
	if channelSet.GetLoraConfig() != nil {
		lora = channelSet.GetLoraConfig()
	}
	// newRegion is set when the import changes the region.
	var newRegion generated.Config_LoRaConfig_RegionCode
	var read func(context.Context, *nodeLink) error
	if lora != nil {
		read = func(readCtx context.Context, node *nodeLink) error {
			current, err := s.readConfig(readCtx, node, generated.AdminMessage_LORA_CONFIG, "get_config.lora before install_profile")
			if err != nil {
				return fmt.Errorf("read current settings: %w", err)
			}
			if current.GetLora().GetRegion() != lora.GetRegion() {
				newRegion = lora.GetRegion()
			}
			// A link describes the radio settings of a channel, not this hardware.
			if urlLoRa != nil {
				urlLoRa.FemLnaMode = current.GetLora().GetFemLnaMode()
				urlLoRa.SerialHalOnly = current.GetLora().GetSerialHalOnly()
				urlLoRa.TransparentMode = current.GetLora().GetTransparentMode()
			}

			return nil
		}
	}

	// MQTT and Serial settings would cut off the commit on some connections.
	// leftOut names those of them which the node doesn't have already.
	var leftOut []NodeProfileSkip
	cutsBluetooth := s.sessionCutsBluetooth(target)
	if cutsBluetooth {
		readLoRa := read
		read = func(readCtx context.Context, node *nodeLink) error {
			if readLoRa != nil {
				if err := readLoRa(readCtx, node); err != nil {
					return err
				}
			}
			leftOut = s.differingBluetoothCutters(readCtx, node, profile.GetModuleConfig())

			return nil
		}
	}

	// started is set once something may have been written.
	var started bool
	err := s.editSettings(ctx, target, "install_profile", nodeSettingsProfileImportTimeout, read, func(saveCtx context.Context, node *nodeLink) error {
		started = true
		// Not earlier: an import which writes nothing leaves nothing out.
		ReportSkipped(ctx, profileSkips(profile, capabilities, currentOwner.GetIsLicensed())...)
		ReportSkipped(ctx, leftOut...)
		setOwner := func() error {
			if !writeOwner {
				return nil
			}
			// Licensed mode is not taken from the profile, as on Android: it
			// needs more than the flag.
			owner := cloneProtoMessage(currentOwner)
			owner.Id = strings.TrimSpace(target.NodeID)
			owner.LongName = firstNonEmpty(profile.GetLongName(), currentOwner.GetLongName())
			owner.ShortName = firstNonEmpty(profile.GetShortName(), currentOwner.GetShortName())
			if profile.IsUnmessagable != nil {
				owner.IsUnmessagable = boolPtr(profile.GetIsUnmessagable())
			}
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_owner", &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetOwner{SetOwner: owner},
			}); err != nil {
				return fmt.Errorf("set owner from profile: %w", err)
			}

			return nil
		}
		// A new role brings its own unmessageable flag, which the profile's must
		// follow. Without one the owner goes first: firmware takes a missing flag
		// for false, so the current one is sent, and the role has to override it.
		ownerAfterDevice := profile.IsUnmessagable != nil && profile.GetConfig().GetDevice() != nil
		if !ownerAfterDevice {
			if err := setOwner(); err != nil {
				return err
			}
		}

		if cfg := profile.GetConfig(); cfg != nil {
			if cfg.GetDevice() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.device", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Device{Device: cloneProtoMessage(cfg.GetDevice())},
					}},
				}); err != nil {
					return fmt.Errorf("set device config from profile: %w", err)
				}
			}
			if ownerAfterDevice {
				if err := setOwner(); err != nil {
					return err
				}
			}
			if cfg.GetPosition() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.position", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Position{Position: cloneProtoMessage(cfg.GetPosition())},
					}},
				}); err != nil {
					return fmt.Errorf("set position config from profile: %w", err)
				}
			}
			if cfg.GetPower() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.power", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Power{Power: cloneProtoMessage(cfg.GetPower())},
					}},
				}); err != nil {
					return fmt.Errorf("set power config from profile: %w", err)
				}
			}
			if cfg.GetNetwork() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.network", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Network{Network: cloneProtoMessage(cfg.GetNetwork())},
					}},
				}); err != nil {
					return fmt.Errorf("set network config from profile: %w", err)
				}
			}
			if cfg.GetDisplay() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.display", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Display{Display: cloneProtoMessage(cfg.GetDisplay())},
					}},
				}); err != nil {
					return fmt.Errorf("set display config from profile: %w", err)
				}
			}
			if cfg.GetLora() != nil && (channelSet == nil || channelSet.GetLoraConfig() == nil) {
				node.reload = true
				applied := s.regionApplied(node, newRegion)
				if err := s.sendAdminUnlessApplied(saveCtx, node, "set_config.lora", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Lora{Lora: cloneProtoMessage(cfg.GetLora())},
					}},
				}, applied); err != nil {
					return fmt.Errorf("set lora config from profile: %w", err)
				}
			}
			if cfg.GetBluetooth() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.bluetooth", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Bluetooth{Bluetooth: cloneProtoMessage(cfg.GetBluetooth())},
					}},
				}); err != nil {
					return fmt.Errorf("set bluetooth config from profile: %w", err)
				}
			}
			if cfg.GetSecurity() != nil {
				if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_config.security", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Security{Security: cloneProtoMessage(cfg.GetSecurity())},
					}},
				}); err != nil {
					return fmt.Errorf("set security config from profile: %w", err)
				}
			}
		}

		if fixed := profile.GetFixedPosition(); fixed != nil {
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_fixed_position", &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetFixedPosition{
					SetFixedPosition: cloneProtoMessage(fixed),
				},
			}); err != nil {
				return fmt.Errorf("set fixed position from profile: %w", err)
			}
		}

		for _, module := range ProfileModules(profile.GetModuleConfig(), capabilities) {
			if cutsBluetooth && (module.Name == "mqtt" || module.Name == "serial") {
				continue
			}
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_module_config."+module.Name, &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetModuleConfig{SetModuleConfig: module.Config},
			}); err != nil {
				return fmt.Errorf("set %s config from profile: %w", module.Name, err)
			}
		}

		if profile.Ringtone != nil {
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_ringtone_message", &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetRingtoneMessage{SetRingtoneMessage: profile.GetRingtone()},
			}); err != nil {
				return fmt.Errorf("set ringtone from profile: %w", err)
			}
		}
		if profile.CannedMessages != nil {
			if err := s.sendAdminAndWaitStatus(saveCtx, node, "set_canned_message_module_messages", &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_SetCannedMessageModuleMessages{
					SetCannedMessageModuleMessages: profile.GetCannedMessages(),
				},
			}); err != nil {
				return fmt.Errorf("set canned messages from profile: %w", err)
			}
		}

		if channelSet != nil {
			if channelSet.GetLoraConfig() != nil {
				node.reload = true
				applied := s.regionApplied(node, newRegion)
				if err := s.sendAdminUnlessApplied(saveCtx, node, "set_config.lora.channel_url", &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetConfig{SetConfig: &generated.Config{
						PayloadVariant: &generated.Config_Lora{
							Lora: cloneProtoMessage(channelSet.GetLoraConfig()),
						},
					}},
				}, applied); err != nil {
					return fmt.Errorf("set lora config from profile channel URL: %w", err)
				}
			}

			// Also after a failure: the channels sent until then may have changed. A
			// LoRa config counts, because its modem preset names the unnamed ones.
			node.reload = true
			for index := 0; index < NodeChannelMaxSlots; index++ {
				channel := &generated.Channel{
					Index:    int32(index),
					Role:     generated.Channel_DISABLED,
					Settings: &generated.ChannelSettings{},
				}
				if index < len(channelSet.GetSettings()) {
					channel.Settings = cloneProtoMessage(channelSet.GetSettings()[index])
					if index == 0 {
						channel.Role = generated.Channel_PRIMARY
					} else {
						channel.Role = generated.Channel_SECONDARY
					}
				}
				if err := s.sendAdminAndWaitStatus(saveCtx, node, fmt.Sprintf("set_channel.%d", index), &generated.AdminMessage{
					PayloadVariant: &generated.AdminMessage_SetChannel{SetChannel: channel},
				}); err != nil {
					return fmt.Errorf("set channel %d from profile: %w", index, err)
				}
			}
		}

		return nil
	})
	if err != nil {
		if !started {
			return fmt.Errorf("profile import failed: %w", err)
		}

		return fmt.Errorf("profile import failed; settings may have been partially applied: %w", err)
	}
	if device := profile.GetConfig().GetDevice(); device != nil {
		s.capabilities.RecordDeviceRole(target.NodeID, device.GetRole())
	}

	return nil
}

// differingBluetoothCutters names the MQTT and Serial settings of a profile
// which the node doesn't have. A section which can't be read counts as differing.
func (s *NodeSettingsService) differingBluetoothCutters(
	ctx context.Context,
	node *nodeLink,
	modules *generated.LocalModuleConfig,
) []NodeProfileSkip {
	// One limit for both reads, as they use up the time of the import.
	ctx, cancel := context.WithTimeout(ctx, NodeProfileImportCompareTimeout)
	defer cancel()

	var out []NodeProfileSkip
	differs := func(
		configType generated.AdminMessage_ModuleConfigType,
		wanted proto.Message,
		held func(*generated.ModuleConfig) proto.Message,
	) bool {
		current, err := s.readModuleConfig(ctx, node, configType, "get_module_config before install_profile")
		if err != nil {
			s.logger.Warn("can't compare settings which the import leaves out", "config_type", configType, "error", err)

			return true
		}

		return !proto.Equal(held(current), wanted)
	}
	if wanted := modules.GetMqtt(); wanted != nil && differs(generated.AdminMessage_MQTT_CONFIG, wanted,
		func(c *generated.ModuleConfig) proto.Message { return c.GetMqtt() }) {
		out = append(out, NodeProfileSkip{Section: NodeProfileSectionMQTT})
	}
	if wanted := modules.GetSerial(); wanted != nil && differs(generated.AdminMessage_SERIAL_CONFIG, wanted,
		func(c *generated.ModuleConfig) proto.Message { return c.GetSerial() }) {
		out = append(out, NodeProfileSkip{Section: NodeProfileSectionSerial})
	}

	return out
}

// targetCapabilities knows nothing about a node which isn't the connected one.
func (s *NodeSettingsService) targetCapabilities(target NodeSettingsTarget) NodeCapabilities {
	if !target.IsLocal {
		return NodeCapabilities{}
	}

	return s.capabilities.Current()
}

// ProfileModule is a module section which an import writes.
type ProfileModule struct {
	Name   string
	Config *generated.ModuleConfig
}

// ProfileModules lists the sections of a profile which an import writes to a
// node with these capabilities.
func ProfileModules(modules *generated.LocalModuleConfig, capabilities NodeCapabilities) []ProfileModule {
	if modules == nil {
		return nil
	}
	source := modules.ProtoReflect()
	fields := source.Descriptor().Fields()
	var out []ProfileModule
	for i := range fields.Len() {
		field := fields.Get(i)
		if field.Kind() != protoreflect.MessageKind || !source.Has(field) {
			continue
		}
		switch field.Name() {
		case "traffic_management", "mesh_beacon":
			continue
		case "tak":
			if !takAvailability(capabilities).OK() {
				continue
			}
		}
		config := &generated.ModuleConfig{}
		target := config.ProtoReflect()
		section := proto.Clone(source.Get(field).Message().Interface())
		target.Set(target.Descriptor().Fields().ByName(field.Name()), protoreflect.ValueOfMessage(section.ProtoReflect()))
		out = append(out, ProfileModule{Name: string(field.Name()), Config: config})
	}

	return out
}

// takAvailability matters because firmware without TAK settings acknowledges a
// write and stores nothing.
func takAvailability(capabilities NodeCapabilities) Availability {
	return moduleAvailability(capabilities, "tak", generated.ExcludedModules_TAK_CONFIG)
}

func moduleAvailability(capabilities NodeCapabilities, field string, module generated.ExcludedModules) Availability {
	result := capabilities.OffersField(&generated.ModuleConfig{}, field, false)
	if result.OK() && capabilities.ExcludesModule(module) {
		return Availability{Reason: UnavailableUnsupported}
	}

	return result
}

// exportFixedPosition returns the coordinates of a fixed position. If they
// aren't known, it reports them as left out.
func (s *NodeSettingsService) exportFixedPosition(
	ctx context.Context,
	target NodeSettingsTarget,
	config *generated.Config_PositionConfig,
) *generated.Position {
	if !config.GetFixedPosition() {
		return nil
	}
	if num, err := parseNodeID(target.NodeID); err == nil {
		// Firmware 2.8 can have changed its number while being read.
		if resolver, ok := s.radio.(localNodeResolver); ok {
			num = resolver.ResolveLocalNode(num)
		}
		if position, ok := s.position.Position(num); ok {
			return position
		}
	}
	ReportSkipped(ctx, NodeProfileSkip{Section: NodeProfileSectionFixedCoordinates})

	return nil
}

// noteMeshBeacon reports Mesh Beacon settings, which a profile doesn't carry. It
// reads only for the note, so a failure isn't one of the export. Traffic
// Management isn't noted: firmware enables a part of it on every node.
func (s *NodeSettingsService) noteMeshBeacon(ctx context.Context, target NodeSettingsTarget) {
	if !moduleAvailability(s.targetCapabilities(target), "mesh_beacon", generated.ExcludedModules_MESHBEACON_CONFIG).OK() {
		return
	}
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_MESHBEACON_CONFIG, "get_module_config.mesh_beacon")
	if err != nil {
		s.logger.Warn("can't check for Mesh Beacon settings", "node_id", target.NodeID, "error", err)

		return
	}
	beacon := cloneProtoMessage(cfg.GetMeshBeacon())
	if beacon == nil {
		return
	}
	// Firmware sets flags on a new node, so of them only broadcasting counts.
	broadcasts := beacon.GetFlags()&uint32(generated.ModuleConfig_MeshBeaconConfig_FLAG_BROADCAST_ENABLED) != 0
	beacon.Flags = 0
	if broadcasts || proto.Size(beacon) > 0 {
		ReportSkipped(ctx, NodeProfileSkip{Section: NodeProfileSectionMeshBeacon})
	}
}

// withoutBlankSecondaries drops the padding of Android's URLs, as Android does:
// slots after the first with neither a name nor a key.
func withoutBlankSecondaries(channels []*generated.ChannelSettings) []*generated.ChannelSettings {
	out := channels[:1:1]
	for _, channel := range channels[1:] {
		if strings.TrimSpace(channel.GetName()) != "" || len(channel.GetPsk()) > 0 {
			out = append(out, channel)
		}
	}

	return out
}

// isShareFormOf reports whether url is config as older MeshGo put it into the
// channel URL: without some fields, with the slot of an automatic one worked
// out, and with no coding rate if a preset is used.
func isShareFormOf(url, config *generated.Config_LoRaConfig) bool {
	if url == nil || config == nil {
		return false
	}
	if url.GetCodingRate() != 0 && url.GetCodingRate() != config.GetCodingRate() {
		return false
	}
	if config.GetChannelNum() != 0 && url.GetChannelNum() != config.GetChannelNum() {
		return false
	}
	shared := func(lora *generated.Config_LoRaConfig) *generated.Config_LoRaConfig {
		out := cloneProtoMessage(lora)
		out.ChannelNum, out.CodingRate, out.FemLnaMode = 0, 0, 0
		out.SerialHalOnly, out.TransparentMode = false, false
		out.ProtoReflect().SetUnknown(nil)

		return out
	}

	return proto.Equal(shared(url), shared(config))
}

// exportTAK returns nil if there are no TAK settings to export.
func (s *NodeSettingsService) exportTAK(ctx context.Context, target NodeSettingsTarget) (*generated.ModuleConfig_TAKConfig, error) {
	capabilities := s.targetCapabilities(target)
	if !takAvailability(capabilities).OK() {
		return nil, nil
	}
	cfg, err := s.loadModuleConfig(ctx, target, generated.AdminMessage_TAK_CONFIG, "get_module_config.tak")
	if err != nil {
		// With an unknown version the node may well be too old to have them.
		if capabilities.FirmwareVersion().Known() {
			return nil, err
		}
		s.logger.Warn("leaving TAK settings out of the profile", "node_id", target.NodeID, "error", err)
		ReportSkipped(ctx, NodeProfileSkip{Section: NodeProfileSectionTAK})

		return nil, nil
	}

	return cloneProtoMessage(cfg.GetTak()), nil
}

// profileSkips lists what an import of the profile leaves out. licensed is what
// the node is now.
func profileSkips(profile *generated.DeviceProfile, capabilities NodeCapabilities, licensed bool) []NodeProfileSkip {
	var out []NodeProfileSkip
	add := func(skipped bool, item NodeProfileSkip) {
		if skipped {
			out = append(out, item)
		}
	}
	modules := profile.GetModuleConfig()
	takSupport := takAvailability(capabilities)
	add(modules.GetTak() != nil && !takSupport.OK(), NodeProfileSkip{Section: NodeProfileSectionTAK, Availability: takSupport})
	// Android doesn't import it either.
	add(modules.GetTrafficManagement() != nil, NodeProfileSkip{Section: NodeProfileSectionTrafficManagement})
	add(modules.GetMeshBeacon() != nil, NodeProfileSkip{Section: NodeProfileSectionMeshBeacon})
	unknown := func(message proto.Message) bool { return len(message.ProtoReflect().GetUnknown()) > 0 }
	add(unknown(profile) || unknown(profile.GetConfig()) || unknown(modules), NodeProfileSkip{Section: NodeProfileSectionUnknown})
	add(profile.GetIsLicensed() && !licensed, NodeProfileSkip{Section: NodeProfileSectionLicensed})
	limit := capabilities.MaxLongNameBytes()
	add(len(strings.TrimSpace(profile.GetLongName())) > limit, NodeProfileSkip{Section: NodeProfileSectionLongName, Limit: limit})

	return out
}

// profileChannelURL carries the whole LoRa config, as on Android. An import
// takes it from the URL, so a share link's part of it would reset the rest.
func profileChannelURL(channels []NodeChannelSettings, lora *generated.Config_LoRaConfig) (string, error) {
	set := &generated.ChannelSet{LoraConfig: cloneProtoMessage(lora)}
	for _, channel := range channels {
		// As the node has it: firmware reads a missing module_settings of the
		// primary channel differently from an empty one.
		settings := cloneProtoMessage(channel.source)
		if settings == nil {
			settings = channel.Proto()
		}
		set.Settings = append(set.Settings, settings)
	}
	raw, err := proto.Marshal(set)
	if err != nil {
		return "", fmt.Errorf("marshal channel set: %w", err)
	}

	return channelSharePrefix + "#" + base64.RawURLEncoding.EncodeToString(raw), nil
}

func DecodeDeviceProfile(raw []byte) (*generated.DeviceProfile, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("device profile is empty")
	}
	var profile generated.DeviceProfile
	if err := proto.Unmarshal(raw, &profile); err != nil {
		return nil, fmt.Errorf("decode device profile: %w", err)
	}

	return &profile, nil
}

func EncodeDeviceProfile(profile *generated.DeviceProfile) ([]byte, error) {
	if profile == nil {
		return nil, fmt.Errorf("device profile is empty")
	}

	raw, err := proto.Marshal(profile)
	if err != nil {
		return nil, fmt.Errorf("encode device profile: %w", err)
	}

	return raw, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}

	return ""
}

func strPtr(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}

	return &value
}
