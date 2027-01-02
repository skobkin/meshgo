package domain

import (
	"slices"
	"strings"
	"time"
)

// ChatSnapshot is a consistent view of the chat list and of the key moves since a revision.
type ChatSnapshot struct {
	Chats []Chat
	// Moves maps a key of the asked revision to the key that holds its history
	// now. The entries apply all at once. Keys that did not move are absent.
	Moves    map[string]string
	Revision uint64
}

// Snapshot returns the chats together with the key moves made after revision since.
func (s *ChatStore) Snapshot(since uint64) ChatSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	revision := s.revisionLocked()
	moved := make(map[string]string)
	for _, step := range s.moves[min(since, revision):] {
		added := make(map[string]string, len(step))
		for from, move := range step {
			if _, ok := moved[from]; !ok {
				added[from] = move.To
			}
		}
		for origin, key := range moved {
			if move, ok := step[key]; ok {
				moved[origin] = move.To
			}
		}
		for from, to := range added {
			moved[from] = to
		}
	}
	for from, to := range moved {
		if from == to {
			delete(moved, from)
		}
	}

	return ChatSnapshot{Chats: s.chatListSortedLocked(), Moves: moved, Revision: revision}
}

// ResolveChatKey returns the key that now holds the history which key had at
// revision, and the title of that chat, empty if nothing is known about it.
func (s *ChatStore) ResolveChatKey(key string, revision uint64) (string, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.resolveChatKeyLocked(key, revision)
}

func (s *ChatStore) resolveChatKeyLocked(key string, revision uint64) (string, string) {
	var title string
	for _, step := range s.moves[min(revision, s.revisionLocked()):] {
		if move, ok := step[key]; ok {
			key, title = move.To, move.Title
		}
	}
	// A removed channel without messages has no chat that could move back when it
	// returns, so it is looked up among the current ones.
	if token, ok := strings.CutPrefix(key, retiredKeyPrefix); ok {
		if index, ok := s.slotByToken[token]; ok {
			key = ChatKeyForChannel(index)
		}
	}
	if chat, ok := s.chats[key]; ok {
		title = chat.Title
	}

	return key, title
}

// CurrentChatKey is ResolveChatKey with the revision which the answer belongs
// to.
func (s *ChatStore) CurrentChatKey(key string, revision uint64) (string, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	key, _ = s.resolveChatKeyLocked(key, revision)

	return key, s.revisionLocked()
}

// ChannelToken returns the token of the channel in a slot of the node, empty for
// a slot without one. It reports false if no channel list was synced yet.
func (s *ChatStore) ChannelToken(slot int) (token string, synced bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.tokenBySlot[slot], s.tokenBySlot != nil
}

// Revision is the number of channel plans applied so far which moved history.
func (s *ChatStore) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.revisionLocked()
}

func (s *ChatStore) revisionLocked() uint64 {
	return uint64(len(s.moves))
}

// ApplyChannelPlan makes the store follow a new channel list the same way the
// database did, and returns the resulting revision. It waits for nothing but the
// store's own lock, so it may be called from the writer queue.
func (s *ChatStore) ApplyChannelPlan(plan ChannelPlan) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := len(plan.Moves) > 0
	s.applyMovesLocked(plan.Moves)
	s.slotByToken = make(map[string]int, len(plan.Chats))
	s.tokenBySlot = make(map[int]string, len(plan.Chats))
	for _, slot := range slices.Backward(plan.Chats) {
		s.slotByToken[slot.Token] = slot.Index
		s.tokenBySlot[slot.Index] = slot.Token
	}
	for _, slot := range plan.Chats {
		key := ChatKeyForChannel(slot.Index)
		title := slot.Title
		if title == "" {
			title = key
		}
		chat, ok := s.chats[key]
		switch {
		case !ok:
			chat = Chat{Key: key, Title: title, Type: ChatTypeChannel, UpdatedAt: time.Now()}
		case chat.Title != title || chat.Type != ChatTypeChannel:
			chat.Title = title
			chat.Type = ChatTypeChannel
		default:
			continue
		}
		s.chats[key] = chat
		changed = true
	}
	if changed {
		s.notify()
	}

	return s.revisionLocked()
}

func (s *ChatStore) applyMovesLocked(moves []ChatKeyMove) {
	if len(moves) == 0 {
		return
	}

	// Everything leaves its old key before anything arrives, so that keys can be swapped.
	type held struct {
		chat     Chat
		hasChat  bool
		messages []ChatMessage
	}
	taken := make([]held, len(moves))
	for i, move := range moves {
		chat, ok := s.chats[move.From]
		taken[i] = held{chat: chat, hasChat: ok, messages: s.messages[move.From]}
		delete(s.chats, move.From)
		delete(s.messages, move.From)
	}

	step := make(map[string]ChatKeyMove, len(moves))
	for i, move := range moves {
		step[move.From] = move
		s.arriveLocked(move, taken[i].chat, taken[i].hasChat, taken[i].messages)
	}
	for _, move := range moves {
		if IsRetiredKey(move.To) && len(s.messages[move.To]) == 0 {
			delete(s.chats, move.To)
			delete(s.messages, move.To)
		}
	}
	s.moves = append(s.moves, step)
}

func (s *ChatStore) arriveLocked(move ChatKeyMove, chat Chat, hasChat bool, messages []ChatMessage) {
	if !hasChat && len(messages) == 0 {
		return
	}

	merged := s.messages[move.To]
	seen := make(map[string]bool, len(merged))
	for _, msg := range merged {
		seen[msg.DeviceMessageID] = true
	}
	for _, msg := range messages {
		if msg.DeviceMessageID != "" && seen[msg.DeviceMessageID] {
			continue
		}
		msg.ChatKey = move.To
		merged = append(merged, msg)
	}
	if len(merged) > 0 {
		s.messages[move.To] = merged
	}

	if existing, ok := s.chats[move.To]; ok {
		if existing.LastSentByMeAt.After(chat.LastSentByMeAt) {
			chat.LastSentByMeAt = existing.LastSentByMeAt
		}
		if existing.UpdatedAt.After(chat.UpdatedAt) {
			chat.UpdatedAt = existing.UpdatedAt
		}
		if move.Title == "" {
			chat.Title = existing.Title
		}
	}
	chat.Key = move.To
	chat.Type = ChatTypeChannel
	if move.Title != "" {
		chat.Title = move.Title
	}
	if chat.Title == "" {
		chat.Title = move.To
	}
	s.chats[move.To] = chat
}
