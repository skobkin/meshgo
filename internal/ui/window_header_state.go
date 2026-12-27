package ui

import (
	"fmt"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"

	meshapp "github.com/skobkin/meshgo/internal/app"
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
	// LocalNode is empty while the connected node isn't known for sure.
	LocalNode meshapp.LocalNodeSnapshot
	CanRetry  bool
	// Notices counts the node's notifications, Unread those not seen yet.
	Notices int
	Unread  int
}

// windowHeaderState is what the header shows. It is comparable.
type windowHeaderState struct {
	glyph     resources.UIIcon // empty for an unknown state
	tone      fyne.ThemeColorName
	text      string
	transport string
	target    string

	// stage is what a connection is loading, shortStage the same for a narrow
	// header. counts marks a stage with a node count, whose width changes.
	stage      string
	shortStage string
	counts     bool
	bar        progressBarKind
	value      float64 // from 0 to 1, for progressBarValue

	errorLine string // shown in the row
	fullError string

	// nodeName is the ID if the node has no name. nodeID is empty unless the
	// app is connected and knows the node.
	nodeID   string
	nodeName string
	canOpen  bool

	retry bool

	// notices and unread are of the bell, which is shown if there are notices.
	notices int
	unread  int
}

func describeWindowHeader(in windowHeaderInput) windowHeaderState {
	conn := in.Conn
	state := windowHeaderState{
		tone:      widgets.WindowColorMuted,
		transport: transportDisplayName(conn.TransportName),
		target:    flattenLine(conn.Target),
		fullError: strings.TrimSpace(conn.Err),
		notices:   in.Notices,
		unread:    min(in.Unread, headerUnreadMax+1),
	}
	show := func(glyph resources.UIIcon, tone fyne.ThemeColorName, text string) {
		state.glyph, state.tone, state.text = glyph, tone, text
	}

	switch {
	case conn.Paused != busmsg.ConnectionPauseNone:
		if conn.Paused == busmsg.ConnectionPauseCanceled {
			show(resources.UIIconPaused, widgets.WindowColorMuted, "Paused")
		} else {
			show(resources.UIIconDisconnected, widgets.WindowColorBad, "Connection failed")
		}
		state.retry = in.CanRetry
	case nothingConfigured(conn):
		show(resources.UIIconNotConfigured, widgets.WindowColorMuted, "Not configured")
	case conn.State == busmsg.ConnectionStateConnecting:
		show(resources.UIIconConnecting, widgets.WindowColorWarn, "Connecting")
		state.errorLine = flattenLine(conn.Err)
		state.retry = conn.OfferRetry && in.CanRetry
		// Attempts after a failure can go on for hours, so they are not
		// animated: that would repaint the window all this time.
		if !in.FailedBefore {
			state.bar = progressBarAnimated
		}
	case conn.State == busmsg.ConnectionStateReconnecting:
		show(resources.UIIconConnecting, widgets.WindowColorWarn, "Reconnecting")
		state.errorLine = flattenLine(conn.Err)
		state.retry = conn.OfferRetry && in.CanRetry
	case conn.State == busmsg.ConnectionStateConnected:
		if in.Download.ChannelsReady {
			show(resources.UIIconConnected, widgets.WindowColorGood, "Connected")
		} else {
			show(resources.UIIconConnecting, widgets.WindowColorWarn, "Connected")
			state.setStage(in.Download)
		}
		state.setLocalNode(in.LocalNode)
	case conn.State == busmsg.ConnectionStateDisconnected:
		show(resources.UIIconDisconnected, widgets.WindowColorBad, "Disconnected")
	}

	return state
}

func (s *windowHeaderState) setStage(download busmsg.DownloadStatus) {
	switch download.Stage {
	case busmsg.DownloadStageRetry:
		s.stage, s.shortStage = "Channels not ready · Retrying soon…", "Retrying soon…"
	case busmsg.DownloadStageNodes:
		received, total := download.NodesReceived, download.NodesTotal
		count := fmt.Sprintf("%d", received)
		s.bar = progressBarAnimated
		if received > 0 && received <= total {
			count = fmt.Sprintf("%d / %d", received, total)
			s.bar, s.value = progressBarValue, float64(received)/float64(total)
		}
		s.stage, s.shortStage = "Loading nodes · "+count, "Nodes · "+count
		s.counts = true
	default:
		s.stage, s.shortStage = "Loading settings…", "Settings…"
		s.bar = progressBarAnimated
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
	add("", s.stage)
	add("Transport: ", s.transport)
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
// last worked.
type connectionFailures struct {
	conn   busmsg.ConnectionStatus
	failed bool
}

// update takes a new status and tells whether the current attempt follows a
// failure.
func (f *connectionFailures) update(status busmsg.ConnectionStatus) (failedBefore bool) {
	// Another target has not failed yet. Its first status can be a Reconnecting
	// one, which reports how the connection to the old target was closed.
	sameTarget := f.conn.State == "" ||
		(status.TransportName == f.conn.TransportName && status.Target == f.conn.Target)
	switch status.State {
	case busmsg.ConnectionStateReconnecting:
		f.failed = sameTarget
	case busmsg.ConnectionStateConnecting:
		f.failed = f.failed && sameTarget
	case busmsg.ConnectionStateConnected, busmsg.ConnectionStateDisconnected:
		f.failed = false
	}
	f.conn = status

	return f.failed
}
