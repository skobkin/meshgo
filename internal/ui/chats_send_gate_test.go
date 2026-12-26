package ui

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	gateLoadingReason = "Waiting for the channel list"
	gateOfflineReason = "Not connected to the node"
)

type gateSend struct {
	chatKey string
	text    string
	opts    radio.TextSendOptions
	result  chan radio.SendResult
}

type gateTestTab struct {
	*closeTestTab
	gate  *channelSendGate
	sends chan gateSend
	// node is the ID of the connected node.
	node string
}

// newGateTestTab opens the channel "Alpha" of a connected node which still loads
// its channel list. "Bob" is a direct chat and "Gone" a removed channel.
func newGateTestTab(t *testing.T) *gateTestTab {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	ui := useQueuedUI(t)
	now := time.Now()
	store := domain.NewChatStore()
	incoming := func(chatKey, id, body string) []domain.ChatMessage {
		return []domain.ChatMessage{{
			ChatKey: chatKey, DeviceMessageID: id, Direction: domain.MessageDirectionIn, Body: body, At: now,
		}}
	}
	store.Load(
		[]domain.Chat{
			{Key: "channel:0", Title: "Alpha", Type: domain.ChatTypeChannel, UpdatedAt: now},
			{Key: "dm:!00000002", Title: "Bob", Type: domain.ChatTypeDM, UpdatedAt: now.Add(-time.Minute)},
			{Key: "retired:1", Title: "Gone", Type: domain.ChatTypeChannel, UpdatedAt: now.Add(-time.Hour)},
		},
		map[string][]domain.ChatMessage{
			"channel:0":    incoming("channel:0", "11", "in alpha"),
			"dm:!00000002": incoming("dm:!00000002", "12", "from bob"),
		},
	)
	drainChatChanges(store)

	h := &gateTestTab{
		closeTestTab: &closeTestTab{store: store, ui: ui},
		gate: newChannelSendGate(gateDeps(false),
			busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}),
		sends: make(chan gateSend, 8),
		node:  "!0000000f",
	}
	sender := sendTextFunc(func(chatKey, text string, opts radio.TextSendOptions) <-chan radio.SendResult {
		result := make(chan radio.SendResult, 1)
		h.sends <- gateSend{chatKey: chatKey, text: text, opts: opts, result: result}

		return result
	})
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.tab = newChatsTab(chatsTabOptions{
		Window:      h.window,
		Store:       store,
		Sender:      sender,
		SelectedKey: "channel:0",
		SendGate:    h.gate,
		LocalNodeID: func() string { return h.node },
	})
	chatsTabParts(h.tab).notices.now = stepClock()
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	ui.run()
	h.entry = composerOf(h.tab).entry
	h.window.Canvas().Focus(h.entry)

	return h
}

func (h *gateTestTab) ready() {
	h.gate.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
}

func (h *gateTestTab) loading() {
	h.gate.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
}

// paused is the reason by which the header tells that sending is blocked.
func (h *closeTestTab) paused() string {
	header := chatsTabParts(h.tab).header
	if !header.pausedButton.Visible() {
		return ""
	}

	return header.state.PausedReason
}

func (h *gateTestTab) assertBlocked(t *testing.T, reason string) {
	t.Helper()
	if !h.sendButton().Disabled() || composerOf(h.tab).state.CanSend {
		t.Fatalf("expected Send to be disabled")
	}
	if h.entry.Disabled() {
		t.Fatalf("expected the entry to stay enabled")
	}
	if got := h.paused(); got != reason {
		t.Fatalf("expected the reason %q, got %q", reason, got)
	}
}

func (h *gateTestTab) assertOpenForSending(t *testing.T) {
	t.Helper()
	// The button stays disabled for an empty text.
	if !composerOf(h.tab).state.CanSend || h.entry.Disabled() {
		t.Fatalf("expected the composer to be enabled")
	}
	if got := h.paused(); got != "" {
		t.Fatalf("expected no pause, got %q", got)
	}
	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected no notice, got %v", got)
	}
}

func (h *gateTestTab) awaitSend(t *testing.T) gateSend {
	t.Helper()
	select {
	case send := <-h.sends:
		return send
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for a send")

		return gateSend{}
	}
}

// messageMenu right-clicks the message with body and returns the items of its
// menu, which it then closes.
func messageMenu(t *testing.T, window fyne.Window, root fyne.CanvasObject, body string) map[string]*fyne.MenuItem {
	t.Helper()
	rightClickMessage(t, root, body)
	overlay := window.Canvas().Overlays().Top()
	if overlay == nil {
		t.Fatalf("expected a message menu")
	}
	defer window.Canvas().Overlays().Remove(overlay)

	items := map[string]*fyne.MenuItem{}
	for _, object := range fynetest.LaidOutObjects(overlay) {
		if item := menuItemOf(object); item != nil {
			items[item.Label] = item
		}
	}
	if items["Reply"] == nil || items["Add reaction"] == nil {
		t.Fatalf("expected the message menu items, got %v", items)
	}

	return items
}

// menuItemOf is the entry which a widget of a menu shows, or nil. The widget is
// private, its Item field is not.
func menuItemOf(object fyne.CanvasObject) *fyne.MenuItem {
	value := reflect.Indirect(reflect.ValueOf(object))
	if value.Kind() != reflect.Struct {
		return nil
	}
	field := value.FieldByName("Item")
	if !field.IsValid() || !field.CanInterface() {
		return nil
	}
	item, _ := field.Interface().(*fyne.MenuItem)

	return item
}

func (h *gateTestTab) menu(t *testing.T, body string) map[string]*fyne.MenuItem {
	t.Helper()

	return messageMenu(t, h.window, h.tab, body)
}

// pickReaction taps an emoji of the open reaction picker.
func pickReaction(t *testing.T, window fyne.Window, emoji string) {
	t.Helper()
	if window.Canvas().Overlays().Top() == nil {
		t.Fatalf("expected the reaction picker")
	}
	fynetest.Tap(pickerButton(t, window, emoji))
}

func TestChatsTabKeepsTheDraftWhileSendingIsBlocked(t *testing.T) {
	h := newGateTestTab(t)
	h.assertBlocked(t, gateLoadingReason)
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("draft")

	h.press(fyne.KeyReturn)

	h.assertBlocked(t, gateLoadingReason)
	if got := noticeTexts(h.tab); len(got) != 0 {
		t.Fatalf("expected a pause to raise no notice, got %v", got)
	}
	if h.entry.Text != "draft" || !h.replyShown() {
		t.Fatalf("expected the draft and the reply to be kept")
	}
	if h.window.Canvas().Focused() == nil {
		t.Fatalf("expected the entry to keep the focus")
	}

	h.gate.SetConnection(busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting})
	h.assertBlocked(t, gateOfflineReason)

	h.gate.SetConnection(busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
	h.ready()
	h.assertOpenForSending(t)
	h.press(fyne.KeyReturn)
	send := h.awaitSend(t)
	if send.chatKey != "channel:0" || send.text != "draft" || send.opts.ReplyToDeviceMessageID != "11" {
		t.Fatalf("expected the reply to go out, got %+v", send)
	}
	if len(h.sends) != 0 {
		t.Fatalf("expected nothing to have been sent while blocked")
	}
}

func TestChatsTabDoesNotBlockDirectMessages(t *testing.T) {
	h := newGateTestTab(t)

	h.tapChat(t, "Bob")

	h.assertOpenForSending(t)
	if h.menu(t, "from bob")["Add reaction"].Disabled {
		t.Fatalf("expected reactions to direct messages to stay available")
	}
	// The click on the message has taken the focus.
	h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())
	h.window.Canvas().Focus(h.entry)
	h.entry.SetText("hi Bob")
	h.press(fyne.KeyReturn)
	send := h.awaitSend(t)
	if send.chatKey != "dm:!00000002" || send.text != "hi Bob" {
		t.Fatalf("expected the direct message, got %+v", send)
	}
	send.result <- radio.SendResult{}
	h.ui.waitFor(t, func() bool { return h.entry.Text == "" })

	h.tapChat(t, "Alpha")
	h.assertBlocked(t, gateLoadingReason)
}

func TestChatsTabReactionsFollowTheSendGate(t *testing.T) {
	h := newGateTestTab(t)

	items := h.menu(t, "in alpha")
	if !items["Add reaction"].Disabled || items["Reply"].Disabled {
		t.Fatalf("expected only the reaction to be unavailable")
	}
	h.window.Canvas().Overlays().Remove(h.window.Canvas().Overlays().Top())
	if !shownMessage(t, h.tab, "in alpha").state.SendBlocked {
		t.Fatal("expected the row to offer no reaction")
	}

	h.ready()

	if shownMessage(t, h.tab, "in alpha").state.SendBlocked {
		t.Fatal("expected the row to offer reactions again")
	}
	if h.menu(t, "in alpha")["Add reaction"].Disabled {
		t.Fatalf("expected reactions to be available again")
	}
}

func TestChatsTabReasonIsOnlyForChatsWhichCanBeSentTo(t *testing.T) {
	h := newGateTestTab(t)

	h.tapChat(t, "Gone")

	if got := h.paused(); got != "" || len(noticeTexts(h.tab)) != 0 {
		t.Fatalf("expected no reason for a removed channel, got %q", got)
	}
	if !h.noticeShown() || !h.entry.Disabled() {
		t.Fatalf("expected the composer of a removed channel to be disabled")
	}

	h.tapChat(t, "Alpha")
	h.press(fyne.KeyEscape)

	if got := h.paused(); got != "" || len(noticeTexts(h.tab)) != 0 {
		t.Fatalf("expected no reason without an open chat, got %q", got)
	}
	if !h.entry.Disabled() || !h.sendButton().Disabled() {
		t.Fatalf("expected the composer to be disabled without an open chat")
	}
}

// A failure is a notice of its own chat, also while sending is blocked. Only
// the word that the channel list is not there goes with the pause and after.
func TestChatsTabFailureAndTheSendGate(t *testing.T) {
	unknown := fmt.Errorf("send: %w", radio.ErrChannelsUnknown)
	tests := []struct {
		name     string
		reaction bool
		err      error
		// want follows the name of the action.
		want  string
		retry bool
	}{
		{name: "message refused without channels", err: unknown, want: " was not sent.", retry: true},
		{name: "message failed", err: errors.New("boom"), want: " may not have been sent: boom."},
		{name: "reaction refused without channels", reaction: true, err: unknown, want: " was not sent.", retry: true},
		{name: "reaction failed", reaction: true, err: errors.New("boom"), want: " may not have been sent: boom."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newGateTestTab(t)
			h.ready()
			var send gateSend
			kind, want := chatNoticeMessage, "Message"+tc.want
			if tc.reaction {
				kind, want = chatNoticeReaction, actionOn(t, h.tab, "Reaction")+tc.want
				h.menu(t, "in alpha")["Add reaction"].Action()
				pickReaction(t, h.window, "👍")
				send = h.awaitSend(t)
				h.loading()
			} else {
				h.entry.SetText("draft")
				h.press(fyne.KeyReturn)
				send = h.awaitSend(t)
				h.loading()
				if !h.entry.Disabled() || !h.sendButton().Disabled() {
					t.Fatalf("expected the composer to be disabled while sending")
				}
				h.ready()
				if !h.entry.Disabled() || !h.sendButton().Disabled() {
					t.Fatalf("expected the gate not to enable a composer which is sending")
				}
				h.loading()
			}
			h.ui.run()

			h.finish(t, send, tc.err)

			h.tapChat(t, "Bob")
			if got := noticeTexts(h.tab); len(got) != 0 {
				t.Fatalf("expected no notice in another chat, got %v", got)
			}
			h.tapChat(t, "Alpha")
			h.assertBlocked(t, gateLoadingReason)
			expectNotices(t, h.tab, want)
			if h.retryShown(kind) {
				t.Fatalf("expected no Retry while blocked")
			}

			h.ready()

			expectNotices(t, h.tab, want)
			if h.retryShown(kind) != tc.retry {
				t.Fatalf("expected Retry %v", tc.retry)
			}
			if !composerOf(h.tab).state.CanSend {
				t.Fatalf("expected Send to be enabled")
			}
			// The message cases still have their draft.
			if !tc.reaction && h.sendButton().Disabled() {
				t.Fatalf("expected the Send button to be enabled")
			}
		})
	}
}

// The chat which the failure belongs to stays open, so nothing but the pause
// shows beside the notice.
func TestChatsTabLateFailureDoesNotReplaceTheReason(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Add reaction"].Action()
	pickReaction(t, h.window, "👍")
	send := h.awaitSend(t)
	h.loading()
	h.ui.run()

	h.finish(t, send, errors.New("boom"))

	h.assertBlocked(t, gateLoadingReason)
	want := []string{actionOn(t, h.tab, "Reaction") + " may not have been sent: boom."}
	if got := noticeTexts(h.tab); !slices.Equal(got, want) {
		t.Fatalf("expected %v beside the reason, got %v", want, got)
	}
	h.ready()
	if got := noticeTexts(h.tab); !slices.Equal(got, want) {
		t.Fatalf("expected the failure to have been kept, got %v", got)
	}
}
