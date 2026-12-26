package ui

import (
	"log/slog"
	"strings"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

// openReactionPicker shows the reaction picker next to the anchor. The user's
// selection is sent as a reaction packet through the supplied sender.
//
// It opens nothing and returns nil if the message does not satisfy
// canReactToMessage, the sender is nil, or the message has no chat key or
// target ID.
func openReactionPicker(
	fyneCanvas fyne.Canvas,
	at chatAnchor,
	takeFocus bool,
	message domain.ChatMessage,
	sender MessageSender,
	failed func(text string, cause error),
	closed func(),
	logger *slog.Logger,
) (closePicker func()) {
	if fyneCanvas == nil || sender == nil || !canReactToMessage(message) {
		return nil
	}

	chatKey := strings.TrimSpace(message.ChatKey)
	targetID := strings.TrimSpace(message.DeviceMessageID)
	if chatKey == "" || targetID == "" {
		return nil
	}

	return openChatReactionPicker(fyneCanvas, at, takeFocus, func(emoji string) {
		opts := radio.TextSendOptions{
			Emoji:                  1,
			ReplyToDeviceMessageID: targetID,
			// The revision the message was shown at: the chat may have moved since.
			ChatRevision: message.ChatRevision,
		}
		logger.Info("sending reaction", "chat_key", chatKey, "emoji", emoji, "target_message_id", targetID)
		go func() {
			res := <-sender.SendText(chatKey, emoji, opts)
			if res.Err != nil {
				fyne.Do(func() {
					logger.Warn("reaction send failed", "chat_key", chatKey, "emoji", emoji, "target_message_id", targetID, "error", res.Err)
					if failed != nil {
						failed("Reaction failed: "+res.Err.Error(), res.Err)
					}
				})

				return
			}
			fyne.Do(func() {
				logger.Info("reaction sent", "chat_key", chatKey, "emoji", emoji, "target_message_id", targetID)
			})
		}()
	}, closed)
}
