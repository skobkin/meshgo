package ui

import (
	"fmt"
	"image/color"
	"slices"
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
	// chatMessageDetailsScrollStep is what an arrow key scrolls.
	chatMessageDetailsScrollStep float32 = 48
)

type chatMessageDetailsRow struct {
	label, value string
	// emoji is that of a reaction, shown after the label.
	emoji string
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
		if data.Signed {
			add("Signed", "Verified with the sender's key")
		}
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
	// The chips tell this by pointer only.
	for _, reaction := range data.Reactions {
		rows = append(rows, chatMessageDetailsRow{
			label: "Reaction", emoji: reaction.Emoji,
			value: chatMessageDetailsReaction(reaction, domain.IsDMKey(msg.ChatKey)),
		})
	}

	return rows
}

// chatMessageDetailsReaction names those who reacted and tells what became of
// our attempt, in lines.
func chatMessageDetailsReaction(reaction chatReaction, direct bool) string {
	var lines []string
	if len(reaction.Voters) > 0 {
		names := make([]string, len(reaction.Voters))
		for i, voter := range reaction.Voters {
			names[i] = compactWhitespace(voter.Name)
		}
		lines = append(lines, strings.Join(names, ", "))
	}
	if reaction.Own {
		lines = append(lines, chatReactionOwnText)
	}
	switch reaction.Attempt.Status {
	case domain.MessageStatusFailed:
		lines = append(lines, chatReactionFailedText)
		if words := chatMessageFailureReason(reaction.Attempt.Reason, direct); words != "" {
			lines = append(lines, words)
		}
		if chatMessageTooltipUncertain(reaction.Attempt.Reason) {
			lines = append(lines, chatMessageTooltipUncertainText)
		}
	case domain.MessageStatusPending:
		lines = append(lines, chatReactionPendingText)
		lines = append(lines, strings.Split(messageStatusPendingTooltipText, "\n")...)
	}

	return strings.Join(lines, "\n")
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
		label := row.label
		if row.emoji != "" {
			label += " " + row.emoji
		}
		lines = append(lines, strings.ReplaceAll(label+": "+row.value, "\n", "\n  "))
	}

	return strings.Join(lines, "\n")
}

// chatMessageDetailsOpen shows the packet details next to a message. takeFocus
// is as for the reaction picker. update shows what has become of the message.
func chatMessageDetailsOpen(
	fyneCanvas fyne.Canvas, at chatAnchor, takeFocus bool, data chatMessageData, closed func(),
) (closeDetails func(), update func(chatMessageData)) {
	rows := chatMessageDetailsRows(data)
	update = func(chatMessageData) {}

	closeDetails = openChatPopup(fyneCanvas, at, takeFocus, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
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
			copied := look
			copied.Text = "Copied"
			copyButton.SetLook(copied)
		})
		// The keys go to the focused button, so each passes Escape on.
		closeButton.onEscape, copyButton.onEscape = controls.Close, controls.Close
		// Many reactions make the details scroll, also without a pointer.
		scroll := func(event *fyne.KeyEvent) {
			switch event.Name {
			case fyne.KeyUp:
				controls.ScrollBy(-chatMessageDetailsScrollStep)
			case fyne.KeyDown:
				controls.ScrollBy(chatMessageDetailsScrollStep)
			}
		}
		closeButton.onKey, copyButton.onKey = scroll, scroll
		// Opened by pointer, nothing is focused, so that no button is outlined.
		controls.SetKeys(scroll)

		title := newThemedText(chatMessageDetailsTitle, widgets.WindowColorText)
		title.Style.Bold = true
		form := container.New(layout.NewFormLayout())
		fillChatMessageDetails(form, rows)
		content := container.NewVBox(
			container.NewBorder(nil, nil, title, closeButton),
			newChatMessageDetailsLine(),
			form,
			container.NewHBox(layout.NewSpacer(), copyButton),
		)
		// The buttons stay, and with them the focus and the scroll position.
		update = func(data chatMessageData) {
			next := chatMessageDetailsRows(data)
			if slices.Equal(next, rows) {
				return
			}
			rows = next
			fillChatMessageDetails(form, rows)
			copyButton.SetLook(look)
			controls.Resize()
		}

		return content, copyButton
	}, closed)

	return closeDetails, update
}

// fillChatMessageDetails puts the rows into the form, instead of those it has.
func fillChatMessageDetails(form *fyne.Container, rows []chatMessageDetailsRow) {
	form.RemoveAll()
	width := theme.Size(theme.SizeNameText)
	for _, row := range rows {
		label := container.NewHBox(newThemedText(row.label, widgets.WindowColorMuted))
		value := row.value
		if row.emoji != "" {
			if picture := chatEmojiResource(row.emoji); picture != nil {
				label.Add(newChatMessageDetailsEmoji(picture, width))
			} else {
				// A peer chooses it, and it may be long, so it is wrapped with
				// the value.
				value = compactWhitespace(row.emoji) + "\n" + value
			}
		}
		values := container.NewVBox()
		for _, line := range wrapChatText(value, chatMessageDetailsValueWidth*width/chatMessageGeometryBaseText, width, fyne.TextStyle{}) {
			values.Add(newThemedText(line.Text, widgets.WindowColorText))
		}
		label.Add(horizontalSpacer(16))
		form.Add(container.NewBorder(label, nil, nil, nil))
		form.Add(values)
	}
}

// newChatMessageDetailsEmoji draws the picture of an emoji as the chips do.
func newChatMessageDetailsEmoji(picture fyne.Resource, size float32) fyne.CanvasObject {
	image := canvas.NewImageFromResource(picture)
	image.FillMode = canvas.ImageFillContain
	image.SetMinSize(fyne.NewSquareSize(size))

	return image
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
