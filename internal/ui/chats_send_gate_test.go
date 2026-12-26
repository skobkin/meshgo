package ui

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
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
	})
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	ui.run()
	h.entry = mustFindEntryByPlaceholder(t, h.tab, closeTestPlaceholder)
	h.window.Canvas().Focus(mustFindEscEntry(t, h.tab))

	return h
}

func mustFindEscEntry(t *testing.T, root fyne.CanvasObject) *escEntry {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(root) {
		if entry, ok := object.(*escEntry); ok {
			return entry
		}
	}
	t.Fatalf("message entry not found")

	return nil
}

func (h *gateTestTab) ready() {
	h.gate.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
}

func (h *gateTestTab) loading() {
	h.gate.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
}

func (h *gateTestTab) sendButton(t *testing.T) *widget.Button {
	t.Helper()

	return mustFindButtonByText(t, h.tab, "Send")
}

// status is the text of the line below the messages.
func (h *gateTestTab) status(t *testing.T) string {
	t.Helper()

	return mustFindSendStatus(t, h.tab).Text
}

// mustFindSendStatus finds the status line, the only label aligned to the end.
func mustFindSendStatus(t *testing.T, root fyne.CanvasObject) *widget.Label {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(root) {
		if label, ok := object.(*widget.Label); ok && label.Alignment == fyne.TextAlignTrailing {
			return label
		}
	}
	t.Fatalf("send status label not found")

	return nil
}

func (h *gateTestTab) assertBlocked(t *testing.T, reason string) {
	t.Helper()
	if !h.sendButton(t).Disabled() {
		t.Fatalf("expected Send to be disabled")
	}
	if h.entry.Disabled() {
		t.Fatalf("expected the entry to stay enabled")
	}
	if got := h.status(t); got != reason {
		t.Fatalf("expected the reason %q, got %q", reason, got)
	}
}

func (h *gateTestTab) assertOpenForSending(t *testing.T) {
	t.Helper()
	if h.sendButton(t).Disabled() || h.entry.Disabled() {
		t.Fatalf("expected the composer to be enabled")
	}
	if got := h.status(t); got != "" {
		t.Fatalf("expected no status, got %q", got)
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
	var row *chatMessageRowItem
	for _, object := range fynetest.LaidOutObjects(root) {
		if found, ok := object.(*chatMessageRowItem); ok && found.Visible() && strings.Contains(drawnText(found), body) {
			row = found
		}
	}
	if row == nil {
		t.Fatalf("message %q not found", body)
	}
	row.TappedSecondary(&fyne.PointEvent{})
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
	overlay := window.Canvas().Overlays().Top()
	if overlay == nil {
		t.Fatalf("expected the reaction picker")
	}
	for _, object := range fynetest.LaidOutObjects(overlay) {
		if button, ok := object.(*widget.Button); ok && button.Text == emoji {
			fynetest.Tap(button)

			return
		}
	}
	t.Fatalf("reaction %q not found", emoji)
}

func TestChatsTabKeepsTheDraftWhileSendingIsBlocked(t *testing.T) {
	h := newGateTestTab(t)
	h.assertBlocked(t, gateLoadingReason)
	h.menu(t, "in alpha")["Reply"].Action()
	h.entry.SetText("draft")

	h.press(fyne.KeyReturn)

	h.assertBlocked(t, gateLoadingReason)
	if h.entry.Text != "draft" || findLabelByPrefix(h.tab, "Replying to") == nil {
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

	h.ready()

	if h.menu(t, "in alpha")["Add reaction"].Disabled {
		t.Fatalf("expected reactions to be available again")
	}
}

func TestChatsTabReasonIsOnlyForChatsWhichCanBeSentTo(t *testing.T) {
	h := newGateTestTab(t)

	h.tapChat(t, "Gone")

	if got := h.status(t); got != "" {
		t.Fatalf("expected no reason for a removed channel, got %q", got)
	}
	if !h.noticeShown() || !h.entry.Disabled() {
		t.Fatalf("expected the composer of a removed channel to be disabled")
	}

	h.tapChat(t, "Alpha")
	h.press(fyne.KeyEscape)

	if got := h.status(t); got != "" {
		t.Fatalf("expected no reason without an open chat, got %q", got)
	}
	if !h.entry.Disabled() || !h.sendButton(t).Disabled() {
		t.Fatalf("expected the composer to be disabled without an open chat")
	}
}

// A failure which arrives while sending is blocked waits for the gate to open,
// unless it only told that the channel list was not there.
func TestChatsTabFailureAndTheSendGate(t *testing.T) {
	unknown := fmt.Errorf("send: %w", radio.ErrChannelsUnknown)
	tests := []struct {
		name     string
		reaction bool
		err      error
		want     string
	}{
		{name: "message refused without channels", err: unknown},
		{name: "message failed", err: errors.New("boom"), want: "Send failed: boom"},
		{name: "reaction refused without channels", reaction: true, err: unknown},
		{name: "reaction failed", reaction: true, err: errors.New("boom"), want: "Reaction failed: boom"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newGateTestTab(t)
			h.ready()
			var send gateSend
			if tc.reaction {
				// The picker is opened while the gate is, and used after it has closed.
				h.menu(t, "in alpha")["Add reaction"].Action()
				h.loading()
				pickReaction(t, h.window, "👍")
				send = h.awaitSend(t)
				h.assertBlocked(t, gateLoadingReason)
			} else {
				h.entry.SetText("draft")
				h.press(fyne.KeyReturn)
				send = h.awaitSend(t)
				h.loading()
				if !h.entry.Disabled() || !h.sendButton(t).Disabled() {
					t.Fatalf("expected the composer to be disabled while sending")
				}
				h.ready()
				if !h.entry.Disabled() || !h.sendButton(t).Disabled() {
					t.Fatalf("expected the gate not to enable a composer which is sending")
				}
				h.loading()
			}

			send.result <- radio.SendResult{Err: tc.err}

			// A direct chat shows the text which the reason hides.
			h.tapChat(t, "Bob")
			h.ui.waitFor(t, func() bool { return strings.Contains(h.status(t), tc.err.Error()) })
			h.tapChat(t, "Alpha")
			h.assertBlocked(t, gateLoadingReason)

			h.ready()

			if got := h.status(t); got != tc.want {
				t.Fatalf("expected the status %q, got %q", tc.want, got)
			}
			if h.sendButton(t).Disabled() {
				t.Fatalf("expected Send to be enabled")
			}
		})
	}
}

// The chat which the failure belongs to stays open, so nothing but the status
// line itself keeps the reason on screen.
func TestChatsTabLateFailureDoesNotReplaceTheReason(t *testing.T) {
	h := newGateTestTab(t)
	h.ready()
	h.menu(t, "in alpha")["Add reaction"].Action()
	h.loading()
	pickReaction(t, h.window, "👍")
	send := h.awaitSend(t)
	h.ui.run()

	send.result <- radio.SendResult{Err: errors.New("boom")}
	h.ui.runNext(t)

	h.assertBlocked(t, gateLoadingReason)
	h.ready()
	if got := h.status(t); got != "Reaction failed: boom" {
		t.Fatalf("expected the failure to have been kept, got %q", got)
	}
}
