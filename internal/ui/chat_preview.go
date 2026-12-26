package ui

import (
	"fmt"

	"github.com/skobkin/meshgo/internal/domain"
)

func chatUnreadMarker(hasUnread bool) string {
	if hasUnread {
		return "●"
	}

	return " "
}

func chatPreviewByKey(store chatMessageSource, chats []domain.Chat, nodeNameByID func(string) string) map[string]string {
	previews := make(map[string]string, len(chats))
	for _, chat := range chats {
		previews[chat.Key] = chatPreviewLine(store.Messages(chat.Key), nodeNameByID)
	}

	return previews
}

func chatPreviewLine(messages []domain.ChatMessage, nodeNameByID func(string) string) string {
	last, ok := latestNonReactionMessage(messages)
	if !ok {
		return "No messages yet"
	}
	body := compactWhitespace(last.Body)
	if body == "" {
		body = "(empty)"
	}

	return truncatePreview(fmt.Sprintf("%s: %s", previewSender(last, nodeNameByID), body), 72)
}

func previewSender(msg domain.ChatMessage, nodeNameByID func(string) string) string {
	if msg.Direction == domain.MessageDirectionOut {
		return "you"
	}
	meta, hasMeta := parseMessageMeta(msg.MetaJSON)
	if !hasMeta {
		return "someone"
	}
	if sender := domain.NormalizeNodeID(meta.From); sender != "" {
		return displaySender(sender, nodeNameByID)
	}

	return "someone"
}

func truncatePreview(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	if limit <= 3 {
		return string(runes[:limit])
	}

	return string(runes[:limit-3]) + "..."
}
