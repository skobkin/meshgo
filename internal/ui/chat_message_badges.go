package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func messageMetaLine(m domain.ChatMessage, meta messageMeta, hasMeta bool) string {
	chunks := messageMetaChunks(m, meta, hasMeta)
	var b strings.Builder
	for i, chunk := range chunks {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(chunk.PlainText)
	}

	return b.String()
}

func messageMetaSegments(m domain.ChatMessage, meta messageMeta, hasMeta bool) []widget.RichTextSegment {
	chunks := messageMetaChunks(m, meta, hasMeta)
	segments := make([]widget.RichTextSegment, 0, len(chunks)*2)
	for i, chunk := range chunks {
		if i > 0 {
			segments = append(segments, &widget.TextSegment{Text: " ", Style: widget.RichTextStyleInline})
		}
		segments = append(segments, chunk.Segments...)
	}

	return segments
}

func messageMetaWidgets(
	m domain.ChatMessage,
	meta messageMeta,
	hasMeta bool,
	nodeNameByID func(string) string,
	relayNodeNameByLastByte func(uint32) string,
	tooltipManager *widgets.HoverTooltipManager,
) []fyne.CanvasObject {
	chunks := messageMetaChunksWithContext(m, meta, hasMeta, nodeNameByID, relayNodeNameByLastByte)
	widgetsList := make([]fyne.CanvasObject, 0, len(chunks))
	for _, chunk := range chunks {
		if len(chunk.Tooltip) > 0 {
			widgetsList = append(widgetsList, widgets.NewTooltipRichText(chunk.Segments, chunk.Tooltip, tooltipManager))

			continue
		}
		widgetsList = append(widgetsList, widget.NewRichText(chunk.Segments...))
	}

	return widgetsList
}

var hopBadges = [...]string{
	"⓪", "①", "②", "③", "④", "⑤", "⑥", "⑦",
}

type messageMetaChunk struct {
	PlainText string
	Segments  []widget.RichTextSegment
	Tooltip   []widget.RichTextSegment
}

func newMetaChunkInline(text string) messageMetaChunk {
	return messageMetaChunk{
		PlainText: text,
		Segments:  []widget.RichTextSegment{&widget.TextSegment{Text: text, Style: widget.RichTextStyleInline}},
	}
}

func messageMetaChunks(m domain.ChatMessage, meta messageMeta, hasMeta bool) []messageMetaChunk {
	return messageMetaChunksWithContext(m, meta, hasMeta, nil, nil)
}

func messageMetaChunksWithContext(
	m domain.ChatMessage,
	meta messageMeta,
	hasMeta bool,
	nodeNameByID func(string) string,
	relayNodeNameByLastByte func(uint32) string,
) []messageMetaChunk {
	hops, hopsKnown := messageHops(meta, hasMeta)
	parts := make([]messageMetaChunk, 0, 2)
	if hopsKnown && hops > 0 {
		hopChunk := newMetaChunkInline(hopBadge(hops))
		if m.Direction == domain.MessageDirectionIn {
			hopChunk.Tooltip = hopTooltipSegments(hops, meta, hasMeta, nodeNameByID, relayNodeNameByLastByte)
		}
		parts = append(parts, hopChunk)
	}
	if isMessageFromMQTT(meta, hasMeta) {
		return parts
	}

	if m.Direction == domain.MessageDirectionIn && hopsKnown && hops == 0 {
		if quality, ok := signalQualityFromMetrics(meta.RxRSSI, meta.RxSNR); ok {
			bars := signalBarsForQuality(quality)
			parts = append(parts, messageMetaChunk{
				PlainText: bars,
				Segments: []widget.RichTextSegment{
					&widget.TextSegment{
						Text:  bars,
						Style: signalRichTextStyle(signalThemeColorForQuality(quality), true),
					},
				},
				Tooltip: signalTooltipSegments(meta),
			})
		}
	}

	return parts
}

func hopTooltipSegments(
	hops int,
	meta messageMeta,
	hasMeta bool,
	nodeNameByID func(string) string,
	relayNodeNameByLastByte func(uint32) string,
) []widget.RichTextSegment {
	if hops < 0 {
		return nil
	}

	lines := []string{fmt.Sprintf("Hops: %d", hops)}
	if relay := resolveRelayNodeDisplay(meta, hasMeta, nodeNameByID, relayNodeNameByLastByte); relay != "" {
		lines = append(lines, fmt.Sprintf("Received from: %s (last relay node)", relay))
	}
	if isMessageFromMQTT(meta, hasMeta) {
		lines = append(lines, "MQTT involved")
	}

	return []widget.RichTextSegment{
		&widget.TextSegment{Text: strings.Join(lines, "\n"), Style: widget.RichTextStyleInline},
	}
}

func signalTooltipSegments(meta messageMeta) []widget.RichTextSegment {
	segments := make([]widget.RichTextSegment, 0, 6)
	if meta.RxRSSI != nil {
		rssiText := fmt.Sprintf("%d", *meta.RxRSSI)
		segments = append(segments,
			&widget.TextSegment{Text: "RSSI: ", Style: widget.RichTextStyleInline},
			&widget.TextSegment{
				Text:  rssiText,
				Style: signalRichTextStyle(signalThemeColorForRSSI(*meta.RxRSSI), false),
			},
		)
	}
	if meta.RxSNR != nil {
		if len(segments) > 0 {
			segments = append(segments, &widget.TextSegment{Text: " ", Style: widget.RichTextStyleInline})
		}
		snrText := fmt.Sprintf("%.2f", *meta.RxSNR)
		segments = append(segments,
			&widget.TextSegment{Text: "SNR: ", Style: widget.RichTextStyleInline},
			&widget.TextSegment{
				Text:  snrText,
				Style: signalRichTextStyle(signalThemeColorForSNR(*meta.RxSNR), false),
			},
		)
	}

	return segments
}

func hopBadge(hops int) string {
	if hops < 0 {
		return "?"
	}
	if hops < len(hopBadges) {
		return hopBadges[hops]
	}

	return fmt.Sprintf("h%d", hops)
}

func signalRichTextStyle(colorName fyne.ThemeColorName, monospace bool) widget.RichTextStyle {
	style := widget.RichTextStyleInline
	style.ColorName = colorName
	if monospace {
		style.TextStyle.Monospace = true
	}

	return style
}

func messageStatusBadge(m domain.ChatMessage) (text, tooltip string) {
	if m.Direction != domain.MessageDirectionOut {
		return "", ""
	}
	switch m.Status {
	case domain.MessageStatusPending:
		return "◷", messageStatusPendingTooltipText
	case domain.MessageStatusSent:
		if domain.IsDMKey(m.ChatKey) {
			return "✓", messageStatusSentDMTooltipText
		}

		return "✓", messageStatusSentChannelTooltipText
	case domain.MessageStatusAcked:
		if domain.IsDMKey(m.ChatKey) {
			return "✓✓", messageStatusAckedDMTooltipText
		}

		return "✓✓", messageStatusAckedChannelTooltipText
	case domain.MessageStatusFailed:
		reason := compactWhitespace(strings.TrimSpace(m.StatusReason))
		if reason == "" {
			return "⚠", messageStatusFailedTooltipText
		}

		return "⚠", fmt.Sprintf("%s\nReason: %s.", messageStatusFailedTooltipText, reason)
	default:
		return "", ""
	}
}

type messageStatusTooltipCache struct {
	pending       fyne.CanvasObject
	sentChannel   fyne.CanvasObject
	sentDM        fyne.CanvasObject
	ackedChannel  fyne.CanvasObject
	ackedDM       fyne.CanvasObject
	failedGeneric fyne.CanvasObject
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

func newMessageStatusTooltipCache() messageStatusTooltipCache {
	return messageStatusTooltipCache{
		pending:       widget.NewLabel(messageStatusPendingTooltipText),
		sentChannel:   widget.NewLabel(messageStatusSentChannelTooltipText),
		sentDM:        widget.NewLabel(messageStatusSentDMTooltipText),
		ackedChannel:  widget.NewLabel(messageStatusAckedChannelTooltipText),
		ackedDM:       widget.NewLabel(messageStatusAckedDMTooltipText),
		failedGeneric: widget.NewLabel(messageStatusFailedTooltipText),
	}
}

func messageStatusTooltipContent(m domain.ChatMessage, cache messageStatusTooltipCache) fyne.CanvasObject {
	if m.Direction != domain.MessageDirectionOut {
		return nil
	}

	switch m.Status {
	case domain.MessageStatusPending:
		return cache.pending
	case domain.MessageStatusSent:
		if domain.IsDMKey(m.ChatKey) {
			return cache.sentDM
		}

		return cache.sentChannel
	case domain.MessageStatusAcked:
		if domain.IsDMKey(m.ChatKey) {
			return cache.ackedDM
		}

		return cache.ackedChannel
	case domain.MessageStatusFailed:
		if strings.TrimSpace(m.StatusReason) == "" {
			return cache.failedGeneric
		}

		return nil
	default:
		return nil
	}
}

func messageTransportBadge(m domain.ChatMessage, meta messageMeta, hasMeta bool) (text, tooltip string) {
	if m.Direction != domain.MessageDirectionIn {
		return "", ""
	}
	if isMessageFromMQTT(meta, hasMeta) {
		return "☁", "via MQTT"
	}

	return "📡", "via Radio"
}
