package ui

import (
	"testing"

	"github.com/skobkin/meshgo/internal/domain"
)

func TestChatKindOf(t *testing.T) {
	for _, tc := range []struct {
		chat domain.Chat
		want chatKind
	}{
		{domain.Chat{Key: "channel:0", Type: domain.ChatTypeChannel}, chatKindChannel},
		{domain.Chat{Key: "dm:!00000001", Type: domain.ChatTypeDM}, chatKindDM},
		{domain.Chat{Key: domain.ChatKeyForRetired("token"), Type: domain.ChatTypeChannel}, chatKindRemoved},
	} {
		if got := chatKindOf(tc.chat); got != tc.want {
			t.Errorf("%s: expected %v, got %v", tc.chat.Key, tc.want, got)
		}
	}
}
