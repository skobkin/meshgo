package ui

import (
	"errors"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

func TestChatNoticeBook(t *testing.T) {
	store := domain.NewChatStore()
	store.Load([]domain.Chat{{Key: "channel:0"}, {Key: "dm:a"}}, nil)
	book := chatNoticeBook{store: store}
	put := func(key string, kind chatNoticeKind, text string) {
		book.put(chatNoticeEntry{chatKey: key, kind: kind, text: text})
	}
	texts := func() []string {
		var got []string
		for _, e := range book.entries {
			got = append(got, e.text)
		}
		slices.Sort(got)

		return got
	}
	expect := func(want ...string) {
		t.Helper()
		if got := texts(); !slices.Equal(got, want) {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}

	put("channel:0", chatNoticeMessage, "a")
	put("channel:0", chatNoticeMessage, "b")
	put("channel:0", chatNoticeReaction, "c")
	put("dm:a", chatNoticeMessage, "d")
	put("dm:gone", chatNoticeMessage, "e")
	put("retired:1", chatNoticeMessage, "f")
	expect("b", "c", "d", "e", "f")

	book.remove("channel:0", 0, chatNoticeMessage)
	expect("c", "d", "e", "f")

	// A removed channel may come back.
	book.prune()
	expect("c", "d", "f")

	book.removeChat("retired:1")
	expect("c", "d")
}

func TestChatsTabForgetsTheNoticesOfDeletedChats(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	failure := chatNoticeEntry{chatKey: "dm:!00000002", kind: chatNoticeMessage, text: "boom", cause: errors.New("boom")}
	h.parts().addNotice(failure)

	h.store.DeleteChat("dm:!00000002")
	h.ui.waitFor(t, func() bool { return len(h.parts().book.entries) == 0 })

	// A failure which arrives late.
	h.parts().addNotice(failure)
	if got := len(h.parts().book.entries); got != 0 {
		t.Fatalf("expected no notice for a deleted chat, got %d", got)
	}
}

func TestChatsTabForgetsTheNoticesOfAChatItDeletes(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{deleteChat: func(store *domain.ChatStore, key string) error {
		store.DeleteChat(key)

		return nil
	}})
	h.removeAlpha(t)
	h.parts().openChatNotice("refused")
	removed := h.parts().selectedKey

	h.parts().deleteChat(removed)

	if got := len(h.parts().book.entries); got != 0 {
		t.Fatalf("expected the notices to go with the history, got %d", got)
	}
	h.ui.waitFor(t, h.noChatShown)
}

func TestChatsTabRefusalKeepsTheFailure(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.parts().openChatNotice("first refusal")
	h.parts().openChatNotice("second refusal")
	if got := noticeTexts(h.tab); !slices.Equal(got, []string{"second refusal"}) {
		t.Fatalf("expected a refusal to take the place of another, got %v", got)
	}

	h.parts().addNotice(chatNoticeEntry{
		chatKey: "channel:0", kind: chatNoticeMessage, text: "Send failed: boom", cause: errors.New("boom"),
	})
	h.parts().openChatNotice("third refusal")

	if got := noticeTexts(h.tab); !slices.Equal(got, []string{"Send failed: boom"}) {
		t.Fatalf("expected the failure to stay, got %v", got)
	}

	list, _ := h.lists(t)
	h.window.Canvas().Focus(list)
	h.parts().dismissNotice(chatNoticeMessage)
	if h.focusedOn() != fyne.Focusable(list) {
		t.Fatalf("expected a dismissal to leave the focus, got %T", h.focusedOn())
	}
}

func TestChatsTabFailedReactionBelongsToItsChat(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Add reaction"].Action()
	fynetest.Tap(pickerButton(t, h.window, defaultReactionEmojis[1]))
	send := h.awaitSend(t)

	h.tapChat(t, "Bob")
	h.finish(t, send, errors.New("boom"))

	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected no notice in another chat, got %v", got)
	}
	h.tapChat(t, "Alpha")
	if got := noticeTexts(h.tab); !slices.Equal(got, []string{actionOn(t, h.tab, "Reaction") + " may not have been sent: boom."}) {
		t.Fatalf("expected the notice in its chat, got %v", got)
	}
}

func TestChatsTabReplyAfterASend(t *testing.T) {
	tests := []struct {
		name string
		// meanwhile happens while the reply is on its way.
		meanwhile func(t *testing.T, h *movesTestTab)
		kept      bool
	}{
		{name: "cleared", meanwhile: func(*testing.T, *movesTestTab) {}},
		{name: "cleared after a move", meanwhile: func(t *testing.T, h *movesTestTab) {
			h.swap()
			h.ui.waitFor(t, func() bool { return h.parts().selectedKey == "channel:1" })
		}},
		{name: "another one chosen", kept: true, meanwhile: func(t *testing.T, h *movesTestTab) {
			h.store.AppendMessage(incomingMessage("channel:0", "3", "also alpha", time.Now().Add(time.Hour)))
			h.awaitMessage(t, "channel:0", "also alpha")
			h.replyTo(t, "also alpha")
		}},
		// Packet IDs may repeat between chats.
		{name: "in another chat", kept: true, meanwhile: func(t *testing.T, h *movesTestTab) {
			h.store.AppendMessage(incomingMessage("channel:1", "1", "same id", time.Now().Add(time.Hour)))
			h.ui.waitFor(t, func() bool { return h.previewShown("same id") })
			h.tapChat(t, "Beta")
			h.replyTo(t, "same id")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.hold = make(chan radio.SendResult, 1)
			h.replyTo(t, "in alpha")
			h.send(t, "hello")

			tc.meanwhile(t, h)
			h.hold <- radio.SendResult{}
			h.ui.waitFor(t, func() bool { return !h.parts().isSending })

			if h.replyShown() != tc.kept {
				t.Fatalf("expected the reply kept %v", tc.kept)
			}
		})
	}
}

// A send must not take the focus from where the user has put it.
func TestChatsTabFinishedSendLeavesTheFocus(t *testing.T) {
	for _, err := range []error{nil, errors.New("boom")} {
		h := newMovesTestTab(t, movesTabOptions{})
		h.hold = make(chan radio.SendResult, 1)
		h.send(t, "hello")
		list, _ := h.lists(t)
		h.window.Canvas().Focus(list)

		h.hold <- radio.SendResult{Err: err}
		h.ui.waitFor(t, func() bool { return !h.parts().isSending })

		if h.focusedOn() != fyne.Focusable(list) {
			t.Fatalf("%v: expected the list to keep the focus, got %T", err, h.focusedOn())
		}
	}
}

func TestChatsTabOtherChatKeepsTheFocusDuringASend(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.hold = make(chan radio.SendResult, 1)
	h.send(t, "hello")
	h.tapChat(t, "Beta")

	// A redraw of the store, while nothing can be typed yet.
	h.store.AppendMessage(incomingMessage("channel:1", "9", "news", time.Now().Add(time.Hour)))
	h.awaitMessage(t, "channel:1", "news")

	if h.focusedOn() != fyne.Focusable(h.entry) {
		t.Fatalf("expected the composer of the chosen chat to keep the focus, got %T", h.focusedOn())
	}
}

func TestChatsTabNoticeInARemovedChannel(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.tapChat(t, "Gone")
	right := h.parts().right
	bare := right.Objects[1].Size().Height

	h.parts().openChatNotice("refused")

	if got := noticeTexts(h.tab); !slices.Equal(got, []string{"refused"}) {
		t.Fatalf("expected the notice, got %v", got)
	}
	// The messages make room.
	if right.Objects[1].Size().Height >= bare {
		t.Fatalf("expected less room for the messages, got %v of %v", right.Objects[1].Size().Height, bare)
	}
	list, _ := h.lists(t)
	h.window.Canvas().Focus(list)
	h.parts().dismissNotice(chatNoticeMessage)

	if h.parts().composerArea.Visible() || right.Objects[1].Size().Height != bare {
		t.Fatalf("expected the area of the notice to go")
	}
	if h.focusedOn() != fyne.Focusable(list) {
		t.Fatalf("expected the focus to stay, got %T", h.focusedOn())
	}
}

func TestChatsTabComposerLayout(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	parts := h.parts()
	composerTop := func() float32 { return parts.composer.Position().Y }

	// Under the divider only.
	if got := composerTop(); got != 1 {
		t.Fatalf("expected the composer under the divider, at %v", got)
	}
	parts.openChatNotice("refused")
	if parts.notices.Position().Y != 1 || composerTop() != 1+parts.notices.Size().Height {
		t.Fatalf("expected no gaps, got notices at %v and composer at %v", parts.notices.Position().Y, composerTop())
	}

	tooltips := h.tab.(*chatsTabWidget).content.Objects[2]
	h.entry.SetText("hi")
	h.sendButton().MouseIn(&desktop.MouseEvent{})
	if tooltipText(tooltips) == "" {
		t.Fatal("expected a tooltip of the composer")
	}
	h.tab.Hide()
	if got := tooltipText(tooltips); got != "" {
		t.Fatalf("expected the tooltip to go with the tab, got %q", got)
	}
}

func TestChatsTabReplyStrip(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	name := "Ann"
	h := newMovesTestTab(t, movesTabOptions{messageBus: messageBus, nodeName: func(string) string { return name }})
	strip := composerOf(h.tab).strip
	message := incomingMessage("channel:0", "5", "signed", time.Now().Add(time.Hour))
	message.MetaJSON = `{"from":"!00000009"}`
	h.store.AppendMessage(message)
	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: "6", Direction: domain.MessageDirectionOut, Body: " ",
		At: time.Now().Add(2 * time.Hour),
	})
	h.ui.waitFor(t, func() bool { return len(h.parts().shown.Messages("channel:0")) == 3 })
	fynetest.LaidOutObjects(h.tab)

	list, _ := h.lists(t)
	h.window.Canvas().Focus(list)
	h.replyTo(t, "signed")
	if strip.reply.Sender != "Ann" || strip.reply.SenderID != "!00000009" {
		t.Fatalf("unexpected sender %q %q", strip.reply.Sender, strip.reply.SenderID)
	}
	if h.focusedOn() != fyne.Focusable(h.entry) {
		t.Fatalf("expected the composer to get the focus, got %T", h.focusedOn())
	}

	name = "Bob"
	h.ui.waitFor(t, func() bool {
		publishNodeStoreChanged(messageBus, 200)
		h.ui.run()

		return strip.reply.Sender == "Bob"
	})

	h.parts().replyToDeviceMessageID = "6"
	h.parts().refreshReplyIndicator()
	if strip.reply.Sender != "You" || strip.reply.Text != "(empty)" {
		t.Fatalf("unexpected reply %q %q", strip.reply.Sender, strip.reply.Text)
	}

	h.removeAlpha(t)
	if strip.Visible() {
		t.Fatal("expected no reply in a removed channel")
	}
}

func TestChatsTabKeysOfTheComposerArea(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})

	h.entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})
	if !h.replyShown() {
		t.Fatal("expected Ctrl+R in the composer to reply")
	}

	h.parts().openChatNotice("refused")
	h.window.Canvas().Focus(h.parts().notices.shown[0].dismiss)
	h.press(fyne.KeyEscape)

	if h.replyShown() {
		t.Fatal("expected Escape on a notice to cancel the reply")
	}
	h.assertOpen(t)
}
