package radio

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"google.golang.org/protobuf/proto"
)

const broadcastNodeNum = ^uint32(0)
const meshtasticPositionScale = 1e-7

// minWallClock is 2020-01-01. An earlier time of a node or a position is an
// uptime, as in the firmware's lastHeardIsWallClock.
const minWallClock = 1577836800

// MeshtasticCodec implements Codec for Meshtastic protobuf frames.
type MeshtasticCodec struct {
	wantConfigID atomic.Uint32
	packetID     atomic.Uint32
	localNodeNum atomic.Uint32
	heartbeatID  atomic.Uint32
	channels     *channelTitles
	mqttProxy    mqttProxyCollector
	// downloadedAt is when the latest download was completed, in Unix
	// nanoseconds, or 0 while none is.
	downloadedAt atomic.Int64
}

func NewMeshtasticCodec() (*MeshtasticCodec, error) {
	var seedRaw [4]byte
	if _, err := rand.Read(seedRaw[:]); err != nil {
		return nil, fmt.Errorf("seed meshtastic codec packet id: %w", err)
	}
	seed := binary.BigEndian.Uint32(seedRaw[:])
	c := &MeshtasticCodec{channels: newChannelTitles()}
	c.mqttProxy.reset()
	c.packetID.Store(seed)

	return c, nil
}

func (c *MeshtasticCodec) LocalNodeID() string {
	localNodeNum := c.localNodeNum.Load()
	if localNodeNum == 0 {
		return ""
	}

	return formatNodeNum(localNodeNum)
}

// Firmware answers these want_config ids with only a part of its data.
const (
	configOnlyWantConfigID = 69420
	nodesOnlyWantConfigID  = 69421
)

// EncodeWantConfig asks for everything: the config and all known nodes. It
// returns the id which the node sends back when it is done.
func (c *MeshtasticCodec) EncodeWantConfig() ([]byte, uint32, error) {
	id := c.nextNonZeroID()
	for id == configOnlyWantConfigID || id == nodesOnlyWantConfigID {
		id = c.nextNonZeroID()
	}

	return c.encodeWantConfig(id)
}

// EncodeWantConfigOnly asks for the config without the list of other nodes.
func (c *MeshtasticCodec) EncodeWantConfigOnly() ([]byte, uint32, error) {
	return c.encodeWantConfig(configOnlyWantConfigID)
}

func (c *MeshtasticCodec) encodeWantConfig(id uint32) ([]byte, uint32, error) {
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_WantConfigId{WantConfigId: id}}
	payload, err := proto.Marshal(wire)
	if err != nil {
		return nil, 0, err
	}
	c.wantConfigID.Store(id)

	return payload, id, nil
}

// EncodeHeartbeat returns a heartbeat that differs from the previous one, because
// a node ignores a Bluetooth write identical to the last one.
func (c *MeshtasticCodec) EncodeHeartbeat() ([]byte, error) {
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_Heartbeat{
		Heartbeat: &generated.Heartbeat{Nonce: c.nextHeartbeatNonce()},
	}}

	return proto.Marshal(wire)
}

// nextHeartbeatNonce never returns 0, which is the same as no nonce, or 1, which
// makes the node broadcast its NodeInfo.
func (c *MeshtasticCodec) nextHeartbeatNonce() uint32 {
	for {
		if nonce := c.heartbeatID.Add(1); nonce > 1 {
			return nonce
		}
	}
}

func (c *MeshtasticCodec) EncodeText(chatKey, text string, opts TextSendOptions) (EncodedText, error) {
	to, channel, err := parseChatTarget(chatKey)
	if err != nil {
		return EncodedText{}, err
	}
	packetID := c.nextNonZeroID()
	replyID, err := parseDeviceMessageID(opts.ReplyToDeviceMessageID)
	if err != nil {
		return EncodedText{}, err
	}

	packet := &generated.MeshPacket{
		To:      to,
		Channel: channel,
		Id:      packetID,
		WantAck: true,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum: generated.PortNum_TEXT_MESSAGE_APP,
			Payload: []byte(text),
			ReplyId: replyID,
			Emoji:   opts.Emoji,
		}},
	}
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_Packet{Packet: packet}}
	payload, err := proto.Marshal(wire)
	if err != nil {
		return EncodedText{}, err
	}

	return EncodedText{
		Payload:         payload,
		DeviceMessageID: strconv.FormatUint(uint64(packetID), 10),
		WantAck:         packet.GetWantAck(),
		TargetNodeNum:   to,
	}, nil
}

func (c *MeshtasticCodec) EncodeAdmin(
	to uint32,
	channel uint32,
	wantResponse bool,
	payload *generated.AdminMessage,
) (EncodedAdmin, error) {
	if payload == nil {
		return EncodedAdmin{}, fmt.Errorf("admin payload is required")
	}
	encodedAdmin, err := proto.Marshal(payload)
	if err != nil {
		return EncodedAdmin{}, fmt.Errorf("marshal admin payload: %w", err)
	}
	packetID := c.nextNonZeroID()
	packet := &generated.MeshPacket{
		To:       to,
		Channel:  channel,
		Id:       packetID,
		WantAck:  true,
		Priority: generated.MeshPacket_RELIABLE,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum:      generated.PortNum_ADMIN_APP,
			Payload:      encodedAdmin,
			WantResponse: wantResponse,
		}},
	}
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_Packet{Packet: packet}}
	encoded, err := proto.Marshal(wire)
	if err != nil {
		return EncodedAdmin{}, fmt.Errorf("marshal admin packet: %w", err)
	}

	return EncodedAdmin{
		Payload:         encoded,
		DeviceMessageID: strconv.FormatUint(uint64(packetID), 10),
	}, nil
}

func (c *MeshtasticCodec) EncodeTraceroute(to uint32, channel uint32) (EncodedTraceroute, error) {
	packetID := c.nextNonZeroID()
	packet := &generated.MeshPacket{
		To:      to,
		Channel: channel,
		Id:      packetID,
		WantAck: true,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum:      generated.PortNum_TRACEROUTE_APP,
			WantResponse: true,
		}},
	}
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_Packet{Packet: packet}}
	encoded, err := proto.Marshal(wire)
	if err != nil {
		return EncodedTraceroute{}, fmt.Errorf("marshal traceroute packet: %w", err)
	}

	return EncodedTraceroute{
		Payload:         encoded,
		DeviceMessageID: strconv.FormatUint(uint64(packetID), 10),
	}, nil
}

func (c *MeshtasticCodec) EncodeNodeInfoRequest(to uint32, channel uint32, requester *generated.User) (EncodedNodeInfoRequest, error) {
	if requester == nil {
		return EncodedNodeInfoRequest{}, fmt.Errorf("requester is required")
	}
	encodedUser, err := proto.Marshal(requester)
	if err != nil {
		return EncodedNodeInfoRequest{}, fmt.Errorf("marshal node info request payload: %w", err)
	}
	packetID := c.nextNonZeroID()
	packet := &generated.MeshPacket{
		To:      to,
		Channel: channel,
		Id:      packetID,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum:      generated.PortNum_NODEINFO_APP,
			Payload:      encodedUser,
			WantResponse: true,
		}},
	}
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_Packet{Packet: packet}}
	encoded, err := proto.Marshal(wire)
	if err != nil {
		return EncodedNodeInfoRequest{}, fmt.Errorf("marshal node info request packet: %w", err)
	}

	return EncodedNodeInfoRequest{
		Payload:         encoded,
		DeviceMessageID: strconv.FormatUint(uint64(packetID), 10),
	}, nil
}

func (c *MeshtasticCodec) EncodeTelemetryRequest(to uint32, channel uint32, kind TelemetryRequestKind) (EncodedTelemetryRequest, error) {
	var payload *generated.Telemetry
	switch kind {
	case TelemetryRequestDevice:
		payload = &generated.Telemetry{
			Variant: &generated.Telemetry_DeviceMetrics{DeviceMetrics: &generated.DeviceMetrics{}},
		}
	case TelemetryRequestEnvironment:
		payload = &generated.Telemetry{
			Variant: &generated.Telemetry_EnvironmentMetrics{EnvironmentMetrics: &generated.EnvironmentMetrics{}},
		}
	case TelemetryRequestAirQuality:
		payload = &generated.Telemetry{
			Variant: &generated.Telemetry_AirQualityMetrics{AirQualityMetrics: &generated.AirQualityMetrics{}},
		}
	case TelemetryRequestPower:
		payload = &generated.Telemetry{
			Variant: &generated.Telemetry_PowerMetrics{PowerMetrics: &generated.PowerMetrics{}},
		}
	default:
		return EncodedTelemetryRequest{}, fmt.Errorf("unsupported telemetry request kind: %q", kind)
	}
	encodedTelemetry, err := proto.Marshal(payload)
	if err != nil {
		return EncodedTelemetryRequest{}, fmt.Errorf("marshal telemetry request payload: %w", err)
	}
	packetID := c.nextNonZeroID()
	packet := &generated.MeshPacket{
		To:      to,
		Channel: channel,
		Id:      packetID,
		PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
			Portnum:      generated.PortNum_TELEMETRY_APP,
			Payload:      encodedTelemetry,
			WantResponse: true,
		}},
	}
	wire := &generated.ToRadio{PayloadVariant: &generated.ToRadio_Packet{Packet: packet}}
	encoded, err := proto.Marshal(wire)
	if err != nil {
		return EncodedTelemetryRequest{}, fmt.Errorf("marshal telemetry request packet: %w", err)
	}

	return EncodedTelemetryRequest{
		Payload:         encoded,
		DeviceMessageID: strconv.FormatUint(uint64(packetID), 10),
	}, nil
}

func (c *MeshtasticCodec) DecodeFromRadio(payload []byte) (DecodedFrame, error) {
	out := DecodedFrame{Raw: payload}

	var wire generated.FromRadio
	if err := proto.Unmarshal(payload, &wire); err != nil {
		return out, fmt.Errorf("decode fromradio protobuf: %w", err)
	}

	now := time.Now()
	out.Rebooted = wire.GetRebooted()
	out.DownloadFrame = isDownloadFrame(&wire)
	if my := wire.GetMyInfo(); my != nil {
		// A node starts sending its config with this.
		c.channels.reset()
		c.mqttProxy.reset()
		c.downloadedAt.Store(0)
		out.DownloadStart = &DownloadStart{NodesTotal: int(my.GetNodedbCount())}
		if my.GetMyNodeNum() != 0 {
			c.localNodeNum.Store(my.GetMyNodeNum())
		}
		out.MyInfo = &MyInfo{NodeNum: my.GetMyNodeNum(), DeviceID: my.GetDeviceId()}
	}
	c.mqttProxy.apply(&wire)
	if notification := wire.GetClientNotification(); notification != nil {
		out.ClientNotification = &busmsg.ClientNotification{
			Level: notification.GetLevel(), Message: notification.GetMessage(), ReplyID: notification.GetReplyId(),
			Type: notification.GetType(), Time: notification.GetTime(),
			KeyProblem: notification.GetDuplicatedPublicKey() != nil || notification.GetLowEntropyKey() != nil,
		}
	}
	if lora := wire.GetConfig().GetLora(); lora != nil {
		if channels, ok := c.channels.applyLoRa(lora); ok {
			out.setChannels(channels)
		}
	}

	if configID := wire.GetConfigCompleteId(); configID != 0 {
		out.ConfigCompleteID = configID
		expected := c.wantConfigID.Load()
		download := c.channels.takeDownload()
		if expected != 0 && configID == expected {
			out.WantConfigReady = true
			c.downloadedAt.Store(now.UnixNano())
			out.ChannelDownload = download
			out.MQTTProxySetup = c.mqttProxy.setup(c.localNodeNum.Load())
		}
	}
	out.MQTTProxyMessage = wire.GetMqttClientProxyMessage()
	out.NodeData = wire.GetPacket() != nil || out.MQTTProxyMessage != nil

	if nodeInfo := wire.GetNodeInfo(); nodeInfo != nil {
		out.NodeInfo = NodeInfoOwnerOther
		if nodeInfo.GetNum() == c.localNodeNum.Load() {
			out.NodeInfo = NodeInfoOwnerLocal
			out.LocalUser = nodeInfo.GetUser()
			out.OwnPosition = ownPositionFromNodeInfo(nodeInfo, c.localNodeNum.Load())
		}
		nodeUpdate := decodeNodeInfo(nodeInfo, out.NodeInfo == NodeInfoOwnerLocal, now)
		assignSplitNodeUpdates(&out, nodeUpdate)
	}
	out.RegionPresets = wire.GetRegionPresets()
	if metadata := wire.GetMetadata(); metadata != nil {
		out.DeviceMetadata = metadata
		if nodeUpdate, ok := decodeMetadataNodeUpdate(metadata, c.localNodeNum.Load(), now); ok {
			assignSplitNodeUpdates(&out, nodeUpdate)
		}
	}

	if channelInfo := wire.GetChannel(); channelInfo != nil {
		if channels, ok := c.channels.decode(channelInfo); ok {
			out.setChannels(channels)
		}
	}
	if queueStatus := wire.GetQueueStatus(); queueStatus != nil {
		if status, ok := decodeQueueStatus(queueStatus); ok {
			out.MessageStatus = &status
		}
	}

	if packet := wire.GetPacket(); packet != nil {
		localNode := c.localNodeNum.Load()
		backlog := c.isBacklog(packet, now)
		if !backlog {
			out.Heard = heardPacket(packet, localNode, now)
		}
		decodePacket(packet, now, localNode, backlog, &out)
		if out.TextMessage != nil {
			out.TextMessage.Delayed = backlog
		}
	}

	return out, nil
}

// isDownloadFrame reports whether a frame is a part of the reply to want_config.
// A node sends other frames, like queue_status, at any time.
func isDownloadFrame(wire *generated.FromRadio) bool {
	switch wire.GetPayloadVariant().(type) {
	case *generated.FromRadio_MyInfo,
		*generated.FromRadio_NodeInfo,
		*generated.FromRadio_Metadata,
		*generated.FromRadio_Channel,
		*generated.FromRadio_Config,
		*generated.FromRadio_ModuleConfig,
		*generated.FromRadio_DeviceuiConfig,
		*generated.FromRadio_RegionPresets,
		*generated.FromRadio_FileInfo,
		*generated.FromRadio_ConfigCompleteId:
		return true
	default:
		return false
	}
}

// heardPacket is nil for our own packets and for replays.
func heardPacket(packet *generated.MeshPacket, localNode uint32, now time.Time) *busmsg.PacketHeard {
	from := packet.GetFrom()
	if from == 0 || from == localNode || isReplayShaped(packet, localNode) {
		return nil
	}

	return &busmsg.PacketHeard{
		From: from, ID: packet.GetId(), At: now,
		ViaMQTT: fromBroker(packet),
	}
}

// fromBroker reports whether the node itself got the packet from a broker. A
// rebroadcast of one keeps via_mqtt. Older firmware names no transport, and gives
// rx_rssi only for what it has received over the air.
func fromBroker(packet *generated.MeshPacket) bool {
	if !packet.GetViaMqtt() {
		return false
	}
	transport := packet.GetTransportMechanism()

	return transport == generated.MeshPacket_TRANSPORT_MQTT ||
		transport == generated.MeshPacket_TRANSPORT_INTERNAL && packet.RxRssi == nil
}

// decodePacket reads a packet into out. backlog tells that the node has kept it
// while the app was away.
func decodePacket(packet *generated.MeshPacket, now time.Time, localNode uint32, backlog bool, out *DecodedFrame) {
	// Before the check below, as a direct reception needs no content.
	var links []domain.NodeLink
	if backlog {
		links = decodeNodeLinks(packet, localNode, now)
	} else {
		// Heard now, also if the clock of the node is far behind.
		links = nodeLinksHeardAt(packet, localNode, now.Round(0))
	}
	if len(links) > 0 {
		out.NodeLinks = &domain.NodeLinkReport{Links: links, ReceivedAt: now}
	}
	decoded := packet.GetDecoded()
	if decoded == nil {
		return
	}
	if status, ok := decodePacketStatus(packet, decoded); ok {
		out.MessageStatus = &status
	}

	heardAt := packetHeardAt(packet, localNode, now)
	// A position without its own time is as new as a live packet with it. A
	// replayed one can be any age.
	positionAt := heardAt
	if isReplayShaped(packet, localNode) {
		positionAt = time.Time{}
	}

	// Deferred, because it adds to what the port's decoding leaves.
	defer markSignedSender(packet, localNode, now, out)

	switch decoded.GetPortnum() {
	case generated.PortNum_TEXT_MESSAGE_APP, generated.PortNum_TEXT_MESSAGE_COMPRESSED_APP, generated.PortNum_DETECTION_SENSOR_APP, generated.PortNum_ALERT_APP:
		text := strings.TrimSpace(string(decoded.GetPayload()))
		if text == "" {
			return
		}

		direction := domain.MessageDirectionIn
		if localNode != 0 && packet.GetFrom() == localNode {
			direction = domain.MessageDirectionOut
		}
		status := domain.MessageStatusSent
		if direction == domain.MessageDirectionOut && packet.GetWantAck() {
			status = domain.MessageStatusPending
		}

		msg := domain.ChatMessage{
			ReplyToDeviceMessageID: formatPacketID(decoded.GetReplyId()),
			Emoji:                  decoded.GetEmoji(),
			ChatKey:                chatKeyForPacket(packet, direction),
			Direction:              direction,
			Body:                   text,
			Status:                 status,
			At:                     packetTimestamp(packet.GetRxTime(), now),
			MetaJSON:               packetMetaJSON(decoded.GetPortnum(), packet),
		}
		if packet.GetId() != 0 {
			msg.DeviceMessageID = strconv.FormatUint(uint64(packet.GetId()), 10)
		}
		out.TextMessage = &msg
	case generated.PortNum_WAYPOINT_APP:
		if waypoint, ok := decodeWaypoint(packet, decoded, localNode, now); ok {
			out.Waypoint = &waypoint
		}
	case generated.PortNum_NODEINFO_APP:
		if nodeUpdate, ok := decodeNodeFromPacketPayload(packet, decoded.GetPayload(), heardAt, now); ok {
			assignSplitNodeUpdates(out, nodeUpdate)
		}
	case generated.PortNum_TELEMETRY_APP:
		if nodeUpdate, ok := decodeNodeTelemetryFromPacket(packet, decoded.GetPayload(), heardAt, now); ok {
			assignSplitNodeUpdates(out, nodeUpdate)
		}
	case generated.PortNum_POSITION_APP:
		out.OwnPosition = ownPositionFromPacket(packet, decoded.GetPayload(), localNode)
		if nodeUpdate, ok := decodeNodePositionFromPacket(packet, decoded.GetPayload(), heardAt, positionAt, now); ok {
			assignSplitNodeUpdates(out, nodeUpdate)
			if out.NodePositionUpdate != nil {
				out.NodePositionUpdate.ReceivedLive = !isReplayShaped(packet, localNode)
			}
		}
	case generated.PortNum_ADMIN_APP:
		var admin generated.AdminMessage
		if err := proto.Unmarshal(decoded.GetPayload(), &admin); err != nil {
			return
		}
		out.AdminMessage = &busmsg.AdminMessageEvent{
			From:      packet.GetFrom(),
			To:        packet.GetTo(),
			PacketID:  packet.GetId(),
			RequestID: decoded.GetRequestId(),
			ReplyID:   decoded.GetReplyId(),
			Message:   &admin,
		}
	case generated.PortNum_TRACEROUTE_APP:
		if event, ok := decodeTracerouteEvent(packet, decoded); ok {
			out.Traceroute = &event
		}
	}
}

// markSignedSender records that the firmware has just verified a signature of
// the sender. A replay is not such a moment, and the local node usually has no
// verdict about itself.
func markSignedSender(packet *generated.MeshPacket, localNode uint32, now time.Time, out *DecodedFrame) {
	from := packet.GetFrom()
	if !packet.GetXeddsaSigned() || from == 0 || from == localNode || isReplayShaped(packet, localNode) {
		return
	}
	signed := true
	if out.NodeCoreUpdate == nil {
		out.NodeCoreUpdate = &domain.NodeCoreUpdate{
			Core:       domain.NodeCore{NodeID: formatNodeNum(from), UpdatedAt: now},
			FromPacket: true,
			Type:       domain.NodeUpdateTypeSignedPacket,
		}
	}
	out.NodeCoreUpdate.Core.HasXeddsaSigned = &signed
}

func assignSplitNodeUpdates(out *DecodedFrame, update domain.NodeUpdate) {
	if out == nil {
		return
	}
	if core, ok := splitNodeCoreUpdate(update); ok {
		out.NodeCoreUpdate = &core
	}
	if position, ok := splitNodePositionUpdate(update); ok {
		out.NodePositionUpdate = &position
	}
	if telemetry, ok := splitNodeTelemetryUpdate(update); ok {
		out.NodeTelemetryUpdate = &telemetry
	}
}

func splitNodeCoreUpdate(update domain.NodeUpdate) (domain.NodeCoreUpdate, bool) {
	node := update.Node
	if strings.TrimSpace(node.NodeID) == "" {
		return domain.NodeCoreUpdate{}, false
	}

	return domain.NodeCoreUpdate{
		Core: domain.NodeCore{
			NodeID:          node.NodeID,
			LongName:        node.LongName,
			ShortName:       node.ShortName,
			PublicKey:       cloneCodecKeyBytes(node.PublicKey),
			Channel:         node.Channel,
			BoardModel:      node.BoardModel,
			FirmwareVersion: node.FirmwareVersion,
			Role:            node.Role,
			IsFavorite:      node.IsFavorite,
			IsUnmessageable: node.IsUnmessageable,
			HasXeddsaSigned: node.HasXeddsaSigned,
			LastHeardAt:     node.LastHeardAt,
			RSSI:            node.RSSI,
			SNR:             node.SNR,
			UpdatedAt:       node.UpdatedAt,
		},
		FromPacket: update.FromPacket,
		Type:       update.Type,
	}, true
}

func splitNodePositionUpdate(update domain.NodeUpdate) (domain.NodePositionUpdate, bool) {
	node := update.Node
	if strings.TrimSpace(node.NodeID) == "" {
		return domain.NodePositionUpdate{}, false
	}
	if node.Latitude == nil || node.Longitude == nil {
		return domain.NodePositionUpdate{}, false
	}

	return domain.NodePositionUpdate{
		Position: domain.NodePosition{
			NodeID:                node.NodeID,
			Channel:               node.Channel,
			Latitude:              node.Latitude,
			Longitude:             node.Longitude,
			Altitude:              node.Altitude,
			PositionPrecisionBits: node.PositionPrecisionBits,
			PositionUpdatedAt:     node.PositionUpdatedAt,
			ObservedAt:            node.LastHeardAt,
			UpdatedAt:             node.UpdatedAt,
		},
		FromPacket: update.FromPacket,
		Type:       update.Type,
	}, true
}

func splitNodeTelemetryUpdate(update domain.NodeUpdate) (domain.NodeTelemetryUpdate, bool) {
	node := update.Node
	if strings.TrimSpace(node.NodeID) == "" {
		return domain.NodeTelemetryUpdate{}, false
	}
	if node.BatteryLevel == nil &&
		node.Voltage == nil &&
		node.UptimeSeconds == nil &&
		node.ChannelUtilization == nil &&
		node.AirUtilTx == nil &&
		node.Temperature == nil &&
		node.Humidity == nil &&
		node.Pressure == nil &&
		node.SoilTemperature == nil &&
		node.SoilMoisture == nil &&
		node.GasResistance == nil &&
		node.Lux == nil &&
		node.UVLux == nil &&
		node.Radiation == nil &&
		node.AirQualityIndex == nil &&
		node.PowerVoltage == nil &&
		node.PowerCurrent == nil {
		return domain.NodeTelemetryUpdate{}, false
	}

	return domain.NodeTelemetryUpdate{
		Telemetry: domain.NodeTelemetry{
			NodeID:             node.NodeID,
			Channel:            node.Channel,
			BatteryLevel:       node.BatteryLevel,
			Voltage:            node.Voltage,
			UptimeSeconds:      node.UptimeSeconds,
			ChannelUtilization: node.ChannelUtilization,
			AirUtilTx:          node.AirUtilTx,
			Temperature:        node.Temperature,
			Humidity:           node.Humidity,
			Pressure:           node.Pressure,
			SoilTemperature:    node.SoilTemperature,
			SoilMoisture:       node.SoilMoisture,
			GasResistance:      node.GasResistance,
			Lux:                node.Lux,
			UVLux:              node.UVLux,
			Radiation:          node.Radiation,
			AirQualityIndex:    node.AirQualityIndex,
			PowerVoltage:       node.PowerVoltage,
			PowerCurrent:       node.PowerCurrent,
			ObservedAt:         node.LastHeardAt,
			UpdatedAt:          node.UpdatedAt,
		},
		FromPacket: update.FromPacket,
		Type:       update.Type,
	}, true
}

func decodeTracerouteEvent(packet *generated.MeshPacket, decoded *generated.Data) (busmsg.TracerouteEvent, bool) {
	if decoded == nil || decoded.GetWantResponse() {
		return busmsg.TracerouteEvent{}, false
	}
	var routeDiscovery generated.RouteDiscovery
	if err := proto.Unmarshal(decoded.GetPayload(), &routeDiscovery); err != nil {
		return busmsg.TracerouteEvent{}, false
	}

	destinationID := decoded.GetDest()
	if destinationID == 0 {
		destinationID = packet.GetTo()
	}
	sourceID := decoded.GetSource()
	if sourceID == 0 {
		sourceID = packet.GetFrom()
	}

	fullRoute := make([]uint32, 0, len(routeDiscovery.GetRoute())+2)
	if destinationID != 0 {
		fullRoute = append(fullRoute, destinationID)
	}
	fullRoute = append(fullRoute, routeDiscovery.GetRoute()...)
	if sourceID != 0 {
		fullRoute = append(fullRoute, sourceID)
	}

	routeBack := routeDiscovery.GetRouteBack()
	fullRouteBack := make([]uint32, 0, len(routeBack)+2)
	if (packet.GetHopStart() > 0 || decoded.GetBitfield() != 0) && len(routeDiscovery.GetSnrBack()) > 0 {
		if sourceID != 0 {
			fullRouteBack = append(fullRouteBack, sourceID)
		}
		fullRouteBack = append(fullRouteBack, routeBack...)
		if destinationID != 0 {
			fullRouteBack = append(fullRouteBack, destinationID)
		}
	} else {
		fullRouteBack = append(fullRouteBack, routeBack...)
	}

	requestID := decoded.GetRequestId()
	if requestID == 0 {
		requestID = decoded.GetReplyId()
	}

	return busmsg.TracerouteEvent{
		From:       packet.GetFrom(),
		To:         packet.GetTo(),
		PacketID:   packet.GetId(),
		RequestID:  requestID,
		ReplyID:    decoded.GetReplyId(),
		Route:      fullRoute,
		SnrTowards: append([]int32(nil), routeDiscovery.GetSnrTowards()...),
		RouteBack:  fullRouteBack,
		SnrBack:    append([]int32(nil), routeDiscovery.GetSnrBack()...),
		IsComplete: len(fullRoute) > 0 && len(fullRouteBack) > 0,
	}, true
}

func decodeQueueStatus(queueStatus *generated.QueueStatus) (domain.MessageStatusUpdate, bool) {
	packetID := queueStatus.GetMeshPacketId()
	if packetID == 0 {
		return domain.MessageStatusUpdate{}, false
	}

	res := generated.Routing_Error(queueStatus.GetRes())
	if res == generated.Routing_NONE {
		return domain.MessageStatusUpdate{}, false
	}

	return domain.MessageStatusUpdate{
		DeviceMessageID: strconv.FormatUint(uint64(packetID), 10),
		Status:          domain.MessageStatusFailed,
		Reason:          res.String(),
	}, true
}

func decodePacketStatus(packet *generated.MeshPacket, decoded *generated.Data) (domain.MessageStatusUpdate, bool) {
	requestID := decoded.GetRequestId()
	if requestID == 0 {
		return domain.MessageStatusUpdate{}, false
	}

	isRouting := decoded.GetPortnum() == generated.PortNum_ROUTING_APP
	isAck := packet.GetPriority() == generated.MeshPacket_ACK
	if !isRouting && !isAck {
		return domain.MessageStatusUpdate{}, false
	}

	update := domain.MessageStatusUpdate{
		DeviceMessageID: strconv.FormatUint(uint64(requestID), 10),
		Status:          domain.MessageStatusAcked,
		FromNodeNum:     packet.GetFrom(),
	}

	if isRouting {
		var routing generated.Routing
		if err := proto.Unmarshal(decoded.GetPayload(), &routing); err == nil {
			if reason := routing.GetErrorReason(); reason != generated.Routing_NONE {
				update.Status = domain.MessageStatusFailed
				update.Reason = reason.String()
			}
		}
	}

	return update, true
}

// isReplayShaped reports whether packet looks like one which firmware 2.8
// replays after a sync, from what it has cached about other nodes
// (PhoneAPI::makeReplay*): an ordinary LoRa packet, but without the rx_rssi
// which every real reception has.
func isReplayShaped(packet *generated.MeshPacket, localNode uint32) bool {
	return packet.GetTransportMechanism() == generated.MeshPacket_TRANSPORT_LORA &&
		packet.RxRssi == nil &&
		packet.GetFrom() != localNode
}

// packetHeardAt is when the packet's sender was heard, or zero if that is
// unknown, as for a replay of a node without a wall clock time.
func packetHeardAt(packet *generated.MeshPacket, localNode uint32, now time.Time) time.Time {
	if packet.RxTime == nil && isReplayShaped(packet, localNode) {
		return time.Time{}
	}

	return packetTimestamp(packet.GetRxTime(), now)
}

// nodeInfoHeardAt is like packetHeardAt for an entry of the node database. The
// app is talking to the local node, so that one is heard now.
func nodeInfoHeardAt(nodeInfo *generated.NodeInfo, local bool, now time.Time) time.Time {
	if lastHeard := nodeInfo.GetLastHeard(); lastHeard >= minWallClock {
		return time.Unix(int64(lastHeard), 0)
	}
	if local {
		return now
	}

	return time.Time{}
}

func decodeNodeInfo(nodeInfo *generated.NodeInfo, local bool, now time.Time) domain.NodeUpdate {
	user := nodeInfo.GetUser()
	node := domain.Node{
		NodeID:      formatNodeNum(nodeInfo.GetNum()),
		LongName:    strings.TrimSpace(user.GetLongName()),
		ShortName:   strings.TrimSpace(user.GetShortName()),
		LastHeardAt: nodeInfoHeardAt(nodeInfo, local, now),
		UpdatedAt:   now,
	}
	if len(user.GetPublicKey()) > 0 {
		node.PublicKey = cloneCodecKeyBytes(user.GetPublicKey())
	}
	if model := user.GetHwModel(); model != generated.HardwareModel_UNSET {
		node.BoardModel = model.String()
	}
	if role := strings.TrimSpace(user.GetRole().String()); role != "" {
		node.Role = role
	}
	isFavorite := nodeInfo.GetIsFavorite()
	node.IsFavorite = &isFavorite
	if user != nil && user.IsUnmessagable != nil {
		v := user.GetIsUnmessagable()
		node.IsUnmessageable = &v
	}
	// False is also what firmware too old to check sends, so it says nothing.
	if nodeInfo.GetHasXeddsaSigned() {
		signed := true
		node.HasXeddsaSigned = &signed
	}
	applyPositionCoordinates(&node, nodeInfo.GetPosition())
	if node.PositionUpdatedAt.IsZero() {
		// An entry's position can be much older than its last_heard, except for
		// the node which the app is connected to.
		var positionAt time.Time
		if local {
			positionAt = node.LastHeardAt
		}
		node.PositionUpdatedAt = positionUpdateTime(nodeInfo.GetPosition(), positionAt)
	}
	applyDeviceMetrics(&node, nodeInfo.GetDeviceMetrics())

	if snr := nodeInfo.GetSnr(); snr != 0 {
		snrVal := float64(snr)
		node.SNR = &snrVal
	}

	return domain.NodeUpdate{
		Node:       node,
		LastHeard:  node.LastHeardAt,
		FromPacket: true,
		Type:       domain.NodeUpdateTypeNodeInfoSnapshot,
	}
}

func decodeNodeTelemetryFromPacket(packet *generated.MeshPacket, payload []byte, heardAt, now time.Time) (domain.NodeUpdate, bool) {
	if packet.GetFrom() == 0 {
		return domain.NodeUpdate{}, false
	}

	var telemetry generated.Telemetry
	if err := proto.Unmarshal(payload, &telemetry); err != nil {
		return domain.NodeUpdate{}, false
	}

	node := domain.Node{
		NodeID:      formatNodeNum(packet.GetFrom()),
		Channel:     uint32Ptr(packet.GetChannel()),
		LastHeardAt: heardAt,
		UpdatedAt:   now,
	}

	applyDeviceMetrics(&node, telemetry.GetDeviceMetrics())
	applyEnvironmentMetrics(&node, telemetry.GetEnvironmentMetrics())
	applyPowerMetrics(&node, telemetry.GetPowerMetrics())
	applyAirQualityMetrics(&node, telemetry.GetAirQualityMetrics())

	if telemetry.GetEnvironmentMetrics() == nil && telemetry.GetPowerMetrics() == nil && telemetry.GetAirQualityMetrics() == nil && telemetry.GetDeviceMetrics() == nil {
		return domain.NodeUpdate{}, false
	}
	if rssi := packet.GetRxRssi(); rssi != 0 {
		rssiVal := int(rssi)
		node.RSSI = &rssiVal
	}
	if snr := packet.GetRxSnr(); snr != 0 {
		snrVal := float64(snr)
		node.SNR = &snrVal
	}

	return domain.NodeUpdate{
		Node:       node,
		LastHeard:  node.LastHeardAt,
		FromPacket: true,
		Type:       domain.NodeUpdateTypeTelemetryPacket,
	}, true
}

func decodeNodeFromPacketPayload(packet *generated.MeshPacket, payload []byte, heardAt, now time.Time) (domain.NodeUpdate, bool) {
	if packet.GetFrom() == 0 {
		return domain.NodeUpdate{}, false
	}

	var user generated.User
	if err := proto.Unmarshal(payload, &user); err != nil {
		return domain.NodeUpdate{}, false
	}

	node := domain.Node{
		NodeID:      formatNodeNum(packet.GetFrom()),
		Channel:     uint32Ptr(packet.GetChannel()),
		LongName:    strings.TrimSpace(user.GetLongName()),
		ShortName:   strings.TrimSpace(user.GetShortName()),
		LastHeardAt: heardAt,
		UpdatedAt:   now,
	}
	if len(user.GetPublicKey()) > 0 {
		node.PublicKey = cloneCodecKeyBytes(user.GetPublicKey())
	}
	if model := user.GetHwModel(); model != generated.HardwareModel_UNSET {
		node.BoardModel = model.String()
	}
	if role := strings.TrimSpace(user.GetRole().String()); role != "" {
		node.Role = role
	}
	if user.IsUnmessagable != nil {
		v := user.GetIsUnmessagable()
		node.IsUnmessageable = &v
	}
	if rssi := packet.GetRxRssi(); rssi != 0 {
		rssiVal := int(rssi)
		node.RSSI = &rssiVal
	}
	if snr := packet.GetRxSnr(); snr != 0 {
		snrVal := float64(snr)
		node.SNR = &snrVal
	}

	return domain.NodeUpdate{
		Node:       node,
		LastHeard:  node.LastHeardAt,
		FromPacket: true,
		Type:       domain.NodeUpdateTypeNodeInfoPacket,
	}, true
}

func decodeNodePositionFromPacket(packet *generated.MeshPacket, payload []byte, heardAt, positionAt, now time.Time) (domain.NodeUpdate, bool) {
	if packet.GetFrom() == 0 {
		return domain.NodeUpdate{}, false
	}

	var position generated.Position
	if err := proto.Unmarshal(payload, &position); err != nil {
		return domain.NodeUpdate{}, false
	}
	node := domain.Node{
		NodeID:      formatNodeNum(packet.GetFrom()),
		Channel:     uint32Ptr(packet.GetChannel()),
		LastHeardAt: heardAt,
		UpdatedAt:   now,
	}
	if !applyPositionCoordinates(&node, &position) {
		return domain.NodeUpdate{}, false
	}
	node.PositionUpdatedAt = positionUpdateTime(&position, positionAt)
	if rssi := packet.GetRxRssi(); rssi != 0 {
		rssiVal := int(rssi)
		node.RSSI = &rssiVal
	}
	if snr := packet.GetRxSnr(); snr != 0 {
		snrVal := float64(snr)
		node.SNR = &snrVal
	}

	return domain.NodeUpdate{
		Node:       node,
		LastHeard:  node.LastHeardAt,
		FromPacket: true,
		Type:       domain.NodeUpdateTypePositionPacket,
	}, true
}

func isValidNodeCoordinate(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lat, 0) || math.IsInf(lon, 0) {
		return false
	}

	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func applyPositionCoordinates(node *domain.Node, position *generated.Position) bool {
	if node == nil || position == nil || position.LatitudeI == nil || position.LongitudeI == nil {
		return false
	}

	lat := float64(position.GetLatitudeI()) * meshtasticPositionScale
	lon := float64(position.GetLongitudeI()) * meshtasticPositionScale
	if !isValidNodeCoordinate(lat, lon) {
		return false
	}

	node.Latitude = &lat
	node.Longitude = &lon
	if position.Altitude != nil {
		alt := position.GetAltitude()
		node.Altitude = &alt
	}
	if bits := position.GetPrecisionBits(); bits > 0 {
		precisionBits := bits
		node.PositionPrecisionBits = &precisionBits
	}

	return true
}

func applyDeviceMetrics(node *domain.Node, dm *generated.DeviceMetrics) {
	if dm == nil || node == nil {
		return
	}
	if dm.BatteryLevel != nil {
		v := dm.GetBatteryLevel()
		node.BatteryLevel = &v
	}
	if dm.Voltage != nil {
		v := float64(dm.GetVoltage())
		node.Voltage = &v
	}
	if dm.UptimeSeconds != nil {
		v := dm.GetUptimeSeconds()
		node.UptimeSeconds = &v
	}
	if dm.ChannelUtilization != nil {
		v := float64(dm.GetChannelUtilization())
		node.ChannelUtilization = &v
	}
	if dm.AirUtilTx != nil {
		v := float64(dm.GetAirUtilTx())
		node.AirUtilTx = &v
	}
}

func decodeMetadataNodeUpdate(
	metadata *generated.DeviceMetadata,
	localNodeNum uint32,
	now time.Time,
) (domain.NodeUpdate, bool) {
	if metadata == nil || localNodeNum == 0 {
		return domain.NodeUpdate{}, false
	}

	node := domain.Node{
		NodeID:          formatNodeNum(localNodeNum),
		FirmwareVersion: strings.TrimSpace(metadata.GetFirmwareVersion()),
		LastHeardAt:     now,
		UpdatedAt:       now,
	}
	if hwModel := metadata.GetHwModel(); hwModel != generated.HardwareModel_UNSET {
		node.BoardModel = hwModel.String()
	}
	if role := strings.TrimSpace(metadata.GetRole().String()); role != "" {
		node.Role = role
	}

	return domain.NodeUpdate{
		Node:       node,
		LastHeard:  node.LastHeardAt,
		FromPacket: true,
		Type:       domain.NodeUpdateTypeMetadata,
	}, true
}

func positionUpdateTime(position *generated.Position, fallback time.Time) time.Time {
	if position == nil {
		return fallback
	}
	if ts := position.GetTimestamp(); ts >= minWallClock {
		return packetTimestamp(ts, fallback)
	}
	if ts := position.GetTime(); ts >= minWallClock {
		return packetTimestamp(ts, fallback)
	}

	return fallback
}

func applyEnvironmentMetrics(node *domain.Node, env *generated.EnvironmentMetrics) {
	if env == nil || node == nil {
		return
	}
	if env.Temperature != nil {
		v := float64(env.GetTemperature())
		node.Temperature = &v
	}
	if env.RelativeHumidity != nil {
		v := float64(env.GetRelativeHumidity())
		node.Humidity = &v
	}
	if env.BarometricPressure != nil {
		v := float64(env.GetBarometricPressure())
		node.Pressure = &v
	}
	if env.SoilTemperature != nil {
		v := float64(env.GetSoilTemperature())
		node.SoilTemperature = &v
	}
	if env.SoilMoisture != nil {
		v := env.GetSoilMoisture()
		node.SoilMoisture = &v
	}
	if env.GasResistance != nil {
		v := float64(env.GetGasResistance())
		node.GasResistance = &v
	}
	if env.Lux != nil {
		v := float64(env.GetLux())
		node.Lux = &v
	}
	if env.UvLux != nil {
		v := float64(env.GetUvLux())
		node.UVLux = &v
	}
	if env.Radiation != nil {
		v := float64(env.GetRadiation())
		node.Radiation = &v
	}
	if env.Iaq != nil {
		v := float64(env.GetIaq())
		node.AirQualityIndex = &v
	}
	// Some older telemetry reports power metrics in environment payload.
	if env.Voltage != nil {
		v := float64(env.GetVoltage())
		node.PowerVoltage = &v
		if node.Voltage == nil {
			node.Voltage = &v
		}
	}
	if env.Current != nil {
		v := float64(env.GetCurrent())
		node.PowerCurrent = &v
	}
}

func cloneCodecKeyBytes(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}

	out := make([]byte, len(raw))
	copy(out, raw)

	return out
}

func applyPowerMetrics(node *domain.Node, power *generated.PowerMetrics) {
	if power == nil || node == nil {
		return
	}
	if power.Ch1Voltage != nil {
		v := float64(power.GetCh1Voltage())
		node.PowerVoltage = &v
		if node.Voltage == nil {
			node.Voltage = &v
		}
	}
	if power.Ch1Current != nil {
		v := float64(power.GetCh1Current())
		node.PowerCurrent = &v
	}
}

func applyAirQualityMetrics(node *domain.Node, aq *generated.AirQualityMetrics) {
	if aq == nil || node == nil {
		return
	}
	if node.AirQualityIndex == nil && aq.PmVocIdx != nil {
		v := float64(aq.GetPmVocIdx())
		node.AirQualityIndex = &v
	}
}

func parseChatTarget(chatKey string) (to uint32, channel uint32, err error) {
	chatKey = strings.TrimSpace(chatKey)
	switch {
	case strings.HasPrefix(chatKey, "channel:"):
		idx, parseErr := strconv.ParseUint(strings.TrimPrefix(chatKey, "channel:"), 10, 32)
		if parseErr != nil || idx > math.MaxUint32 {
			return 0, 0, fmt.Errorf("invalid channel chat key: %q", chatKey)
		}

		return broadcastNodeNum, uint32(idx), nil
	case strings.HasPrefix(chatKey, "dm:"):
		nodeNum, parseErr := parseNodeNum(strings.TrimPrefix(chatKey, "dm:"))
		if parseErr != nil {
			return 0, 0, fmt.Errorf("invalid dm chat key: %q", chatKey)
		}

		return nodeNum, 0, nil
	default:
		return 0, 0, fmt.Errorf("unsupported chat key: %q", chatKey)
	}
}

func parseNodeNum(raw string) (uint32, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("node id is empty")
	}
	if strings.HasPrefix(raw, "!") {
		v, err := strconv.ParseUint(strings.TrimPrefix(raw, "!"), 16, 32)
		if err != nil {
			return 0, err
		}

		return uint32(v), nil
	}
	if strings.HasPrefix(strings.ToLower(raw), "0x") {
		v, err := strconv.ParseUint(raw, 0, 32)
		if err != nil {
			return 0, err
		}

		return uint32(v), nil
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
	}) >= 0 {
		v, err := strconv.ParseUint(raw, 16, 32)
		if err != nil {
			return 0, err
		}

		return uint32(v), nil
	}
	v, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, err
	}

	return uint32(v), nil
}

func parseDeviceMessageID(raw string) (uint32, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid reply device message id: %q", raw)
	}

	return uint32(id), nil
}

func formatPacketID(v uint32) string {
	if v == 0 {
		return ""
	}

	return strconv.FormatUint(uint64(v), 10)
}

func chatKeyForPacket(packet *generated.MeshPacket, direction domain.MessageDirection) string {
	if packet.GetTo() == broadcastNodeNum {
		return domain.ChatKeyForChannel(int(packet.GetChannel()))
	}
	if direction == domain.MessageDirectionOut {
		if packet.GetTo() != 0 {
			return domain.ChatKeyForDM(formatNodeNum(packet.GetTo()))
		}
	}
	if packet.GetFrom() != 0 {
		return domain.ChatKeyForDM(formatNodeNum(packet.GetFrom()))
	}
	if packet.GetTo() != 0 {
		return domain.ChatKeyForDM(formatNodeNum(packet.GetTo()))
	}

	return domain.ChatKeyForDM("unknown")
}

func formatNodeNum(num uint32) string {
	if num == 0 {
		return "unknown"
	}

	return fmt.Sprintf("!%08x", num)
}

func packetTimestamp(epochSec uint32, fallback time.Time) time.Time {
	if epochSec == 0 {
		return fallback
	}

	return time.Unix(int64(epochSec), 0)
}

func packetMetaJSON(port generated.PortNum, packet *generated.MeshPacket) string {
	meta := map[string]any{
		"codec":     "meshtastic-proto",
		"portnum":   port.String(),
		"from":      formatNodeNum(packet.GetFrom()),
		"to":        formatNodeNum(packet.GetTo()),
		"channel":   packet.GetChannel(),
		"packet_id": packet.GetId(),
		"transport": packet.GetTransportMechanism().String(),
	}
	if hops, ok := packetHops(packet); ok {
		meta["hops"] = hops
	}
	if hopStart := packet.GetHopStart(); hopStart != 0 {
		meta["hop_start"] = hopStart
	}
	if hopLimit := packet.GetHopLimit(); hopLimit != 0 {
		meta["hop_limit"] = hopLimit
	}
	if relayNode := packet.GetRelayNode(); relayNode != 0 {
		meta["relay_node"] = relayNode
	}
	if rxRssi := packet.GetRxRssi(); rxRssi != 0 {
		meta["rx_rssi"] = int(rxRssi)
	}
	if rxSnr := packet.GetRxSnr(); rxSnr != 0 {
		meta["rx_snr"] = float64(rxSnr)
	}
	if packet.GetViaMqtt() {
		meta["via_mqtt"] = true
	}
	// The firmware sets this only after its own check, and clears it otherwise.
	if packet.GetXeddsaSigned() {
		meta["xeddsa_signed"] = true
	}
	if decoded := packet.GetDecoded(); decoded != nil {
		if replyID := decoded.GetReplyId(); replyID != 0 {
			meta["reply_id"] = replyID
		}
		if emoji := decoded.GetEmoji(); emoji != 0 {
			meta["emoji"] = emoji
		}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return ""
	}

	return string(raw)
}

func packetHops(packet *generated.MeshPacket) (int, bool) {
	hopStart := packet.GetHopStart()
	hopLimit := packet.GetHopLimit()
	if hopStart == 0 && hopLimit == 0 {
		return 0, false
	}
	if hopStart < hopLimit {
		return 0, false
	}

	return int(hopStart - hopLimit), true
}

func uint32Ptr(v uint32) *uint32 {
	return &v
}

func (c *MeshtasticCodec) nextNonZeroID() uint32 {
	for {
		id := c.packetID.Add(1)
		if id != 0 {
			return id
		}
	}
}
