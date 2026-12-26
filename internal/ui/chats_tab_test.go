package ui

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
)

type sendTextFunc func(chatKey string, text string, opts radio.TextSendOptions) <-chan radio.SendResult

func (f sendTextFunc) SendText(chatKey string, text string, opts radio.TextSendOptions) <-chan radio.SendResult {
	return f(chatKey, text, opts)
}

func TestPrepareOutgoingText(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		compact bool
		want    string
		bytes   int
	}{
		{name: "empty", input: " \n\t ", compact: true, want: "", bytes: 0},
		{name: "trim disabled", input: "  А test  ", want: "А test", bytes: 7},
		{name: "trim enabled", input: "  А test  ", compact: true, want: "A test", bytes: 6},
		{name: "disabled boundary", input: strings.Repeat("x", 200), want: strings.Repeat("x", 200), bytes: 200},
		{name: "enabled effective boundary", input: strings.Repeat("А", 200), compact: true, want: strings.Repeat("A", 200), bytes: 200},
		{name: "disabled oversized", input: strings.Repeat("А", 101), want: strings.Repeat("А", 101), bytes: 202},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := prepareOutgoingText(tc.input, tc.compact)
			if got.body != tc.want {
				t.Fatalf("expected body %q, got %q", tc.want, got.body)
			}
			if got.byteCount != tc.bytes {
				t.Fatalf("expected %d bytes, got %d", tc.bytes, got.byteCount)
			}
		})
	}
}

func TestChatsTabCompactCyrillicComposerBehavior(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	tests := []struct {
		name        string
		input       string
		enabled     bool
		wantBody    string
		wantSend    bool
		wantCounter string
	}{
		{
			name:        "transformed text is sent",
			input:       "  АаЗ  ",
			enabled:     true,
			wantBody:    "Aa3",
			wantSend:    true,
			wantCounter: "3 / 200 B",
		},
		{
			name:        "oversized original accepted when effective body fits",
			input:       strings.Repeat("А", 200),
			enabled:     true,
			wantBody:    strings.Repeat("A", 200),
			wantSend:    true,
			wantCounter: "200 / 200 B",
		},
		{
			name:        "disabled optimization rejects oversized text",
			input:       strings.Repeat("А", 101),
			enabled:     false,
			wantSend:    false,
			wantCounter: "202 / 200 B",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ui := useQueuedUI(t)
			sent := make(chan string, 1)
			store := domain.NewChatStore()
			store.Load(
				[]domain.Chat{{Key: "ch:general", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: time.Now()}},
				map[string][]domain.ChatMessage{},
			)
			drainChatChanges(store)
			tab := newChatsTab(chatsTabOptions{
				Store: store,
				Sender: sendTextFunc(func(_ string, text string, _ radio.TextSendOptions) <-chan radio.SendResult {
					sent <- text
					result := make(chan radio.SendResult, 1)
					result <- radio.SendResult{}
					close(result)

					return result
				}),
				SelectedKey:     "ch:general",
				CompactCyrillic: func() bool { return tc.enabled },
			})
			_ = fynetest.NewTempWindow(t, tab)
			ui.run()
			entry := composerOf(tab).entry
			entry.SetText(tc.input)
			if counter := composerOf(tab).counter; !counter.Visible() || counter.Text != tc.wantCounter {
				t.Fatalf("expected counter %q", tc.wantCounter)
			}

			fynetest.Tap(composerOf(tab).send)
			select {
			case got := <-sent:
				if !tc.wantSend {
					t.Fatalf("unexpected send with body %q", got)
				}
				if got != tc.wantBody {
					t.Fatalf("expected sent body %q, got %q", tc.wantBody, got)
				}
				// The completion must not run after the test.
				ui.waitFor(t, func() bool { return !chatsTabParts(tab).isSending })
			case <-time.After(time.Second):
				if tc.wantSend {
					t.Fatalf("expected message to be sent")
				}
			}
		})
	}
}

func TestChatsTabSendReadsCurrentCompactCyrillicPreference(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	enabled := false
	sent := make(chan string, 1)
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "ch:general", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(store)
	tab := newChatsTab(chatsTabOptions{
		Store: store,
		Sender: sendTextFunc(func(_ string, text string, _ radio.TextSendOptions) <-chan radio.SendResult {
			sent <- text
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{}
			close(result)

			return result
		}),
		SelectedKey:     "ch:general",
		CompactCyrillic: func() bool { return enabled },
	})
	_ = fynetest.NewTempWindow(t, tab)
	ui.run()
	entry := composerOf(tab).entry
	entry.SetText("А")
	if counter := composerOf(tab).counter; !counter.Visible() || counter.Text != "2 / 200 B" {
		t.Fatalf("expected disabled preference to count original bytes")
	}

	enabled = true
	fynetest.Tap(composerOf(tab).send)

	select {
	case got := <-sent:
		if got != "A" {
			t.Fatalf("expected current preference to transform body, got %q", got)
		}
		ui.waitFor(t, func() bool { return !chatsTabParts(tab).isSending })
	case <-time.After(time.Second):
		t.Fatalf("expected message to be sent")
	}
}

// chatPreviewOf is the second line of the row which the tab makes for a chat
// with these messages.
func chatPreviewOf(messages []domain.ChatMessage, nodeName func(string) string) string {
	chat := domain.Chat{Key: "channel:0", Type: domain.ChatTypeChannel}
	tab := &chatsTab{
		shown:    shownChats{messages: map[string][]domain.ChatMessage{chat.Key: messages}},
		nodeName: nodeName,
	}

	return chatListPreview(chatListItemFor(tab.chatFacts(chat)))
}

func TestChatPreview(t *testing.T) {
	alice := func(string) string { return "Alice" }
	incoming := domain.ChatMessage{
		DeviceMessageID: "100", Direction: domain.MessageDirectionIn, Body: "hello", MetaJSON: `{"from":"!1234abcd"}`,
	}
	reaction := domain.ChatMessage{
		DeviceMessageID: "101", Direction: domain.MessageDirectionIn, Body: "👍",
		ReplyToDeviceMessageID: "100", Emoji: 1, MetaJSON: `{"from":"!1234abcd"}`,
	}
	for _, tc := range []struct {
		name     string
		messages []domain.ChatMessage
		want     string
	}{
		{name: "empty", want: "No messages yet"},
		{
			name:     "outgoing",
			messages: []domain.ChatMessage{{Direction: domain.MessageDirectionOut, Body: "  hello there  "}},
			want:     "You · hello there",
		},
		{name: "resolved sender", messages: []domain.ChatMessage{incoming}, want: "Alice · hello"},
		{name: "reaction ignored", messages: []domain.ChatMessage{incoming, reaction}, want: "Alice · hello"},
	} {
		if got := chatPreviewOf(tc.messages, alice); got != tc.want {
			t.Errorf("%s: unexpected preview %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMessageTextParts_IncomingWithSender(t *testing.T) {
	sender, body, hasSender := messageTextParts(
		domain.ChatMessage{Direction: domain.MessageDirectionIn, Body: "hello"},
		messageMeta{From: "!1234abcd"},
		true,
		func(nodeID string) string {
			if nodeID != "!1234abcd" {
				t.Fatalf("unexpected node id: %q", nodeID)
			}

			return "Alice"
		},
		nil,
	)
	if sender != "Alice" || body != "hello" || !hasSender {
		t.Fatalf("unexpected parts: sender=%q body=%q hasSender=%v", sender, body, hasSender)
	}
}

func TestChatIndexByKey(t *testing.T) {
	chats := []domain.Chat{
		{Key: "dm:alice"},
		{Key: "ch:1"},
		{Key: "ch:2"},
	}

	if got := chatIndexByKey(chats, "ch:1"); got != 1 {
		t.Fatalf("unexpected index for ch:1: %d", got)
	}
	if got := chatIndexByKey(chats, "missing"); got != -1 {
		t.Fatalf("unexpected index for missing key: %d", got)
	}
	if got := chatIndexByKey(chats, ""); got != -1 {
		t.Fatalf("unexpected index for empty key: %d", got)
	}
}

func TestChatReadMarkOf(t *testing.T) {
	base := time.Date(2026, 2, 11, 12, 0, 0, 0, time.UTC)
	messages := []domain.ChatMessage{
		{Direction: domain.MessageDirectionOut, At: base.Add(1 * time.Minute)},
		{Direction: domain.MessageDirectionIn, At: base.Add(2 * time.Minute)},
		{Direction: domain.MessageDirectionIn, At: base.Add(5 * time.Minute)},
	}

	got := chatReadMarkOf(messages)
	want := base.Add(5 * time.Minute)
	if !got.at.Equal(want) || len(got.latest) != 1 {
		t.Fatalf("unexpected read mark: got %+v want %v", got, want)
	}
}

func TestChatUnreadByKeyAndMarkRead(t *testing.T) {
	base := time.Date(2026, 2, 11, 12, 0, 0, 0, time.UTC)
	chats := []domain.Chat{
		{Key: "ch:1", Title: "One", Type: domain.ChatTypeChannel},
		{Key: "ch:2", Title: "Two", Type: domain.ChatTypeChannel},
	}
	store := domain.NewChatStore()
	store.Load(chats, map[string][]domain.ChatMessage{
		"ch:1": {
			{ChatKey: "ch:1", Direction: domain.MessageDirectionIn, Body: "hello", At: base},
		},
		"ch:2": {
			{ChatKey: "ch:2", Direction: domain.MessageDirectionOut, Body: "out", At: base},
		},
	})

	read := initialReadIncomingByChat(store, chats)
	unread := chatUnreadByKey(store, chats, read)
	if unread["ch:1"] {
		t.Fatalf("chat ch:1 should be read initially")
	}
	if unread["ch:2"] {
		t.Fatalf("chat ch:2 should be read initially")
	}

	store.AppendMessage(domain.ChatMessage{
		ChatKey:   "ch:1",
		Direction: domain.MessageDirectionIn,
		Body:      "new",
		At:        base.Add(10 * time.Minute),
		MetaJSON:  `{"from":"!abcd1234"}`,
	})

	unread = chatUnreadByKey(store, chats, read)
	if !unread["ch:1"] {
		t.Fatalf("chat ch:1 should be unread after new incoming message")
	}

	markChatRead(store, read, "ch:1")
	unread = chatUnreadByKey(store, chats, read)
	if unread["ch:1"] {
		t.Fatalf("chat ch:1 should be read after markChatRead")
	}
}
func TestChatUnreadWithinTheSecondOfAReadMessage(t *testing.T) {
	at := time.Unix(100, 0)
	message := func(id string) domain.ChatMessage { return incomingMessage("dm:a", id, "text "+id, at) }
	store := domain.NewChatStore()
	store.AppendMessage(message("1"))
	chats := store.ChatListSorted()
	read := initialReadIncomingByChat(store, chats)
	unread := func() bool { return chatUnreadByKey(store, chats, read)["dm:a"] }
	if unread() {
		t.Fatal("expected the chat to start as read")
	}

	store.UpdateMessageStatusByDeviceID("1", domain.MessageStatusFailed, "reason")
	store.AppendMessage(domain.ChatMessage{ChatKey: "dm:a", DeviceMessageID: "9", Direction: domain.MessageDirectionOut, At: at})
	store.UpdateMessageStatusByDeviceID("9", domain.MessageStatusAcked, "")
	// The same packet again, heard later.
	again := message("1")
	again.At = at.Add(time.Second)
	store.AppendMessage(again)
	if unread() {
		t.Fatal("expected no new message")
	}

	markChatRead(store, read, "dm:a")
	for _, id := range []string{"2", "3"} {
		next := message(id)
		next.At = again.At
		store.AppendMessage(next)
		if !unread() {
			t.Fatalf("expected message %s to be unread", id)
		}
		markChatRead(store, read, "dm:a")
		if unread() {
			t.Fatalf("expected message %s to be read", id)
		}
	}
}

// Read chats which become one stay read, and what comes within the same second
// is new.
func TestChatUnreadAfterAMergeWithinASecond(t *testing.T) {
	at := time.Unix(100, 0)
	store := domain.NewChatStore()
	store.AppendMessage(incomingMessage("channel:0", "1", "one", at))
	store.AppendMessage(incomingMessage("channel:1", "2", "two", at))
	read := initialReadIncomingByChat(store, store.ChatListSorted())
	unread := map[string]bool{"channel:0": false, "channel:1": false}
	store.ApplyChannelPlan(domain.ChannelPlan{Moves: []domain.ChatKeyMove{{From: "channel:1", To: "channel:0"}}})

	read = followReadMarks(read, unread, map[string]string{"channel:1": "channel:0"})

	if chatUnreadByKey(store, store.ChatListSorted(), read)["channel:0"] {
		t.Fatal("expected the merged chat to be read")
	}
	store.AppendMessage(domain.ChatMessage{
		ChatKey: "channel:0", ChatRevision: 1, DeviceMessageID: "3", Direction: domain.MessageDirectionIn, Body: "three", At: at,
	})
	if !chatUnreadByKey(store, store.ChatListSorted(), read)["channel:0"] {
		t.Fatal("expected the new message to be unread")
	}
}


func TestMessageStatusTooltipText_Outgoing(t *testing.T) {
	tests := []struct {
		name    string
		message domain.ChatMessage
		hint    string
	}{
		{name: "pending", message: domain.ChatMessage{Direction: domain.MessageDirectionOut, Status: domain.MessageStatusPending}, hint: messageStatusPendingTooltipText},
		{name: "sent channel", message: domain.ChatMessage{Direction: domain.MessageDirectionOut, Status: domain.MessageStatusSent, ChatKey: "channel:0"}, hint: messageStatusSentChannelTooltipText},
		{name: "sent dm", message: domain.ChatMessage{Direction: domain.MessageDirectionOut, Status: domain.MessageStatusSent, ChatKey: "dm:!abcd1234"}, hint: messageStatusSentDMTooltipText},
		{name: "acked channel", message: domain.ChatMessage{Direction: domain.MessageDirectionOut, Status: domain.MessageStatusAcked, ChatKey: "channel:0"}, hint: messageStatusAckedChannelTooltipText},
		{name: "acked dm", message: domain.ChatMessage{Direction: domain.MessageDirectionOut, Status: domain.MessageStatusAcked, ChatKey: "dm:!abcd1234"}, hint: messageStatusAckedDMTooltipText},
		{name: "failed", message: domain.ChatMessage{Direction: domain.MessageDirectionOut, Status: domain.MessageStatusFailed}, hint: messageStatusFailedTooltipText},
	}
	for _, tc := range tests {
		if got := messageStatusTooltipText(tc.message); got != tc.hint {
			t.Fatalf("%s: expected tooltip %q, got %q", tc.name, tc.hint, got)
		}
	}
}

func TestMessageStatusTooltipText_IncomingHidden(t *testing.T) {
	got := messageStatusTooltipText(domain.ChatMessage{
		Direction: domain.MessageDirectionIn,
		Status:    domain.MessageStatusAcked,
	})
	if got != "" {
		t.Fatalf("unexpected incoming tooltip %q", got)
	}
}

func TestChatsTabSendFailureShowsStatusAndKeepsEntryText(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "ch:general", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(store)

	tab := newChatsTab(chatsTabOptions{
		Store: store,
		Sender: sendTextFunc(func(_ string, _ string, _ radio.TextSendOptions) <-chan radio.SendResult {
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{Err: errors.New("send failed")}
			close(result)

			return result
		}),
		SelectedKey: "ch:general",
	})
	_ = fynetest.NewTempWindow(t, tab)
	ui.run()

	entry := composerOf(tab).entry
	sendButton := composerOf(tab).send
	entry.SetText("hello from test")

	fynetest.Tap(sendButton)

	ui.waitFor(t, func() bool {
		return slices.Equal(noticeTexts(tab), []string{"Message may not have been sent: send failed."})
	})

	var got string
	fyne.DoAndWait(func() {
		got = entry.Text
	})
	if got != "hello from test" {
		t.Fatalf("entry text should stay unchanged after send failure, got %q", got)
	}
}

func TestChatsTabSendSuccessClearsPreviousFailureStatus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "ch:general", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(store)

	sendAttempt := 0
	tab := newChatsTab(chatsTabOptions{
		Store: store,
		Sender: sendTextFunc(func(_ string, _ string, _ radio.TextSendOptions) <-chan radio.SendResult {
			sendAttempt++
			result := make(chan radio.SendResult, 1)
			if sendAttempt == 1 {
				result <- radio.SendResult{Err: errors.New("send failed")}
			} else {
				result <- radio.SendResult{}
			}
			close(result)

			return result
		}),
		SelectedKey: "ch:general",
	})
	_ = fynetest.NewTempWindow(t, tab)
	ui.run()

	entry := composerOf(tab).entry
	sendButton := composerOf(tab).send
	entry.SetText("first")
	fynetest.Tap(sendButton)

	ui.waitFor(t, func() bool {
		return slices.Equal(noticeTexts(tab), []string{"Message may not have been sent: send failed."}) &&
			!sendButton.Disabled() &&
			!entry.Disabled()
	})

	fyne.DoAndWait(func() {
		entry.SetText("second")
	})
	fynetest.Tap(sendButton)

	ui.waitFor(t, func() bool {
		return len(noticeTexts(tab)) == 0 && entry.Text == ""
	})
}

func TestChatsTabMessageRichTextWrapsLongSingleLine(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	store := domain.NewChatStore()
	store.Load(
		[]domain.Chat{{Key: "ch:general", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: time.Now()}},
		map[string][]domain.ChatMessage{
			"ch:general": {
				{
					ChatKey:   "ch:general",
					Direction: domain.MessageDirectionOut,
					Body:      "wrap-token " + strings.Repeat("longword ", 48),
					At:        time.Now(),
					Status:    domain.MessageStatusSent,
				},
			},
		},
	)
	drainChatChanges(store)

	tab := newChatsTab(chatsTabOptions{
		Store: store,
		Sender: sendTextFunc(func(_ string, _ string, _ radio.TextSendOptions) <-chan radio.SendResult {
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{}
			close(result)

			return result
		}),
		SelectedKey: "ch:general",
	})
	_ = fynetest.NewTempWindow(t, tab)
	ui.run()

	ui.waitFor(t, func() bool {
		return hasMessage(tab, "wrap-token")
	})
	lines := 0
	walkRenderedObjects(shownMessage(t, tab, "wrap-token").view, func(object fyne.CanvasObject) {
		if text, ok := object.(*canvas.Text); ok && strings.Contains(text.Text, "longword") {
			lines++
		}
	})
	if lines < 2 {
		t.Fatalf("expected the body to be wrapped, got %d lines", lines)
	}
}

func TestChatsTabOpenRequestSelectsExistingChat(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	store := domain.NewChatStore()
	base := time.Now()
	store.Load(
		[]domain.Chat{
			{Key: "channel:0", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: base.Add(1 * time.Hour)},
			{Key: "dm:!0000002a", Title: "dm:!0000002a", Type: domain.ChatTypeDM, UpdatedAt: base},
		},
		map[string][]domain.ChatMessage{},
	)
	drainChatChanges(store)

	openRequests := make(chan string, 1)
	var selectedKeysMu sync.Mutex
	selectedKeys := make([]string, 0, 2)
	tab := newChatsTab(chatsTabOptions{
		Store: store,
		Sender: sendTextFunc(func(_ string, _ string, _ radio.TextSendOptions) <-chan radio.SendResult {
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{}
			close(result)

			return result
		}),
		SelectedKey:  "channel:0",
		OpenRequests: openRequests,
		OnChatSelected: func(chatKey string, _ uint64) {
			selectedKeysMu.Lock()
			selectedKeys = append(selectedKeys, chatKey)
			selectedKeysMu.Unlock()
		},
	})
	_ = fynetest.NewTempWindow(t, tab)
	ui.run()

	openRequests <- "dm:!0000002a"

	ui.waitFor(t, func() bool {
		selectedKeysMu.Lock()
		defer selectedKeysMu.Unlock()
		if len(selectedKeys) == 0 {
			return false
		}

		return selectedKeys[len(selectedKeys)-1] == "dm:!0000002a"
	})
}

// chatMenuLabels are the entries of the menu of a chat which is not open.
func chatMenuLabels(chat domain.Chat) []string {
	events := chatMenuEvents{Share: func(string, uint64) {}, Delete: func(string, uint64) {}}
	var labels []string
	for _, item := range chatMenuFor(chatListMenuState(chatListFacts{Chat: chat}), chat.Key, 0, false, events).Items {
		label := item.Label
		if item.Disabled {
			label += " (disabled)"
		}
		labels = append(labels, label)
	}

	return labels
}

func TestChatMenuOffersNoDeletionOfAChannel(t *testing.T) {
	got := chatMenuLabels(domain.Chat{Key: "channel:0", Title: "General", Type: domain.ChatTypeChannel})
	if !slices.Equal(got, []string{"Share channel"}) {
		t.Fatalf("unexpected menu: %v", got)
	}
}

func TestChatMenuDeletesDirectChats(t *testing.T) {
	got := chatMenuLabels(domain.Chat{Key: "dm:!12345678", Title: "Alice", Type: domain.ChatTypeDM})
	if !slices.Equal(got, []string{"Delete history"}) {
		t.Fatalf("unexpected menu: %v", got)
	}
}

func TestRemovedChannelChat(t *testing.T) {
	chat := domain.Chat{Key: domain.ChatKeyForRetired("token"), Title: "Alpha", Type: domain.ChatTypeChannel}

	if got := chatMenuLabels(chat); !slices.Equal(got, []string{"Delete history"}) {
		t.Fatalf("expected only an enabled delete action, got %v", got)
	}
	if got := chatTypeLabel(chat); got != "Removed channel" {
		t.Fatalf("unexpected type label: %q", got)
	}
	message := domain.ChatMessage{ChatKey: chat.Key, DeviceMessageID: "1", Direction: domain.MessageDirectionIn}
	for _, item := range testMessageMenu(message, nil).Items {
		if !item.Disabled {
			t.Fatalf("expected %q to be disabled", item.Label)
		}
	}
}

func TestChatsTabStoreDeleteSelectedDMClearsSelectionAndDisablesComposer(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	store := domain.NewChatStore()
	base := time.Now()
	store.Load(
		[]domain.Chat{
			{Key: "channel:0", Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: base.Add(1 * time.Hour)},
			{Key: "dm:!0000002a", Title: "dm:!0000002a", Type: domain.ChatTypeDM, UpdatedAt: base},
		},
		map[string][]domain.ChatMessage{
			"dm:!0000002a": {
				{ChatKey: "dm:!0000002a", Body: "hello", Direction: domain.MessageDirectionIn, Status: domain.MessageStatusSent, At: base},
			},
		},
	)
	drainChatChanges(store)

	tab := newChatsTab(chatsTabOptions{
		Store: store,
		Sender: sendTextFunc(func(_ string, _ string, _ radio.TextSendOptions) <-chan radio.SendResult {
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{}
			close(result)

			return result
		}),
		SelectedKey: "dm:!0000002a",
	})
	_ = fynetest.NewTempWindow(t, tab)
	ui.run()

	fyne.DoAndWait(func() {
		store.DeleteChat("dm:!0000002a")
	})

	entry := composerOf(tab).entry
	sendButton := composerOf(tab).send
	ui.waitFor(t, func() bool {
		h := &closeTestTab{tab: tab}

		return h.noChatShown() && !h.composerShown() && entry.Disabled() && sendButton.Disabled()
	})
}

func ptrInt(v int) *int {
	return &v
}

func ptrUint32(v uint32) *uint32 {
	return &v
}

func richTextSegmentsText(segs []widget.RichTextSegment) string {
	var b strings.Builder
	for _, seg := range segs {
		text, ok := seg.(*widget.TextSegment)
		if !ok {
			continue
		}
		b.WriteString(text.Text)
	}

	return b.String()
}

func findLabelByPrefix(root fyne.CanvasObject, prefix string) *widget.Label {
	for _, object := range fynetest.LaidOutObjects(root) {
		label, ok := object.(*widget.Label)
		if !ok {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(label.Text), prefix) {
			return label
		}
	}

	return nil
}
