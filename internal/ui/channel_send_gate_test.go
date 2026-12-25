package ui

import (
	"testing"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func gateDeps(channelsReady bool) RuntimeDependencies {
	return RuntimeDependencies{Data: DataDependencies{
		CurrentDownloadStatus: func() busmsg.DownloadStatus {
			return busmsg.DownloadStatus{ChannelsReady: channelsReady}
		},
	}}
}

func TestChannelSendGateReason(t *testing.T) {
	const (
		disconnected = "Not connected to the node"
		loading      = "Waiting for the channel list"
	)
	connected := busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}
	tests := []struct {
		name string
		gate *channelSendGate
		chat string
		want string
	}{
		{name: "ready", gate: newChannelSendGate(gateDeps(true), connected), chat: "channel:0"},
		{name: "loading", gate: newChannelSendGate(gateDeps(false), connected), chat: "channel:0", want: loading},
		{name: "direct message while loading", gate: newChannelSendGate(gateDeps(false), connected), chat: "dm:!00000001"},
		{
			name: "direct message while disconnected",
			gate: newChannelSendGate(gateDeps(true), busmsg.ConnectionStatus{State: busmsg.ConnectionStateDisconnected}),
			chat: "dm:!00000001",
		},
		{
			name: "connecting",
			gate: newChannelSendGate(gateDeps(true), busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting}),
			chat: "channel:0", want: disconnected,
		},
		{
			name: "reconnecting",
			gate: newChannelSendGate(gateDeps(true), busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting}),
			chat: "channel:0", want: disconnected,
		},
		{name: "unknown state", gate: newChannelSendGate(gateDeps(true), busmsg.ConnectionStatus{}), chat: "channel:0", want: disconnected},
		{name: "no radio service", gate: newChannelSendGate(RuntimeDependencies{}, busmsg.ConnectionStatus{}), chat: "channel:0"},
		{name: "no gate", chat: "channel:0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.gate.Reason(tc.chat); got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestChannelSendGateTellsOnlyAboutNewAnswers(t *testing.T) {
	connected := busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}
	gate := newChannelSendGate(gateDeps(false), busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting})
	calls := 0
	gate.onChange = func() { calls++ }
	expect := func(step string, want int) {
		t.Helper()
		if calls != want {
			t.Fatalf("%s: expected %d calls, got %d", step, want, calls)
		}
	}

	gate.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
	expect("ready while not connected", 0)
	gate.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
	expect("loading while not connected", 0)
	gate.SetConnection(connected)
	expect("connected", 1)
	for received := range 5 {
		gate.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: received})
	}
	expect("nodes counted", 1)
	gate.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
	expect("loaded", 2)
	gate.SetConnection(connected)
	expect("same status again", 2)

	var missing *channelSendGate
	missing.SetConnection(connected)
	missing.SetDownload(busmsg.DownloadStatus{})
}
