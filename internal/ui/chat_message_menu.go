package ui

import (
	"strings"
	"unicode/utf8"

	"fyne.io/fyne/v2"
)

const chatMenuTitleMaxLen = 32

// chatMessageActions tells what can be done with a message. It does not know
// whether sending is blocked, which is a state of the whole chat.
type chatMessageActions struct {
	CopyText     bool
	Details      bool
	React        bool
	Reply        bool
	ShowOriginal bool
	NodeInfo     bool
	// ShowOnMap is about the sender. Whether it has a place is asked when the
	// menu opens, as that changes without the chat.
	ShowOnMap bool
	Resend    bool
	// ShowWaypoint is about the waypoint of the line.
	ShowWaypoint bool
}

// chatMessageActionsFor is the only place which says what a message allows.
func chatMessageActionsFor(data chatMessageData) chatMessageActions {
	return chatMessageActions{
		CopyText:     data.Message.Body != "",
		Details:      true,
		React:        canReactToMessage(data.Message),
		Reply:        canReplyToMessage(data.Message),
		ShowOriginal: data.Quote != nil && data.Quote.Available,
		NodeInfo:     !data.outgoing() && data.SenderID != "",
		ShowOnMap:    !data.outgoing() && data.SenderID != "",
		Resend:       canResendMessage(data.Message),
		ShowWaypoint: data.WaypointID != 0 && !data.WaypointGone,
	}
}

// chatMessageMenuHandlers carry out the menu entries. An entry without a
// handler is left out.
type chatMessageMenuHandlers struct {
	Resend       func(chatMessageData)
	Reply        func(chatMessageData)
	React        func(chatMessageData)
	CopyText     func(chatMessageData)
	Details      func(chatMessageData)
	ShowOriginal func(chatMessageData)
	NodeInfo     func(chatMessageData)
	ShowOnMap    func(chatMessageData)
	ShowWaypoint func(chatMessageData)
}

// newChatMessageMenu builds the menu of a message. sendBlocked means that the
// chat can't be sent to right now. A reply can still be prepared then.
func newChatMessageMenu(data chatMessageData, sendBlocked bool, handlers chatMessageMenuHandlers) *fyne.Menu {
	actions := data.Actions
	var items []*fyne.MenuItem
	add := func(label string, handler func(chatMessageData), allowed, shown bool) {
		if handler == nil || !shown {
			return
		}
		item := fyne.NewMenuItem(label, func() { handler(data) })
		item.Disabled = !allowed
		items = append(items, item)
	}
	add("Resend", handlers.Resend, !sendBlocked, actions.Resend)
	add("Reply", handlers.Reply, actions.Reply, true)
	add("Add reaction", handlers.React, actions.React && !sendBlocked, true)
	add("Copy text", handlers.CopyText, actions.CopyText, true)
	add("Packet details", handlers.Details, actions.Details, true)
	add("Show original", handlers.ShowOriginal, actions.ShowOriginal, data.Quote != nil)
	add("Sender's node info", handlers.NodeInfo, actions.NodeInfo, !data.outgoing())
	waypoint := chatWaypointMenuText
	if data.WaypointGone {
		waypoint = chatWaypointMenuGone
	}
	add(waypoint, handlers.ShowWaypoint, actions.ShowWaypoint, data.WaypointID != 0)
	add("Show sender on map", handlers.ShowOnMap, actions.ShowOnMap, !data.outgoing())

	return fyne.NewMenu(chatMenuTitle(data.Message.Body), items...)
}

// chatMenuTitle is the start of the body, cut between characters.
func chatMenuTitle(body string) string {
	title := strings.TrimSpace(body)
	if title == "" {
		return "Message"
	}
	if utf8.RuneCountInString(title) <= chatMenuTitleMaxLen {
		return title
	}
	cut := 0
	for _, end := range graphemeEnds(title) {
		if utf8.RuneCountInString(title[:end]) >= chatMenuTitleMaxLen {
			break
		}
		cut = end
	}

	return title[:cut] + "…"
}
