//nolint:unused // The tab of the later stage uses it.
package ui

import (
	"cmp"
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

// chatListFacts is what the tab knows of one chat. The list item and the header
// state are both made of it, so that they can't disagree.
type chatListFacts struct {
	Chat domain.Chat
	// Revision is that of the shownChats the facts come from, for every kind of
	// chat. The list items of one SetItems call must agree on it.
	Revision uint64
	// Latest is the newest message which is no reaction; HasLatest is false
	// without one. See latestNonReactionMessage.
	Latest    domain.ChatMessage
	HasLatest bool
	// The functions may be nil. Without NodeKnown every identified peer has a
	// node overview.
	NodeName  func(string) string
	NodeKnown func(string) bool
	Unread    bool
	// PausedReason is that of the send gate. It only counts for a channel.
	PausedReason string
	// ShareDisabled is set while the channel list loads.
	ShareDisabled bool
}

// chatListPeerID is the node ID of a direct chat, else empty.
func chatListPeerID(chat domain.Chat) string {
	return domain.NormalizeNodeID(domain.NodeIDFromDMChatKey(chat.Key))
}

func chatListTitle(f chatListFacts) string {
	return cmp.Or(strings.TrimSpace(chatDisplayTitle(f.Chat, f.NodeName)), f.Chat.Key)
}

func chatListMenuState(f chatListFacts) chatMenuState {
	switch chatKindOf(f.Chat) {
	case chatKindDM:
		peer := chatListPeerID(f.Chat)

		return chatMenuState{NodeInfo: peer != "" && (f.NodeKnown == nil || f.NodeKnown(peer)), Delete: true}
	case chatKindRemoved:
		return chatMenuState{Delete: true}
	default:
		return chatMenuState{Share: true, ShareDisabled: f.ShareDisabled}
	}
}

func chatListItemFor(f chatListFacts) chatListItem {
	item := chatListItem{
		Chat:     f.Chat,
		Revision: f.Revision,
		Title:    chatListTitle(f),
		Unread:   f.Unread,
		Menu:     chatListMenuState(f),
	}
	if !f.HasLatest {
		return item
	}
	item.At = f.Latest.At
	item.PreviewText = cmp.Or(compactWhitespace(f.Latest.Body), "(empty)")
	if f.Latest.Direction == domain.MessageDirectionOut {
		item.PreviewSender = "You"

		return item
	}
	// A sender who is not recorded is left out.
	meta, _ := parseMessageMeta(f.Latest.MetaJSON)
	if id := domain.NormalizeNodeID(meta.From); id != "" {
		item.PreviewSender = compactWhitespace(displaySender(id, f.NodeName))
	}

	return item
}

// chatListPreview is the second line of a row, or what stands there instead.
func chatListPreview(item chatListItem) string {
	switch {
	case item.PreviewText == "":
		return "No messages yet"
	case item.PreviewSender == "":
		return item.PreviewText
	default:
		return item.PreviewSender + " · " + item.PreviewText
	}
}

// chatListTime is the time of today, else the day, with the year if it is
// another one. A zero time gives nothing.
func chatListTime(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at = at.In(now.Location())
	switch {
	case at.Year() != now.Year():
		return at.Format("2 Jan 2006")
	case at.YearDay() != now.YearDay():
		return at.Format("2 Jan")
	default:
		return at.Format("15:04")
	}
}
