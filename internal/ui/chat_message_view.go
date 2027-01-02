package ui

import (
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

func isReactionMessage(message domain.ChatMessage) bool {
	return strings.TrimSpace(message.ReplyToDeviceMessageID) != "" && message.Emoji != 0
}

func canReplyToMessage(message domain.ChatMessage) bool {
	// Nothing can be sent to a removed channel, so no reply or reaction either.
	if isReactionMessage(message) || domain.IsRetiredKey(message.ChatKey) {
		return false
	}
	// The line of a waypoint is answered by editing the waypoint. A text sent for
	// it would be an ordinary message.
	if _, ok := domain.WaypointIDFromMeta(message.MetaJSON); ok {
		return false
	}

	return strings.TrimSpace(message.DeviceMessageID) != ""
}

// canResendMessage reports whether an own message can be sent again. Reactions
// are left out, and failures which another attempt would repeat.
func canResendMessage(message domain.ChatMessage) bool {
	if message.Direction != domain.MessageDirectionOut || message.Status != domain.MessageStatusFailed {
		return false
	}
	switch strings.TrimSpace(message.StatusReason) {
	case "NO_CHANNEL", "TOO_LARGE":
		return false
	}

	return canReplyToMessage(message) && message.Body != ""
}

// canReactToMessage reports whether a reaction can be attached to the given
// message. Mirrors canReplyToMessage but additionally rejects outgoing
// messages that have not yet been acknowledged — reacting to our own
// un-sent bubble would point at a packet id the radio has not assigned yet.
func canReactToMessage(message domain.ChatMessage) bool {
	if isReactionMessage(message) {
		return false
	}
	if !canReplyToMessage(message) {
		return false
	}
	if message.Direction == domain.MessageDirectionOut && message.Status == domain.MessageStatusPending {
		return false
	}

	return true
}

func latestReplyTarget(messages []domain.ChatMessage) *domain.ChatMessage {
	for i := len(messages) - 1; i >= 0; i-- {
		if !canReplyToMessage(messages[i]) {
			continue
		}
		target := messages[i]

		return &target
	}

	return nil
}

func latestNonReactionMessage(messages []domain.ChatMessage) (domain.ChatMessage, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		if isReactionMessage(messages[i]) {
			continue
		}

		return messages[i], true
	}

	return domain.ChatMessage{}, false
}

func reactionSenderKeyAndLabel(
	message domain.ChatMessage,
	meta messageMeta,
	hasMeta bool,
	nodeNameByID func(string) string,
) (string, string) {
	if hasMeta {
		if sender := domain.NormalizeNodeID(meta.From); sender != "" {
			return sender, displaySender(sender, nodeNameByID)
		}
	}
	if message.Direction == domain.MessageDirectionOut {
		// Kept apart from the voters whose node is known.
		return "you", ownSenderName
	}

	return "someone", "someone"
}
