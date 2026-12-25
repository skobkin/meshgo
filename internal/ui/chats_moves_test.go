package ui

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	busmsg "github.com/skobkin/meshgo/internal/radio/busmsg"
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
	ui    *uiQueue
	known []domain.ChannelSlot
	sent  chan sentText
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

	return plan.Known
}

func incomingMessage(chatKey, id, body string, at time.Time) domain.ChatMessage {
	return domain.ChatMessage{
		ChatKey: chatKey, DeviceMessageID: id, Direction: domain.MessageDirectionIn, Body: body, At: at,
	}
}

type movesTabOptions struct {
	emptyAlpha bool
	deleteChat func(*domain.ChatStore, string) error
	share      func(domain.Chat, uint64)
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
		closeTestTab: &closeTestTab{store: domain.NewChatStore()},
		ui:           useQueuedUI(t),
		sent:         make(chan sentText, 4),
	}
	h.known = setChannels(h.store, nil, testChannel{0, "Alpha"}, testChannel{1, "Beta"})
	if !options.emptyAlpha {
		h.store.AppendMessage(incomingMessage("channel:0", "1", "in alpha", now))
	}
	h.store.AppendMessage(incomingMessage("channel:1", "2", "in beta", now.Add(time.Minute)))
	select {
	case <-h.store.Changes():
	default:
	}
	var deleteChat func(string) error
	if options.deleteChat != nil {
		deleteChat = func(key string) error { return options.deleteChat(h.store, key) }
	}
	h.window = fynetest.NewTempWindow(t, widget.NewLabel(""))
	h.tab = newChatsTab(
		h.window,
		h.store,
		sendTextFunc(func(chatKey, _ string, opts radio.TextSendOptions) <-chan radio.SendResult {
			result := make(chan radio.SendResult, 1)
			result <- radio.SendResult{Err: h.sendErr}
			h.sent <- sentText{chatKey: chatKey, opts: opts}

			return result
		}),
		nil, nil, nil, nil,
		"channel:0",
		nil, nil, deleteChat, options.share, nil,
	)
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

// awaitMessage files a new message in slot 1, where the open chat is after a swap,
// and waits until the tab shows it, which means that it has caught up with the store.
func (h *movesTestTab) awaitMessage(t *testing.T) {
	t.Helper()
	const body = "alpha again"
	msg := incomingMessage("channel:1", body, body, time.Now().Add(time.Hour))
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

	h.swap()
	h.awaitMessage(t)

	h.messageRow(t, "in alpha")
	h.assertOpen(t)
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
	h.awaitMessage(t)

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
	h.messageRow(t, "in alpha").TappedSecondary(&fyne.PointEvent{})
	h.chooseMenuItem(2)
	picker := h.window.Canvas().Overlays().Top()
	button := mustFindLaidOutButton(t, picker, defaultReactionEmojis[0])

	h.swap()
	h.awaitMessage(t)
	fynetest.Tap(button)

	got := h.awaitSent(t)
	if got.chatKey != "channel:0" || got.opts.ChatRevision != 0 {
		t.Fatalf("expected the key and revision the picker was opened with, got %+v", got)
	}
	h.ui.waitFor(t, func() bool {
		return findLabelByPrefix(h.tab, "Reaction failed: "+channelsChangedError) != nil
	})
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
}

func TestChatsTabShareFromMenuOpenedBeforeMove(t *testing.T) {
	var shared []domain.Chat
	var revisions []uint64
	h := newMovesTestTab(t, movesTabOptions{share: func(chat domain.Chat, revision uint64) {
		shared = append(shared, chat)
		revisions = append(revisions, revision)
	}})
	h.chatRow(t, "Alpha").TappedSecondary(&fyne.PointEvent{})

	h.swap()
	h.awaitMessage(t)
	h.chooseMenuItem(1)

	if len(shared) != 1 || shared[0].Key != "channel:0" || revisions[0] != 0 {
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
