package domain

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	channelKeyPrefix = "channel:"
	retiredKeyPrefix = "retired:"
)

func ChatKeyForChannel(index int) string {
	return fmt.Sprintf("%s%d", channelKeyPrefix, index)
}

func ChatKeyForDM(nodeID string) string {
	return "dm:" + nodeID
}

func IsDMKey(key string) bool {
	return strings.HasPrefix(strings.TrimSpace(key), "dm:")
}

func ChatTypeForKey(key string) ChatType {
	if IsDMKey(key) {
		return ChatTypeDM
	}

	return ChatTypeChannel
}

func IsDMChat(chat Chat) bool {
	if chat.Type == ChatTypeDM {
		return true
	}

	return IsDMKey(chat.Key)
}

func NodeIDFromDMChatKey(key string) string {
	key = strings.TrimSpace(key)
	if !IsDMKey(key) {
		return ""
	}

	return strings.TrimPrefix(key, "dm:")
}

// ChatKeyForRetired is the key of a removed channel's history. Nothing can be sent to it.
func ChatKeyForRetired(token string) string {
	return retiredKeyPrefix + token
}

// IsRetiredKey reports whether the key belongs to a removed channel.
func IsRetiredKey(key string) bool {
	return strings.HasPrefix(strings.TrimSpace(key), retiredKeyPrefix)
}

func channelIndexFromKey(key string) (int, bool) {
	value, ok := strings.CutPrefix(key, channelKeyPrefix)
	if !ok {
		return 0, false
	}
	index, err := strconv.Atoi(value)

	return index, err == nil
}
