package ui

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type progressBarKind int

const (
	progressBarNone progressBarKind = iota
	progressBarAnimated
	progressBarValue
)

type windowHeaderInput struct {
	Conn         busmsg.ConnectionStatus
	Download     busmsg.DownloadStatus
	FailedBefore bool
	// LastError is why the last attempt failed. It stands for the error while
	// the next one has none yet.
	LastError string
	// LocalNode is empty while the connected node isn't known for sure.
	LocalNode meshapp.LocalNodeSnapshot
	CanRetry  bool
	// Proxy is what the MQTT proxy does, or zero without a proxy.
	Proxy busmsg.MQTTProxyStatus
	// Notices counts the node's notifications, Unread those not seen yet.
	Notices int
	Unread  int
}

// windowHeaderState is what the header shows. It is comparable.
type windowHeaderState struct {
	glyph resources.UIIcon // empty for an unknown state
	tone  fyne.ThemeColorName
	// text names the state. The header doesn't draw it: the glyph and the center
	// text say it there.
	text string
	// transport is the short name in the header, transportName the full one.
	transport     string
	transportName string
	target        string

	// stage is the center text, shortStage and shortestStage the same for a
	// narrow header. counts marks a stage with a node count, whose width changes.
	stage         string
	shortStage    string
	shortestStage string
	counts        bool
	bar           progressBarKind
	value         float64 // from 0 to 1, for progressBarValue

	connected bool
	// syncing means connected while the channels aren't ready yet.
	syncing bool

	errorLine string // shown after the stage
	fullError string

	// nodeName is the ID if the node has no name. nodeID is empty unless the
	// app is connected and knows the node.
	nodeID   string
	nodeName string
	canOpen  bool

	retry bool
	// disconnect marks that there is a connection, or an attempt at one, which
	// the user can end.
	disconnect bool

	// cloud is empty while the MQTT proxy isn't shown, and proxy is zero then.
	cloud resources.UIIcon
	proxy busmsg.MQTTProxyStatus

	// notices and unread are of the bell, which is shown if there are notices.
	notices int
	unread  int
}

func describeWindowHeader(in windowHeaderInput) windowHeaderState {
	conn := in.Conn
	state := windowHeaderState{
		tone:          widgets.WindowColorMuted,
		transport:     headerTransportName(conn.TransportName),
		transportName: flattenLine(transportDisplayName(conn.TransportName)),
		target:        flattenLine(conn.Target),
		fullError:     strings.TrimSpace(conn.Err),
		notices:       in.Notices,
		unread:        min(in.Unread, headerUnreadMax+1),
	}
	show := func(glyph resources.UIIcon, tone fyne.ThemeColorName, text string) {
		state.glyph, state.tone, state.text = glyph, tone, text
	}
	center := func(stage, shortest string) {
		state.stage, state.shortStage, state.shortestStage = stage, stage, shortest
	}

	offline := func() {
		show(resources.UIIconDisconnected, widgets.WindowColorBad, "Disconnected")
		center("Disconnected", "Offline")
	}

	switch {
	case nothingConfigured(conn):
		show(resources.UIIconNotConfigured, widgets.WindowColorMuted, "Not configured")
		center("Not configured", "Not set up")
		if conn.Paused == busmsg.ConnectionPauseNotConfigured {
			// Why it is paused is no failure to show.
			state.fullError = ""
		}
	case conn.Paused != busmsg.ConnectionPauseNone:
		switch conn.Paused {
		case busmsg.ConnectionPauseCanceled:
			show(resources.UIIconPaused, widgets.WindowColorMuted, "Paused")
			center("Paused", "Paused")
		case busmsg.ConnectionPauseManual:
			offline()
		default:
			show(resources.UIIconDisconnected, widgets.WindowColorBad, "Connection failed")
			center("Connection failed", "Failed")
			state.errorLine = flattenLine(conn.Err)
		}
		state.retry = in.CanRetry
	case conn.State == busmsg.ConnectionStateConnecting, conn.State == busmsg.ConnectionStateReconnecting:
		state.disconnect = true
		// A Reconnecting status without a failure is about another target, which
		// gets its first attempt.
		if in.FailedBefore {
			show(resources.UIIconNodeReconnecting, widgets.WindowColorWarn, "Reconnecting")
			center("Reconnecting…", "Retrying…")
			reason := conn.Err
			if reason == "" {
				reason = in.LastError
			}
			state.errorLine, state.fullError = flattenLine(reason), strings.TrimSpace(reason)
			state.retry = conn.OfferRetry && in.CanRetry
		} else {
			show(resources.UIIconNodeConnecting, widgets.WindowColorAccent, "Connecting")
			center("Connecting…", "Connecting…")
		}
	case conn.State == busmsg.ConnectionStateConnected:
		state.connected, state.disconnect = true, true
		if in.Download.ChannelsReady {
			show(resources.UIIconConnected, widgets.WindowColorGood, "Connected")
		} else {
			show(resources.UIIconConnecting, widgets.WindowColorWarn, "Connected")
			state.syncing = true
			state.setStage(in.Download)
		}
		state.setLocalNode(in.LocalNode)
		state.setProxy(in.Proxy)
	case conn.State == busmsg.ConnectionStateDisconnected:
		offline()
	}

	return state
}

func (s *windowHeaderState) setStage(download busmsg.DownloadStatus) {
	switch download.Stage {
	case busmsg.DownloadStageRetry:
		s.stage, s.shortStage = "Syncing · Retrying soon…", "Retrying soon…"
		s.shortestStage = "Retrying…"
	case busmsg.DownloadStageNodes:
		received, total := download.NodesReceived, download.NodesTotal
		count := fmt.Sprintf("%d", received)
		s.bar = progressBarAnimated
		if received > 0 && received <= total {
			count = fmt.Sprintf("%d / %d", received, total)
			s.bar, s.value = progressBarValue, float64(received)/float64(total)
		}
		s.stage, s.shortStage = "Syncing · "+count+" nodes", "Syncing · "+count
		s.shortestStage = count
		s.counts = true
	default:
		s.stage, s.shortStage = "Syncing · Loading settings…", "Syncing · Settings…"
		s.shortestStage = "Syncing…"
		s.bar = progressBarAnimated
	}
}

// setProxy shows the cloud for a proxy which the node uses.
func (s *windowHeaderState) setProxy(status busmsg.MQTTProxyStatus) {
	switch status.State {
	case busmsg.MQTTProxyConnecting:
		s.cloud = resources.UIIconMQTTProxyConnecting
	case busmsg.MQTTProxyConnected:
		s.cloud = resources.UIIconMQTTProxyConnected
		if status.Refused > 0 || status.Skipped > 0 {
			s.cloud = resources.UIIconMQTTProxyLimited
		}
	case busmsg.MQTTProxyRetrying:
		s.cloud = resources.UIIconMQTTProxyRetrying
	case busmsg.MQTTProxyFailed:
		s.cloud = resources.UIIconMQTTProxyFailed
	default:
		return
	}
	s.proxy = status
}

// headerTransportName is the transport as the header has it.
func headerTransportName(name string) string {
	switch config.TransportType(strings.ToLower(strings.TrimSpace(name))) {
	case config.TransportIP:
		return "IP"
	case config.TransportSerial:
		return "Serial"
	case config.TransportBluetooth:
		return "BLE"
	default:
		return flattenLine(name)
	}
}

func (s *windowHeaderState) setLocalNode(snapshot meshapp.LocalNodeSnapshot) {
	id := strings.TrimSpace(snapshot.ID)
	if id == "" {
		return
	}
	s.nodeID, s.nodeName, s.canOpen = id, id, snapshot.Present
	if name := flattenLine(domain.NodeDisplayName(snapshot.Node)); name != "" {
		s.nodeName = name
	}
}

func (s windowHeaderState) windowTitle() string {
	title := "MeshGo " + meshapp.BuildVersion()
	label := s.text
	if s.nodeName != "" {
		label = s.nodeName
	}
	if label == "" {
		return title
	}

	return title + " — " + label
}

// unreadText is the count beside the bell, at most "9+".
func (s windowHeaderState) unreadText() string {
	switch {
	case s.unread == 0:
		return ""
	case s.unread > headerUnreadMax:
		return fmt.Sprintf("%d+", headerUnreadMax)
	default:
		return strconv.Itoa(s.unread)
	}
}

// noticesText says what is behind the bell.
func (s windowHeaderState) noticesText() string {
	text := "1 notice from the node"
	if s.notices != 1 {
		text = fmt.Sprintf("%d notices from the node", s.notices)
	}
	if unread := s.unreadText(); unread != "" {
		text += ", " + unread + " unread"
	}

	return text
}

// fullText is everything the header knows, untruncated, one fact per line.
func (s windowHeaderState) fullText() string {
	var lines []string
	add := func(label, value string) {
		if value != "" {
			lines = append(lines, label+value)
		}
	}
	add("", s.text)
	// Elsewhere the center text says what the name of the state does.
	if s.syncing {
		add("", s.stage)
	}
	add("Transport: ", s.transportName)
	add("Target: ", s.target)
	add("Error: ", s.fullError)
	node := s.nodeName
	if s.nodeID != node {
		node += " (" + s.nodeID + ")"
	}
	add("Local node: ", node)

	return strings.Join(lines, "\n")
}

// flattenLine makes a text fit a single row.
func flattenLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// connectionFailures remembers whether an attempt has failed since a connection
// last worked, and why.
type connectionFailures struct {
	conn      busmsg.ConnectionStatus
	failed    bool
	lastError string
}

// update takes a new status and tells whether the current attempt follows a
// failure, and the error of the last one which told it.
func (f *connectionFailures) update(status busmsg.ConnectionStatus) (failedBefore bool, lastError string) {
	// Another target has not failed yet. Its first status can be a Reconnecting
	// one, which reports how the connection to the old target was closed.
	sameTarget := f.conn.State == "" ||
		(status.TransportName == f.conn.TransportName && status.Target == f.conn.Target)
	switch status.State {
	case busmsg.ConnectionStateReconnecting:
		f.failed = sameTarget
	case busmsg.ConnectionStateConnecting:
		// Only a failure brings an offer to retry.
		f.failed = (f.failed && sameTarget) || status.OfferRetry
	case busmsg.ConnectionStateConnected, busmsg.ConnectionStateDisconnected:
		f.failed = false
	}
	switch {
	case !f.failed, status.Err == "" && f.conn.OfferRetry:
		// An offer to retry stays until an attempt gets through, and then its
		// advice is of no use anymore.
		f.lastError = ""
	case status.Err != "":
		f.lastError = status.Err
	}
	f.conn = status

	return f.failed, f.lastError
}
