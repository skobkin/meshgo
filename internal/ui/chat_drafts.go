package ui

import (
	"math"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2/driver/desktop"

	"github.com/skobkin/meshgo/internal/domain"
)

const chatDraftKeptNotice = "Another draft of this chat is kept. " +
	"It appears after this one is sent, or when the chat is opened with an empty field."

// chatDraft is what was in the composer of a chat, which had the key at the
// revision. It is kept in memory only and must not be logged.
type chatDraft struct {
	chatKey  string
	revision uint64
	text     string
	// reply is the packet which was replied to and replyRow its row, as the
	// packet changes if the message is sent again.
	reply     string
	replyRow  chatRowKey
	replyNode string
	// aside is set once the draft waits behind another one of its chat, which
	// the chat tells about until the notice is dismissed.
	aside, dismissed bool
}

// chatDraftBook keeps the drafts of the chats which are not in the composer.
// A chat has more than one only if histories were merged. Channels can move
// under them, so keys are compared after resolving them.
type chatDraftBook struct {
	store *domain.ChatStore
	// entries are in the order in which the chats were left.
	entries []chatDraft
	// resets is that of the store when the drafts were last known to be good.
	resets uint64
}

func (b *chatDraftBook) keyNow(chatKey string, revision uint64) string {
	key, _ := b.store.ResolveChatKey(chatKey, revision)

	return key
}

// last is the index of the newest draft of the chat which match accepts, or -1.
func (b *chatDraftBook) last(chatKey string, revision uint64, match func(chatDraft) bool) int {
	key := b.keyNow(chatKey, revision)
	for i := len(b.entries) - 1; i >= 0; i-- {
		if e := b.entries[i]; b.keyNow(e.chatKey, e.revision) == key && (match == nil || match(e)) {
			return i
		}
	}

	return -1
}

func (b *chatDraftBook) put(draft chatDraft) {
	draft.aside, draft.dismissed = false, false
	b.entries = append(b.entries, draft)
}

// take hands out the newest draft of the chat which match accepts.
func (b *chatDraftBook) take(chatKey string, revision uint64, match func(chatDraft) bool) (chatDraft, bool) {
	i := b.last(chatKey, revision, match)
	if i < 0 {
		return chatDraft{}, false
	}
	draft := b.entries[i]
	b.entries = slices.Delete(b.entries, i, i+1)

	return draft, true
}

// setAside marks all drafts of the chat as waiting, to be told about.
func (b *chatDraftBook) setAside(chatKey string, revision uint64) {
	key := b.keyNow(chatKey, revision)
	for i, e := range b.entries {
		if b.keyNow(e.chatKey, e.revision) == key {
			b.entries[i].aside, b.entries[i].dismissed = true, false
		}
	}
}

// waiting tells whether the chat has a draft to tell about.
func (b *chatDraftBook) waiting(chatKey string, revision uint64) bool {
	return b.last(chatKey, revision, func(e chatDraft) bool { return e.aside && !e.dismissed }) >= 0
}

// dismiss stops telling about the waiting drafts of the chat. They stay.
func (b *chatDraftBook) dismiss(chatKey string, revision uint64) {
	key := b.keyNow(chatKey, revision)
	for i, e := range b.entries {
		if b.keyNow(e.chatKey, e.revision) == key {
			b.entries[i].dismissed = true
		}
	}
}

// sent drops from the draft of a chat what has been sent from it, unless it has
// changed since.
func (b *chatDraftBook) sent(req chatSendRequest) {
	i := b.last(req.chatKey, req.revision, func(e chatDraft) bool { return e.text == req.draft })
	if i < 0 {
		return
	}
	e := &b.entries[i]
	e.text = ""
	if e.reply == req.targetID || (req.targetRow != "" && e.replyRow == req.targetRow) {
		e.reply, e.replyRow = "", ""
	}
	if e.reply == "" {
		b.entries = slices.Delete(b.entries, i, i+1)
	}
}

// removeChat drops the drafts of a chat.
func (b *chatDraftBook) removeChat(chatKey string) {
	b.entries = slices.DeleteFunc(b.entries, func(e chatDraft) bool {
		return b.keyNow(e.chatKey, e.revision) == chatKey
	})
}

// prune drops the drafts of deleted chats. A removed channel may come back.
func (b *chatDraftBook) prune() {
	b.entries = slices.DeleteFunc(b.entries, func(e chatDraft) bool {
		key := b.keyNow(e.chatKey, e.revision)
		_, listed := b.store.ChatByKey(key)

		return !listed && !domain.IsRetiredKey(key)
	})
}

// leaveChat puts the composer's content away with the open chat and empties the
// composer. It has to run before the open chat, its messages or the revision are
// changed.
func (t *chatsTab) leaveChat() {
	text, reply := t.composer.Text(), strings.TrimSpace(t.replyToDeviceMessageID)
	if t.selectedKey != "" && (text != "" || reply != "") {
		draft := chatDraft{
			chatKey: t.selectedKey, revision: t.chatRevision, text: text, reply: reply, replyNode: t.replyNode,
		}
		if original, ok := t.messageByPacket(reply); ok {
			draft.replyRow = original.Key
		}
		t.drafts.put(draft)
	}
	t.keptDraftShown = time.Time{}
	t.clearComposer()
}

// enterChat brings back the draft of the chat which has just been opened, into
// the empty composer. Its messages have to be there already.
func (t *chatsTab) enterChat() {
	if draft, ok := t.drafts.take(t.selectedKey, t.chatRevision, nil); ok {
		t.restoreDraft(draft)
	}
	t.drafts.setAside(t.selectedKey, t.chatRevision)
}

// adoptMergedDraft follows a merge of another history into the open chat, which
// may have brought a draft with it.
func (t *chatsTab) adoptMergedDraft() {
	fresh := func(d chatDraft) bool { return !d.aside }
	if t.drafts.last(t.selectedKey, t.chatRevision, fresh) < 0 {
		return
	}
	if t.composer.Text() == "" && t.replyToDeviceMessageID == "" {
		if draft, ok := t.drafts.take(t.selectedKey, t.chatRevision, fresh); ok {
			t.restoreDraft(draft)
		}
	}
	t.drafts.setAside(t.selectedKey, t.chatRevision)
}

// showKeptDraft brings the next draft of the open chat into the composer, if
// that is free.
func (t *chatsTab) showKeptDraft() {
	if t.composer.Text() != "" || t.replyToDeviceMessageID != "" {
		return
	}
	draft, ok := t.drafts.take(t.selectedKey, t.chatRevision, nil)
	if !ok {
		return
	}
	t.restoreDraft(draft)
	t.drafts.setAside(t.selectedKey, t.chatRevision)
	// A second click or Enter, meant for the message just sent, must not send
	// this one unread.
	t.keptDraftShown = t.notices.now()
	t.drawOpenChat()
}

// restoreDraft puts a draft into the composer. drawOpenChat cancels a reply
// whose original is gone.
func (t *chatsTab) restoreDraft(draft chatDraft) {
	reply := draft.reply
	// The row finds an original which was sent again meanwhile.
	original := func(m chatMessageData) bool { return m.Key == draft.replyRow }
	if i := slices.IndexFunc(t.messages, original); draft.replyRow != "" && i >= 0 {
		reply = strings.TrimSpace(t.messages[i].Message.DeviceMessageID)
	}
	t.replyToDeviceMessageID, t.replyNode = reply, draft.replyNode
	// Restoring is not typing, which the notices would take it for.
	t.swappingDraft = true
	t.composer.SetDraft(draft.text)
	t.swappingDraft = false
}

// clearComposer empties the composer without it counting as an edit.
func (t *chatsTab) clearComposer() {
	t.swappingDraft = true
	t.replyToDeviceMessageID = ""
	t.composer.SetDraft("")
	t.swappingDraft = false
	t.composer.SetReply(nil)
}

// dropDraftsAfterReset forgets everything typed before "Clear database", also in
// a chat which is back already.
func (t *chatsTab) dropDraftsAfterReset() {
	resets := t.opts.Store.Resets()
	if resets == t.drafts.resets {
		return
	}
	t.drafts.resets = resets
	t.drafts.entries = nil
	t.clearComposer()
	// The refresh may find nothing else to redraw.
	t.renderNotices()
	t.layoutComposer()
}

// SetDraft puts a text back into the composer, with the cursor at its end and
// nothing selected.
func (c *chatComposer) SetDraft(text string) {
	// An entry goes on selecting when its text is replaced, so a selection made in
	// another chat would cover the whole draft, and the next key would erase it.
	// MouseUp ends a selection which is empty, as that of an empty text is.
	c.SetText("")
	c.entry.MouseUp(&desktop.MouseEvent{})
	c.SetText(text)
	// The entry brings the cursor back into the text.
	c.entry.CursorRow, c.entry.CursorColumn = math.MaxInt32, math.MaxInt32
	c.SetText(text)
	c.entry.Refresh()
}
