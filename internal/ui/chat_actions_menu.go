package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

// ChatAction identifies a message-level action available from context menu.
type ChatAction string

const (
	ChatActionReply ChatAction = "reply"
	ChatActionReact ChatAction = "react"
)

// ChatActionHandler handles selected chat message context action.
type ChatActionHandler func(message domain.ChatMessage, action ChatAction)

const chatMenuTitleMaxLen = 32

// newChatMessageContextMenu is the menu of the current message rows, which
// offer replies and reactions only.
func newChatMessageContextMenu(message domain.ChatMessage, sendBlocked bool, onAction ChatActionHandler) *fyne.Menu {
	handle := func(action ChatAction) func(chatMessageData) {
		return func(chatMessageData) {
			if onAction != nil {
				onAction(message, action)
			}
		}
	}
	data := chatMessageData{Message: message}
	data.Actions = chatMessageActionsFor(data)

	return newChatMessageMenu(data, sendBlocked, chatMessageMenuHandlers{
		Reply: handle(ChatActionReply),
		React: handle(ChatActionReact),
	})
}

func showChatMessageContextMenu(
	fyneCanvas fyne.Canvas,
	position fyne.Position,
	message domain.ChatMessage,
	sendBlocked bool,
	onAction ChatActionHandler,
) {
	if fyneCanvas == nil {
		return
	}
	widget.ShowPopUpMenuAtPosition(newChatMessageContextMenu(message, sendBlocked, onAction), fyneCanvas, position)
}
