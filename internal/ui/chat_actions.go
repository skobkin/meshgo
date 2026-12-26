package ui

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

// chatSendRequest is one message or reaction, bound to what the user saw when
// they made it.
type chatSendRequest struct {
	kind     chatNoticeKind
	chatKey  string
	revision uint64
	// targetID is the packet which is replied or reacted to.
	targetID string
	// body is what goes out: the message or the emoji. draft is the text of the
	// composer which a message was made from.
	body, draft string
	// action names it in notices.
	action string
	// node is the ID of the node which was connected when the user chose what to
	// send. If it was not known then, send takes the one connected by now.
	node string
	// attempt is the number which send gives to the request.
	attempt uint64
}

const chatNodeChangedReason = "The connected node changed. Choose the message again."

// localNodeID is empty while unknown.
func (t *chatsTab) localNodeID() string {
	if t.opts.LocalNodeID == nil {
		return ""
	}

	return domain.NormalizeNodeID(t.opts.LocalNodeID())
}

// nodeChangedFrom reports another node than the one of then. Before a node was
// known there is none to differ from.
func (t *chatsTab) nodeChangedFrom(node string) bool {
	return node != "" && node != t.localNodeID()
}

type chatSendVerdict int

const (
	chatSendOK chatSendVerdict = iota
	// chatSendPaused is silent: "Send paused" explains it.
	chatSendPaused
	chatSendStale
)

// checkSend is the one check of every way of sending, made at the moment of
// sending. why tells what made a request stale.
func (t *chatsTab) checkSend(req chatSendRequest) (verdict chatSendVerdict, why string) {
	if t.opts.SendGate.Reason(req.chatKey) != "" {
		return chatSendPaused, ""
	}
	key := t.book.keyNow(req.chatKey, req.revision)
	_, listed := t.opts.Store.ChatByKey(key)
	switch {
	case !t.isOpenChat(req.chatKey, req.revision):
		return chatSendStale, "The chat is not open."
	case t.nodeChangedFrom(req.node):
		return chatSendStale, chatNodeChangedReason
	case req.node == "" && t.opts.LocalNodeID != nil:
		return chatSendStale, chatNoticeSentence(radio.ErrNodeUnknown.Error())
	case domain.IsRetiredKey(key):
		return chatSendStale, "The channel was removed."
	// Only channels move.
	case !domain.IsDMKey(key) && req.revision != t.opts.Store.Revision():
		return chatSendStale, chatNoticeSentence(radio.ErrChannelsChanged.Error())
	case !listed:
		return chatSendStale, "The chat is gone."
	case t.opts.Sender == nil:
		return chatSendStale, "Sending is not available."
	case req.targetID == "":
		return chatSendOK, ""
	}
	messages := t.opts.Store.Messages(key)
	at := slices.IndexFunc(messages, func(m domain.ChatMessage) bool {
		return strings.TrimSpace(m.DeviceMessageID) == req.targetID && !isReactionMessage(m)
	})
	eligible := canReplyToMessage
	if req.kind == chatNoticeReaction {
		eligible = canReactToMessage
	}
	switch {
	case at < 0:
		return chatSendStale, "The original message is gone."
	case !eligible(messages[at]):
		return chatSendStale, "The original message can't be answered."
	}

	return chatSendOK, ""
}

// send checks the request and sends it.
func (t *chatsTab) send(req chatSendRequest) {
	t.attempts++
	req.attempt = t.attempts
	if req.node == "" {
		req.node = t.localNodeID()
	}
	switch verdict, why := t.checkSend(req); verdict {
	case chatSendPaused:
		chatsLogger.Info("send blocked", "chat_key", req.chatKey, "reason", t.opts.SendGate.Reason(req.chatKey))

		return
	case chatSendStale:
		chatsLogger.Info("send refused", "chat_key", req.chatKey, "reason", why)
		t.addNotice(chatNoticeEntry{
			chatKey: req.chatKey, revision: req.revision, kind: req.kind,
			text: req.action + " was not sent.", reason: why, attempt: req.attempt,
		})

		return
	}

	chatsLogger.Info("sending", "chat_key", req.chatKey, "bytes", len(req.body), "target_message_id", req.targetID)
	opts := radio.TextSendOptions{ReplyToDeviceMessageID: req.targetID, ChatRevision: req.revision, LocalNodeID: req.node}
	t.book.remove(req.chatKey, req.revision, req.kind)
	if req.kind == chatNoticeReaction {
		opts.Emoji = 1
		t.renderNotices()
		t.layoutComposer()
	} else {
		if req.targetID != "" {
			t.replyNode = req.node
		}
		t.awaitSentMessage()
		t.setSending(true)
	}
	go func() {
		res := <-t.opts.Sender.SendText(req.chatKey, req.body, opts)
		fyne.Do(func() { t.finishSend(req, res.Err) })
	}()
}

// sendFailure is the notice of a request which the radio service gave back.
func sendFailure(req chatSendRequest, err error) chatNoticeEntry {
	entry := chatNoticeEntry{
		chatKey: req.chatKey, revision: req.revision, kind: req.kind, cause: err,
		text: req.action + " was not sent.", attempt: req.attempt,
	}
	switch {
	case errors.Is(err, radio.ErrChannelsUnknown):
		// Nothing was transmitted, so it can be tried again as it is. No reason:
		// the channel list was not there yet, which "Send paused" tells for as
		// long as it lasts.
		entry.retry = &req
	case errors.Is(err, radio.ErrNodeUnknown):
		// The same, but nothing else tells about the node of a direct chat.
		entry.retry = &req
		entry.reason = chatNoticeSentence(err.Error())
	case errors.Is(err, radio.ErrChannelsChanged), errors.Is(err, radio.ErrNodeChanged):
		entry.reason = chatNoticeSentence(err.Error())
	default:
		// Some of these failed before anything left, others may not have, and
		// nothing but the text of the error tells which.
		entry.text = req.action + " may not have been sent:"
		entry.reason = chatNoticeSentence(rootCause(err).Error())
	}

	return entry
}

// rootCause leaves out what the layers put in front of an error.
func rootCause(err error) error {
	for {
		cause := errors.Unwrap(err)
		if cause == nil {
			return err
		}
		err = cause
	}
}

func chatNoticeSentence(text string) string {
	return strings.TrimSuffix(text, ".") + "."
}

// sameDraft tells whether the composer still holds what a message was made
// from. A reaction has no draft.
func (t *chatsTab) sameDraft(req chatSendRequest) bool {
	return req.kind != chatNoticeMessage ||
		(t.composer.Text() == req.draft && t.prepare(req.draft).body == req.body &&
			strings.TrimSpace(t.replyToDeviceMessageID) == req.targetID)
}

func (t *chatsTab) canRetry(req chatSendRequest) bool {
	verdict, _ := t.checkSend(req)

	// Without a known node nothing tells that it is still the same one.
	return verdict == chatSendOK && req.node != "" && !t.isSending && t.sameDraft(req)
}

// retry sends the request of a notice again, if the user's click still means it.
func (t *chatsTab) retry(kind chatNoticeKind) {
	for _, e := range t.book.of(t.selectedKey, t.chatRevision) {
		if e.kind == kind && e.retry != nil && e.retry.node != "" && !t.isSending && t.sameDraft(*e.retry) {
			t.send(*e.retry)
			// The button is gone, with the focus on it if a key pressed it. A
			// message on its way has disabled the composer, which gets the focus
			// once it is sent.
			if fyneCanvas := canvasForObject(t.root); !t.isSending && fyneCanvas != nil && fyneCanvas.Focused() == nil {
				t.focusComposer()
			}

			return
		}
	}
	t.renderNotices()
}

// messageAction names a message of the composer in notices.
func (t *chatsTab) messageAction(replyID string) string {
	if replyID == "" {
		return "Message"
	}
	if original, ok := t.messageByPacket(replyID); ok {
		return chatActionOn("Reply", original)
	}

	return "Reply"
}

// chatActionOn names an action on a message.
func chatActionOn(action string, data chatMessageData) string {
	whom := "your message"
	if !data.outgoing() {
		whom = cmp.Or(data.SenderName, data.SenderID, "unknown sender")
	}

	return action + " to " + whom + " (" + data.Message.At.Local().Format("15:04") + ")"
}
