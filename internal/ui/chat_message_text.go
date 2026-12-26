package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

func messageTextLine(m domain.ChatMessage, meta messageMeta, hasMeta bool, nodeNameByID func(string) string, localNodeID func() string) string {
	sender, body, hasSender := messageTextParts(m, meta, hasMeta, nodeNameByID, localNodeID)
	if hasSender {
		return fmt.Sprintf("%s: %s", sender, body)
	}

	return body
}

func messageTextParts(m domain.ChatMessage, meta messageMeta, hasMeta bool, nodeNameByID func(string) string, localNodeID func() string) (sender, body string, hasSender bool) {
	if m.Direction == domain.MessageDirectionOut {
		if hasMeta {
			if localID := domain.NormalizeNodeID(meta.From); localID != "" {
				return displaySender(localID, nodeNameByID), m.Body, true
			}
		}
		if localNodeID != nil {
			if localID := domain.NormalizeNodeID(localNodeID()); localID != "" {
				return displaySender(localID, nodeNameByID), m.Body, true
			}
		}

		return "you", m.Body, true
	}
	if hasMeta {
		if sender := domain.NormalizeNodeID(meta.From); sender != "" {
			return displaySender(sender, nodeNameByID), m.Body, true
		}
	}

	return "", m.Body, false
}

func messageTextSegments(m domain.ChatMessage, meta messageMeta, hasMeta bool, nodeNameByID func(string) string, localNodeID func() string) []widget.RichTextSegment {
	sender, body, hasSender := messageTextParts(m, meta, hasMeta, nodeNameByID, localNodeID)
	if hasSender {
		return []widget.RichTextSegment{
			&widget.TextSegment{Text: sender, Style: widget.RichTextStyleStrong},
			&widget.TextSegment{Text: ": " + body, Style: widget.RichTextStyleInline},
		}
	}

	return []widget.RichTextSegment{
		&widget.TextSegment{Text: body, Style: widget.RichTextStyleInline},
	}
}

func quoteSegments(message domain.ChatMessage, nodeNameByID func(string) string, localNodeID func() string) []widget.RichTextSegment {
	meta, hasMeta := parseMessageMeta(message.MetaJSON)
	sender, body, hasSender := messageTextParts(message, meta, hasMeta, nodeNameByID, localNodeID)
	if !hasSender {
		return []widget.RichTextSegment{
			&widget.TextSegment{Text: body, Style: widget.RichTextStyleInline},
		}
	}

	return []widget.RichTextSegment{
		&widget.TextSegment{Text: sender, Style: widget.RichTextStyleStrong},
		&widget.TextSegment{Text: "\n" + body, Style: widget.RichTextStyleInline},
	}
}

func compactWhitespace(s string) string {
	parts := strings.Fields(strings.TrimSpace(s))
	if len(parts) == 0 {
		return ""
	}

	return strings.Join(parts, " ")
}

func displaySender(nodeID string, nodeNameByID func(string) string) string {
	if nodeNameByID == nil {
		return nodeID
	}
	if v := strings.TrimSpace(nodeNameByID(nodeID)); v != "" {
		return v
	}

	return nodeID
}
