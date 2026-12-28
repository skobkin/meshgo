package ui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

// chatNoticeEntry is a notice of one chat, which had the key at the revision.
type chatNoticeEntry struct {
	chatKey  string
	revision uint64
	kind     chatNoticeKind
	text     string
	// reason follows the text, if there is one to give.
	reason string
	cause  error
	// retry is set if the same request can be sent again.
	retry *chatSendRequest
	// attempt numbers the request which the notice is about, zero for none.
	attempt uint64
	// dismissed keeps out what older requests still have to tell.
	dismissed bool
}

// chatNoticeBook keeps the notices of all chats, one of each kind for a chat.
// Channels can move under them, so keys are compared after resolving them.
type chatNoticeBook struct {
	store   *domain.ChatStore
	entries []chatNoticeEntry
}

func (b *chatNoticeBook) keyNow(chatKey string, revision uint64) string {
	key, _ := b.store.ResolveChatKey(chatKey, revision)

	return key
}

// put adds a notice in the place of an older one of its chat and kind. Requests
// can finish in any order, so one which was made before that of the notice
// changes nothing, also after the user has dismissed the notice.
func (b *chatNoticeBook) put(entry chatNoticeEntry) {
	key := b.keyNow(entry.chatKey, entry.revision)
	newer := func(e chatNoticeEntry) bool {
		return e.kind == entry.kind && e.attempt > entry.attempt && b.keyNow(e.chatKey, e.revision) == key
	}
	if entry.attempt != 0 && slices.ContainsFunc(b.entries, newer) {
		return
	}
	b.remove(entry.chatKey, entry.revision, entry.kind)
	b.entries = append(b.entries, entry)
}

// remove takes a notice away without the user having dismissed it.
func (b *chatNoticeBook) remove(chatKey string, revision uint64, kind chatNoticeKind) {
	key := b.keyNow(chatKey, revision)
	b.entries = slices.DeleteFunc(b.entries, func(e chatNoticeEntry) bool {
		return e.kind == kind && !e.dismissed && b.keyNow(e.chatKey, e.revision) == key
	})
}

func (b *chatNoticeBook) dismiss(chatKey string, revision uint64, kind chatNoticeKind) {
	key := b.keyNow(chatKey, revision)
	var latest uint64
	b.entries = slices.DeleteFunc(b.entries, func(e chatNoticeEntry) bool {
		gone := e.kind == kind && b.keyNow(e.chatKey, e.revision) == key
		if gone {
			latest = max(latest, e.attempt)
		}

		return gone
	})
	if latest != 0 {
		b.entries = append(b.entries, chatNoticeEntry{
			chatKey: chatKey, revision: revision, kind: kind, attempt: latest, dismissed: true,
		})
	}
}

// removeChat drops all notices of a chat.
func (b *chatNoticeBook) removeChat(chatKey string) {
	b.entries = slices.DeleteFunc(b.entries, func(e chatNoticeEntry) bool {
		return b.keyNow(e.chatKey, e.revision) == chatKey
	})
}

// of returns the notices of a chat in the order shown: that of the composer is
// the last, next to it.
func (b *chatNoticeBook) of(chatKey string, revision uint64) []chatNoticeEntry {
	key := b.keyNow(chatKey, revision)
	var found []chatNoticeEntry
	for _, e := range b.entries {
		if !e.dismissed && b.keyNow(e.chatKey, e.revision) == key {
			found = append(found, e)
		}
	}
	slices.SortFunc(found, func(x, y chatNoticeEntry) int { return cmp.Compare(y.kind, x.kind) })

	return found
}

// prune drops the notices of deleted chats. A removed channel may come back.
func (b *chatNoticeBook) prune() {
	b.entries = slices.DeleteFunc(b.entries, func(e chatNoticeEntry) bool {
		key := b.keyNow(e.chatKey, e.revision)
		_, listed := b.store.ChatByKey(key)

		return !listed && !domain.IsRetiredKey(key)
	})
}

// addNotice is the one way to tell about a refused action of a chat.
func (t *chatsTab) addNotice(entry chatNoticeEntry) {
	// A failure can arrive after its chat was deleted.
	key := t.book.keyNow(entry.chatKey, entry.revision)
	if _, listed := t.opts.Store.ChatByKey(key); !listed && !domain.IsRetiredKey(key) {
		return
	}
	t.book.put(entry)
	t.renderNotices()
	t.layoutComposer()
}

// openChatNotice is for a refusal of something done in the open chat.
func (t *chatsTab) openChatNotice(text string) {
	// A refusal does not take the place of one which tells about an action.
	failed := slices.ContainsFunc(t.book.of(t.selectedKey, t.chatRevision), func(e chatNoticeEntry) bool {
		return e.kind == chatNoticeMessage && (e.cause != nil || e.reason != "")
	})
	if t.selectedKey != "" && !failed {
		t.addNotice(chatNoticeEntry{
			chatKey: t.selectedKey, revision: t.chatRevision, kind: chatNoticeMessage, text: text,
		})
	}
}

// renderNotices shows the notices of the open chat.
func (t *chatsTab) renderNotices() {
	var shown []chatNotice
	if t.selectedKey != "" {
		for _, e := range t.book.of(t.selectedKey, t.chatRevision) {
			text := e.text
			if e.reason != "" {
				text = strings.TrimSpace(text + " " + e.reason)
			}
			shown = append(shown, chatNotice{Kind: e.kind, Text: text, Retry: e.retry != nil && t.canRetry(*e.retry)})
		}
		// A waiting draft is told about whenever no other notice needs the row
		// of the composer, which is the last one. A removed channel can't be sent to.
		if !domain.IsRetiredKey(t.selectedKey) && !t.hasMessageNotice() && t.drafts.waiting(t.selectedKey, t.chatRevision) {
			shown = append(shown, chatNotice{Kind: chatNoticeMessage, Text: chatDraftKeptNotice})
		}
	}
	t.notices.SetNotices(shown)
}

// hasMessageNotice tells whether the book has a notice about the composer of the
// open chat.
func (t *chatsTab) hasMessageNotice() bool {
	return slices.ContainsFunc(t.book.of(t.selectedKey, t.chatRevision), func(e chatNoticeEntry) bool {
		return e.kind == chatNoticeMessage
	})
}

// noticesFollowDraft shows or hides Retry, which depends on the composer.
func (t *chatsTab) noticesFollowDraft() {
	if slices.ContainsFunc(t.book.entries, func(e chatNoticeEntry) bool { return e.retry != nil }) {
		t.renderNotices()
	}
}

func (t *chatsTab) dismissNotice(kind chatNoticeKind) {
	if kind == chatNoticeMessage && !t.hasMessageNotice() {
		t.drafts.dismiss(t.selectedKey, t.chatRevision)
	} else {
		t.book.dismiss(t.selectedKey, t.chatRevision, kind)
	}
	t.renderNotices()
	t.layoutComposer()
	// A button dismissed by keyboard goes away with the focus on it.
	if fyneCanvas := canvasForObject(t.root); fyneCanvas != nil && fyneCanvas.Focused() == nil {
		t.focusComposer()
	}
}
