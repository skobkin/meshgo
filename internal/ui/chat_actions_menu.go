package ui

import (
	"strings"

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

// newChatMessageContextMenu builds the menu of a message. sendBlocked means that
// the chat can't be sent to right now. A reply can still be prepared then.
func newChatMessageContextMenu(message domain.ChatMessage, sendBlocked bool, onAction ChatActionHandler) *fyne.Menu {
	title := "Message"
	if body := strings.TrimSpace(message.Body); body != "" {
		title = body
		if len(title) > chatMenuTitleMaxLen {
			title = title[:chatMenuTitleMaxLen-1] + "…"
		}
	}

	itemReply := fyne.NewMenuItem("Reply", func() {
		if onAction != nil {
			onAction(message, ChatActionReply)
		}
	})
	if !canReplyToMessage(message) {
		itemReply.Disabled = true
	}

	itemReact := fyne.NewMenuItem("Add reaction", func() {
		if onAction != nil {
			onAction(message, ChatActionReact)
		}
	})
	if sendBlocked || !canReactToMessage(message) {
		itemReact.Disabled = true
	}

	return fyne.NewMenu(title, itemReply, itemReact)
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
