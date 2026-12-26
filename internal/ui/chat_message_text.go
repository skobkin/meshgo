package ui

import (
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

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
