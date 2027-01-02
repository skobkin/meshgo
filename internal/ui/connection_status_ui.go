package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// connectionStatusPresenter shows the connection in the header, the window's
// title and the settings. Use it only on the UI thread.
type connectionStatusPresenter struct {
	dep         RuntimeDependencies
	window      fyne.Window
	statusLabel *widget.Label
	header      *windowHeader

	conn         busmsg.ConnectionStatus
	failures     connectionFailures
	failedBefore bool
	lastError    string
	// knowsLocalNode is set once the node of this connection has told about
	// itself. Until then the radio can still report the ID of the previous one.
	knowsLocalNode bool
}

func newConnectionStatusPresenter(
	dep RuntimeDependencies,
	window fyne.Window,
	statusLabel *widget.Label,
	header *windowHeader,
) *connectionStatusPresenter {
	return &connectionStatusPresenter{dep: dep, window: window, statusLabel: statusLabel, header: header}
}

// SetConnection shows a new connection status.
func (p *connectionStatusPresenter) SetConnection(status busmsg.ConnectionStatus) {
	p.conn = status
	p.failedBefore, p.lastError = p.failures.update(status)
	p.Refresh()
}

// Refresh reads the download status, the local node, the MQTT proxy and the
// node's notices anew, after any of them may have changed.
func (p *connectionStatusPresenter) Refresh() {
	// Read before the ID, so that a download which proves the node is never newer
	// than the ID.
	download := currentDownloadStatus(p.dep)
	p.knowsLocalNode = p.conn.State == busmsg.ConnectionStateConnected &&
		(p.knowsLocalNode || download.ChannelsReady || download.NodesTotal > 0)
	var local meshapp.LocalNodeSnapshot
	if p.knowsLocalNode {
		local = localNodeSnapshot(p.dep)
	}

	var proxy busmsg.MQTTProxyStatus
	if p.dep.Data.CurrentMQTTProxyStatus != nil {
		proxy = p.dep.Data.CurrentMQTTProxyStatus()
	}

	var notices, unread int
	if p.dep.Data.FirmwareNotices != nil {
		for _, notice := range p.dep.Data.FirmwareNotices.Notices() {
			notices++
			if notice.Unread {
				unread++
			}
		}
	}

	state := describeWindowHeader(windowHeaderInput{
		Conn:         p.conn,
		Download:     download,
		FailedBefore: p.failedBefore,
		LastError:    p.lastError,
		LocalNode:    local,
		CanRetry:     p.dep.Actions.OnRetryConnection != nil,
		Proxy:        proxy,
		Notices:      notices,
		Unread:       unread,
	})
	p.header.SetState(state)
	if title := state.windowTitle(); title != p.window.Title() {
		p.window.SetTitle(title)
	}
	// Set only when it changes: progress must leave the settings alone.
	if text := formatConnStatus(p.conn, state.nodeName); text != p.statusLabel.Text {
		p.statusLabel.SetText(text)
	}
}

// stop ends what the header animates.
func (p *connectionStatusPresenter) stop() {
	p.header.stop()
}

// currentDownloadStatus returns the radio service's download status. Without a
// radio service there is nothing to wait for.
func currentDownloadStatus(dep RuntimeDependencies) busmsg.DownloadStatus {
	if dep.Data.CurrentDownloadStatus == nil {
		return busmsg.DownloadStatus{ChannelsReady: true}
	}

	return dep.Data.CurrentDownloadStatus()
}

func formatConnStatus(status busmsg.ConnectionStatus, localShortName string) string {
	if status.Paused == busmsg.ConnectionPauseNotConfigured {
		return strings.TrimSpace(transportDisplayName(status.TransportName) + " not configured")
	}
	text := string(status.State)
	if transportName := transportDisplayName(status.TransportName); transportName != "" {
		text = transportName + " " + text
	}
	details := make([]string, 0, 2)
	if target := strings.TrimSpace(status.Target); target != "" {
		details = append(details, target)
	}
	if shortName := strings.TrimSpace(localShortName); shortName != "" {
		details = append(details, shortName)
	}
	if len(details) > 0 {
		text += " (" + strings.Join(details, ", ") + ")"
	}
	if status.Err != "" {
		text += " (" + status.Err + ")"
	}

	return text
}

func transportDisplayName(name string) string {
	normalized := config.TransportType(strings.ToLower(strings.TrimSpace(name)))
	switch normalized {
	case config.TransportIP, config.TransportSerial, config.TransportBluetooth:
		return transportOptionFromType(normalized)
	default:
		return strings.TrimSpace(name)
	}
}

// nothingConfigured reports a connection which has nowhere to go: the pause for
// it, or the attempt which leads to that pause.
func nothingConfigured(status busmsg.ConnectionStatus) bool {
	if status.Paused == busmsg.ConnectionPauseNotConfigured {
		return true
	}
	switch status.State {
	case busmsg.ConnectionStateConnecting, busmsg.ConnectionStateReconnecting:
		return strings.TrimSpace(status.Target) == ""
	default:
		return false
	}
}
