package radio

import (
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// DecodedFrame is a parsed inbound radio frame with optional event payloads.
type DecodedFrame struct {
	Raw                 []byte
	NodeCoreUpdate      *domain.NodeCoreUpdate
	NodePositionUpdate  *domain.NodePositionUpdate
	NodeTelemetryUpdate *domain.NodeTelemetryUpdate
	Channels            *domain.ChannelList
	TextMessage         *domain.ChatMessage
	Waypoint            *domain.WaypointPacket
	NodeLinks           *domain.NodeLinkReport
	MessageStatus       *domain.MessageStatusUpdate
	ConfigSnapshot      *busmsg.ConfigSnapshot
	AdminMessage        *busmsg.AdminMessageEvent
	Traceroute          *busmsg.TracerouteEvent
	ClientNotification  *busmsg.ClientNotification
	ConfigCompleteID    uint32
	WantConfigReady     bool
	Rebooted            bool
	// ChannelDownload is set on the frame which completes a requested download, if
	// that had both the channels and the LoRa config.
	ChannelDownload *ChannelDownload
	// DownloadFrame marks a part of the data sent in reply to want_config.
	DownloadFrame bool
	// NodeData marks data from the mesh or for the MQTT broker, also if it can't
	// be read.
	NodeData bool
	// Heard is set for a live packet of another node.
	Heard *busmsg.PacketHeard
	// DownloadStart is set on MyInfo, with which a node starts a download.
	DownloadStart *DownloadStart
	// NodeInfo tells whose entry of the node database the frame has, if any.
	NodeInfo NodeInfoOwner

	// LocalNode is what the service concludes from MyInfo. The codec leaves it
	// unset.
	LocalNode *busmsg.LocalNodeInfo

	// MyInfo is what the node says about itself. Whether it is still the same node
	// is told by LocalNode.
	MyInfo *MyInfo
	// What app.NodeCapabilitiesTracker follows, together with LocalUser.
	DeviceMetadata *generated.DeviceMetadata
	RegionPresets  *generated.LoRaRegionPresetMap
	// LocalUser is the owner of the node which the app is connected to.
	LocalUser *generated.User
	// OwnPosition is where that node says it is, for app.LocalPositionTracker.
	OwnPosition *OwnPosition

	// MQTTProxyMessage is what the node wants to be published to its broker.
	MQTTProxyMessage *generated.MqttClientProxyMessage
	// MQTTProxySetup is set on the frame which completes a requested download.
	MQTTProxySetup *MQTTProxySetup
}

// MyInfo is what the node which the app is connected to says about itself.
type MyInfo struct {
	NodeNum uint32
	// DeviceID stays when the node's number changes. It can be empty.
	DeviceID []byte
}

// DownloadStart is what a node announces about a download which it starts.
type DownloadStart struct {
	// NodesTotal is the size of the node database, or 0 with older firmware.
	NodesTotal int
}

// NodeInfoOwner tells which node an entry of the node database describes.
type NodeInfoOwner int

const (
	NodeInfoOwnerNone NodeInfoOwner = iota
	// NodeInfoOwnerLocal is the node which the app is connected to.
	NodeInfoOwnerLocal
	NodeInfoOwnerOther
)

// ChannelDownload is the channel list of one complete download.
type ChannelDownload struct {
	Set domain.ChannelSet
}

// TextSendOptions provides optional fields for outgoing text frames.
type TextSendOptions struct {
	ReplyToDeviceMessageID string
	Emoji                  uint32
	// ChatRevision is the ChatStore revision at which the sender chose the chat.
	// A channel slot may hold another channel after a later one.
	ChatRevision uint64
	// LocalNodeID is the connected node which the sender meant. The message is
	// refused if it would go out through another one. Empty means any.
	LocalNodeID string
	// ReplacesDeviceMessageID is the packet ID of a failed message which this
	// one is another attempt to send.
	ReplacesDeviceMessageID string
}

// EncodedText contains an outbound text frame and its tracking metadata.
type EncodedText struct {
	Payload         []byte
	DeviceMessageID string
	WantAck         bool
	TargetNodeNum   uint32
}

// EncodedWaypoint is an outbound waypoint frame.
type EncodedWaypoint struct {
	EncodedText
	// WaypointPayload is the protobuf message inside the frame.
	WaypointPayload []byte
}

// WaypointSendOptions provides optional fields for outgoing waypoint frames.
type WaypointSendOptions struct {
	// Edit tells that the waypoint is known already, so that it gets no new line
	// in the chat.
	Edit bool
}

// EncodedAdmin contains an outbound admin frame and its tracking metadata.
type EncodedAdmin struct {
	Payload         []byte
	DeviceMessageID string
}

// EncodedTraceroute contains an outbound traceroute frame and tracking metadata.
type EncodedTraceroute struct {
	Payload         []byte
	DeviceMessageID string
}

// EncodedNodeInfoRequest contains an outbound node info request frame and tracking metadata.
type EncodedNodeInfoRequest struct {
	Payload         []byte
	DeviceMessageID string
}

// TelemetryRequestKind identifies telemetry payload group to request from a node.
type TelemetryRequestKind string

const (
	TelemetryRequestDevice      TelemetryRequestKind = "device"
	TelemetryRequestEnvironment TelemetryRequestKind = "environment"
	TelemetryRequestAirQuality  TelemetryRequestKind = "air_quality"
	TelemetryRequestPower       TelemetryRequestKind = "power"
)

// EncodedTelemetryRequest contains an outbound telemetry request frame and tracking metadata.
type EncodedTelemetryRequest struct {
	Payload         []byte
	DeviceMessageID string
}

// Codec translates between transport frames and domain events.
type Codec interface {
	EncodeWantConfig() (payload []byte, id uint32, err error)
	EncodeWantConfigOnly() (payload []byte, id uint32, err error)
	EncodeHeartbeat() ([]byte, error)
	EncodeText(chatKey, text string, opts TextSendOptions) (EncodedText, error)
	EncodeWaypoint(chatKey string, waypoint domain.WaypointPacket) (EncodedWaypoint, error)
	EncodeAdmin(to uint32, channel uint32, wantResponse bool, payload *generated.AdminMessage) (EncodedAdmin, error)
	EncodeTraceroute(to uint32, channel uint32) (EncodedTraceroute, error)
	EncodeNodeInfoRequest(to uint32, channel uint32, requester *generated.User) (EncodedNodeInfoRequest, error)
	EncodeTelemetryRequest(to uint32, channel uint32, kind TelemetryRequestKind) (EncodedTelemetryRequest, error)
	EncodeMQTTProxy(msg *generated.MqttClientProxyMessage) ([]byte, error)
	DecodeFromRadio(payload []byte) (DecodedFrame, error)
}
