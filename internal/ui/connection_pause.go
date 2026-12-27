package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const connectAgainText = "Connect again"

// connectionPauseNotice explains why connecting has stopped and offers to go on:
// once in a dialog, and with a button for as long as the pause lasts. The button
// is also there while attempts go on but the user can help. Use it only on the UI
// thread.
type connectionPauseNotice struct {
	button  *widget.Button
	row     *fyne.Container // contains the button
	window  func() fyne.Window
	onRetry func()

	current dialog.Dialog
	shown   time.Time // the timestamp of the last shown status
}

func newConnectionPauseNotice(dep RuntimeDependencies) *connectionPauseNotice {
	n := &connectionPauseNotice{
		window:  func() fyne.Window { return currentRuntimeWindow(dep) },
		onRetry: dep.Actions.OnRetryConnection,
	}
	n.button = widget.NewButton(connectAgainText, n.retry)
	n.button.Hide()

	return n
}

// retry goes on after a pause, whichever control asked for it.
func (n *connectionPauseNotice) retry() {
	if n.onRetry != nil {
		n.onRetry()
	}
}

// withButton puts the button next to the connection status.
func (n *connectionPauseNotice) withButton(status fyne.CanvasObject) fyne.CanvasObject {
	n.row = container.NewBorder(nil, nil, nil, n.button, status)

	return n.row
}

// Update shows the notice for a new pause and removes it when connecting goes on.
// A pause caused by the user needs no explanation.
func (n *connectionPauseNotice) Update(status busmsg.ConnectionStatus) {
	offered := status.Paused != busmsg.ConnectionPauseNone || status.OfferRetry
	setVisible(offered && n.onRetry != nil, n.button)
	if n.row != nil {
		// Fyne doesn't update the layout when a child is shown or hidden.
		n.row.Refresh()
	}
	if status.Paused != busmsg.ConnectionPauseFailed {
		n.hide()

		return
	}
	window := n.window()
	if window == nil || n.onRetry == nil || status.Timestamp.Equal(n.shown) {
		return
	}
	n.hide()
	n.shown = status.Timestamp

	title := "Not connected"
	if target := strings.TrimSpace(status.Target); target != "" {
		title = fmt.Sprintf("Not connected to %s", target)
	}
	message := widget.NewLabel(sentence(status.Err))
	message.Wrapping = fyne.TextWrapWord
	n.current = dialog.NewCustomConfirm(title, connectAgainText, "Close", message, func(retry bool) {
		if retry {
			n.retry()
		}
	}, window)
	n.current.Resize(fyne.NewSize(pairingDialogWidth, 0))
	n.current.Show()
}

func (n *connectionPauseNotice) hide() {
	if n.current != nil {
		n.current.Hide()
		n.current = nil
	}
}

// sentence turns an error text into a sentence.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return ""
	}
	text = string(unicode.ToUpper(first)) + text[size:]
	if !strings.HasSuffix(text, ".") {
		text += "."
	}

	return text
}
