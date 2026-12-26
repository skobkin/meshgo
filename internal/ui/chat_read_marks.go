package ui

import (
	"strings"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func initialReadIncomingByChat(store chatMessageSource, chats []domain.Chat) map[string]time.Time {
	readIncomingUpToByKey := make(map[string]time.Time, len(chats))
	for _, chat := range chats {
		readIncomingUpToByKey[chat.Key] = latestIncomingAt(store.Messages(chat.Key))
	}

	return readIncomingUpToByKey
}

func markChatRead(store chatMessageSource, readIncomingUpToByKey map[string]time.Time, chatKey string) {
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return
	}
	readIncomingUpToByKey[chatKey] = latestIncomingAt(store.Messages(chatKey))
}

func pruneReadIncomingByChat(readIncomingUpToByKey map[string]time.Time, chats []domain.Chat) {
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

func chatUnreadByKey(store chatMessageSource, chats []domain.Chat, readIncomingUpToByKey map[string]time.Time) map[string]bool {
	unreadByKey := make(map[string]bool, len(chats))
	for _, chat := range chats {
		latestIncoming := latestIncomingAt(store.Messages(chat.Key))
		lastReadIncoming := readIncomingUpToByKey[chat.Key]
		unreadByKey[chat.Key] = latestIncoming.After(lastReadIncoming)
	}

	return unreadByKey
}

func latestIncomingAt(messages []domain.ChatMessage) time.Time {
	var latest time.Time
	for _, msg := range messages {
		if msg.Direction != domain.MessageDirectionIn {
			continue
		}
		if msg.At.After(latest) {
			latest = msg.At
		}
	}

	return latest
}
