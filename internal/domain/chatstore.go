package domain

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
)

// ChatStore keeps chats and per-chat messages in memory for UI reads.
type ChatStore struct {
	mu       sync.RWMutex
	chats    map[string]Chat
	messages map[string][]ChatMessage
	changes  chan struct{}
	// moves[i] holds the key moves that made revision i+1.
	moves []map[string]ChatKeyMove
	// slotByToken has the slots of the current channels.
	slotByToken map[string]int
	// tokenBySlot has the current channels too, nil until a list was synced.
	tokenBySlot map[int]string
	// early has the statuses which came before their message.
	early *StatusBuffer
	// replaced has the packets of failed messages which were sent again.
	replaced ReplacedPackets
	// resets counts the calls of Reset.
	resets uint64
}

func NewChatStore() *ChatStore {
	return &ChatStore{
		chats:    make(map[string]Chat),
		messages: make(map[string][]ChatMessage),
		changes:  make(chan struct{}, 1),
		early:    NewStatusBuffer(time.Now),
	}
}

func (s *ChatStore) Load(chats []Chat, messages map[string][]ChatMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, chat := range chats {
		s.chats[chat.Key] = chat
	}
	for key, msgs := range messages {
		cloned := make([]ChatMessage, len(msgs))
		copy(cloned, msgs)
		s.messages[key] = cloned
	}
	s.notify()
}

func (s *ChatStore) Start(ctx context.Context, b bus.MessageBus) {
	// One subscription, so that a status and a message which replaces another are
	// taken in the order they were published.
	sub := b.Subscribe(bus.TopicTextMessage, bus.TopicMessageStatus)

	go func() {
		defer b.Unsubscribe(sub, bus.TopicTextMessage, bus.TopicMessageStatus)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				switch msg := raw.(type) {
				case ChatMessage:
					s.AppendMessage(msg)
				case MessageStatusUpdate:
					s.UpdateMessageStatusByDeviceID(msg.DeviceMessageID, msg.Status, msg.Reason)
				}
			}
		}
	}()
}

func (s *ChatStore) UpsertChat(chat Chat) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.chats[chat.Key]
	if ok {
		if !chat.LastSentByMeAt.After(existing.LastSentByMeAt) {
			chat.LastSentByMeAt = existing.LastSentByMeAt
		}
		if existing.UpdatedAt.After(chat.UpdatedAt) {
			chat.UpdatedAt = existing.UpdatedAt
		}
	}
	if chat.UpdatedAt.IsZero() {
		chat.UpdatedAt = time.Now()
	}
	s.chats[chat.Key] = chat
	s.notify()
}

// AppendMessage files msg under the key that holds the history of msg.ChatKey as
// it was at msg.ChatRevision. A new attempt takes the place of the failed
// message it names, and is a message of its own if that one is gone or has not
// failed any more: it was sent either way.
func (s *ChatStore) AppendMessage(msg ChatMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Under the same lock as the append, so that no plan can apply in between.
	key, title := s.resolveChatKeyLocked(msg.ChatKey, msg.ChatRevision)
	msg.ChatKey = key
	if msg.At.IsZero() {
		msg.At = time.Now()
	}
	s.replaced.Follow(&msg)
	s.early.Apply(&msg)
	// Whatever becomes of msg, its status is with it from here on.
	defer s.early.Forget(msg.DeviceMessageID)
	if s.replaceFailedLocked(msg) {
		s.notify()

		return
	}
	msg.ReplacesDeviceMessageID = ""
	if msg.DeviceMessageID != "" {
		msgs := s.messages[msg.ChatKey]
		for i := range msgs {
			if msgs[i].DeviceMessageID != msg.DeviceMessageID {
				continue
			}
			changed := false
			if msgs[i].Body == "" && msg.Body != "" {
				msgs[i].Body = msg.Body
				changed = true
			}
			if msgs[i].ReplyToDeviceMessageID == "" && msg.ReplyToDeviceMessageID != "" {
				msgs[i].ReplyToDeviceMessageID = msg.ReplyToDeviceMessageID
				changed = true
			}
			if msgs[i].Emoji == 0 && msg.Emoji != 0 {
				msgs[i].Emoji = msg.Emoji
				changed = true
			}
			if msgs[i].MetaJSON == "" && msg.MetaJSON != "" {
				msgs[i].MetaJSON = msg.MetaJSON
				changed = true
			}
			if !msg.At.IsZero() && msgs[i].At.Before(msg.At) {
				msgs[i].At = msg.At
				changed = true
			}
			if ShouldTransitionMessageStatus(msgs[i].Status, msg.Status) {
				msgs[i].Status = msg.Status
				if msg.Status == MessageStatusFailed {
					msgs[i].StatusReason = strings.TrimSpace(msg.StatusReason)
				} else {
					msgs[i].StatusReason = ""
				}
				changed = true
			}
			if changed {
				s.messages[msg.ChatKey] = msgs
				chat, ok := s.chats[msg.ChatKey]
				if ok && msg.At.After(chat.UpdatedAt) {
					chat.UpdatedAt = msg.At
					s.chats[msg.ChatKey] = chat
				}
				s.notify()
			}

			return
		}
	}
	s.messages[msg.ChatKey] = append(s.messages[msg.ChatKey], msg)

	chat, ok := s.chats[msg.ChatKey]
	if !ok {
		if title == "" {
			title = msg.ChatKey
		}
		chat = Chat{Key: msg.ChatKey, Type: ChatTypeForKey(msg.ChatKey), Title: title}
	}
	if msg.Direction == MessageDirectionOut {
		chat.LastSentByMeAt = msg.At
	}
	chat.UpdatedAt = msg.At
	s.chats[msg.ChatKey] = chat
	s.notify()
}

// replaceFailedLocked puts a new attempt into the row of the failed message. The
// row keeps its time, so the chat and the message stay where they are. It is the
// one way back from failed to pending.
func (s *ChatStore) replaceFailedLocked(msg ChatMessage) bool {
	old := msg.ReplacesDeviceMessageID
	if old == "" || msg.DeviceMessageID == "" {
		return false
	}
	msgs := s.messages[msg.ChatKey]
	at := -1
	for i := range msgs {
		switch msgs[i].DeviceMessageID {
		case msg.DeviceMessageID:
			return false
		case old:
			if msgs[i].Direction == MessageDirectionOut && msgs[i].Status == MessageStatusFailed {
				at = i
			}
		}
	}
	if at < 0 {
		return false
	}
	row := &msgs[at]
	if row.FirstDeviceMessageID == "" {
		row.FirstDeviceMessageID, row.FirstMetaJSON = old, row.MetaJSON
	}
	row.DeviceMessageID = msg.DeviceMessageID
	row.Status, row.StatusReason = msg.Status, msg.StatusReason
	// A waypoint may have been edited since, unlike the text of a message.
	row.Body, row.MetaJSON = msg.Body, msg.MetaJSON
	// Replies and reactions follow the message, also those which are yet to come.
	s.replaced.Add(old, msg.DeviceMessageID)
	for i := range msgs {
		if msgs[i].ReplyToDeviceMessageID == old {
			msgs[i].ReplyToDeviceMessageID = msg.DeviceMessageID
		}
	}

	return true
}

func (s *ChatStore) UpdateMessageStatusByDeviceID(deviceMessageID string, status MessageStatus, reason string) {
	deviceMessageID = strings.TrimSpace(deviceMessageID)
	if deviceMessageID == "" || status == 0 {
		return
	}
	reason = strings.TrimSpace(reason)

	s.mu.Lock()
	defer s.mu.Unlock()

	changed, found := false, false
	for chatKey, messages := range s.messages {
		for i := range messages {
			if messages[i].DeviceMessageID != deviceMessageID {
				continue
			}
			found = true
			statusChanged := ShouldTransitionMessageStatus(messages[i].Status, status)
			if statusChanged {
				messages[i].Status = status
				if status == MessageStatusFailed {
					messages[i].StatusReason = reason
				} else {
					messages[i].StatusReason = ""
				}
				changed = true

				continue
			}
			if status == MessageStatusFailed &&
				messages[i].Status == MessageStatusFailed &&
				reason != "" &&
				messages[i].StatusReason != reason {
				messages[i].StatusReason = reason
				changed = true
			}
		}
		s.messages[chatKey] = messages
	}
	if !found {
		s.early.Put(MessageStatusUpdate{DeviceMessageID: deviceMessageID, Status: status, Reason: reason})
	}
	if changed {
		s.notify()
	}
}

func (s *ChatStore) ChatListSorted() []Chat {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.chatListSortedLocked()
}

func (s *ChatStore) chatListSortedLocked() []Chat {
	out := make([]Chat, 0, len(s.chats))
	for _, chat := range s.chats {
		out = append(out, chat)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastSentByMeAt.Equal(out[j].LastSentByMeAt) {
			return out[i].LastSentByMeAt.After(out[j].LastSentByMeAt)
		}
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}

		// Channels without messages are stored with the same time, and the map has
		// no order of its own.
		return out[i].Key < out[j].Key
	})

	return out
}

func (s *ChatStore) ChatByKey(chatKey string) (Chat, bool) {
	if s == nil {
		return Chat{}, false
	}
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return Chat{}, false
	}

	s.mu.RLock()
	chat, ok := s.chats[chatKey]
	s.mu.RUnlock()

	return chat, ok
}

func ChatDisplayTitle(chat Chat) string {
	if title := strings.TrimSpace(chat.Title); title != "" {
		return title
	}

	return strings.TrimSpace(chat.Key)
}

func ChatTitleByKey(store *ChatStore, chatKey string) string {
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return ""
	}
	if store == nil {
		return chatKey
	}
	chat, ok := store.ChatByKey(chatKey)
	if !ok {
		return chatKey
	}
	if title := ChatDisplayTitle(chat); title != "" {
		return title
	}

	return chatKey
}

func (s *ChatStore) Messages(chatKey string) []ChatMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	msgs := s.messages[chatKey]
	cloned := make([]ChatMessage, len(msgs))
	copy(cloned, msgs)
	for i := range cloned {
		cloned[i].ChatRevision = s.revisionLocked()
	}
	// Radio time has whole seconds, so messages of one second stay as they came.
	sort.SliceStable(cloned, func(i, j int) bool {
		return cloned[i].At.Before(cloned[j].At)
	})

	return cloned
}

func (s *ChatStore) Changes() <-chan struct{} {
	return s.changes
}

func (s *ChatStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chats = make(map[string]Chat)
	s.messages = make(map[string][]ChatMessage)
	s.resets++
	s.notify()
}

// Resets is the number of times the store was emptied as a whole. A reader which
// was not told about each of them sees from it that its chats are new ones, also
// if they have the old keys.
func (s *ChatStore) Resets() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.resets
}

func (s *ChatStore) DeleteChat(chatKey string) {
	if s == nil {
		return
	}
	chatKey = strings.TrimSpace(chatKey)
	if chatKey == "" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	_, chatExists := s.chats[chatKey]
	_, messagesExist := s.messages[chatKey]
	if !chatExists && !messagesExist {
		return
	}

	delete(s.chats, chatKey)
	delete(s.messages, chatKey)
	s.notify()
}

func (s *ChatStore) notify() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}
