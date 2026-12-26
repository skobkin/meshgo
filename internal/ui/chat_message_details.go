//nolint:unused // The timeline and the tab of the later stages use these.
package ui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatMessageDetailsTitle = "Packet details"
	// chatMessageDetailsValueWidth is where long values wrap.
	chatMessageDetailsValueWidth float32 = 220
	chatMessageDetailsPadding    float32 = 16
)

type chatMessageDetailsRow struct {
	label, value string
}

// chatMessageDetailsRows has what is recorded about a packet, and nothing else.
func chatMessageDetailsRows(data chatMessageData) []chatMessageDetailsRow {
	var rows []chatMessageDetailsRow
	add := func(label, value string) {
		if value != "" {
			rows = append(rows, chatMessageDetailsRow{label: label, value: value})
		}
	}
	msg := data.Message
	// Without an ID the name of an outgoing message is not recorded either.
	if data.SenderID != "" {
		sender := data.SenderID
		if name := compactWhitespace(data.SenderName); name != "" && name != sender {
			sender = name + " · " + sender
		}
		add("Sender", sender)
	}
	if !msg.At.IsZero() {
		label := "Received"
		if data.outgoing() {
			label = "Sent"
		}
		add(label, msg.At.Local().Format("2 Jan 2006 · 15:04"))
	}
	add("Packet ID", strings.TrimSpace(msg.DeviceMessageID))
	add("Reply to", strings.TrimSpace(msg.ReplyToDeviceMessageID))
	add("Transport", chatMessageTooltipRoute(data))
	// For an own packet which the device reports back, hops, relay and
	// measurements would look like the way it was delivered.
	if !data.outgoing() {
		chatMessageDetailsRoute(data, add)
	}
	if data.outgoing() {
		add("Delivery", chatMessageDetailsDelivery(msg))
		if msg.Status == domain.MessageStatusFailed {
			reason := compactWhitespace(msg.StatusReason)
			if words, ok := chatMessageMissingAck(reason, domain.IsDMKey(msg.ChatKey)); ok {
				reason = words
			}
			add("Reason", reason)
			if chatMessageTooltipUncertain(msg.StatusReason) {
				add("Note", chatMessageTooltipUncertainText)
			}
		}
	}

	return rows
}

// chatMessageDetailsRoute adds the way an incoming packet came.
func chatMessageDetailsRoute(data chatMessageData, add func(label, value string)) {
	if data.HopsKnown {
		add("Hops", strconv.Itoa(data.Hops))
	}
	if data.Relay != "" {
		relay := fmt.Sprintf("0x%02x", data.RelayByte)
		if data.RelayResolved {
			add("Last relay", data.Relay+" · "+relay)
		} else {
			add("Last relay", relay+" · Unresolved")
		}
	}
	var signal []string
	if data.RSSI != nil {
		signal = append(signal, fmt.Sprintf("%d dBm", *data.RSSI))
	}
	if data.SNR != nil {
		signal = append(signal, fmt.Sprintf("%.2f dB", *data.SNR))
	}
	label := "Last link"
	if data.Direct {
		label = "Direct signal"
	}
	add(label, strings.Join(signal, " · "))
}

// chatMessageDetailsDelivery is the delivery state in the words of the status
// tooltip. It is empty for an unknown state.
func chatMessageDetailsDelivery(msg domain.ChatMessage) string {
	dm := domain.IsDMKey(msg.ChatKey)
	switch msg.Status {
	case domain.MessageStatusPending:
		return "Waiting for mesh confirmation"
	case domain.MessageStatusSent:
		if dm {
			return "Relayed in mesh; waiting target ack"
		}

		return "Heard by at least one neighbor node"
	case domain.MessageStatusAcked:
		if dm {
			return "Delivered to target node"
		}

		return "Mesh ack received"
	case domain.MessageStatusFailed:
		return "Failed"
	default:
		return ""
	}
}

// chatMessageDetailsText is the copy of the details.
func chatMessageDetailsText(rows []chatMessageDetailsRow) string {
	lines := []string{chatMessageDetailsTitle}
	for _, row := range rows {
		lines = append(lines, row.label+": "+row.value)
	}

	return strings.Join(lines, "\n")
}

// chatMessageDetailsOpen shows the packet details next to a message. It is a
// chatDetailsOpener.
func chatMessageDetailsOpen(
	fyneCanvas fyne.Canvas, at chatAnchor, takeFocus bool, data chatMessageData, closed func(),
) (closeDetails func()) {
	rows := chatMessageDetailsRows(data)

	return openChatPopup(fyneCanvas, at, takeFocus, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		controls.SetPadding(chatMessageDetailsPadding)
		closeButton := newChatButton("Close", chatButtonLook{Glyph: resources.GlyphClose}, func(fyne.Focusable) { controls.Close() })
		closeButton.SetTooltips(controls.Tooltips)

		look := chatButtonLook{
			Glyph: resources.GlyphCopy, Text: "Copy details",
			Fill: widgets.ChatColorDialogButton, Border: widgets.ChatColorDialogOutline,
		}
		var copyButton *chatButton
		copyButton = newChatButton("Copy details", look, func(fyne.Focusable) {
			fyne.CurrentApp().Clipboard().SetContent(chatMessageDetailsText(rows))
			look.Text = "Copied"
			copyButton.SetLook(look)
		})
		// The keys go to the focused button, so each passes Escape on.
		closeButton.onEscape, copyButton.onEscape = controls.Close, controls.Close

		title := newThemedText(chatMessageDetailsTitle, widgets.WindowColorText)
		title.Style.Bold = true
		form := container.New(layout.NewFormLayout())
		width := theme.Size(theme.SizeNameText)
		for _, row := range rows {
			label := newThemedText(row.label, widgets.WindowColorMuted)
			values := container.NewVBox()
			for _, line := range wrapChatText(row.value, chatMessageDetailsValueWidth*width/chatMessageGeometryBaseText, width, fyne.TextStyle{}) {
				values.Add(newThemedText(line.Text, widgets.WindowColorText))
			}
			form.Add(container.NewBorder(container.NewHBox(label, horizontalSpacer(16)), nil, nil, nil))
			form.Add(values)
		}
		content := container.NewVBox(
			container.NewBorder(nil, nil, title, closeButton),
			newChatMessageDetailsLine(),
			form,
			container.NewHBox(layout.NewSpacer(), copyButton),
		)

		return content, copyButton
	}, closed)
}

// chatMessageDetailsLine separates the title. Fyne's separator is nearly black.
type chatMessageDetailsLine struct {
	widget.BaseWidget
}

func newChatMessageDetailsLine() *chatMessageDetailsLine {
	l := &chatMessageDetailsLine{}
	l.ExtendBaseWidget(l)

	return l
}

func (l *chatMessageDetailsLine) CreateRenderer() fyne.WidgetRenderer {
	r := &chatMessageDetailsLineRenderer{line: l, drawn: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type chatMessageDetailsLineRenderer struct {
	line  *chatMessageDetailsLine
	drawn *canvas.Rectangle
}

func (r *chatMessageDetailsLineRenderer) Destroy() {}

func (r *chatMessageDetailsLineRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.drawn}
}

func (r *chatMessageDetailsLineRenderer) MinSize() fyne.Size { return fyne.NewSize(0, 1) }

func (r *chatMessageDetailsLineRenderer) Layout(size fyne.Size) { r.drawn.Resize(size) }

func (r *chatMessageDetailsLineRenderer) Refresh() {
	r.drawn.FillColor = nodeThemeColor(r.line.Theme(), widgets.ChatColorDialogLine)
	r.drawn.Refresh()
}
