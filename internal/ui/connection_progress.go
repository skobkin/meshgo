package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	progressBarWidth  float32 = 160
	progressBarHeight float32 = 6
)

type progressBarKind int

const (
	progressBarNone progressBarKind = iota
	progressBarAnimated
	progressBarValue
)

// connectionProgress is what the progress strip shows.
type connectionProgress struct {
	visible bool
	text    string
	bar     progressBarKind
	value   float64 // from 0 to 1, for progressBarValue
}

// describeConnectionProgress tells what the app is waiting for. failedBefore
// means that an attempt has failed or a connection has dropped, and nothing has
// worked since. Attempts can then go on for hours, so they are not animated: that
// would repaint the window all this time.
func describeConnectionProgress(
	conn busmsg.ConnectionStatus,
	download busmsg.DownloadStatus,
	failedBefore bool,
) connectionProgress {
	if nothingConfigured(conn) {
		return connectionProgress{}
	}
	switch conn.State {
	case busmsg.ConnectionStateConnecting:
		progress := connectionProgress{visible: true, text: attemptText("Connecting", conn)}
		if !failedBefore {
			progress.bar = progressBarAnimated
		}

		return progress
	case busmsg.ConnectionStateReconnecting:
		return connectionProgress{visible: true, text: attemptText("Reconnecting", conn)}
	case busmsg.ConnectionStateConnected:
		if !download.ChannelsReady {
			return describeDownloadProgress(download)
		}
	}

	return connectionProgress{}
}

func attemptText(verb string, conn busmsg.ConnectionStatus) string {
	// The strip has one row only.
	err := strings.Join(strings.Fields(conn.Err), " ")
	text := verb + " to " + strings.TrimSpace(conn.Target)
	if err != "" {
		return text + ": " + err
	}

	return text + "…"
}

func describeDownloadProgress(download busmsg.DownloadStatus) connectionProgress {
	switch download.Stage {
	case busmsg.DownloadStageRetry:
		return connectionProgress{visible: true, text: "Channels are not loaded yet, trying again soon…"}
	case busmsg.DownloadStageNodes:
		received, total := download.NodesReceived, download.NodesTotal
		if received <= 0 || received > total {
			return connectionProgress{
				visible: true,
				text:    fmt.Sprintf("Loading nodes: %d", received),
				bar:     progressBarAnimated,
			}
		}

		return connectionProgress{
			visible: true,
			text:    fmt.Sprintf("Loading nodes: %d of %d", received, total),
			bar:     progressBarValue,
			value:   float64(received) / float64(total),
		}
	default:
		return connectionProgress{visible: true, text: "Loading settings…", bar: progressBarAnimated}
	}
}

// currentDownloadStatus returns the radio service's download status. Without a
// radio service there is nothing to wait for.
func currentDownloadStatus(dep RuntimeDependencies) busmsg.DownloadStatus {
	if dep.Data.CurrentDownloadStatus == nil {
		return busmsg.DownloadStatus{ChannelsReady: true}
	}

	return dep.Data.CurrentDownloadStatus()
}

// connectionProgressStrip is the thin row below the tabs which shows the
// connectionProgress. Use it only on the UI thread.
type connectionProgressStrip struct {
	object   *fyne.Container
	label    *widget.Label
	barSlot  *fyne.Container
	bars     *fyne.Container
	progress *widget.ProgressBar
	// activity only exists while it is animated. A kept one could start again
	// while hidden, for example when a theme change refreshes it.
	activity *widget.ProgressBarInfinite

	// onVisibilityChange has to update the layout around the strip, because Fyne
	// doesn't do that when an object is shown or hidden.
	onVisibilityChange func()

	conn         busmsg.ConnectionStatus
	download     busmsg.DownloadStatus
	failedBefore bool
}

func newConnectionProgressStrip() *connectionProgressStrip {
	label := widget.NewLabel("")
	label.SizeName = theme.SizeNameCaptionText
	label.Truncation = fyne.TextTruncateEllipsis

	progress := widget.NewProgressBar()
	// The count is in the text, and the bar is too low for a percentage.
	progress.TextFormatter = func() string { return "" }
	progress.Hide()

	bars := container.NewStack(progress)
	barSlot := container.NewCenter(container.NewGridWrap(fyne.NewSize(progressBarWidth, progressBarHeight), bars))
	barSlot.Hide()

	object := container.NewBorder(
		widget.NewSeparator(), nil, nil, nil,
		container.NewBorder(nil, nil, nil, barSlot, label),
	)
	object.Hide()

	return &connectionProgressStrip{
		object:   object,
		label:    label,
		barSlot:  barSlot,
		bars:     bars,
		progress: progress,
		download: busmsg.DownloadStatus{ChannelsReady: true},
	}
}

// SetConnection shows a new connection status.
func (s *connectionProgressStrip) SetConnection(status busmsg.ConnectionStatus) {
	// Another target has not failed yet. Its first status can be a Reconnecting
	// one, which reports how the connection to the old target was closed.
	sameTarget := s.conn.State == "" ||
		(status.TransportName == s.conn.TransportName && status.Target == s.conn.Target)
	switch status.State {
	case busmsg.ConnectionStateReconnecting:
		s.failedBefore = sameTarget
	case busmsg.ConnectionStateConnecting:
		s.failedBefore = s.failedBefore && sameTarget
	case busmsg.ConnectionStateConnected, busmsg.ConnectionStateDisconnected:
		s.failedBefore = false
	}
	s.conn = status
	s.render()
}

// SetDownload shows a new download status.
func (s *connectionProgressStrip) SetDownload(status busmsg.DownloadStatus) {
	s.download = status
	s.render()
}

func (s *connectionProgressStrip) render() {
	progress := describeConnectionProgress(s.conn, s.download, s.failedBefore)
	s.label.SetText(progress.text)
	s.showBar(progress.bar, progress.value)

	if progress.visible == s.object.Visible() {
		return
	}
	setVisible(progress.visible, s.object)
	if s.onVisibilityChange != nil {
		s.onVisibilityChange()
	}
}

func (s *connectionProgressStrip) showBar(kind progressBarKind, value float64) {
	if kind != progressBarAnimated {
		s.stopActivity()
	}
	if kind == progressBarValue {
		s.progress.SetValue(value)
	}
	setVisible(kind == progressBarValue, s.progress)
	if kind == progressBarAnimated && s.activity == nil {
		s.activity = widget.NewProgressBarInfinite()
		s.bars.Add(s.activity)
	}

	setVisible(kind != progressBarNone, s.barSlot)
	// Gives the text the room of a hidden bar.
	s.object.Refresh()
}

func (s *connectionProgressStrip) stopActivity() {
	if s.activity == nil {
		return
	}
	// Hide alone leaves the animation running, and Stop does nothing after Hide.
	s.activity.Stop()
	s.activity.Hide()
	s.bars.Remove(s.activity)
	s.activity = nil
}
