package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const otherNode = "!000000ff"

func (h *gateTestTab) expectNodeRefusal(t *testing.T, action string) {
	t.Helper()
	h.expectNoSend(t)
	expectNotices(t, h.tab, action+" was not sent. "+chatNodeChangedReason)
}

func TestChatsTabNoRetryFromAnotherNode(t *testing.T) {
	for _, reaction := range []bool{false, true} {
		h := newGateTestTab(t)
		h.ready()
		kind, action := chatNoticeMessage, "Message"
		if reaction {
			kind, action = chatNoticeReaction, actionOn(t, h.tab, "Reaction")
			h.finish(t, h.react(t), radio.ErrChannelsUnknown)
		} else {
			h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)
		}
		button := h.retryRow(kind).retry
		h.node = otherNode

		// The button was drawn for the node before.
		fynetest.Tap(button)

		h.expectNodeRefusal(t, action)
		if h.retryShown(kind) || (!reaction && h.entry.Text != "hello") {
			t.Fatalf("expected no Retry and the text kept, got %q", h.entry.Text)
		}
	}
}

// Nothing was sent, so it can be tried again as soon as the node is there.
func TestChatsTabRetriesWhileTheNodeIsNotKnownYet(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.tapChat(t, "Bob")
	send := h.sendDraft(t, "hello")
	if send.opts.LocalNodeID != h.node {
		t.Fatalf("expected the message to be bound to %s, got %+v", h.node, send.opts)
	}

	h.finish(t, send, radio.ErrNodeUnknown)

	expectNotices(t, h.tab, "Message was not sent. "+radio.ErrNodeUnknown.Error()+".")
	fynetest.Tap(h.retryRow(chatNoticeMessage).retry)
	again := h.awaitSend(t)
	h.finish(t, again, radio.ErrNodeChanged)
	expectNotices(t, h.tab, "Message was not sent. "+radio.ErrNodeChanged.Error()+".")
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry for another node")
	}
}

// Nothing goes out without a node to bind it to.
func TestChatsTabSendsNothingWithoutAKnownNode(t *testing.T) {
	for _, action := range []string{"Message", "Reply", "Reaction"} {
		t.Run(action, func(t *testing.T) {
			h := newGateTestTab(t)
			h.ready()
			h.node = ""
			kind, named := chatNoticeMessage, action
			if action != "Message" {
				named = actionOn(t, h.tab, action)
			}
			submit := func() {
				h.window.Canvas().Focus(h.entry)
				h.press(fyne.KeyReturn)
			}
			if action == "Reaction" {
				kind = chatNoticeReaction
				submit = func() {
					h.menu(t, "in alpha")["Add reaction"].Action()
					pickReaction(t, h.window, defaultReactionEmojis[1])
				}
			} else {
				if action == "Reply" {
					h.menu(t, "in alpha")["Reply"].Action()
				}
				h.entry.SetText("hello")
			}

			submit()

			h.expectNoSend(t)
			expectNotices(t, h.tab, named+" was not sent. "+radio.ErrNodeUnknown.Error()+".")
			h.node = otherNode
			h.parts().renderNotices()
			if h.retryShown(kind) || (action != "Reaction" && h.entry.Text != "hello") {
				t.Fatalf("expected no Retry and the text kept, got %q", h.entry.Text)
			}

			// The node is there by now, so the same again goes out through it.
			submit()

			if got := h.awaitSend(t); got.opts.LocalNodeID != otherNode {
				t.Fatalf("expected it to be bound to %s, got %+v", otherNode, got.opts)
			}
		})
	}
}

func TestChatsTabNoRetryAfterTheNodeIsForgotten(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.finish(t, h.sendDraft(t, "hello"), radio.ErrChannelsUnknown)
	h.node = ""
	h.parts().renderNotices()

	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry")
	}
}

// What the user types afterwards is for whatever node is there.
func TestChatsTabPlainMessageAfterANodeChange(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.node = otherNode

	if got := h.sendDraft(t, "hello"); got.text != "hello" {
		t.Fatalf("expected the message, got %+v", got)
	}
}

func TestChatsTabReplyStartedOnAnotherNode(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Reply"].Action()
	action := h.parts().messageAction("11")
	h.entry.SetText("hello")
	h.node = otherNode

	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)

	h.expectNodeRefusal(t, action)
	if h.entry.Text != "hello" || h.parts().replyToDeviceMessageID != "11" {
		t.Fatalf("expected the text and the reply kept, got %q", h.entry.Text)
	}
	if !strings.HasSuffix(noticeTexts(h.tab)[0], "Choose the message again.") {
		t.Fatalf("expected to be told what to do, got %q", noticeTexts(h.tab))
	}
	// A second Enter is no review of the reply.
	h.press(fyne.KeyReturn)
	h.expectNodeRefusal(t, action)
	// Chosen again, it goes out.
	h.parts().clearReplyTarget()
	h.menu(t, "in alpha")["Reply"].Action()
	if got := h.sendDraft(t, "hello"); got.opts.ReplyToDeviceMessageID != "11" {
		t.Fatalf("expected the reply, got %+v", got)
	}
}

// A reply started before any node was known has none to differ from.
func TestChatsTabReplyStartedBeforeTheNodeWasKnown(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.node = ""
	h.menu(t, "in alpha")["Reply"].Action()
	action := h.parts().messageAction("11")
	h.node = otherNode

	send := h.sendDraft(t, "hello")

	if send.opts.ReplyToDeviceMessageID != "11" || send.opts.LocalNodeID != otherNode {
		t.Fatalf("expected the reply through %s, got %+v", otherNode, send)
	}
	// Replaced before its turn in the outbox: from now on the reply is bound like
	// any other.
	h.node = "!0000000f"
	h.finish(t, send, radio.ErrNodeChanged)
	expectNotices(t, h.tab, action+" was not sent. "+radio.ErrNodeChanged.Error()+".")
	if h.retryShown(chatNoticeMessage) {
		t.Fatal("expected no Retry")
	}
	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)
	h.expectNodeRefusal(t, action)
}

func TestChatsTabPickerOpenedBeforeTheNodeWasKnown(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.node = ""
	action := actionOn(t, h.tab, "Reaction")
	h.menu(t, "in alpha")["Add reaction"].Action()
	h.node = otherNode

	pickReaction(t, h.window, defaultReactionEmojis[1])

	send := h.awaitSend(t)
	if send.opts.ReplyToDeviceMessageID != "11" || send.opts.Emoji == 0 || send.opts.LocalNodeID != otherNode {
		t.Fatalf("expected the reaction through %s, got %+v", otherNode, send)
	}
	h.node = "!0000000f"
	h.finish(t, send, radio.ErrNodeChanged)
	expectNotices(t, h.tab, action+" was not sent. "+radio.ErrNodeChanged.Error()+".")
	if h.retryShown(chatNoticeReaction) {
		t.Fatal("expected no Retry")
	}
}

// While sending is paused, Enter doesn't choose a node for the reply.
func TestChatsTabPausedReplyStaysUnbound(t *testing.T) {
	h := newGateTestTab(t)
	h.node = ""
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("hello")
	h.node = "!0000000f"
	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)
	h.expectNoSend(t)
	h.node = otherNode
	h.ready()

	if got := h.sendDraft(t, "hello"); got.opts.LocalNodeID != otherNode {
		t.Fatalf("expected the reply through %s, got %+v", otherNode, got.opts)
	}
}

func TestChatsTabMenuOpenedOnAnotherNode(t *testing.T) {
	for _, item := range []string{"Reply", "Add reaction"} {
		h := newGateTestTab(t)
		h.ready()
		items := h.menu(t, "in alpha")
		h.node = otherNode

		items[item].Action()

		if h.parts().replyToDeviceMessageID != "" || h.parts().popup != nil && h.parts().popup.picker {
			t.Fatalf("%s: expected nothing to start", item)
		}
		expectNotices(t, h.tab, chatNodeChangedReason)
	}
}

func TestChatsTabPickerOpenedOnAnotherNode(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	action := actionOn(t, h.tab, "Reaction")
	h.menu(t, "in alpha")["Add reaction"].Action()
	h.node = otherNode

	pickReaction(t, h.window, defaultReactionEmojis[1])

	h.expectNodeRefusal(t, action)
}

// "Reply unavailable" tells less than what is shown already.
func TestChatsTabReplyRefusalKeepsAStaleSend(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Reply"].Action()
	action := h.parts().messageAction("11")
	h.node = otherNode
	h.entry.SetText("hello")
	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)

	h.parts().setReplyTarget(nil)

	h.expectNodeRefusal(t, action)
}

// Both messages carry the same second, so their chat does not change.
func TestChatsTabPreviewFollowsWithinASecond(t *testing.T) {
	h := newGateTestTab(t)
	at := time.Now().Add(time.Hour)
	preview := func() string {
		for _, item := range h.parts().drawnItems {
			if item.Chat.Key == "dm:!00000002" {
				return chatListPreview(item)
			}
		}

		return ""
	}
	for i, body := range []string{"first", "second"} {
		h.store.AppendMessage(domain.ChatMessage{
			ChatKey: "dm:!00000002", DeviceMessageID: []string{"21", "22"}[i],
			Direction: domain.MessageDirectionIn, Body: body, At: at,
		})
		h.ui.waitFor(t, func() bool { return strings.Contains(preview(), body) })
	}
}

// The padded tooltips still fit the smallest window of the tab.
func TestChatsTabLongTooltipFitsTheSmallestWindow(t *testing.T) {
	nodesRowTestApp(t)
	// The minimum size of the main window with the chats open.
	smallest := fyne.NewSize(510, 312)
	long := strings.Repeat("a long reason which wraps ", 8)
	lines := chatMessageTooltipStatus(chatMessageData{Message: domain.ChatMessage{
		ChatKey: "dm:!00000002", Direction: domain.MessageDirectionOut,
		Status: domain.MessageStatusFailed, StatusReason: long,
	}})

	got := widgets.NewTooltipBubble(chatMessageTooltipContent(lines)).MinSize()

	if got.Width > smallest.Width || got.Height > smallest.Height {
		t.Fatalf("tooltip of %v does not fit %v", got, smallest)
	}
}

// Both chats may have a message with the same packet ID.
func TestChatsTabReplyStaysInItsChat(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "dm:!00000002", DeviceMessageID: "11", Direction: domain.MessageDirectionIn,
		Body: "same ID", At: time.Now(),
	})
	// The tab has to know of it when the other chat opens.
	h.ui.waitFor(t, func() bool {
		return slices.ContainsFunc(h.parts().drawnItems, func(item chatListItem) bool { return item.PreviewText == "same ID" })
	})
	h.menu(t, "in alpha")["Reply"].Action()

	h.tapChat(t, "Bob")

	h.ui.waitFor(t, func() bool { return hasMessage(h.tab, "same ID") })
	if h.parts().replyToDeviceMessageID != "" {
		t.Fatal("expected the reply to stay behind")
	}

	h.tapChat(t, "Alpha")

	if h.parts().replyToDeviceMessageID != "11" || !h.replyShown() {
		t.Fatal("expected the reply to be back")
	}
}
