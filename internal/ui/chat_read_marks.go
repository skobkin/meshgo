package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

// chatReadMark is how far the incoming messages of a chat were read. The node
// tells their time in whole seconds, so the messages of the last one are named.
type chatReadMark struct {
	at time.Time
	// latest are the messages of that time which were read.
	latest []string
}

func initialReadIncomingByChat(store chatMessageSource, chats []domain.Chat) map[string]chatReadMark {
	readIncomingUpToByKey := make(map[string]chatReadMark, len(chats))
	for _, chat := range chats {
		readIncomingUpToByKey[chat.Key] = chatReadMarkOf(store.Messages(chat.Key))
	}

	return readIncomingUpToByKey
}

func markChatRead(store chatMessageSource, readIncomingUpToByKey map[string]chatReadMark, chatKey string) {
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return
	}
	readIncomingUpToByKey[chatKey] = chatReadMarkOf(store.Messages(chatKey))
}

func pruneReadIncomingByChat(readIncomingUpToByKey map[string]chatReadMark, chats []domain.Chat) {
	keep := make(map[string]struct{}, len(chats))
	for _, chat := range chats {
		keep[chat.Key] = struct{}{}
	}
	for key := range readIncomingUpToByKey {
		if _, ok := keep[key]; ok {
			continue
		}
		delete(readIncomingUpToByKey, key)
	}
}

func chatUnreadByKey(store chatMessageSource, chats []domain.Chat, readIncomingUpToByKey map[string]chatReadMark) map[string]bool {
	unreadByKey := make(map[string]bool, len(chats))
	for _, chat := range chats {
		unreadByKey[chat.Key] = readIncomingUpToByKey[chat.Key].hasUnread(store.Messages(chat.Key))
	}

	return unreadByKey
}

// hasUnread reports whether there is an incoming message which was not there when
// the mark was made.
func (m chatReadMark) hasUnread(messages []domain.ChatMessage) bool {
	return slices.ContainsFunc(messages, func(msg domain.ChatMessage) bool {
		return msg.Direction == domain.MessageDirectionIn && !msg.At.Before(m.at) &&
			!slices.Contains(m.latest, readMarkID(msg))
	})
}

func chatReadMarkOf(messages []domain.ChatMessage) chatReadMark {
	var mark chatReadMark
	for _, msg := range messages {
		if msg.Direction != domain.MessageDirectionIn || msg.At.Before(mark.at) {
			continue
		}
		if msg.At.After(mark.at) {
			mark = chatReadMark{at: msg.At}
		}
		mark.latest = append(mark.latest, readMarkID(msg))
	}

	return mark
}

// readMarkID tells apart the messages of one chat, which has every packet ID once.
func readMarkID(msg domain.ChatMessage) string {
	if id := strings.TrimSpace(msg.DeviceMessageID); id != "" {
		return "p " + id
	}

	return "t " + strconv.FormatInt(msg.LocalID, 10) + " " + msg.Body
}
