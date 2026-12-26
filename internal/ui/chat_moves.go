package ui

import (
	"maps"
	"slices"

	"github.com/skobkin/meshgo/internal/domain"
)

// chatMessageSource reads the messages of one chat.
type chatMessageSource interface {
	Messages(chatKey string) []domain.ChatMessage
}

// shownChats is what the chats tab draws: chats and messages of one revision.
type shownChats struct {
	domain.ChatSnapshot
	messages map[string][]domain.ChatMessage
}

func (s shownChats) Messages(chatKey string) []domain.ChatMessage {
	return s.messages[chatKey]
}

// readShownChats reads the store with the key moves made after revision since.
func readShownChats(store *domain.ChatStore, since uint64) shownChats {
	for {
		shown := shownChats{ChatSnapshot: store.Snapshot(since), messages: make(map[string][]domain.ChatMessage)}
		for _, chat := range shown.Chats {
			shown.messages[chat.Key] = store.Messages(chat.Key)
		}
		// A move made while reading would file messages under other keys than the chats.
		if store.Snapshot(shown.Revision).Revision == shown.Revision {
			return shown
		}
	}
}

// followKey is where the history of key is after the moves of one snapshot.
func followKey(moves map[string]string, key string) string {
	if to, ok := moves[key]; ok {
		return to
	}

	return key
}

// followOpenChat is the key of the open chat key, shown at revision since.
func followOpenChat(store *domain.ChatStore, shown shownChats, key string, since uint64) string {
	to := followKey(shown.Moves, key)
	// A removed channel without messages has no chat, but it may be back in a slot.
	if domain.IsRetiredKey(to) && !hasChat(shown.Chats, to) {
		if back, _ := store.ResolveChatKey(key, since); hasChat(shown.Chats, back) {
			return back
		}
	}

	return to
}

// chatsTabMoves are the moves since the chats which the list shows. A channel
// without messages which was removed and is back is not among the store's.
func chatsTabMoves(
	store *domain.ChatStore, updated shownChats, previous []domain.Chat, since uint64,
) map[string]string {
	moves := maps.Clone(updated.Moves)
	if moves == nil {
		moves = make(map[string]string)
	}
	for _, chat := range previous {
		if to := followOpenChat(store, updated, chat.Key, since); to != chat.Key {
			moves[chat.Key] = to
		} else {
			delete(moves, chat.Key)
		}
	}

	return moves
}

// followReadMarks moves the read marks with their chats. unread tells which of the
// old chats had unread messages, so that merged chats do not lose them.
func followReadMarks(read map[string]chatReadMark, unread map[string]bool, moves map[string]string) map[string]chatReadMark {
	out := make(map[string]chatReadMark, len(unread))
	outUnread := make(map[string]bool, len(unread))
	for key, keyUnread := range unread {
		to, mark := followKey(moves, key), read[key]
		current, seen := out[to]
		// What was read of the same second in either chat stays read.
		if seen && mark.at.Equal(current.at) {
			current.latest = slices.Concat(current.latest, mark.latest)
			out[to], outUnread[to] = current, outUnread[to] || keyUnread

			continue
		}
		// Among unread chats the older mark keeps all of them unread, among read
		// ones the newer mark covers all that was read.
		if !seen || (keyUnread && !outUnread[to]) ||
			(keyUnread == outUnread[to] && keyUnread == mark.at.Before(current.at)) {
			out[to], outUnread[to] = mark, keyUnread
		}
	}

	return out
}
