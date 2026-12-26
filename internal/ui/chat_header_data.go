//nolint:unused // The tab of the later stage uses it.
package ui

import (
	"strconv"
	"strings"
)

// chatHeaderStateFor is what the header shows for the open chat. Without a chat
// it is the zero state.
func chatHeaderStateFor(f chatListFacts) chatHeaderState {
	if f.Chat.Key == "" {
		return chatHeaderState{}
	}
	state := chatHeaderState{
		ChatKey:  f.Chat.Key,
		Revision: f.Revision,
		Kind:     chatKindOf(f.Chat),
		Title:    chatListTitle(f),
		Menu:     chatListMenuState(f),
	}
	switch state.Kind {
	case chatKindDM:
		// A peer known by its ID only is named once, by the title.
		if peer := chatListPeerID(f.Chat); !strings.EqualFold(peer, state.Title) {
			state.Subtitle = peer
		}
	case chatKindRemoved:
		state.Subtitle = "Removed channel"
	default:
		state.Subtitle = chatHeaderSlot(f.Chat.Key)
		state.PausedReason = f.PausedReason
	}

	return state
}

// chatHeaderSlot names the channel slot of a key; an unknown one has no name.
func chatHeaderSlot(key string) string {
	value, ok := strings.CutPrefix(key, "channel:")
	index, err := strconv.Atoi(value)
	if !ok || err != nil || index < 0 {
		return ""
	}

	return "Channel " + strconv.Itoa(index)
}
