package ui

import (
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// channelSendGate tells why a message to a channel is bound to be refused now.
// Direct messages don't depend on the channel list. A nil gate is open. Use it
// only on the UI thread.
type channelSendGate struct {
	// Without a radio service there is nothing to wait for.
	hasRadio      bool
	connected     bool
	channelsReady bool

	// onChange is called when Reason may answer differently, and so are the
	// watchers.
	onChange   func()
	watchers   map[int]func()
	watcherSeq int
}

func newChannelSendGate(dep RuntimeDependencies, conn busmsg.ConnectionStatus) *channelSendGate {
	return &channelSendGate{
		hasRadio:      dep.Data.CurrentDownloadStatus != nil,
		connected:     conn.State == busmsg.ConnectionStateConnected,
		channelsReady: currentDownloadStatus(dep).ChannelsReady,
	}
}

// Reason returns why the chat can't be sent to, or nothing if it can.
func (g *channelSendGate) Reason(chatKey string) string {
	if g == nil || domain.IsDMKey(chatKey) {
		return ""
	}

	return g.channelReason()
}

func (g *channelSendGate) channelReason() string {
	switch {
	case !g.hasRadio:
		return ""
	case !g.connected:
		return "Not connected to the node"
	case !g.channelsReady:
		return "Waiting for the channel list"
	default:
		return ""
	}
}

// channelsLoading tells that the node is connected and its channels are still to
// come.
func (g *channelSendGate) channelsLoading() bool {
	return g != nil && g.hasRadio && g.connected && !g.channelsReady
}

// SetConnection follows a new connection status.
func (g *channelSendGate) SetConnection(status busmsg.ConnectionStatus) {
	if g == nil {
		return
	}
	g.update(func() { g.connected = status.State == busmsg.ConnectionStateConnected })
}

// SetDownload follows a new download status.
func (g *channelSendGate) SetDownload(status busmsg.DownloadStatus) {
	if g == nil {
		return
	}
	g.update(func() { g.channelsReady = status.ChannelsReady })
}

func (g *channelSendGate) update(change func()) {
	previous := g.channelReason()
	change()
	// A download reports every node, which changes nothing here.
	if g.channelReason() == previous {
		return
	}
	if g.onChange != nil {
		g.onChange()
	}
	for _, watcher := range g.watchers {
		watcher()
	}
}

// watch calls changed, besides onChange, until the returned function is called.
func (g *channelSendGate) watch(changed func()) (stop func()) {
	if g == nil {
		return func() {}
	}
	if g.watchers == nil {
		g.watchers = make(map[int]func())
	}
	g.watcherSeq++
	id := g.watcherSeq
	g.watchers[id] = changed

	return func() { delete(g.watchers, id) }
}
