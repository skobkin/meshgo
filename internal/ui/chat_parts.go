package ui

import (
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
)

// The chats tab owns state and decisions. Its parts only draw what they are
// given and report what the user does, through these types. All of it is for
// the UI thread. Event functions may be nil.

// chatAnchor is the place of a part on the canvas, in absolute coordinates.
// Pop-ups open next to it.
type chatAnchor struct {
	Position fyne.Position
	Size     fyne.Size
	// Beside is a bubble which the pop-up goes next to, if the canvas has room
	// there.
	Beside *chatBubbleSide
	// Above prefers the place above to the one below.
	Above bool
	// AlignRight lines up the right edges instead of the left ones.
	AlignRight bool
}

// chatBubbleSide is a bubble on the canvas and the side of it which is free:
// left of an outgoing one, right of an incoming one.
type chatBubbleSide struct {
	Position fyne.Position
	Size     fyne.Size
	Left     bool
}

// chatRowKind is what the message row part gives to the timeline.
type chatRowKind struct {
	// New makes an empty row. The timeline reuses rows for other messages.
	New func() chatRowView
	// Height is the height of a row of the width, computed without a widget by
	// the same layout which draws it. The timeline asks for it when it measures
	// a visible message and caches the answer.
	Height func(data chatMessageData, width float32) float32
}

// chatRowView draws one message across the whole width of the timeline. It takes
// no pointer or key events: the timeline is the only target and asks the row
// what is where.
type chatRowView interface {
	fyne.CanvasObject
	// Bind replaces everything the row shows and lays it out. The timeline moves
	// and resizes the row first, and calls Bind for a reused row and again when
	// the data, the state, the size or the theme change. Bind sets the colors
	// too: a spare row misses theme changes.
	Bind(data chatMessageData, state chatRowState)
	// Hit tells what is at a position relative to the row.
	Hit(position fyne.Position) chatRowHit
	// AreaBounds finds an area without a position, to open a menu or a picker
	// next to the bubble from the keyboard. It reports false if the row has no
	// such area. For chips it is the first one.
	AreaBounds(area chatRowArea) (chatRowHit, bool)
}

// chatRowState is how the timeline wants a row drawn. The row shows the React,
// Reply and More actions beside the bubble if it is Hovered or Active.
type chatRowState struct {
	// Hovered is set for the message under the pointer, until a key is used.
	Hovered bool
	// Active marks the message which the focused timeline has chosen.
	Active bool
	// HoverArea is the area of a hovered row under the pointer, for the row to
	// mark the action there.
	HoverArea chatRowArea
	// Highlighted marks the original after a jump from a quote.
	Highlighted bool
	// SendBlocked disables React.
	SendBlocked bool
}

type chatRowArea int

const (
	chatRowNowhere chatRowArea = iota
	chatRowBubble
	chatRowSender    // opens the node overview
	chatRowQuote     // jumps to the original
	chatRowIndicator // transport and signal; opens the packet details
	chatRowStatus    // of an own message; opens the packet details
	chatRowTime
	chatRowReaction // a chip of voters; only shows who they are
	chatRowAttempt  // a chip of our pending or failed reaction
	chatRowReact
	chatRowReply
	chatRowMore
	chatRowWaypoint // the button which shows the waypoint on the map
)

// chatRowHit is an area of a row. A dimmed action is not reported as its own:
// Hit gives chatRowBubble there, with the bubble's bounds. AreaBounds reports
// false for an action for which the row has no room, so the caller falls back to
// chatRowMore, then to chatRowBubble.
type chatRowHit struct {
	Area chatRowArea
	// Position and Size are the bounds of the area, relative to the row.
	Position fyne.Position
	Size     fyne.Size
	// Emoji is set for chips.
	Emoji string
	// Tooltip builds the tooltip of the area; it is nil if there is none.
	Tooltip func() fyne.CanvasObject
}

// chatTimelineEvents are called by the timeline for what the user does.
type chatTimelineEvents struct {
	// Menu is for a right click, More, Enter, Menu and Shift+F10.
	Menu     func(data chatMessageData, at chatAnchor, byKeyboard bool)
	React    func(data chatMessageData, at chatAnchor, byKeyboard bool)
	Reply    func(data chatMessageData)
	Details  func(data chatMessageData, at chatAnchor, byKeyboard bool)
	NodeInfo func(data chatMessageData)
	// ShowWaypoint may be nil.
	ShowWaypoint func(data chatMessageData)
	// Escape is Esc while the timeline has the focus.
	Escape func()
	// Interacted follows every pointer move, key and scroll in the timeline, for
	// the tab to check whether the chat is read now.
	Interacted func()
	// AtEndChanged follows every change of AtEnd, whatever caused it: a scroll,
	// a key, a resize, the jump button, ScrollToEnd, Open or Update. It may be
	// called from within one of those calls.
	AtEndChanged func(atEnd bool)
}

type chatComposerReply struct {
	// SenderID is for the sender's color and may be empty.
	SenderID string
	Sender   string
	Text     string
	// Available is false if the original is not in the chat.
	Available bool
}

type chatComposerState struct {
	// CanType is false while a send is in flight and without a chat.
	CanType bool
	// CanSend is false while sending is blocked too. The composer also disables
	// its button for an empty or too long text.
	CanSend bool
}

type chatComposerEvents struct {
	// Prepare gives the body which would be sent and its size, for the counter.
	Prepare func(text string) preparedOutgoingText
	// Send is called for Enter and the button. The tab checks again.
	Send func()
	// Changed follows every change of the text, also by SetText.
	Changed     func()
	CancelReply func()
	// Resized follows a change of the height, HoldEnter keeps Enter from
	// sending. Both may be nil.
	Resized   func()
	HoldEnter func() bool
	// Reply is Ctrl+R while the entry has the focus.
	Reply  func()
	Escape func()
}

type chatNoticeKind int

const (
	chatNoticeMessage chatNoticeKind = iota
	chatNoticeReaction
	chatNoticeResend
	chatNoticeKinds
)

// chatNotice tells about one refused action of the open chat.
type chatNotice struct {
	Kind chatNoticeKind
	Text string
	// Retry offers to try again.
	Retry bool
}

type chatNoticeEvents struct {
	Retry   func(kind chatNoticeKind)
	Dismiss func(kind chatNoticeKind)
	// Escape is Esc while a notice has the focus.
	Escape func()
}

type chatKind int

const (
	chatKindChannel chatKind = iota
	chatKindDM
	chatKindRemoved
)

func chatKindOf(chat domain.Chat) chatKind {
	switch {
	case domain.IsDMChat(chat):
		return chatKindDM
	case domain.IsRetiredKey(chat.Key):
		return chatKindRemoved
	default:
		return chatKindChannel
	}
}

// chatMenuState says which entries the menu of a chat has, both in the list and
// in the header. Close chat is not in it: the header always offers it, the list
// only for the open chat.
type chatMenuState struct {
	Share bool
	// ShareDisabled is set while the channel list loads.
	ShareDisabled bool
	NodeInfo      bool
	Delete        bool
}

// chatMenuEvents are called with the chat the menu or button was made for, and
// the revision it had then. A menu can stay open while channels move, after
// which the key alone may mean another channel.
type chatMenuEvents struct {
	Share    func(chatKey string, revision uint64)
	NodeInfo func(chatKey string, revision uint64)
	Close    func(chatKey string, revision uint64)
	Delete   func(chatKey string, revision uint64)
}

// chatListItem has the facts of one row of the chat list. The list formats the
// time and the preview.
type chatListItem struct {
	Chat domain.Chat
	// Revision is that of the shownChats which the item was made from, so all
	// items of one SetItems call have the same one, direct chats too. A menu
	// made for this item passes it on, and the list tells by it whether the
	// moves are new.
	Revision uint64
	Title    string
	// PreviewSender is "You", the sender's name or empty. At is zero if the chat
	// has no message.
	PreviewSender string
	PreviewText   string
	At            time.Time
	Unread        bool
	Menu          chatMenuState
}

type chatListEvents struct {
	// Open is the user's choice of a chat, also of the open one.
	Open   func(chatKey string)
	Menu   chatMenuEvents
	Escape func()
}

// chatHeaderState is what the header above the timeline shows. The zero value
// is for no open chat.
type chatHeaderState struct {
	ChatKey  string
	Revision uint64
	Kind     chatKind
	Title    string
	// Subtitle is the channel slot, the peer's node ID or "Removed channel".
	Subtitle string
	// PausedReason shows "Send paused" with this text on hover and focus.
	PausedReason string
	Menu         chatMenuState
}

type chatHeaderEvents struct {
	// Menu gets the ChatKey and Revision of the state shown. Activating a
	// resolved peer name is NodeInfo.
	Menu chatMenuEvents
	// Escape is Esc while something in the header has the focus.
	Escape func()
}
