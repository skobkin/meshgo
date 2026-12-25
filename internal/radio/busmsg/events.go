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
