package ui

import (
	"strings"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
)

// openReactionPicker shows the reaction picker next to the anchor.
//
// It opens nothing and returns nil if the message does not satisfy
// canReactToMessage or has no chat key or target ID.
func openReactionPicker(
	fyneCanvas fyne.Canvas,
	at chatAnchor,
	takeFocus bool,
	message domain.ChatMessage,
	selected func(emoji string),
	closed func(),
) (closePicker func()) {
	if fyneCanvas == nil || !canReactToMessage(message) ||
		strings.TrimSpace(message.ChatKey) == "" || strings.TrimSpace(message.DeviceMessageID) == "" {
		return nil
	}

	return openChatReactionPicker(fyneCanvas, at, takeFocus, selected, closed)
}
