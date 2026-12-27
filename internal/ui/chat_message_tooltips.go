package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// chatMessageTooltipWidth is where long texts in a tooltip wrap.
const chatMessageTooltipWidth float32 = 320

const chatMessageTooltipUncertainText = "Delivery is uncertain."

// The packet details tell of reactions in the same words.
const (
	chatReactionFailedText  = "Your reaction failed"
	chatReactionPendingText = "Your reaction is pending"
	chatReactionOwnText     = "Including you"
)

// chatMessageTooltipInsetX and Y are added to the bubble's own padding, which
// is enough for a label but not for these texts.
const (
	chatMessageTooltipInsetX float32 = 8
	chatMessageTooltipInsetY float32 = 4
)

type chatMessageTooltipPart struct {
	text  string
	color fyne.ThemeColorName
	// picture, if set, is drawn instead of the text.
	picture fyne.Resource
}

type chatMessageTooltipLine struct {
	parts []chatMessageTooltipPart
	bold  bool
}

func chatMessageTooltipPlain(text string) chatMessageTooltipLine {
	return chatMessageTooltipColored(text, widgets.WindowColorText, false)
}

func chatMessageTooltipColored(text string, colorName fyne.ThemeColorName, bold bool) chatMessageTooltipLine {
	return chatMessageTooltipLine{parts: []chatMessageTooltipPart{{text: text, color: colorName}}, bold: bold}
}

// chatMessageTooltipWrapped breaks a long text into lines of the tooltip.
func chatMessageTooltipWrapped(text string) []chatMessageTooltipLine {
	var lines []chatMessageTooltipLine
	for _, line := range wrapChatText(text, chatMessageTooltipWidth, theme.Size(theme.SizeNameText), fyne.TextStyle{}) {
		lines = append(lines, chatMessageTooltipPlain(line.Text))
	}

	return lines
}

func chatMessageTooltipContent(lines []chatMessageTooltipLine) fyne.CanvasObject {
	rows := make([]fyne.CanvasObject, 0, len(lines))
	for _, line := range lines {
		parts := make([]fyne.CanvasObject, 0, len(line.parts))
		for i, part := range line.parts {
			// A label keeps off the value before it.
			if i > 0 && part.color == widgets.WindowColorMuted {
				parts = append(parts, horizontalSpacer(8))
			}
			if part.picture != nil {
				image := canvas.NewImageFromResource(part.picture)
				image.FillMode = canvas.ImageFillContain
				image.SetMinSize(fyne.NewSquareSize(chatMessageRowEmojiSize * theme.Size(theme.SizeNameText) / chatMessageGeometryBaseText))
				parts = append(parts, image)

				continue
			}
			text := newThemedText(part.text, part.color)
			text.Style.Bold = line.bold
			parts = append(parts, text)
		}
		rows = append(rows, container.NewHBox(parts...))
	}

	return container.New(layout.NewCustomPaddedLayout(
		chatMessageTooltipInsetY, chatMessageTooltipInsetY, chatMessageTooltipInsetX, chatMessageTooltipInsetX,
	), container.NewVBox(rows...))
}

func chatMessageTooltipSender(data chatMessageData) []chatMessageTooltipLine {
	var lines []chatMessageTooltipLine
	if name := compactWhitespace(data.SenderName); name != "" && name != data.SenderID {
		lines = append(lines, chatMessageTooltipColored(name, widgets.WindowColorText, true))
	}
	if data.SenderID != "" {
		lines = append(lines, chatMessageTooltipColored(data.SenderID, widgets.WindowColorMuted, false))
	}

	return lines
}

func chatMessageTooltipQuote(data chatMessageData) []chatMessageTooltipLine {
	quote := data.Quote
	if quote == nil || !quote.Available {
		return []chatMessageTooltipLine{chatMessageTooltipColored("Original message unavailable", widgets.WindowColorMuted, false)}
	}
	var lines []chatMessageTooltipLine
	if sender := compactWhitespace(quote.Sender); sender != "" {
		lines = append(lines, chatMessageTooltipColored(sender, widgets.WindowColorText, true))
	}

	return append(lines, chatMessageTooltipWrapped(strings.ReplaceAll(quote.Text, "\t", "    "))...)
}

// chatMessageTooltipRoute is the transport of an incoming message as the
// tooltip and the details name it; empty if none is recorded.
func chatMessageTooltipRoute(data chatMessageData) string {
	switch data.Transport {
	case chatTransportRadio:
		return "Radio"
	case chatTransportMQTT:
		return "MQTT"
	case chatTransportOther:
		return data.TransportName
	default:
		return ""
	}
}

func chatMessageTooltipIndicator(data chatMessageData) []chatMessageTooltipLine {
	var head []string
	if route := chatMessageTooltipRoute(data); route != "" {
		head = append(head, "via "+route)
	}
	if data.Direct {
		head = append(head, "Direct", "0 hops")
	}
	var lines []chatMessageTooltipLine
	if len(head) > 0 {
		lines = append(lines, chatMessageTooltipColored(strings.Join(head, " · "), widgets.WindowColorText, true))
	}
	if data.HopsKnown && !data.Direct {
		lines = append(lines, chatMessageTooltipPlain(fmt.Sprintf("Hops: %d", data.Hops)))
	}
	if data.Relay != "" {
		lines = append(lines, chatMessageTooltipPlain(fmt.Sprintf("Received from: %s (last relay node)", data.Relay)))
	}
	if data.Transport == chatTransportMQTT {
		lines = append(lines, chatMessageTooltipPlain("MQTT involved"))
	}
	if data.Signed {
		lines = append(lines, chatMessageTooltipPlain("Signed: verified with the sender's key"))
	}

	// Measurements of a relayed packet are those of its last link only.
	var values []chatMessageTooltipPart
	add := func(label, value string, colorName fyne.ThemeColorName) {
		values = append(values,
			chatMessageTooltipPart{text: label, color: widgets.WindowColorMuted},
			chatMessageTooltipPart{text: value, color: nodeSignalColorName(colorName)})
	}
	if data.RSSI != nil {
		add("RSSI", fmt.Sprintf("%d dBm", *data.RSSI), signalThemeColorForRSSI(*data.RSSI))
	}
	if data.SNR != nil {
		add("SNR", fmt.Sprintf("%.2f dB", *data.SNR), signalThemeColorForSNR(*data.SNR))
	}
	if len(values) > 0 {
		if !data.Direct {
			values = slices.Insert(values, 0, chatMessageTooltipPart{text: "Last link", color: widgets.WindowColorText})
		}
		lines = append(lines, chatMessageTooltipLine{parts: values})
	}

	return lines
}

// chatMessageTooltipUncertain reports a failure which may still have been
// delivered: no acknowledgment came, or nothing tells what happened.
func chatMessageTooltipUncertain(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "", "TIMEOUT", "MAX_RETRANSMIT", "NO_RESPONSE":
		return true
	default:
		return false
	}
}

// chatMessageMissingAck puts the codes of a missing acknowledgment into words.
// direct tells that a target node was to answer.
func chatMessageMissingAck(reason string, direct bool) (string, bool) {
	code := strings.TrimSpace(reason)
	if code != "TIMEOUT" && code != "MAX_RETRANSMIT" {
		return "", false
	}
	from := ""
	if direct {
		from = " from the target node"
	}

	return "No acknowledgment" + from + " (" + code + ").", true
}

// chatMessageFailureReason is the reason of a failure as a sentence, empty if
// none is recorded.
func chatMessageFailureReason(reason string, direct bool) string {
	if words, ok := chatMessageMissingAck(reason, direct); ok {
		return words
	}
	if reason := compactWhitespace(reason); reason != "" {
		return "Reason: " + strings.TrimSuffix(reason, ".") + "."
	}

	return ""
}

// chatMessageTooltipFailure is the reason of a failure and what it leaves open.
func chatMessageTooltipFailure(reason string, direct bool) []chatMessageTooltipLine {
	var lines []chatMessageTooltipLine
	if words := chatMessageFailureReason(reason, direct); words != "" {
		lines = chatMessageTooltipWrapped(words)
	}
	if chatMessageTooltipUncertain(reason) {
		lines = append(lines, chatMessageTooltipColored(chatMessageTooltipUncertainText, widgets.WindowColorMuted, false))
	}

	return lines
}

func chatMessageTooltipStatus(data chatMessageData) []chatMessageTooltipLine {
	msg := data.Message
	failed := msg.Status == domain.MessageStatusFailed
	reason := msg.StatusReason
	text := messageStatusTooltipText(msg)
	if text == "" {
		return nil
	}
	var lines []chatMessageTooltipLine
	for i, line := range strings.Split(text, "\n") {
		if failed && i > 0 {
			lines = append(lines, chatMessageTooltipColored(line, widgets.WindowColorBad, true))

			continue
		}
		lines = append(lines, chatMessageTooltipPlain(line))
	}
	if failed {
		lines = append(lines, chatMessageTooltipFailure(reason, domain.IsDMKey(msg.ChatKey))...)
	}

	return lines
}

func chatMessageTooltipTime(data chatMessageData) []chatMessageTooltipLine {
	return []chatMessageTooltipLine{chatMessageTooltipPlain(data.Message.At.Local().Format("2 January 2006, 15:04:05"))}
}

// chatMessageTooltipChip names the voters of a chip, or tells what became of our
// attempt.
func chatMessageTooltipChip(data chatMessageData, emoji string, attempt bool) []chatMessageTooltipLine {
	index := slices.IndexFunc(data.Reactions, func(r chatReaction) bool { return r.Emoji == emoji })
	if index < 0 {
		return nil
	}
	reaction := data.Reactions[index]
	if attempt {
		if reaction.Attempt.Status == domain.MessageStatusFailed {
			return append([]chatMessageTooltipLine{chatMessageTooltipColored(chatReactionFailedText, widgets.WindowColorBad, true)},
				chatMessageTooltipFailure(reaction.Attempt.Reason, domain.IsDMKey(data.Message.ChatKey))...)
		}

		lines := []chatMessageTooltipLine{chatMessageTooltipColored(chatReactionPendingText, widgets.WindowColorText, true)}
		for line := range strings.SplitSeq(messageStatusPendingTooltipText, "\n") {
			lines = append(lines, chatMessageTooltipPlain(line))
		}

		return lines
	}
	count := strconv.Itoa(len(reaction.Voters))
	var lines []chatMessageTooltipLine
	if picture := chatEmojiResource(emoji); picture != nil {
		lines = []chatMessageTooltipLine{{bold: true, parts: []chatMessageTooltipPart{
			{text: emoji, picture: picture},
			{text: count, color: widgets.WindowColorText},
		}}}
	} else {
		// The chip may show the reaction shortened; here it is whole.
		lines = chatMessageTooltipWrapped(emoji + " " + count)
		for i := range lines {
			lines[i].bold = true
		}
	}
	for _, voter := range reaction.Voters {
		lines = append(lines, chatMessageTooltipPlain(compactWhitespace(voter.Name)))
	}
	if reaction.Own {
		lines = append(lines, chatMessageTooltipColored(chatReactionOwnText, widgets.WindowColorMuted, false))
	}

	return lines
}

const (
	messageStatusPendingTooltipText = `Sent from PC to device.
Waiting for mesh confirmation.`
	messageStatusSentChannelTooltipText = `Sent from PC to device.
Transmitted over radio.
Heard by at least one neighbor node.`
	messageStatusSentDMTooltipText = `Sent from PC to device.
Transmitted over radio.
Relayed in mesh; waiting target ack.`
	messageStatusAckedChannelTooltipText = `Sent from PC to device.
Transmitted over radio.
Mesh ack received.`
	messageStatusAckedDMTooltipText = `Sent from PC to device.
Transmitted over radio.
Delivered to target node.`
	messageStatusFailedTooltipText = `Sent from PC to device.
Transmission or delivery failed.`
)

// messageStatusTooltipText explains the delivery state of an own message. It is
// empty for others and for an unknown state.
func messageStatusTooltipText(m domain.ChatMessage) string {
	if m.Direction != domain.MessageDirectionOut {
		return ""
	}
	dm := domain.IsDMKey(m.ChatKey)
	switch m.Status {
	case domain.MessageStatusPending:
		return messageStatusPendingTooltipText
	case domain.MessageStatusSent:
		if dm {
			return messageStatusSentDMTooltipText
		}

		return messageStatusSentChannelTooltipText
	case domain.MessageStatusAcked:
		if dm {
			return messageStatusAckedDMTooltipText
		}

		return messageStatusAckedChannelTooltipText
	case domain.MessageStatusFailed:
		return messageStatusFailedTooltipText
	default:
		return ""
	}
}
