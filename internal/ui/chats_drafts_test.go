package ui

import (
	"errors"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

// The stored text is the typed one, not what goes out: nothing is trimmed, and
// Cyrillic stays as it is.
const (
	draftToBob   = "  Привет, Боб\n\tsecond line \n"
	draftToAlpha = "for alpha "
)

// assertComposer checks what the composer holds and replies to.
func (h *closeTestTab) assertComposer(t *testing.T, text, reply string) {
	t.Helper()
	parts := chatsTabParts(h.tab)
	if h.entry.Text != text || parts.replyToDeviceMessageID != reply {
		t.Fatalf("expected the text %q replying to %q, got %q replying to %q",
			text, reply, h.entry.Text, parts.replyToDeviceMessageID)
	}
	if h.composerShown() && !domain.IsRetiredKey(parts.selectedKey) && h.replyShown() != (reply != "") {
		t.Fatalf("expected the reply strip shown %t", reply != "")
	}
}

func (h *gateTestTab) draftBoth(t *testing.T) {
	t.Helper()
	h.tapChat(t, "Bob")
	h.menu(t, "from bob")["Reply"].Action()
	h.entry.SetText(draftToBob)
	h.tapChat(t, "Alpha")
	h.assertComposer(t, "", "")
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText(draftToAlpha)
}

func TestChatsTabEachChatKeepsItsDraft(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.draftBoth(t)

	for range 2 {
		h.tapChat(t, "Bob")
		h.assertComposer(t, draftToBob, "12")
		if h.window.Canvas().Focused() != fyne.Focusable(h.entry) {
			t.Fatal("expected the composer to have the focus")
		}
		if got, want := h.parts().composer.counter.Text, "33 / 200 B"; got != want {
			t.Fatalf("expected the bytes to be counted again, got %q", got)
		}
		h.tapChat(t, "Alpha")
		h.assertComposer(t, draftToAlpha, "11")
	}

	h.tapChat(t, "Bob")
	// The cursor is at the end, to go on typing there.
	if h.entry.CursorTextOffset() != len([]rune(draftToBob)) {
		t.Fatalf("expected the cursor at the end, got %d", h.entry.CursorTextOffset())
	}
	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)
	send := h.awaitSend(t)
	if send.chatKey != "dm:!00000002" || send.opts.ReplyToDeviceMessageID != "12" {
		t.Fatalf("unexpected send: %+v", send)
	}
	h.finish(t, send, nil)
	h.assertComposer(t, "", "")

	h.tapChat(t, "Alpha")
	h.assertComposer(t, draftToAlpha, "11")
	h.tapChat(t, "Bob")
	h.assertComposer(t, "", "")
}

func TestChatsTabEscKeepsTheTextOfACancelledReply(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("text")
	h.window.Canvas().Focus(h.entry)

	h.press(fyne.KeyEscape)
	h.assertComposer(t, "text", "")
	h.press(fyne.KeyEscape)
	h.assertClosed(t)
	h.assertComposer(t, "", "")

	h.tapChat(t, "Alpha")
	h.assertComposer(t, "text", "")
}

// A restored draft is not typing: it must not end the hold which protects a
// notice button pressed by key.
func TestChatsTabRestoringIsNotTyping(t *testing.T) {
	h := newGateTestTab(t)
	h.tapChat(t, "Bob")
	h.entry.SetText("hi")
	h.tapChat(t, "Alpha")
	notices := h.parts().notices
	notices.keyed = notices.now()

	h.tapChat(t, "Bob")

	if notices.keyed.IsZero() {
		t.Fatal("expected the hold to stay")
	}
}

// What was selected in one chat must not select the draft of another, which the
// next key would erase then.
func TestChatsTabRestoredDraftIsNotSelected(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.tapChat(t, "Bob")
	h.entry.SetText("to bob")
	h.tapChat(t, "Alpha")
	h.entry.SetText("to alpha")
	h.window.Canvas().Focus(h.entry)
	h.entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	if h.entry.SelectedText() != "to alpha" {
		t.Fatalf("expected the text to be selected, got %q", h.entry.SelectedText())
	}

	h.tapChat(t, "Bob")

	if selected := h.entry.SelectedText(); selected != "" {
		t.Fatalf("expected nothing to be selected, got %q", selected)
	}
	h.entry.TypedRune('!')
	h.assertComposer(t, "to bob!", "")
}

func TestChatsTabSendFinishedAfterASwitch(t *testing.T) {
	t.Run("success leaves the open chat alone", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		h.tapChat(t, "Bob")
		h.entry.SetText("same")
		h.tapChat(t, "Alpha")
		h.menu(t, "in alpha")["Reply"].Action()
		send := h.sendDraft(t, "same")
		h.tapChat(t, "Bob")
		h.assertComposer(t, "same", "")

		h.finish(t, send, nil)

		h.assertComposer(t, "same", "")
		h.tapChat(t, "Alpha")
		h.assertComposer(t, "", "")
		h.tapChat(t, "Bob")
		h.assertComposer(t, "same", "")
	})

	t.Run("success after coming back", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		h.menu(t, "in alpha")["Reply"].Action()
		send := h.sendDraft(t, "answer")
		h.tapChat(t, "Bob")
		h.tapChat(t, "Alpha")
		h.assertComposer(t, "answer", "11")

		h.finish(t, send, nil)

		h.assertComposer(t, "", "")
	})

	t.Run("a reply chosen since is kept", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		send := h.sendDraft(t, "answer")
		h.menu(t, "in alpha")["Reply"].Action()
		h.tapChat(t, "Bob")

		h.finish(t, send, nil)

		h.tapChat(t, "Alpha")
		h.assertComposer(t, "", "11")
	})

	t.Run("failure keeps the draft, and Retry works after coming back", func(t *testing.T) {
		h := newGateTestTab(t)
		h.ready()
		h.menu(t, "in alpha")["Reply"].Action()
		send := h.sendDraft(t, "answer")
		h.tapChat(t, "Bob")
		h.entry.SetText("to bob")

		h.finish(t, send, radio.ErrNotConnected)

		h.assertComposer(t, "to bob", "")
		if len(noticeTexts(h.tab)) != 0 {
			t.Fatalf("expected no notice in another chat, got %v", noticeTexts(h.tab))
		}
		h.tapChat(t, "Alpha")
		h.assertComposer(t, "answer", "11")
		if !h.retryShown(chatNoticeMessage) {
			t.Fatal("expected Retry")
		}
		h.parts().retry(chatNoticeMessage)
		again := h.awaitSend(t)
		if again.text != "answer" || again.opts.ReplyToDeviceMessageID != "11" {
			t.Fatalf("unexpected retry: %+v", again)
		}
	})
}

func TestChatsTabReplyWhoseOriginalIsGoneKeepsTheText(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("answer")
	h.tapChat(t, "Bob")
	// The store has no way to drop one message.
	draft := &h.parts().drafts.entries[0]
	draft.reply, draft.replyRow = "999", "gone"

	h.tapChat(t, "Alpha")

	h.assertComposer(t, "answer", "")
	expectNotices(t, h.tab, "Reply was cancelled: the original message is gone.")
}

func TestChatsTabReplyFollowsAnOriginalResentWhileAway(t *testing.T) {
	h := newResendTestTab(t)
	h.menu(t, "lost")["Reply"].Action()
	h.entry.SetText("answer")
	h.tapChat(t, "Bob")
	h.resent("31")
	// The tab has to know of the resend when the chat is opened again.
	h.ui.waitFor(t, func() bool {
		return slices.ContainsFunc(h.parts().shown.Messages("channel:0"), func(m domain.ChatMessage) bool {
			return m.DeviceMessageID == "31"
		})
	})

	h.tapChat(t, "Alpha")

	h.assertComposer(t, "answer", "31")
}

func TestChatsTabDraftSurvivesOpeningANewDM(t *testing.T) {
	requests := make(chan string)
	h := newMovesTestTab(t, movesTabOptions{openRequests: requests})
	h.replyTo(t, "in alpha")
	h.entry.SetText("for alpha")

	// As from Nodes, for a node without a chat yet.
	requests <- "dm:!00000005"
	requests <- ""
	h.ui.run()
	h.assertComposer(t, "for alpha", "1")
	h.store.UpsertChat(domain.Chat{Key: "dm:!00000005", Title: "Eve", Type: domain.ChatTypeDM})
	h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "dm:!00000005" })
	h.assertComposer(t, "", "")
	h.entry.SetText("for eve")

	h.tapChat(t, "Alpha")
	h.assertComposer(t, "for alpha", "1")
	requests <- "dm:!00000005"
	h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "dm:!00000005" })
	h.assertComposer(t, "for eve", "")
}

func TestChatsTabDraftsFollowTheirChannels(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.replyTo(t, "in alpha")
	h.entry.SetText("for alpha")
	h.tapChat(t, "Beta")
	h.entry.SetText("for beta")

	h.swap()
	h.awaitMessage(t, "channel:0", "beta again")
	h.assertComposer(t, "for beta", "")
	h.tapChat(t, "Alpha")
	h.assertComposer(t, "for alpha", "1")
}

func TestChatsTabDraftStaysWithARemovedChannel(t *testing.T) {
	// Without messages the removed channel has no chat left.
	for _, empty := range []bool{false, true} {
		h := newMovesTestTab(t, movesTabOptions{emptyAlpha: empty})
		h.tapChat(t, "Alpha")
		h.entry.SetText("for alpha")
		h.tapChat(t, "Beta")

		// Gamma takes the slot of Alpha.
		h.setChannels(testChannel{0, "Gamma"}, testChannel{1, "Beta"})
		h.ui.waitFor(t, func() bool { return h.listed("Gamma") })
		h.tapChat(t, "Gamma")
		h.assertComposer(t, "", "")
		h.entry.SetText("for gamma")

		// Alpha is back, in another slot.
		h.setChannels(testChannel{0, "Gamma"}, testChannel{1, "Beta"}, testChannel{2, "Alpha"})
		h.ui.waitFor(t, func() bool { return h.listed("Alpha") })
		h.tapChat(t, "Alpha")
		h.assertComposer(t, "for alpha", "")
		h.tapChat(t, "Gamma")
		h.assertComposer(t, "for gamma", "")
	}
}

func TestChatsTabDeletedChatLosesItsDraft(t *testing.T) {
	const eve = "dm:!00000005"
	// The chat can be back before the tab has redrawn.
	for _, open := range []bool{true, false} {
		h := newMovesTestTab(t, movesTabOptions{deleteChat: func(store *domain.ChatStore, key string) error {
			store.DeleteChat(key)
			store.UpsertChat(domain.Chat{Key: key, Title: "Eve", Type: domain.ChatTypeDM})

			return nil
		}})
		h.store.UpsertChat(domain.Chat{Key: eve, Title: "Eve", Type: domain.ChatTypeDM})
		h.ui.waitFor(t, func() bool { return h.listed("Eve") })
		h.tapChat(t, "Eve")
		h.entry.SetText("secret")
		if !open {
			h.tapChat(t, "Alpha")
		}

		h.parts().deleteChat(eve)
		h.ui.run()
		h.tapChat(t, "Alpha")
		h.tapChat(t, "Eve")

		h.assertComposer(t, "", "")
	}
}

func TestChatsTabClearedDatabaseLosesDrafts(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.entry.SetText("for alpha")
	h.tapChat(t, "Beta")
	h.replyTo(t, "in beta")
	h.entry.SetText("for beta")

	// The channels are back before the next redraw.
	h.store.Reset()
	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.awaitMessage(t, "channel:1", "news")

	h.assertComposer(t, "", "")
	h.tapChat(t, "Alpha")
	h.assertComposer(t, "", "")
}

// newMergeTestTab has two chats of one channel which is in two slots, each with
// a draft. Removing the second slot merges their histories.
func newMergeTestTab(t *testing.T) (*movesTestTab, func()) {
	t.Helper()
	h := newMovesTestTab(t, movesTabOptions{})
	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"}, testChannel{2, "Beta"})
	h.ui.waitFor(t, func() bool { return h.drawnKey("channel:2") })
	h.parts().openChat("channel:1", chatOpenChosen)
	h.entry.SetText("first")
	h.parts().openChat("channel:2", chatOpenChosen)
	h.entry.SetText("second")

	return h, func() {
		h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
		h.ui.waitFor(t, func() bool { return !h.drawnKey("channel:2") })
	}
}

func (h *movesTestTab) drawnKey(key string) bool { return hasChat(h.parts().chats, key) }

func TestChatsTabMergedHistoriesKeepBothDrafts(t *testing.T) {
	t.Run("the open one stays, the other follows a send", func(t *testing.T) {
		h, merge := newMergeTestTab(t)

		merge()

		h.assertComposer(t, "second", "")
		expectNotices(t, h.tab, chatDraftKeptNotice)
		// Deleting does not bring the other one in.
		h.entry.SetText("")
		// Another list of channels redraws the chat.
		h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"}, testChannel{2, "Gamma"})
		h.ui.waitFor(t, func() bool { return h.listed("Gamma") })
		h.assertComposer(t, "", "")

		h.send(t, "second")
		h.ui.waitFor(t, func() bool { return h.entry.Text == "first" })
		expectNotices(t, h.tab)
	})

	t.Run("it follows when the chat is opened empty", func(t *testing.T) {
		h, merge := newMergeTestTab(t)
		merge()
		h.entry.SetText("")

		h.tapChat(t, "Alpha")
		h.tapChat(t, "Beta")

		h.assertComposer(t, "first", "")
		expectNotices(t, h.tab)
	})

	t.Run("the newer one of two closed chats", func(t *testing.T) {
		h, merge := newMergeTestTab(t)
		h.tapChat(t, "Alpha")

		merge()
		h.tapChat(t, "Beta")

		h.assertComposer(t, "second", "")
		expectNotices(t, h.tab, chatDraftKeptNotice)
		h.tapChat(t, "Alpha")
		h.tapChat(t, "Beta")
		h.assertComposer(t, "second", "")
	})

	t.Run("an empty open chat takes the one which arrives", func(t *testing.T) {
		h, merge := newMergeTestTab(t)
		h.parts().openChat("channel:1", chatOpenChosen)
		h.entry.SetText("")

		merge()

		h.assertComposer(t, "second", "")
		expectNotices(t, h.tab)
	})

	t.Run("a send finished after the merge", func(t *testing.T) {
		h, merge := newMergeTestTab(t)
		h.hold = make(chan radio.SendResult, 1)
		// The draft of the first slot is submitted, then the second one is open.
		h.parts().openChat("channel:1", chatOpenChosen)
		fynetest.Tap(h.sendButton())
		h.awaitSent(t)
		h.parts().openChat("channel:2", chatOpenChosen)
		merge()
		h.assertComposer(t, "second", "")
		expectNotices(t, h.tab, chatDraftKeptNotice)

		h.hold <- radio.SendResult{}
		h.ui.waitFor(t, func() bool { return !h.parts().isSending })

		h.assertComposer(t, "second", "")
		if len(h.parts().drafts.entries) != 0 {
			t.Fatal("expected the sent draft to be gone")
		}
		expectNotices(t, h.tab)
	})
}

func TestChatsTabForgetsTheDraftOfAChatGoneFromTheStore(t *testing.T) {
	h := newGateTestTab(t)
	h.tapChat(t, "Bob")
	h.entry.SetText("for bob")
	h.tapChat(t, "Alpha")

	h.store.DeleteChat("dm:!00000002")
	h.ui.waitFor(t, func() bool { return !h.listed("Bob") })

	if got := len(h.parts().drafts.entries); got != 0 {
		t.Fatalf("expected the draft to be gone, %d left", got)
	}
}

func TestChatsTabReplyKeepsItsNodeInTheDraft(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	action := actionOn(t, h.tab, "Reply")
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("answer")
	h.tapChat(t, "Bob")
	h.node = otherNode
	h.menu(t, "from bob")["Reply"].Action()
	h.tapChat(t, "Alpha")

	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)

	h.expectNodeRefusal(t, action)
}

// The entry keeps selecting across a change of its text, so without care the
// first letter typed after Ctrl+A and Enter would select the next one.
func TestChatsTabTypingAfterSendingASelectedText(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.entry.SetText("hello")
	h.window.Canvas().Focus(h.entry)
	h.entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	h.press(fyne.KeyReturn)
	h.finish(t, h.awaitSend(t), nil)

	h.entry.TypedRune('a')
	h.entry.TypedRune('b')

	h.assertComposer(t, "ab", "")
}

func TestChatsTabDeleteWhichFailsAfterDeleting(t *testing.T) {
	for _, open := range []bool{true, false} {
		h := newMovesTestTab(t, movesTabOptions{deleteChat: func(store *domain.ChatStore, key string) error {
			store.DeleteChat(key)

			return errors.New("save config")
		}})
		h.entry.SetText("for alpha")
		h.removeAlpha(t)
		h.parts().openChatNotice("about alpha")
		key := h.parts().selectedKey
		if !open {
			h.tapChat(t, "Beta")
		}

		h.parts().deleteChat(key)
		h.ui.run()
		h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
		h.ui.waitFor(t, func() bool { return h.drawnKey("channel:0") })
		h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())
		h.tapChat(t, "Alpha")

		h.assertComposer(t, "", "")
		expectNotices(t, h.tab)
	}
}

func TestChatsTabTellsAboutAKeptDraftAgain(t *testing.T) {
	// What takes the place of the notice, and how that goes.
	for name, replace := range map[string]func(*movesTestTab){
		"failed send": func(h *movesTestTab) {
			h.sendErr = errors.New("unplugged")
			h.send(t, "second")
			h.ui.waitFor(t, func() bool { return !h.parts().isSending })
		},
		"cancelled reply": func(h *movesTestTab) {
			h.parts().openChatNotice("Reply was cancelled: the original message is gone.")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, merge := newMergeTestTab(t)
			merge()
			replace(h)
			if got := noticeTexts(h.tab); len(got) != 1 || got[0] == chatDraftKeptNotice {
				t.Fatalf("expected the other notice, got %q", got)
			}

			h.parts().dismissNotice(chatNoticeMessage)

			expectNotices(t, h.tab, chatDraftKeptNotice)
			h.parts().dismissNotice(chatNoticeMessage)
			expectNotices(t, h.tab)
			// The draft is still there, and told about when the chat is opened again.
			h.tapChat(t, "Alpha")
			h.tapChat(t, "Beta")
			expectNotices(t, h.tab, chatDraftKeptNotice)
		})
	}
}

func TestChatsTabClearedDatabaseTakesTheKeptDraftNotice(t *testing.T) {
	h, merge := newMergeTestTab(t)
	merge()
	expectNotices(t, h.tab, chatDraftKeptNotice)

	// As a refresh which finds the same chats and messages, and redraws nothing.
	h.store.Reset()
	h.parts().dropDraftsAfterReset()

	expectNotices(t, h.tab)
}

func TestChatsTabHoldsASendRightAfterAKeptDraftAppears(t *testing.T) {
	h, merge := newMergeTestTab(t)
	merge()
	clock := useManualClock(h.tab)
	h.send(t, "second")
	h.ui.waitFor(t, func() bool { return h.entry.Text == "first" && !h.parts().isSending })

	// The second click of a pair, and a second Enter.
	fynetest.Tap(h.sendButton())
	h.window.Canvas().Focus(h.entry)
	h.press(fyne.KeyReturn)

	if len(h.sent) != 0 || h.parts().isSending || h.entry.Text != "first" {
		t.Fatalf("expected the kept draft to stay, got %q", h.entry.Text)
	}
	clock.settle()
	fynetest.Tap(h.sendButton())
	h.awaitSent(t)
}

func TestChatsTabSendsAtOnceInTheNextChat(t *testing.T) {
	h, merge := newMergeTestTab(t)
	h.tapChat(t, "Alpha")
	h.entry.SetText("for alpha")
	h.parts().openChat("channel:2", chatOpenChosen)
	merge()
	useManualClock(h.tab)
	h.send(t, "second")
	h.ui.waitFor(t, func() bool { return h.entry.Text == "first" && !h.parts().isSending })

	h.tapChat(t, "Alpha")
	fynetest.Tap(h.sendButton())

	h.awaitSent(t)
}

func TestChatsTabRemovedChannelDoesNotPromiseItsKeptDraft(t *testing.T) {
	h, merge := newMergeTestTab(t)
	merge()
	expectNotices(t, h.tab, chatDraftKeptNotice)

	h.setChannels(testChannel{0, "Alpha"})
	h.ui.waitFor(t, func() bool { return domain.IsRetiredKey(h.parts().selectedKey) })
	expectNotices(t, h.tab)

	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "channel:1" })
	h.assertComposer(t, "second", "")
	expectNotices(t, h.tab, chatDraftKeptNotice)
}
