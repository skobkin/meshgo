package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	busmsg "github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

const channelsChangedError = "Channels have changed, check the chat and send again"

type testChannel struct {
	slot int
	name string
}

type sentText struct {
	chatKey string
	opts    radio.TextSendOptions
}

type movesTestTab struct {
	*closeTestTab
	canvas *canvasRecord
	known  []domain.ChannelSlot
	sent   chan sentText
	// selectedAt has the revision of each saved selection.
	selectedAt []uint64
	// sendErr is what every send is answered with.
	sendErr error
}

// setChannels plays a new channel list of the node into the store.
func setChannels(store *domain.ChatStore, known []domain.ChannelSlot, channels ...testChannel) []domain.ChannelSlot {
	configs := make([]domain.ChannelConfig, 0, len(channels))
	for _, ch := range channels {
		// The key follows the name, so that a channel is the same one in any slot.
		configs = append(configs, domain.ChannelConfig{Index: ch.slot, Primary: ch.slot == 0, Name: ch.name, Key: []byte(ch.name)})
	}
	plan := domain.PlanChannelMoves(known, domain.NewChannelSet(configs, "LongFast"), store.ChatListSorted())
	store.ApplyChannelPlan(plan)

	return plan.Chats
}

func incomingMessage(chatKey, id, body string, at time.Time) domain.ChatMessage {
	return domain.ChatMessage{
		ChatKey: chatKey, DeviceMessageID: id, Direction: domain.MessageDirectionIn, Body: body, At: at,
	}
}

// canvasRecord keeps what the tab asks of the canvas where the test canvas cannot
// show it: it has no way to type a shortcut, and unlike the desktop one it never
// focuses anything behind an overlay.
type canvasRecord struct {
	shortcuts     fyne.ShortcutHandler
	focusRequests int
}

type recordingDriver struct {
	fyne.Driver
	record *canvasRecord
}

func (d recordingDriver) CanvasForObject(object fyne.CanvasObject) fyne.Canvas {
	c := d.Driver.CanvasForObject(object)
	if c == nil {
		return nil
	}

	return recordingCanvas{Canvas: c, record: d.record}
}

type recordingCanvas struct {
	fyne.Canvas
	record *canvasRecord
}

func (c recordingCanvas) AddShortcut(shortcut fyne.Shortcut, handler func(fyne.Shortcut)) {
	c.record.shortcuts.AddShortcut(shortcut, handler)
	c.Canvas.AddShortcut(shortcut, handler)
}

func (c recordingCanvas) Focus(object fyne.Focusable) {
	c.record.focusRequests++
	c.Canvas.Focus(object)
}

type recordingApp struct {
	fyne.App
	driver recordingDriver
}

func (a recordingApp) Driver() fyne.Driver { return a.driver }

// recordCanvas wraps the current test app, which useQueuedUI restores.
func recordCanvas() *canvasRecord {
	app := fyne.CurrentApp()
	record := &canvasRecord{}
	fyne.SetCurrentApp(recordingApp{App: app, driver: recordingDriver{Driver: app.Driver(), record: record}})

	return record
}

type movesTabOptions struct {
	emptyAlpha bool
	deleteChat func(*domain.ChatStore, string) error
	share      func(domain.Chat, uint64)
	// beforeBuild changes the store after the saved chat was read.
	beforeBuild  func(*movesTestTab)
	openRequests chan string
}

// newMovesTestTab builds the tab with channel "Alpha" open in slot 0 and "Beta"
// in slot 1. Beta has the newer message.
func newMovesTestTab(t *testing.T, options movesTabOptions) *movesTestTab {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	now := time.Now()
	h := &movesTestTab{
		closeTestTab: &closeTestTab{store: domain.NewChatStore(), ui: useQueuedUI(t)},
		sent:         make(chan sentText, 4),
	}
	h.known = setChannels(h.store, nil, testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	if !options.emptyAlpha {
		h.store.AppendMessage(incomingMessage("channel:0", "1", "in alpha", now))
	}
	h.store.AppendMessage(incomingMessage("channel:1", "2", "in beta", now.Add(time.Minute)))
	drainChatChanges(h.store)
	var deleteChat func(string) error
	if options.deleteChat != nil {
		deleteChat = func(key string) error { return options.deleteChat(h.store, key) }
	}
	if options.beforeBuild != nil {
		options.beforeBuild(h)
		<-h.store.Changes()
	}
	h.canvas = recordCanvas()
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.tab = newChatsTab(chatsTabOptions{
		Window: h.window,
		Store:  h.store,
		Sender: sendTextFunc(func(chatKey, _ string, opts radio.TextSendOptions) <-chan radio.SendResult {
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{Err: h.sendErr}
			h.sent <- sentText{chatKey: chatKey, opts: opts}

			return result
		}),
		SelectedKey:  "channel:0",
		OpenRequests: options.openRequests,
		OnChatSelected: func(key string, revision uint64) {
			h.selected = append(h.selected, key)
			h.selectedAt = append(h.selectedAt, revision)
		},
		OnDeleteChat:   deleteChat,
		OnShareChannel: options.share,
	})
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	h.ui.run()
	h.entry = mustFindEntryByPlaceholder(t, h.tab, closeTestPlaceholder)

	return h
}

func (h *movesTestTab) setChannels(channels ...testChannel) {
	h.known = setChannels(h.store, h.known, channels...)
}

func (h *movesTestTab) swap() {
	h.setChannels(testChannel{0, "Beta"}, testChannel{1, "Alpha"})
}

// awaitMessage files a new message in the chat of the open channel and waits until
// the tab shows it, which means that it has caught up with the store.
func (h *movesTestTab) awaitMessage(t *testing.T, chatKey, body string) {
	t.Helper()
	msg := incomingMessage(chatKey, body, body, time.Now().Add(time.Hour))
	msg.ChatRevision = h.store.Snapshot(0).Revision
	h.store.AppendMessage(msg)
	h.ui.waitFor(t, func() bool {
		return findRichTextBySubstringAndWrapping(h.tab, body, fyne.TextWrapWord) != nil
	})
}

func (h *movesTestTab) messageRow(t *testing.T, body string) *chatMessageRowItem {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(h.tab) {
		row, ok := object.(*chatMessageRowItem)
		if ok && findRichTextBySubstringAndWrapping(row, body, fyne.TextWrapWord) != nil {
			return row
		}
	}
	t.Fatalf("message row %q not found", body)

	return nil
}

// mustFindLaidOutButton also looks inside pop-ups and dialogs.
func mustFindLaidOutButton(t *testing.T, root fyne.CanvasObject, text string) *widget.Button {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(root) {
		if button, ok := object.(*widget.Button); ok && button.Text == text {
			return button
		}
	}
	t.Fatalf("button %q not found", text)

	return nil
}

func (h *movesTestTab) chatRow(t *testing.T, title string) *chatRowItem {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(h.tab) {
		row, ok := object.(*chatRowItem)
		if ok && findLabelByPrefix(row, title) != nil {
			return row
		}
	}
	t.Fatalf("chat row %q not found", title)

	return nil
}

// chooseMenuItem activates the n-th enabled item of the open pop-up menu.
func (h *movesTestTab) chooseMenuItem(n int) {
	for range n {
		h.press(fyne.KeyDown)
	}
	h.press(fyne.KeyReturn)
}

func (h *movesTestTab) replyTo(t *testing.T, body string) {
	t.Helper()
	h.messageRow(t, body).TappedSecondary(&fyne.PointEvent{})
	h.chooseMenuItem(1)
	if findLabelByPrefix(h.tab, "Replying to") == nil {
		t.Fatalf("expected an active reply")
	}
}

func (h *movesTestTab) awaitSent(t *testing.T) sentText {
	t.Helper()
	select {
	case got := <-h.sent:
		return got
	case <-time.After(time.Second):
		t.Fatalf("expected a send")

		return sentText{}
	}
}

func (h *movesTestTab) send(t *testing.T, text string) sentText {
	t.Helper()
	h.entry.SetText(text)
	fynetest.Tap(mustFindButtonByText(t, h.tab, "Send"))

	return h.awaitSent(t)
}

func TestChatsTabOpenChatFollowsSwap(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.replyTo(t, "in alpha")
	h.entry.SetText("draft")
	selections := len(h.selected)

	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")

	h.messageRow(t, "in alpha")
	h.assertOpen(t)
	// Whoever moves the channels moves the saved selection, saving it here too
	// would move it twice.
	if len(h.selected) != selections {
		t.Fatalf("expected following a chat not to save the selection, got %v", h.selected[selections:])
	}
	if h.entry.Text != "draft" {
		t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
	}
	if findLabelByPrefix(h.tab, "Replying to") == nil {
		t.Fatalf("expected the reply target to follow")
	}
	// Beta was read before the move, so it has nothing new after it.
	if findLabelByPrefix(h.chatRow(t, "Beta"), chatUnreadMarker(true)) != nil {
		t.Fatalf("expected Beta to stay read")
	}

	got := h.send(t, "hello")
	if got.chatKey != "channel:1" || got.opts.ChatRevision != 1 || got.opts.ReplyToDeviceMessageID != "1" {
		t.Fatalf("unexpected send: %+v", got)
	}
}

func TestChatsTabUnreadMarkFollowsMove(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.store.AppendMessage(incomingMessage("channel:1", "3", "news", time.Now().Add(2*time.Minute)))
	h.ui.waitFor(t, func() bool {
		return findLabelByPrefix(h.chatRow(t, "Beta"), chatUnreadMarker(true)) != nil
	})

	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")

	if findLabelByPrefix(h.chatRow(t, "Beta"), chatUnreadMarker(true)) == nil {
		t.Fatalf("expected Beta to stay unread")
	}
	if findLabelByPrefix(h.chatRow(t, "Alpha"), chatUnreadMarker(true)) != nil {
		t.Fatalf("expected the open chat to be read")
	}
}

func TestChatsTabClosedChatStaysClosedAfterMove(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.entry.SetText("draft")
	h.press(fyne.KeyEscape)

	h.swap()
	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "channel:1", ChatRevision: 1, DeviceMessageID: "3", Direction: domain.MessageDirectionIn,
		Body: "news", At: time.Now().Add(time.Hour),
	})
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "someone: news") != nil })

	h.assertClosed(t)
	if h.entry.Text != "draft" {
		t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
	}
}

func TestChatsTabReactionPickerOpenDuringMove(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New(channelsChangedError)
	// One move before the picker, so that its revision differs from the first one.
	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")
	h.messageRow(t, "in alpha").TappedSecondary(&fyne.PointEvent{})
	h.chooseMenuItem(2)
	picker := h.window.Canvas().Overlays().Top()
	button := mustFindLaidOutButton(t, picker, defaultReactionEmojis[0])

	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.awaitMessage(t, "channel:0", "alpha once more")
	fynetest.Tap(button)

	got := h.awaitSent(t)
	if got.chatKey != "channel:1" || got.opts.ChatRevision != 1 {
		t.Fatalf("expected the key and revision the picker was opened with, got %+v", got)
	}
	h.awaitStatus(t, "Reaction failed: "+channelsChangedError)
}

func TestChatsTabOpenChannelRemovedWithoutMessages(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{emptyAlpha: true})
	h.tapChat(t, "Alpha")
	h.entry.SetText("draft")

	h.setChannels(testChannel{0, "Gamma"}, testChannel{1, "Beta"})

	// It is treated as deleted: the channel now in its slot doesn't take over.
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "No chat selected") != nil })
	if h.entry.Text != "" {
		t.Fatalf("expected the draft of the deleted chat to be cleared, got %q", h.entry.Text)
	}
	h.assertStaysWithoutChat(t)
}

func (h *movesTestTab) replyShortcut(t *testing.T) {
	t.Helper()
	h.canvas.shortcuts.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})
}

func (h *movesTestTab) noticeShown() bool {
	label := findLabelByPrefix(h.tab, removedChannelNotice)

	return label != nil && label.Visible()
}

// removeAlpha leaves only Beta, still in slot 1, so Alpha becomes a removed channel.
func (h *movesTestTab) removeAlpha(t *testing.T) {
	t.Helper()
	h.setChannels(testChannel{1, "Beta"})
	h.ui.waitFor(t, h.noticeShown)
}

func TestChatsTabOpenChannelRemoved(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	if h.noticeShown() {
		t.Fatalf("expected no notice for a current channel")
	}
	h.replyShortcut(t)
	if findLabelByPrefix(h.tab, "Replying to") == nil {
		t.Fatalf("expected the shortcut to reply")
	}
	h.entry.SetText("draft")

	h.removeAlpha(t)

	h.messageRow(t, "in alpha")
	if findLabelByPrefix(h.chatRow(t, "Alpha"), "Removed channel") == nil {
		t.Fatalf("expected the chat to be labelled as removed")
	}
	if !h.entry.Disabled() || !mustFindButtonByText(t, h.tab, "Send").Disabled() {
		t.Fatalf("expected composer to be disabled")
	}
	if h.entry.Text != "draft" {
		t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
	}
	h.replyShortcut(t)
	if findLabelByPrefix(h.tab, "Replying to") != nil {
		t.Fatalf("expected no reply in a removed channel")
	}

	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.ui.waitFor(t, func() bool { return !h.noticeShown() })

	h.assertOpen(t)
	h.messageRow(t, "in alpha")
	if h.entry.Text != "draft" {
		t.Fatalf("expected draft to be kept, got %q", h.entry.Text)
	}
}

func TestChatsTabReplyFromMenuOpenedBeforeRemoval(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.messageRow(t, "in alpha").TappedSecondary(&fyne.PointEvent{})

	h.removeAlpha(t)
	h.chooseMenuItem(1)

	if findLabelByPrefix(h.tab, "Replying to") != nil {
		t.Fatalf("expected no reply in a removed channel")
	}
	h.awaitStatus(t, "Reply unavailable for this message")
}

func TestChatsTabDeleteRemovedChannel(t *testing.T) {
	var deleted []string
	h := newMovesTestTab(t, movesTabOptions{deleteChat: func(store *domain.ChatStore, key string) error {
		deleted = append(deleted, key)
		store.DeleteChat(key)

		return nil
	}})
	h.removeAlpha(t)

	h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})
	h.chooseMenuItem(1)
	dialog := h.window.Canvas().Overlays().Top()
	if dialog == nil {
		t.Fatalf("expected a confirmation")
	}
	var text strings.Builder
	for _, object := range fynetest.LaidOutObjects(dialog) {
		if label, ok := object.(*widget.Label); ok {
			text.WriteString(label.Text + "\n")
		}
	}
	if !strings.Contains(text.String(), "removed channel Alpha") {
		t.Fatalf("expected the confirmation to name the removed channel, got %q", text.String())
	}
	fynetest.Tap(mustFindLaidOutButton(t, dialog, "Yes"))

	if len(deleted) != 1 || !domain.IsRetiredKey(deleted[0]) {
		t.Fatalf("expected the removed channel to be deleted, got %v", deleted)
	}
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "No chat selected") != nil })
}

func TestChatsTabDeleteIgnoredWhenChannelIsBack(t *testing.T) {
	var deleted []string
	h := newMovesTestTab(t, movesTabOptions{deleteChat: func(_ *domain.ChatStore, key string) error {
		deleted = append(deleted, key)

		return nil
	}})
	h.removeAlpha(t)
	h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})
	h.chooseMenuItem(1)
	dialog := h.window.Canvas().Overlays().Top()

	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.ui.waitFor(t, func() bool { return !h.noticeShown() })
	fynetest.Tap(mustFindLaidOutButton(t, dialog, "Yes"))

	if len(deleted) != 0 {
		t.Fatalf("expected nothing to be deleted, got %v", deleted)
	}
	h.assertOpen(t)
}

func TestChatsTabShareFromMenuOpenedBeforeMove(t *testing.T) {
	var shared []domain.Chat
	var revisions []uint64
	h := newMovesTestTab(t, movesTabOptions{share: func(chat domain.Chat, revision uint64) {
		shared = append(shared, chat)
		revisions = append(revisions, revision)
	}})
	h.swap()
	h.awaitMessage(t, "channel:1", "alpha again")
	h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})

	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	h.awaitMessage(t, "channel:0", "alpha once more")
	h.chooseMenuItem(1)

	if len(shared) != 1 || shared[0].Key != "channel:1" || revisions[0] != 1 {
		t.Fatalf("expected the chat and revision the menu was opened with, got %+v %v", shared, revisions)
	}
}

// movingShareSettings swaps the channels while the share dialog is loading.
type movingShareSettings struct {
	NodeSettingsAction
	move func()
}

func (s movingShareSettings) LoadChannelSettings(context.Context, meshapp.NodeSettingsTarget) (meshapp.NodeChannelSettingsList, error) {
	return meshapp.NodeChannelSettingsList{Channels: []meshapp.NodeChannelSettings{{Name: "Beta"}, {Name: "Alpha"}}}, nil
}

func (s movingShareSettings) LoadLoRaSettings(context.Context, meshapp.NodeSettingsTarget) (meshapp.NodeLoRaSettings, error) {
	s.move()

	return meshapp.NodeLoRaSettings{}, nil
}

func TestChannelShareSelectionFollowsMove(t *testing.T) {
	tests := []struct {
		name    string
		after   []testChannel
		checked string
	}{
		{name: "moved", after: []testChannel{{0, "Beta"}, {1, "Alpha"}}, checked: "2. Alpha"},
		{name: "removed", after: []testChannel{{1, "Beta"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if raceDetectorEnabled {
				t.Skip("Fyne GUI interaction tests are not stable under the race detector")
			}
			ui := useQueuedUI(t)
			store := domain.NewChatStore()
			known := setChannels(store, nil, testChannel{0, "Alpha"}, testChannel{1, "Beta"})
			store.AppendMessage(incomingMessage("channel:0", "1", "in alpha", time.Now()))
			window := fynetest.NewTempWindow(t, widget.NewLabel(""))
			window.Resize(fyne.NewSize(900, 600))
			dep := RuntimeDependencies{
				Data: DataDependencies{
					ChatStore:   store,
					LocalNodeID: func() string { return "!00000001" },
					CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
						return busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected}, true
					},
				},
				Actions: ActionDependencies{NodeSettings: movingShareSettings{
					move: func() { setChannels(store, known, tc.after...) },
				}},
				UIHooks: UIHooks{CurrentWindow: func() fyne.Window { return window }},
			}

			handleChannelShareAction(window, dep, domain.Chat{Key: "channel:0", Type: domain.ChatTypeChannel}, 0)

			var checked []string
			ui.waitFor(t, func() bool {
				checked = nil
				var done bool
				for _, overlay := range window.Canvas().Overlays().List() {
					for _, object := range fynetest.LaidOutObjects(overlay) {
						switch o := object.(type) {
						case *widget.Check:
							done = true
							if o.Checked {
								checked = append(checked, o.Text)
							}
						case *widget.Label:
							done = done || o.Text == removedChannelShareMessage
						case *widget.RichText:
							done = done || strings.Contains(richTextSegmentsText(o.Segments), removedChannelShareMessage)
						}
					}
				}

				return done
			})
			if tc.checked == "" && len(checked) != 0 || tc.checked != "" && !slices.Equal(checked, []string{tc.checked}) {
				t.Fatalf("expected %q to be selected, got %v", tc.checked, checked)
			}
		})
	}
}

func TestFollowOpenChat(t *testing.T) {
	alpha, beta := testChannel{0, "Alpha"}, testChannel{1, "Beta"}
	tests := []struct {
		name    string
		message bool
		lists   [][]testChannel
		want    string
	}{
		{name: "unmoved", lists: [][]testChannel{{alpha, beta}}, want: "channel:0"},
		{name: "moved", lists: [][]testChannel{{{0, "Beta"}, {1, "Alpha"}}}, want: "channel:1"},
		{name: "removed without messages", lists: [][]testChannel{{beta}}, want: "retired"},
		{
			name:  "removed without messages and back",
			lists: [][]testChannel{{beta}, {beta, {2, "Alpha"}}},
			want:  "channel:2",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := domain.NewChatStore()
			known := setChannels(store, nil, alpha, beta)
			for _, list := range tc.lists {
				known = setChannels(store, known, list...)
			}

			got := followOpenChat(store, readShownChats(store, 0), "channel:0", 0)

			if tc.want == "retired" {
				if !domain.IsRetiredKey(got) {
					t.Fatalf("expected a retired key, got %q", got)
				}
			} else if got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestFollowReadMarks(t *testing.T) {
	older, newer := time.Unix(100, 0), time.Unix(200, 0)
	tests := []struct {
		name   string
		read   map[string]time.Time
		unread map[string]bool
		moves  map[string]string
		want   map[string]time.Time
	}{
		{
			name:   "swap",
			read:   map[string]time.Time{"a": older, "b": newer},
			unread: map[string]bool{"a": false, "b": false},
			moves:  map[string]string{"a": "b", "b": "a"},
			want:   map[string]time.Time{"a": newer, "b": older},
		},
		{
			name:   "merge of read chats",
			read:   map[string]time.Time{"a": older, "b": newer},
			unread: map[string]bool{"a": false, "b": false},
			moves:  map[string]string{"a": "b"},
			want:   map[string]time.Time{"b": newer},
		},
		{
			name:   "merge keeps what is unread",
			read:   map[string]time.Time{"a": older, "b": newer},
			unread: map[string]bool{"a": true, "b": false},
			moves:  map[string]string{"a": "b"},
			want:   map[string]time.Time{"b": older},
		},
		{
			name:   "merge of unread chats",
			read:   map[string]time.Time{"a": newer, "b": older},
			unread: map[string]bool{"a": true, "b": true},
			moves:  map[string]string{"a": "b"},
			want:   map[string]time.Time{"b": older},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Map order is random, and the result must not depend on it.
			for range 20 {
				got := followReadMarks(tc.read, tc.unread, tc.moves)
				if !maps.Equal(got, tc.want) {
					t.Fatalf("expected %v, got %v", tc.want, got)
				}
			}
		})
	}
}

// drawnText is what the widget puts on screen, which truncation makes differ from
// its text.
func drawnText(object fyne.CanvasObject) string {
	var drawn strings.Builder
	for _, part := range fynetest.LaidOutObjects(object) {
		if text, ok := part.(*canvas.Text); ok && text.Visible() {
			drawn.WriteString(text.Text)
		}
	}

	return drawn.String()
}

func (h *movesTestTab) awaitStatus(t *testing.T, want string) {
	t.Helper()
	var label *widget.Label
	h.ui.waitFor(t, func() bool {
		label = findLabelByPrefix(h.tab, want)

		return label != nil
	})
	if got := drawnText(label); got != want {
		t.Fatalf("expected %q to be drawn, got %q", want, got)
	}
	// The counter shares the row and must not be squeezed by the status.
	counter := findLabelByPrefix(h.tab, fmt.Sprintf("%d/200 bytes", len(h.entry.Text)))
	if counter == nil || drawnText(counter) != counter.Text {
		t.Fatalf("expected the byte counter to stay readable")
	}
}

func TestChatsTabSendRefusalIsReadable(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.sendErr = errors.New(channelsChangedError)

	h.send(t, "hello")

	h.awaitStatus(t, "Send failed: "+channelsChangedError)
	if h.entry.Text != "hello" {
		t.Fatalf("expected the text to be kept, got %q", h.entry.Text)
	}
}

// assertStaysWithoutChat lets a message arrive in another chat and checks that
// nothing opens it.
func (h *movesTestTab) assertStaysWithoutChat(t *testing.T) {
	t.Helper()
	msg := incomingMessage("channel:1", "late", "late news", time.Now().Add(2*time.Hour))
	msg.ChatRevision = h.store.Snapshot(0).Revision
	h.store.AppendMessage(msg)
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "someone: late news") != nil })

	if findLabelByPrefix(h.tab, "No chat selected") == nil {
		t.Fatalf("expected no chat to open by itself")
	}
	if !h.entry.Disabled() {
		t.Fatalf("expected the composer to stay disabled")
	}
}

func TestChatsTabDeletedDMIsNotReplaced(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.store.UpsertChat(domain.Chat{Key: "dm:!00000001", Title: "Carol", Type: domain.ChatTypeDM})
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "Carol") != nil })
	h.tapChat(t, "Carol")
	h.entry.SetText("draft")

	h.store.DeleteChat("dm:!00000001")
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "No chat selected") != nil })

	if h.entry.Text != "" {
		t.Fatalf("expected the draft to be cleared, got %q", h.entry.Text)
	}
	h.assertStaysWithoutChat(t)

	h.tapChat(t, "Beta")
	h.assertOpen(t)
}

func TestChatsTabOpensChatAfterDatabaseClear(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.store.UpsertChat(domain.Chat{Key: "dm:!00000001", Title: "Carol", Type: domain.ChatTypeDM})
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "Carol") != nil })
	h.tapChat(t, "Carol")
	selections := len(h.selected)

	h.store.Reset()
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "No chat selected") != nil })
	h.store.UpsertChat(domain.Chat{Key: "channel:0", Title: "Alpha", Type: domain.ChatTypeChannel})

	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "No chat selected") == nil })
	h.assertOpen(t)
	if len(h.selected) != selections {
		t.Fatalf("expected a chat opened by itself not to replace the saved one, got %v", h.selected[selections:])
	}
}

func TestChatsTabDeleteConfirmedBeforeRedrawOfReturnedChannel(t *testing.T) {
	var deleted []string
	h := newMovesTestTab(t, movesTabOptions{deleteChat: func(_ *domain.ChatStore, key string) error {
		deleted = append(deleted, key)

		return nil
	}})
	h.removeAlpha(t)
	h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})
	h.chooseMenuItem(1)
	dialog := h.window.Canvas().Overlays().Top()

	// The channel is back in the store, but the tab has not redrawn yet.
	h.setChannels(testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	fynetest.Tap(mustFindLaidOutButton(t, dialog, "Yes"))
	h.ui.waitFor(t, func() bool { return !h.noticeShown() })

	if len(deleted) != 0 {
		t.Fatalf("expected nothing to be deleted, got %v", deleted)
	}
	h.assertOpen(t)
}

// newScrolledTestTab has a long open chat scrolled to its start and no focus.
func newScrolledTestTab(t *testing.T) (*movesTestTab, *escList) {
	t.Helper()
	h := newMovesTestTab(t, movesTabOptions{})
	now := time.Now()
	for i := range 30 {
		id := fmt.Sprintf("old-%d", i)
		h.store.AppendMessage(incomingMessage("channel:0", id, id, now.Add(time.Duration(i)*time.Millisecond)))
	}
	_, messages := h.lists(t)
	h.ui.waitFor(t, func() bool { return messages.Length() == 31 })
	// The test driver sizes the list content only in a layout pass, and a stale
	// size keeps the list from scrolling.
	fynetest.LaidOutObjects(h.tab)
	messages.ScrollToTop()
	h.window.Canvas().Unfocus()

	return h, messages
}

// moveOpenRowDown makes Beta the most recent chat, above the open one.
func (h *movesTestTab) moveOpenRowDown(t *testing.T) {
	t.Helper()
	h.store.AppendMessage(incomingMessage("channel:1", "newest", "newest", time.Now().Add(time.Hour)))
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "someone: newest") != nil })
}

func TestChatsTabShiftedRowKeepsScrollAndFocus(t *testing.T) {
	h, messages := newScrolledTestTab(t)
	// Alpha is now above Beta.
	h.store.AppendMessage(incomingMessage("channel:0", "up", "up", time.Now().Add(time.Minute)))
	h.ui.waitFor(t, func() bool { return messages.Length() == 32 })
	fynetest.LaidOutObjects(h.tab)
	messages.ScrollToTop()
	h.window.Canvas().Unfocus()

	h.moveOpenRowDown(t)

	if got := messages.GetScrollOffset(); got != 0 {
		t.Fatalf("expected the scroll position to be kept, got offset %v", got)
	}
	if focused := h.window.Canvas().Focused(); focused != nil {
		t.Fatalf("expected no focus to be taken, got %T", focused)
	}
}

func TestChatsTabScrollsToSentMessageAfterMove(t *testing.T) {
	h, messages := newScrolledTestTab(t)
	h.send(t, "hello")

	h.swap()
	h.store.AppendMessage(domain.ChatMessage{
		ChatKey: "channel:1", ChatRevision: 1, DeviceMessageID: "sent", Direction: domain.MessageDirectionOut,
		Body: "hello", At: time.Now().Add(time.Minute),
	})
	h.ui.waitFor(t, func() bool { return messages.Length() == 32 })

	if messages.GetScrollOffset() == 0 {
		t.Fatalf("expected the list to scroll to the sent message")
	}
}

func TestChatsTabStartsBeforeSavedChatExists(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	h := &closeTestTab{store: domain.NewChatStore()}
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.tab = newChatsTab(chatsTabOptions{
		Window: h.window,
		Store:  h.store,
		Sender: sendTextFunc(func(string, string, radio.TextSendOptions) <-chan radio.SendResult {
			return make(chan radio.SendResult)
		}),
		SelectedKey:    "channel:1",
		OnChatSelected: func(key string, _ uint64) { h.selected = append(h.selected, key) },
	})
	h.window.SetContent(h.tab)
	h.window.Resize(fyne.NewSize(900, 600))
	ui.run()
	h.entry = mustFindEntryByPlaceholder(t, h.tab, closeTestPlaceholder)

	// Nothing can be typed for a chat that is not there.
	if !h.entry.Disabled() || !mustFindButtonByText(t, h.tab, "Send").Disabled() {
		t.Fatalf("expected the composer to be disabled without chats")
	}

	h.store.UpsertChat(domain.Chat{Key: "dm:!00000001", Title: "Carol", Type: domain.ChatTypeDM})
	ui.waitFor(t, func() bool { return !h.entry.Disabled() })

	h.assertOpen(t)
	if len(h.selected) != 0 {
		t.Fatalf("expected the saved selection to be kept, got %v", h.selected)
	}
	// A chat the user picks is saved again.
	h.store.UpsertChat(domain.Chat{Key: "dm:!00000002", Title: "Dave", Type: domain.ChatTypeDM})
	ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "Dave") != nil })
	h.tapChat(t, "Dave")
	if !slices.Equal(h.selected, []string{"dm:!00000002"}) {
		t.Fatalf("expected the picked chat to be saved, got %v", h.selected)
	}
}

func TestChatsTabResetAndNewChatInOneRedraw(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.entry.SetText("secret")

	h.store.Reset()
	h.store.UpsertChat(domain.Chat{Key: "dm:!00000001", Title: "Carol", Type: domain.ChatTypeDM})
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "Carol") != nil })

	if findLabelByPrefix(h.tab, "No chat selected") == nil {
		t.Fatalf("expected no chat to take over")
	}
	if !h.entry.Disabled() || h.entry.Text != "" {
		t.Fatalf("expected an empty, disabled composer, got %q", h.entry.Text)
	}
}

func (h *movesTestTab) composerFocused() bool {
	focused, ok := h.window.Canvas().Focused().(*escEntry)

	return ok && &focused.Entry == h.entry
}

// tapSend sends with the button, which leaves the composer without focus. The
// result is still waiting in the UI queue on return.
func (h *movesTestTab) tapSend(t *testing.T) {
	t.Helper()
	h.entry.SetText("hello")
	h.window.Canvas().Unfocus()
	fynetest.Tap(mustFindButtonByText(t, h.tab, "Send"))
	h.awaitSent(t)
}

func (h *movesTestTab) awaitSendDone(t *testing.T) {
	t.Helper()
	h.ui.waitFor(t, func() bool { return h.entry.Text == "" })
}

func TestChatsTabComposerFocusAfterSend(t *testing.T) {
	for _, moving := range []bool{false, true} {
		t.Run(fmt.Sprintf("row moves %t", moving), func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.tapSend(t)
			h.awaitSendDone(t)
			if moving {
				// The sent message puts the open chat above Beta.
				h.store.AppendMessage(domain.ChatMessage{
					ChatKey: "channel:0", DeviceMessageID: "sent", Direction: domain.MessageDirectionOut,
					Body: "hello", At: time.Now(),
				})
				h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "you: hello") != nil })
			}

			if !h.composerFocused() {
				t.Fatalf("expected the composer to be focused, got %T", h.window.Canvas().Focused())
			}
		})
	}
}

func TestChatsTabSendLeavesFocusBehind(t *testing.T) {
	tests := []struct {
		name  string
		cover func(*movesTestTab)
	}{
		{name: "another tab", cover: func(h *movesTestTab) { h.tab.Hide() }},
		{name: "overlay", cover: func(h *movesTestTab) {
			widget.NewModalPopUp(widget.NewLabel("dialog"), h.window.Canvas()).Show()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.tapSend(t)
			tc.cover(h)
			requests := h.canvas.focusRequests

			h.awaitSendDone(t)

			if got := h.canvas.focusRequests - requests; got != 0 {
				t.Fatalf("expected no focus to be asked for, got %d requests", got)
			}
		})
	}
}

func (h *movesTestTab) lastSaved(t *testing.T) (string, uint64) {
	t.Helper()
	if len(h.selected) == 0 {
		t.Fatalf("expected a saved selection")
	}

	return h.selected[len(h.selected)-1], h.selectedAt[len(h.selectedAt)-1]
}

func (h *movesTestTab) assertSaved(t *testing.T, key string, revision uint64) {
	t.Helper()
	if gotKey, gotRevision := h.lastSaved(t); gotKey != key || gotRevision != revision {
		t.Fatalf("saved %q at revision %d, want %q at %d", gotKey, gotRevision, key, revision)
	}
}

func TestChatsTabSavesTheRevisionOnScreen(t *testing.T) {
	h := newMovesTestTab(t, movesTabOptions{})
	h.swap()
	// Not redrawn yet, so "Beta" is still in the second slot.
	h.tapChat(t, "Beta")
	h.assertSaved(t, "channel:1", 0)

	h.awaitMessage(t, "channel:0", "after the swap")
	h.tapChat(t, "Alpha")
	h.assertSaved(t, "channel:1", 1)
}

func TestChatsTabOpensTheSavedChatAfterAMove(t *testing.T) {
	// The sync ran between reading the saved chat and building the tab.
	h := newMovesTestTab(t, movesTabOptions{beforeBuild: (*movesTestTab).swap})

	if findLabelByPrefix(h.tab, "No chat selected") != nil || h.messageRow(t, "in alpha") == nil {
		t.Fatalf("expected the history of Alpha to be open")
	}
	h.assertSaved(t, "channel:1", 1)
}

func TestChatsTabRequestedChatTakingTheOpenRow(t *testing.T) {
	requests := make(chan string)
	h := newMovesTestTab(t, movesTabOptions{openRequests: requests})
	// Beta is the first row.
	h.tapChat(t, "Beta")
	// The second send returns once the first request has been queued for the UI.
	requests <- "dm:!00000001"
	requests <- "dm:!00000001"
	h.ui.run()
	h.window.Canvas().Unfocus()

	h.store.UpsertChat(domain.Chat{
		Key: "dm:!00000001", Title: "Carol", Type: domain.ChatTypeDM, UpdatedAt: time.Now().Add(2 * time.Hour),
	})
	h.ui.waitFor(t, func() bool { return findLabelByPrefix(h.tab, "Carol") != nil })

	h.assertSaved(t, "dm:!00000001", 0)
	if !h.composerFocused() {
		t.Fatalf("expected the composer to be focused, got %T", h.window.Canvas().Focused())
	}
}

// useDefaultWindow puts the tab into a window of the size and layout the app
// starts with.
func (h *movesTestTab) useDefaultWindow(t *testing.T) {
	t.Helper()
	fyne.CurrentApp().Settings().SetTheme(theme.DefaultTheme())
	sidebar := buildSidebarLayout(
		theme.VariantDark,
		map[string]fyne.CanvasObject{"Chats": h.tab},
		[]string{"Chats"},
		map[string]resources.UIIcon{"Chats": resources.UIIconChats},
		newUpdateIndicator(theme.VariantDark, false, nil).Button(),
	)
	h.window.SetContent(container.NewBorder(nil, nil, sidebar.left, nil, sidebar.rightStack))
	h.window.Resize(fyne.NewSize(1000, 700))
}

func TestChatsTabRadioRefusalsFitTheDefaultWindow(t *testing.T) {
	for _, refusal := range []error{radio.ErrChannelsChanged, radio.ErrChannelsUnknown} {
		t.Run(refusal.Error(), func(t *testing.T) {
			h := newMovesTestTab(t, movesTabOptions{})
			h.useDefaultWindow(t)
			h.sendErr = refusal

			// The widest byte counter leaves the status the least room.
			h.send(t, strings.Repeat("0", maxTextMessageBytes))

			h.awaitStatus(t, "Send failed: "+refusal.Error())
		})
	}
}
