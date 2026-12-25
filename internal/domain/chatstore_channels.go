package domain

import (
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

	revision := uint64(len(s.moves))
	moved := make(map[string]string)
	for _, step := range s.moves[min(since, revision):] {
		added := make(map[string]string, len(step))
		for from, to := range step {
			if _, ok := moved[from]; !ok {
				added[from] = to
			}
		}
		for origin, key := range moved {
			if to, ok := step[key]; ok {
				moved[origin] = to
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

// ApplyChannelPlan makes the store follow a new channel list the same way the
// database did.
func (s *ChatStore) ApplyChannelPlan(plan ChannelPlan) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := len(plan.Moves) > 0
	s.applyMovesLocked(plan.Moves)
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
		case plan.Rename && (chat.Title != title || chat.Type != ChatTypeChannel):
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

	step := make(map[string]string, len(moves))
	for i, move := range moves {
		step[move.From] = move.To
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
