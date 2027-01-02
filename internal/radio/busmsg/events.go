package busmsg

import (
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// TracerouteStatus describes the lifecycle state of a traceroute request.
type TracerouteStatus string

const (
	TracerouteStatusStarted   TracerouteStatus = "started"
	TracerouteStatusProgress  TracerouteStatus = "progress"
	TracerouteStatusCompleted TracerouteStatus = "completed"
	TracerouteStatusFailed    TracerouteStatus = "failed"
	TracerouteStatusTimedOut  TracerouteStatus = "timed_out"
)

// ConnectionState describes the transport lifecycle state shown in UI.
type ConnectionState string

const (
	ConnectionStateDisconnected ConnectionState = "disconnected"
	ConnectionStateConnecting   ConnectionState = "connecting"
	ConnectionStateConnected    ConnectionState = "connected"
	ConnectionStateReconnecting ConnectionState = "reconnecting"
)

// ConnectionPause tells why automatic reconnecting has stopped.
type ConnectionPause string

const (
	ConnectionPauseNone     ConnectionPause = ""
	ConnectionPauseFailed   ConnectionPause = "failed"
	ConnectionPauseCanceled ConnectionPause = "canceled" // by the user
	ConnectionPauseManual   ConnectionPause = "manual"   // disconnected by the user
	// ConnectionPauseNotConfigured means that there is no node to connect to. It
	// is no failure, and saving an address ends it.
	ConnectionPauseNotConfigured ConnectionPause = "not_configured"
)

// ConnectionStatus is a bus event snapshot of current transport status.
type ConnectionStatus struct {
	State         ConnectionState
	Err           string
	TransportName string
	Target        string
	Timestamp     time.Time
	// Paused is set when there are no more attempts until the user acts.
	Paused ConnectionPause
	// OfferRetry is set while automatic attempts go on, but one which the user
	// starts can help more.
	OfferRetry bool
}

// DownloadStage tells which part of the node's data is awaited.
type DownloadStage string

const (
	// DownloadStageConfig covers everything that comes before the node list.
	DownloadStageConfig DownloadStage = "config"
	DownloadStageNodes  DownloadStage = "nodes"
	// DownloadStageRetry means that a download was of no use and will be repeated.
	DownloadStageRetry DownloadStage = "retry"
)

// DownloadStatus tells whether the node's channels are known, and how far the
// download which brings them has come.
type DownloadStatus struct {
	// ChannelsReady is false while channel messages are refused because it is not
	// known what the node's channel slots hold. The other fields only have a
	// meaning until it is true.
	ChannelsReady bool
	Stage         DownloadStage
	NodesReceived int
	// NodesTotal is 0 if the node didn't announce it.
	NodesTotal int
}

// DownloadStatusChanged tells that the radio service has a new DownloadStatus. It
// carries no value, because events may be merged or arrive late.
type DownloadStatusChanged struct{}

// RawFrame carries frame diagnostics for debug/log views.
type RawFrame struct {
	Hex string
	Len int
}

// ConfigSnapshot contains parsed device config values needed by UI.
type ConfigSnapshot struct {
	ChannelTitles []string
}

// TracerouteEvent is a decoded TRACEROUTE_APP payload from the radio.
type TracerouteEvent struct {
	From       uint32
	To         uint32
	PacketID   uint32
	RequestID  uint32
	ReplyID    uint32
	Route      []uint32
	SnrTowards []int32
	RouteBack  []uint32
	SnrBack    []int32
	IsComplete bool
}

// TracerouteUpdate is a UI-facing traceroute progress snapshot.
type TracerouteUpdate struct {
	RequestID    uint32
	TargetNodeID string
	StartedAt    time.Time
	UpdatedAt    time.Time
	CompletedAt  time.Time
	Status       TracerouteStatus
	ForwardRoute []string
	ForwardSNR   []int32
	ReturnRoute  []string
	ReturnSNR    []int32
	Error        string
	DurationMS   int64
}

// AdminMessageEvent is a decoded admin payload received from the mesh.
type AdminMessageEvent struct {
	From      uint32
	To        uint32
	PacketID  uint32
	RequestID uint32
	ReplyID   uint32
	Message   *generated.AdminMessage
}

// LocalNodeInfo tells the number of the node which the app is connected to. The
// node sends it when a download starts, and again when its number changes.
type LocalNodeInfo struct {
	NodeNum uint32
	// PreviousNum is the number which the node has had until now on this
	// connection. It is zero unless the number has changed.
	PreviousNum uint32
	// Identity is different for each node connected one after another, see
	// radio.Service.NodeIdentity.
	Identity uint64
}

// ClientNotification is a message from the node's firmware to the user.
type ClientNotification struct {
	Level   generated.LogRecord_Level
	Message string
	// ReplyID is the ID of the message which caused it, or zero.
	ReplyID uint32
	// Type is unset by firmware before 2.8, and for some notifications.
	Type generated.ClientNotification_NotificationType
	// Time is in Unix seconds, or zero if the node has no clock.
	Time uint32
	// KeyProblem is set if it carries the data of a duplicated or weak key.
	KeyProblem bool
}

// MQTTProxyState tells what the MQTT proxy is doing.
type MQTTProxyState string

const (
	// MQTTProxyDisallowed means that the user has turned it off in the app.
	MQTTProxyDisallowed MQTTProxyState = "disallowed"
	MQTTProxyNoNode     MQTTProxyState = "no_node"
	// MQTTProxyLoading means that the node hasn't sent its settings yet.
	MQTTProxyLoading      MQTTProxyState = "loading"
	MQTTProxyNotRequested MQTTProxyState = "not_requested"
	MQTTProxyConnecting   MQTTProxyState = "connecting"
	MQTTProxyConnected    MQTTProxyState = "connected"
	// MQTTProxyRetrying lasts until the next attempt succeeds.
	MQTTProxyRetrying MQTTProxyState = "retrying"
	// MQTTProxyFailed lasts until the node's settings change or it reconnects.
	MQTTProxyFailed MQTTProxyState = "failed"
)

// MQTTProxyProblem is a reason for a failure which the user can do something about.
type MQTTProxyProblem string

const (
	MQTTProxyProblemNone        MQTTProxyProblem = ""
	MQTTProxyProblemLogin       MQTTProxyProblem = "login"
	MQTTProxyProblemCertificate MQTTProxyProblem = "certificate"
	MQTTProxyProblemAddress     MQTTProxyProblem = "address"
	MQTTProxyProblemRootTopic   MQTTProxyProblem = "root_topic"
)

// MQTTProxyCause sorts the failures of the connection, so that a user can be told
// why it failed without the text of the error, which can name local details.
type MQTTProxyCause string

const (
	MQTTProxyCauseUnknown MQTTProxyCause = ""
	// MQTTProxyCauseLookup means that the broker's name couldn't be looked up.
	MQTTProxyCauseLookup      MQTTProxyCause = "lookup"
	MQTTProxyCauseNoAnswer    MQTTProxyCause = "no_answer"
	MQTTProxyCauseRefused     MQTTProxyCause = "refused"
	MQTTProxyCauseUnreachable MQTTProxyCause = "unreachable"
	MQTTProxyCauseTLS         MQTTProxyCause = "tls"
	MQTTProxyCauseClosed      MQTTProxyCause = "closed"
	// MQTTProxyCauseRejected means that the broker answered the connection with
	// a refusal which isn't about the login.
	MQTTProxyCauseRejected MQTTProxyCause = "rejected"
)

// MQTTProxyTLS tells whether the connection to the broker uses TLS.
type MQTTProxyTLS string

const (
	MQTTProxyTLSUnknown MQTTProxyTLS = ""
	MQTTProxyTLSOff     MQTTProxyTLS = "off"
	MQTTProxyTLSOn      MQTTProxyTLS = "on"
)

// MQTTProxyStatus describes the connection to the node's broker.
type MQTTProxyStatus struct {
	State MQTTProxyState
	// Broker is its host and port, once they are known.
	Broker string
	// TLS and Root are known when Broker is. TLS follows the scheme of the address
	// over the node's setting, and Root is the one which topics are built from.
	TLS     MQTTProxyTLS
	Root    string
	Problem MQTTProxyProblem
	// Err has the details of the last failure. It is raw text for the log, not for
	// the screen: Cause and Problem say what to show.
	Err   string
	Cause MQTTProxyCause
	// Subscriptions are those which the broker has accepted, and Refused the others.
	Subscriptions int
	Refused       int
	// Skipped counts the channels whose name isn't known or can't be used in a
	// topic.
	Skipped int
}

// MQTTProxyStatusChanged tells that the status has to be read again. It carries
// no value, because events may be merged or arrive late.
type MQTTProxyStatusChanged struct{}

// ActivityKind tells which way data has just gone.
type ActivityKind uint8

const (
	// ActivityNodeDownload is a part of the download which is awaited.
	ActivityNodeDownload ActivityKind = iota
	// ActivityNodeData is mesh or MQTT proxy data to or from the node.
	ActivityNodeData
	// ActivityBrokerData is data to or from the MQTT broker.
	ActivityBrokerData
)

// PacketActivity tells that data has just gone through. It only drives
// indicators: events which follow closely on each other are merged.
type PacketActivity struct {
	Kind ActivityKind
	// At is when it happened.
	At time.Time
}

// PacketHeard tells that a packet of another node has just arrived, also one
// which can't be decrypted. What a node replays, or keeps in its database, is no
// such packet.
type PacketHeard struct {
	From uint32
	// ID is the packet's, or zero.
	ID uint32
	// ViaMQTT means that the node got it from a broker, not over the air.
	ViaMQTT bool
	At      time.Time
}

// GatewayPacket tells which gateway uplinked a packet which the node has then
// received through the MQTT proxy. The node itself doesn't keep it.
type GatewayPacket struct {
	Gateway uint32
	From    uint32
	At      time.Time
}
