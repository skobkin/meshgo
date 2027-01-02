package ui

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

var chatsLogger = slog.With("component", "ui.chats")

// chatsListWidth is the width of the chat list until the user drags it.
const chatsListWidth float32 = 250

// chatUncoverPoll is how often a tab with an unread message behind a dialog or a
// menu looks whether that is gone. Fyne does not tell.
const chatUncoverPoll = 500 * time.Millisecond

// chatsTabOptions is what the chats tab is built from. Store is required, the
// rest may be left out.
type chatsTabOptions struct {
	Window      fyne.Window
	Store       *domain.ChatStore
	Sender      MessageSender
	NodeName    func(string) string
	RelayNames  relayNamesResolver
	LocalNodeID func() string
	// Bus reports node changes. Without it node names are read but not followed.
	Bus              bus.MessageBus
	SelectedKey      string
	SelectedRevision uint64
	OpenRequests     <-chan string
	OnChatSelected   func(string, uint64)
	OnDeleteChat     func(string) error
	OnShareChannel   func(domain.Chat, uint64)
	CompactCyrillic  func() bool
	SendGate         *channelSendGate
	// NodeKnown tells whether a peer has a node overview, which OnNodeInfo opens.
	NodeKnown  func(string) bool
	OnNodeInfo func(nodeID string)
	// CanShowOnMap tells whether OnShowOnMap can show a node. Both may be nil.
	CanShowOnMap func(string) bool
	OnShowOnMap  func(nodeID string)
	// WaypointKnown tells whether the waypoint of a line exists, and
	// OnShowWaypoint shows it. WaypointChanges has a value after the waypoints
	// have changed. All may be nil.
	WaypointKnown   func(uint32) bool
	OnShowWaypoint  func(id uint32)
	WaypointChanges <-chan struct{}
	// OtherEscape is asked first about an Escape with nothing focused. It tells
	// whether another tab took it. A canvas gives each press to one handler only.
	OtherEscape func() bool
	// DayTicks is watched for new days, every minute by default.
	DayTicks <-chan time.Time
	// Activity tells whether the window is in front. Without it, it is.
	Activity *windowActivity
}

// chatsTab owns the state of the chats tab. Use it from the UI thread only.
type chatsTab struct {
	opts chatsTabOptions

	nodeNames  *chatNodeNames
	nodeName   func(string) string
	relayNames relayNamesResolver
	// metas is of the messages of the open chat.
	metas chatMetaCache

	// Everything on screen comes from shown, so it belongs to one revision.
	shown        shownChats
	chats        []domain.Chat
	chatRevision uint64
	// moves are the key moves which the list has not been given yet.
	moves         map[string]string
	drawnItems    []chatListItem
	selectedKey   string
	readUpToByKey map[string]chatReadMark
	unreadByKey   map[string]bool
	// messages are those of the open chat, without reactions, which they carry.
	messages []chatMessageData
	// The saved chat can be missing only because the store is not filled yet, as
	// after "Clear database". A chat opened by itself must not replace it then.
	savedChatMissing bool

	pendingScrollChatKey string
	// pendingScrollSeen are the own messages from before the send.
	pendingScrollSeen       map[chatRowKey]bool
	replyToDeviceMessageID  string
	replyShortcutRegistered bool
	pendingRequestedChatKey string
	clearSelectionOnRefresh bool
	// Keeps a store refresh from opening a chat by itself after the user closed
	// the open one, or after it was deleted or removed. Not saved, so a restart
	// opens the last chat.
	keepNoChatOpen bool
	isSending      bool
	// resending has the resends of failed messages, by the packet which their
	// rows still have.
	resending map[string]chatSendRequest
	book      chatNoticeBook
	drafts    chatDraftBook
	// swappingDraft is set while a draft is put into or out of the composer.
	swappingDraft bool
	// keptDraftShown is when a kept draft took the place of a sent message.
	keptDraftShown time.Time
	// attempts counts what was sent or refused.
	attempts uint64

	root        fyne.CanvasObject
	list        *chatListPanel
	header      *chatHeaderBar
	timeline    *chatTimeline
	hint        *chatEmptyHint
	right       *fyne.Container
	composerBox *fyne.Container
	// composerArea holds what a chat which can be sent to has below its messages.
	composerArea *fyne.Container
	composer     *chatComposer
	notices      *chatNoticeList
	readOnly     *chatEmptyReadOnly
	// chromeTooltips are those of everything around the messages, which a redraw
	// of these leaves open.
	chromeTooltips *widgets.HoverTooltipManager
	tooltipManager *widgets.HoverTooltipManager
	// replyNode is the node which was connected when the reply was started, or
	// when it was first sent if none was known then.
	replyNode string
	// popup is the reaction picker or the packet details which are open.
	popup *chatTabPopup
	// awaitingUncover is set while the tab waits for what covers it to go.
	awaitingUncover bool
	after           func(time.Duration, func()) (stop func())
}

func newChatsTab(opts chatsTabOptions) fyne.CanvasObject {
	t := newChatsTabState(opts)
	t.root = newChatsTabWidget(t, t.build())
	t.showInitialChat()
	t.listen()

	return t.root
}

// newChatsTabState reads the store and picks the chat to open.
func newChatsTabState(opts chatsTabOptions) *chatsTab {
	t := &chatsTab{
		opts:       opts,
		nodeName:   opts.NodeName,
		relayNames: opts.RelayNames,
		after:      chatTimelineAfter,
		resending:  make(map[string]chatSendRequest),
	}
	t.book.store = opts.Store
	t.drafts.store = opts.Store
	t.drafts.resets = opts.Store.Resets()
	// Without a bus the node store cannot report changes, so nothing is tracked.
	if opts.Bus != nil {
		t.nodeNames = newChatNodeNames(opts.NodeName, opts.RelayNames, opts.LocalNodeID)
		t.nodeName = t.nodeNames.nameByID
		t.relayNames = t.nodeNames.relayNames
	}
	// The saved key may be from before a move, so the moves since then are read too.
	t.shown = readShownChats(opts.Store, opts.SelectedRevision)
	t.chats = t.shown.Chats
	t.chatRevision = t.shown.Revision
	t.selectedKey = followOpenChat(opts.Store, t.shown, strings.TrimSpace(opts.SelectedKey), opts.SelectedRevision)
	t.readUpToByKey = initialReadIncomingByChat(t.shown, t.chats)
	t.savedChatMissing = t.selectedKey != "" && !hasChat(t.chats, t.selectedKey)
	if t.savedChatMissing {
		t.selectedKey = ""
	}
	if t.selectedKey == "" && len(t.chats) > 0 {
		t.selectedKey = t.chats[0].Key
	}
	chatsLogger.Info(
		"building chats tab",
		"chat_count", len(t.chats),
		"initial_selected_chat", t.selectedKey,
	)
	t.markOpenChatRead()
	t.messages = t.buildMessages(t.shown.Messages(t.selectedKey))

	return t
}

func (t *chatsTab) buildMessages(messages []domain.ChatMessage) []chatMessageData {
	return buildChatMessageData(chatMessageInput{
		Messages:    messages,
		NodeName:    t.nodeName,
		RelayNames:  t.relayNames,
		Metas:       &t.metas,
		LocalNodeID: t.opts.LocalNodeID,
		NodeKnown:   t.opts.NodeKnown,
		// Without a way to show them, the lines need nothing of the waypoints.
		WaypointKnown: t.opts.WaypointKnown,
	})
}

// messageByPacket finds a message of the open chat by its packet ID.
func (t *chatsTab) messageByPacket(packetID string) (chatMessageData, bool) {
	for i := len(t.messages) - 1; i >= 0; i-- {
		if packetID != "" && strings.TrimSpace(t.messages[i].Message.DeviceMessageID) == packetID {
			return t.messages[i], true
		}
	}

	return chatMessageData{}, false
}

// readable reports whether the newest message of the open chat can be seen. The
// second result is set if only a dialog or menu is in the way.
func (t *chatsTab) readable() (seen, covered bool) {
	if t.selectedKey == "" || t.root == nil || !t.root.Visible() ||
		!t.opts.Activity.active() || !t.timeline.AtEnd() {
		return false, false
	}
	covered = !t.inFront()

	return !covered, covered
}

// markOpenChatRead marks the open chat read if it can be seen, and tells again
// what is unread.
func (t *chatsTab) markOpenChatRead() {
	seen, covered := t.readable()
	if seen {
		markChatRead(t.shown, t.readUpToByKey, t.selectedKey)
	}
	t.unreadByKey = chatUnreadByKey(t.shown, t.chats, t.readUpToByKey)
	if covered && t.unreadByKey[t.selectedKey] && !t.awaitingUncover {
		t.awaitingUncover = true
		t.after(chatUncoverPoll, func() {
			t.awaitingUncover = false
			t.checkRead()
		})
	}
}

// checkRead follows everything which can bring unread messages into sight.
func (t *chatsTab) checkRead() {
	if !t.unreadByKey[t.selectedKey] {
		return
	}
	t.markOpenChatRead()
	if !t.unreadByKey[t.selectedKey] {
		t.drawChats()
	}
}

func (t *chatsTab) build() *fyne.Container {
	chromeLayer := container.NewWithoutLayout()
	t.chromeTooltips = widgets.NewHoverTooltipManager(chromeLayer)
	menu := t.menuEvents()
	t.list = newChatListPanel(chatListEvents{
		Open:   func(chatKey string) { t.openChat(chatKey, chatOpenChosen) },
		Menu:   menu,
		Escape: t.handleEscape,
	}, t.chromeTooltips)
	t.header = newChatHeaderBar(chatHeaderEvents{Menu: menu, Escape: t.handleEscape}, t.chromeTooltips)
	t.hint = newChatEmptyHint()
	t.readOnly = newChatEmptyReadOnly()

	tooltipLayer := container.NewWithoutLayout()
	t.tooltipManager = widgets.NewHoverTooltipManager(tooltipLayer)

	events := chatTimelineEvents{
		Menu:         t.openMessageMenu,
		React:        t.openPicker,
		Reply:        t.replyTo,
		Details:      t.openDetails,
		Escape:       t.handleEscape,
		Interacted:   t.checkRead,
		AtEndChanged: func(bool) { t.checkRead() },
	}
	if t.opts.OnNodeInfo != nil {
		events.NodeInfo = t.showSenderInfo
	}
	if t.opts.OnShowWaypoint != nil {
		events.ShowWaypoint = t.showWaypoint
	}
	t.timeline = newChatTimeline(chatMessageRowKind(), events, t.tooltipManager)

	t.notices = newChatNoticeList(chatNoticeEvents{Retry: t.retry, Dismiss: t.dismissNotice, Escape: t.handleEscape}, t.chromeTooltips)
	t.composer = newChatComposer(chatComposerEvents{
		Prepare: t.prepare,
		Send:    t.sendCurrent,
		Changed: func() {
			if t.swappingDraft {
				return
			}
			t.notices.typed()
			t.noticesFollowDraft()
		},
		// The composer grows and shrinks under the notices above it.
		Resized:     func() { t.notices.moved() },
		HoldEnter:   func() bool { return t.notices.justKeyed() },
		CancelReply: t.clearReplyTarget,
		Reply:       t.replyFromShortcut,
		Escape:      t.handleEscape,
	}, t.chromeTooltips)

	if t.opts.SendGate != nil {
		// The tab lives as long as the app, like the gate.
		t.opts.SendGate.onChange = t.onSendGateChange
	}

	if t.opts.Window != nil {
		addCanvasEscapeHandler(t.opts.Window.Canvas(), func() {
			if t.opts.OtherEscape == nil || !t.opts.OtherEscape() {
				t.handleEscape()
			}
		})
	}

	// Without spacing, which would show where there is no notice.
	t.composerArea = container.NewStack(
		newChatFill(widgets.WindowColorContent, 0),
		container.New(layout.NewCustomPaddedVBoxLayout(0),
			newChatFill(widgets.WindowColorDivider, 1), t.notices, t.composer),
	)
	t.composerBox = container.New(layout.NewCustomPaddedVBoxLayout(0), t.composerArea, t.readOnly)
	// The order of the children is that of Tab. The composer is the last one, so
	// that its growth lays out the messages.
	t.right = container.New(
		layout.NewBorderLayout(t.header, t.composerBox, nil, nil),
		t.header, container.NewStack(t.timeline, t.hint), t.composerBox,
	)

	split := newChatSplit(t.list, container.NewStack(newChatFill(widgets.ChatColorBackground, 0), t.right), chatsListWidth)

	return container.NewStack(split, tooltipLayer, chromeLayer)
}

func (t *chatsTab) menuEvents() chatMenuEvents {
	events := chatMenuEvents{Close: t.closeChatFromMenu}
	if t.opts.OnShareChannel != nil {
		events.Share = t.shareChat
	}
	if t.opts.OnNodeInfo != nil {
		events.NodeInfo = t.showNodeInfo
	}
	if t.opts.OnDeleteChat != nil {
		events.Delete = t.confirmDeleteChat
	}

	return events
}

// shareChat shares the channel which had the key at the revision.
func (t *chatsTab) shareChat(chatKey string, revision uint64) {
	t.opts.OnShareChannel(domain.Chat{Key: chatKey, Type: domain.ChatTypeChannel}, revision)
}

func (t *chatsTab) showNodeInfo(chatKey string, _ uint64) {
	// The key of a direct chat doesn't move.
	if peer := chatListPeerID(domain.Chat{Key: chatKey}); peer != "" {
		t.opts.OnNodeInfo(peer)
	}
}

// closeChatFromMenu closes the chat if it is still the open one. The menu or
// button may be from before a move.
func (t *chatsTab) closeChatFromMenu(chatKey string, revision uint64) {
	if t.selectedKey == "" {
		return
	}
	meant, _ := t.opts.Store.ResolveChatKey(chatKey, revision)
	open, _ := t.opts.Store.ResolveChatKey(t.selectedKey, t.chatRevision)
	if meant == open {
		t.closeChat()
	}
}

func (t *chatsTab) chatFacts(chat domain.Chat) chatListFacts {
	latest, ok := latestNonReactionMessage(t.shown.Messages(chat.Key))

	return chatListFacts{
		Chat:          chat,
		Revision:      t.chatRevision,
		Latest:        latest,
		HasLatest:     ok,
		NodeName:      t.nodeName,
		NodeKnown:     t.opts.NodeKnown,
		Unread:        t.unreadByKey[chat.Key],
		PausedReason:  t.opts.SendGate.Reason(chat.Key),
		ShareDisabled: t.opts.SendGate.channelsLoading(),
	}
}

func (t *chatsTab) listItems() []chatListItem {
	items := make([]chatListItem, 0, len(t.chats))
	for _, chat := range t.chats {
		items = append(items, chatListItemFor(t.chatFacts(chat)))
	}

	return items
}

// drawChats shows the chats in the list and the open one in the header.
func (t *chatsTab) drawChats() {
	t.drawnItems = t.listItems()
	t.list.SetItems(t.drawnItems, t.selectedKey, t.moves)
	t.moves = nil

	var open chatListFacts
	if i := chatIndexByKey(t.chats, t.selectedKey); i >= 0 {
		open = t.chatFacts(t.chats[i])
	}
	t.header.SetState(chatHeaderStateFor(open))
}

// drawHint puts a hint in the place of the messages if there are none.
func (t *chatsTab) drawHint() {
	switch {
	case t.selectedKey == "" && len(t.chats) == 0:
		t.hint.SetKind(chatEmptyNoChats)
	case t.selectedKey == "":
		t.hint.SetKind(chatEmptyNoSelection)
	case len(t.messages) == 0:
		t.hint.SetKind(chatEmptyNoMessages)
	default:
		t.hint.Hide()

		return
	}
	t.hint.Show()
}

// layoutComposer shows what the open chat has in place of the composer: nothing
// without a chat, and a note for a removed channel. A notice stays with either.
func (t *chatsTab) layoutComposer() {
	open, removed := t.selectedKey != "", domain.IsRetiredKey(t.selectedKey)
	changed := false
	show := func(object fyne.CanvasObject, shown bool) {
		if object.Visible() != shown {
			setObjectShown(object, shown)
			changed = true
		}
	}
	show(t.composerBox, open)
	show(t.readOnly, removed)
	show(t.composerArea, !removed || len(t.notices.shown) > 0)
	// Hiding the composer itself also drops its focus and tooltips.
	show(t.composer, open && !removed)
	if changed {
		t.notices.moved()
		t.right.Refresh()
	}
}

// focusComposer gives the composer the focus, if the open chat has one. It goes
// by the canvas of the tab: the composer may not have been painted yet.
func (t *chatsTab) focusComposer() {
	fyneCanvas := canvasForObject(t.root)
	if fyneCanvas != nil && t.composer.Visible() {
		fyneCanvas.Focus(t.composer.entry)
	}
}

// leave drops what a hidden tab must not keep.
func (t *chatsTab) leave() {
	t.list.Leave()
	t.header.Leave()
	t.chromeTooltips.Hide(nil)
	t.closePopup()
	t.timeline.Leave()
}

// confirmDeleteChat asks before it deletes a DM or a removed channel.
func (t *chatsTab) confirmDeleteChat(chatKey string, _ uint64) {
	// A channel which is back has another key, so the menu's one finds nothing.
	index := chatIndexByKey(t.chats, chatKey)
	if index < 0 {
		return
	}
	selected := t.chats[index]
	removed := domain.IsRetiredKey(selected.Key)
	if !domain.IsDMChat(selected) && !removed {
		return
	}
	window := t.opts.Window
	if window == nil {
		chatsLogger.Warn("delete chat failed: active window unavailable", "chat_key", selected.Key)

		return
	}
	title := chatDisplayTitle(selected, t.nodeName)
	if strings.TrimSpace(title) == "" {
		title = selected.Key
	}
	question := "Delete DM chat?"
	message := fmt.Sprintf("Delete local DM history for %s from this desktop app?", title)
	if removed {
		question = "Delete removed channel?"
		message = fmt.Sprintf("Delete local history of the removed channel %s from this desktop app?", title)
	}
	dialog.ShowConfirm(
		question,
		message,
		func(ok bool) {
			if ok {
				t.deleteChat(selected.Key)
			}
		},
		window,
	)
}

func (t *chatsTab) deleteChat(chatKey string) {
	// The channel may have come back while the question was open, even if the
	// tab has not redrawn yet.
	if _, exists := t.opts.Store.ChatByKey(chatKey); !exists {
		return
	}
	if chatKey == t.selectedKey {
		t.clearSelectionOnRefresh = true
	}
	if err := t.opts.OnDeleteChat(chatKey); err != nil {
		chatsLogger.Warn("delete chat failed", "chat_key", chatKey, "error", err)
		dialog.ShowError(err, t.opts.Window)
		// The chat can be gone all the same, if only saving the config failed.
		if _, exists := t.opts.Store.ChatByKey(chatKey); exists {
			if chatKey == t.selectedKey {
				t.clearSelectionOnRefresh = false
			}

			return
		}
	}
	// A removed channel keeps its notices otherwise, and could bring them back.
	t.book.removeChat(chatKey)
	// The chat may be back before the redraw, which then would keep its draft.
	t.drafts.removeChat(chatKey)
	if chatKey == t.selectedKey {
		t.clearComposer()
	}
}

// chatOpen says why a chat is opened.
type chatOpen int

const (
	chatOpenChosen    chatOpen = iota // the user picked it in the list
	chatOpenRequested                 // another part of the app asked for it
	chatOpenByItself                  // at the start, or when there was none
	chatOpenKept                      // the open chat, redrawn and perhaps under a new key
)

// openChat makes the chat the open one.
func (t *chatsTab) openChat(chatKey string, why chatOpen) {
	if !hasChat(t.chats, chatKey) || (chatKey == t.selectedKey && why == chatOpenChosen) {
		return
	}
	t.showChat(chatKey, why, t.buildMessages(t.shown.Messages(chatKey)))
}

// showChat shows a listed chat with its messages. Only a new choice is saved as
// such: whoever moves the channels moves the saved selection too.
func (t *chatsTab) showChat(chatKey string, why chatOpen, messages []chatMessageData) {
	changed := why != chatOpenKept && chatKey != t.selectedKey
	if changed {
		t.leaveChat()
	}
	t.selectedKey = chatKey
	t.keepNoChatOpen = false
	if why != chatOpenKept {
		// It opens at its end, which follows a message sent before by itself.
		t.pendingScrollChatKey = ""
		chatsLogger.Debug("chat selected", "chat_key", chatKey, "chat_title", t.chats[chatIndexByKey(t.chats, chatKey)].Title)
		if why != chatOpenByItself || !t.savedChatMissing {
			t.savedChatMissing = false
			if t.opts.OnChatSelected != nil {
				t.opts.OnChatSelected(t.selectedKey, t.chatRevision)
			}
		}
	}
	if why == chatOpenKept {
		t.followResentReplyTarget(messages)
	}
	t.messages = messages
	// A chat which was only redrawn keeps its place.
	if why == chatOpenKept {
		t.timeline.Update(messages)
	} else {
		t.timeline.Open(messages)
	}
	if changed {
		t.enterChat()
	} else if why == chatOpenKept {
		t.adoptMergedDraft()
	}
	t.markOpenChatRead()
	t.drawOpenChat()
	// The user did nothing when the open chat was only redrawn.
	if why != chatOpenKept {
		t.focusComposer()
	}
}

// followResentReplyTarget keeps a reply on its original if that was sent again,
// which gave it another packet ID but left its row.
func (t *chatsTab) followResentReplyTarget(next []chatMessageData) {
	old, ok := t.messageByPacket(t.replyToDeviceMessageID)
	if !ok {
		return
	}
	i := slices.IndexFunc(next, func(m chatMessageData) bool { return m.Key == old.Key })
	if i >= 0 {
		t.replyToDeviceMessageID = strings.TrimSpace(next[i].Message.DeviceMessageID)
	}
}

// drawOpenChat shows all which depends on the chats and on which one is open.
func (t *chatsTab) drawOpenChat() {
	// A reply needs its original.
	if _, ok := t.messageByPacket(t.replyToDeviceMessageID); !ok && t.replyToDeviceMessageID != "" {
		t.replyToDeviceMessageID = ""
		t.openChatNotice("Reply was cancelled: the original message is gone.")
	}
	t.refreshReplyIndicator()
	t.applyComposerState()
	t.drawChats()
	t.drawHint()
	// Nothing is kept of a chat which is closed.
	if t.selectedKey == "" {
		t.metas = chatMetaCache{}
	}
	t.closeStalePopup()
	t.refreshDetails()
	t.ensureReplyShortcut()
}

func (t *chatsTab) openMessageMenu(data chatMessageData, at chatAnchor, byKeyboard bool) {
	fyneCanvas := canvasForObject(t.root)
	if fyneCanvas == nil {
		return
	}
	// Each asks again whether the chat of the message is still the open one.
	inChat := func(handler func(chatMessageData)) func(chatMessageData) {
		return func(data chatMessageData) {
			if !t.isOpenChat(data.Message.ChatKey, data.Message.ChatRevision) {
				chatsLogger.Debug("message menu ignored: the chat is not open", "chat_key", data.Message.ChatKey)

				return
			}
			handler(t.rowNow(data))
		}
	}
	// What sends is bound to the node which was connected when the menu opened.
	node := t.localNodeID()
	onNode := func(handler func(chatMessageData)) func(chatMessageData) {
		return func(data chatMessageData) {
			if t.nodeChangedFrom(node) {
				t.openChatNotice(chatNodeChangedReason)

				return
			}
			handler(data)
		}
	}
	handlers := chatMessageMenuHandlers{
		Reply: inChat(onNode(t.replyTo)),
		React: inChat(onNode(func(data chatMessageData) { t.openPicker(data, at, byKeyboard) })),
		CopyText: inChat(func(data chatMessageData) {
			fyne.CurrentApp().Clipboard().SetContent(data.Message.Body)
		}),
		Details: inChat(func(data chatMessageData) { t.openDetails(data, at, byKeyboard) }),
	}
	// The mouse has the quote and the name of the sender for these.
	if byKeyboard {
		handlers.ShowOriginal = inChat(func(data chatMessageData) { t.timeline.ShowOriginal(data.Quote.Target) })
		if t.opts.OnNodeInfo != nil {
			handlers.NodeInfo = inChat(t.showSenderInfo)
		}
	}
	if t.opts.OnShowWaypoint != nil {
		handlers.ShowWaypoint = inChat(t.showWaypoint)
	}
	if t.opts.OnShowOnMap != nil && t.opts.CanShowOnMap != nil && t.opts.CanShowOnMap(data.SenderID) {
		handlers.ShowOnMap = inChat(func(data chatMessageData) { t.opts.OnShowOnMap(data.SenderID) })
	}
	if _, on := t.resending[data.Message.DeviceMessageID]; !on {
		handlers.Resend = inChat(onNode(func(data chatMessageData) { t.resend(data, node) }))
	}
	blocked := t.opts.SendGate.Reason(data.Message.ChatKey) != ""
	t.openPopup(data, func(_ fyne.Canvas, closed func()) func() {
		return showPopupMenu(
			fyneCanvas, newChatMessageMenu(data, blocked, handlers), chatAnchor{Position: at.Position, Size: at.Size}, closed)
	})
}

// rowNow is the row of data as it is when a menu entry is used: a resend may
// have given its message another packet ID since the menu opened. The chat stays
// the one which the menu was opened on, for checkSend.
func (t *chatsTab) rowNow(data chatMessageData) chatMessageData {
	chatKey, revision := data.Message.ChatKey, data.Message.ChatRevision
	if i := slices.IndexFunc(t.messages, func(m chatMessageData) bool { return m.Key == data.Key }); i >= 0 {
		data = t.messages[i]
	}
	if m, ok := t.messageOfRow(chatKey, revision, data.Key); ok {
		data.Message = m
	}
	data.Message.ChatKey, data.Message.ChatRevision = chatKey, revision

	return data
}

// isOpenChat tells whether the key of that revision means the open chat.
func (t *chatsTab) isOpenChat(chatKey string, revision uint64) bool {
	return t.selectedKey != "" && t.book.keyNow(chatKey, revision) == t.book.keyNow(t.selectedKey, t.chatRevision)
}

// chatTabPopup is a pop-up about a message.
type chatTabPopup struct {
	close func()
	// picker is closed by the send gate too.
	picker bool
	// update is set for the packet details, which show the message of key.
	key    chatRowKey
	update func(chatMessageData)
	// chatKey and revision name the chat of the message, removed tells that its
	// channel was gone already.
	chatKey  string
	revision uint64
	removed  bool
}

// openPopup opens a pop-up about a message in the place of another one.
func (t *chatsTab) openPopup(data chatMessageData, open func(fyne.Canvas, func()) (closePopup func())) {
	fyneCanvas := canvasForObject(t.root)
	if fyneCanvas == nil {
		return
	}
	t.closePopup()
	popup := &chatTabPopup{
		chatKey:  data.Message.ChatKey,
		revision: data.Message.ChatRevision,
		removed:  domain.IsRetiredKey(data.Message.ChatKey),
	}
	t.popup = popup
	t.timeline.setCovered(true)
	popup.close = open(fyneCanvas, func() {
		if t.popup == popup {
			t.popup = nil
			t.timeline.setCovered(false)
		}
		t.checkRead()
	})
	if popup.close == nil {
		t.popup = nil
		t.timeline.setCovered(false)
	}
}

func (t *chatsTab) closePopup() {
	if t.popup != nil && t.popup.close != nil {
		t.popup.close()
	}
}

// closeStalePopup closes a pop-up whose chat was left, deleted or removed, or
// whose key has come to mean another one.
func (t *chatsTab) closeStalePopup() {
	p := t.popup
	if p == nil {
		return
	}
	if !t.isOpenChat(p.chatKey, p.revision) ||
		(!p.removed && domain.IsRetiredKey(t.selectedKey)) {
		t.closePopup()
	}
}

func (t *chatsTab) openPicker(data chatMessageData, at chatAnchor, byKeyboard bool) {
	message := data.Message
	if t.opts.Sender == nil || t.opts.SendGate.Reason(message.ChatKey) != "" {
		return
	}
	node := t.localNodeID()
	t.openPopup(data, func(fyneCanvas fyne.Canvas, closed func()) func() {
		return openReactionPicker(fyneCanvas, at, byKeyboard, message, func(emoji string) {
			t.send(chatSendRequest{
				kind: chatNoticeReaction, chatKey: message.ChatKey, revision: message.ChatRevision,
				targetID: strings.TrimSpace(message.DeviceMessageID), targetRow: data.Key, body: emoji,
				action: chatActionOn("Reaction", data), node: node,
			})
		}, closed)
	})
	if t.popup != nil {
		t.popup.picker = true
	}
}

func (t *chatsTab) openDetails(data chatMessageData, at chatAnchor, byKeyboard bool) {
	if bubble, ok := t.timeline.bubbleAnchor(data.Key); ok {
		at.Beside = &chatBubbleSide{Position: bubble.Position, Size: bubble.Size, Left: data.outgoing()}
	}
	var update func(chatMessageData)
	t.openPopup(data, func(fyneCanvas fyne.Canvas, closed func()) func() {
		closeDetails, show := chatMessageDetailsOpen(fyneCanvas, at, byKeyboard, data, closed)
		update = show

		return closeDetails
	})
	if t.popup != nil {
		t.popup.key, t.popup.update = data.Key, update
	}
}

// refreshDetails keeps open packet details to what their message is now.
func (t *chatsTab) refreshDetails() {
	p := t.popup
	if p == nil || p.update == nil {
		return
	}
	i := slices.IndexFunc(t.messages, func(m chatMessageData) bool { return m.Key == p.key })
	if i < 0 {
		t.closePopup()

		return
	}
	p.update(t.messages[i])
}

func (t *chatsTab) showSenderInfo(data chatMessageData) {
	t.opts.OnNodeInfo(data.SenderID)
}

func (t *chatsTab) replyTo(data chatMessageData) {
	t.setReplyTarget(&data.Message)
}

// refreshReplyIndicator shows in the composer what is replied to.
func (t *chatsTab) refreshReplyIndicator() {
	replyID := strings.TrimSpace(t.replyToDeviceMessageID)
	// A removed channel keeps its reply out of sight, in case it comes back.
	if replyID == "" || domain.IsRetiredKey(t.selectedKey) {
		t.composer.SetReply(nil)

		return
	}
	reply := chatComposerReply{}
	if original, ok := t.messageByPacket(replyID); ok {
		if original.outgoing() {
			reply.Sender = ownSenderName
		} else {
			reply.Sender, reply.SenderID = original.SenderName, original.SenderID
		}
		reply.Text, reply.Available = original.Message.Body, true
		if compactWhitespace(original.Message.Body) == "" {
			reply.Text = "(empty)"
		}
	}
	t.composer.SetReply(&reply)
}

func (t *chatsTab) clearReplyTarget() {
	t.replyToDeviceMessageID = ""
	t.refreshReplyIndicator()
	t.noticesFollowDraft()
}

func (t *chatsTab) setReplyTarget(message *domain.ChatMessage) {
	// A message menu can outlive the channel, so the open chat is checked too.
	if message == nil || !canReplyToMessage(*message) || domain.IsRetiredKey(t.selectedKey) ||
		t.book.keyNow(message.ChatKey, message.ChatRevision) != t.book.keyNow(t.selectedKey, t.chatRevision) {
		t.openChatNotice("Reply unavailable for this message")

		return
	}
	t.replyToDeviceMessageID = strings.TrimSpace(message.DeviceMessageID)
	t.replyNode = t.localNodeID()
	t.refreshReplyIndicator()
	t.noticesFollowDraft()
	t.focusComposer()
}

// replyFromShortcut replies to the message the pointer or the keys chose, else
// to the latest one.
func (t *chatsTab) replyFromShortcut() {
	// Ctrl+R in another tab must not take the focus here.
	if !t.composer.Visible() || !t.inFront() {
		return
	}
	if target, ok := t.timeline.ReplyTarget(); ok && target.Actions.Reply {
		t.setReplyTarget(&target.Message)

		return
	}
	if latest := latestReplyTarget(t.shown.Messages(t.selectedKey)); latest != nil {
		t.setReplyTarget(latest)
	}
}

func (t *chatsTab) ensureReplyShortcut() {
	if t.replyShortcutRegistered {
		return
	}
	fyneCanvas := canvasForObject(t.root)
	if fyneCanvas == nil {
		return
	}
	shortcut := &desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl}
	fyneCanvas.AddShortcut(shortcut, func(fyne.Shortcut) {
		t.replyFromShortcut()
	})
	t.replyShortcutRegistered = true
}

func (t *chatsTab) prepare(text string) preparedOutgoingText {
	compactCyrillic := t.opts.CompactCyrillic != nil && t.opts.CompactCyrillic()

	return prepareOutgoingText(text, compactCyrillic)
}

// inFront is false for a hidden tab, which keeps its focus, and for one behind
// a dialog.
func (t *chatsTab) inFront() bool {
	if t.root == nil || !t.root.Visible() {
		return false
	}
	fyneCanvas := canvasForObject(t.root)

	return fyneCanvas == nil || fyneCanvas.Overlays().Top() == nil
}

func (t *chatsTab) applyComposerState() {
	removed := domain.IsRetiredKey(t.selectedKey)
	canType := !t.isSending && t.selectedKey != "" && !removed && t.opts.Sender != nil
	// A blocked chat keeps the entry, so that typing and the focus stay.
	t.timeline.SetSendBlocked(t.opts.SendGate.Reason(t.selectedKey) != "")
	t.composer.SetState(chatComposerState{
		CanType: canType,
		CanSend: canType && t.opts.SendGate.Reason(t.selectedKey) == "",
	})
	t.renderNotices()
	t.layoutComposer()
}

func (t *chatsTab) onSendGateChange() {
	if p := t.popup; p != nil && p.picker && t.opts.SendGate.Reason(p.chatKey) != "" {
		t.closePopup()
	}
	t.applyComposerState()
	// The header says that sending is paused, and the menus follow too.
	t.drawChats()
}

func (t *chatsTab) setSending(inFlight bool) {
	t.isSending = inFlight
	t.applyComposerState()
}

func (t *chatsTab) sendCurrent() {
	if t.notices.now().Sub(t.keptDraftShown) < chatNoticeSettle {
		chatsLogger.Debug("send ignored: a kept draft has just appeared")

		return
	}
	draft := t.composer.Text()
	prepared := t.prepare(draft)
	if t.selectedKey == "" {
		chatsLogger.Debug("send ignored: no selected chat")

		return
	}
	if prepared.body == "" {
		chatsLogger.Debug("send ignored: empty message text")

		return
	}
	if prepared.byteCount > maxTextMessageBytes {
		chatsLogger.Info("send blocked: message exceeds 200 bytes", "chat_key", t.selectedKey, "bytes", prepared.byteCount)

		return
	}

	replyID := strings.TrimSpace(t.replyToDeviceMessageID)
	var node string
	if replyID != "" {
		node = t.replyNode
	}
	t.send(chatSendRequest{
		kind: chatNoticeMessage, chatKey: t.selectedKey, revision: t.chatRevision, targetID: replyID,
		body: prepared.body, draft: draft, action: t.messageAction(replyID), node: node,
	})
}

func (t *chatsTab) finishSend(sent chatSendRequest, err error) {
	// The chat may have moved or been closed since.
	own := t.isOpenChat(sent.chatKey, sent.revision)
	message := sent.kind == chatNoticeMessage
	// After a failure it can be sent again. After a success the row gets the new
	// packet, maybe only later, and pruneResending forgets the resend then.
	if err != nil {
		delete(t.resending, sent.resendID)
	}
	switch {
	case err != nil:
		chatsLogger.Warn("send failed", "chat_key", sent.chatKey, "bytes", len(sent.body), "target_message_id", sent.targetID, "error", err)
		if message {
			t.pendingScrollChatKey = ""
		}
		t.addNotice(sendFailure(sent, err))
	case message:
		chatsLogger.Info("chat message sent", "chat_key", sent.chatKey, "bytes", len(sent.body))
		// Another chat's composer is left alone, even if it holds the same text.
		submitted := own && t.composer.Text() == sent.draft
		if submitted {
			// Not SetText, which would leave a selection open for the next text.
			t.composer.SetDraft("")
		}
		if own && t.stillReplyingTo(sent) {
			t.clearReplyTarget()
		}
		if submitted {
			t.showKeptDraft()
		} else {
			t.drafts.sent(sent)
		}
	case sent.kind == chatNoticeResend:
		chatsLogger.Info("chat message resent", "chat_key", sent.chatKey, "resent_message_id", sent.resendID)
	default:
		chatsLogger.Info("reaction sent", "chat_key", sent.chatKey, "target_message_id", sent.targetID)
	}
	if !message {
		return
	}
	t.setSending(false)
	// Sending disabled the entry, which took the focus. The user may have put
	// it elsewhere since.
	if fyneCanvas := canvasForObject(t.root); own && t.inFront() && fyneCanvas != nil && fyneCanvas.Focused() == nil {
		t.focusComposer()
	}
}

func (t *chatsTab) closeChat() {
	chatsLogger.Debug("closing chat", "chat_key", t.selectedKey)
	t.keepNoChatOpen = true
	t.leaveChat()
	t.selectedKey = ""
	t.pendingRequestedChatKey = ""
	t.pendingScrollChatKey = ""
	t.messages = nil
	t.timeline.Open(nil)
	t.drawOpenChat()
	// The chat list stays, with its focus.
	if fyneCanvas := canvasForObject(t.root); fyneCanvas != nil && fyneCanvas.Focused() != fyne.Focusable(t.list.rows) {
		fyneCanvas.Unfocus()
	}
}

func (t *chatsTab) handleEscape() {
	if !t.inFront() || t.selectedKey == "" {
		return
	}
	if t.replyToDeviceMessageID != "" && !domain.IsRetiredKey(t.selectedKey) {
		t.clearReplyTarget()

		return
	}
	t.closeChat()
}

func (t *chatsTab) openRequestedChat(chatKey string) {
	requested := strings.TrimSpace(chatKey)
	if requested == "" {
		return
	}
	t.pendingRequestedChatKey = requested
	if hasChat(t.chats, requested) {
		t.pendingRequestedChatKey = ""
		if requested == t.selectedKey {
			t.focusComposer()
		} else {
			t.openChat(requested, chatOpenRequested)
		}

		return
	}
	t.refreshFromStore()
}

func (t *chatsTab) refreshFromStore() {
	chatsLogger.Debug(
		"refreshing chats tab from store",
		"selected_chat", t.selectedKey,
		"chat_count", len(t.chats),
	)
	t.pruneResending()
	t.dropDraftsAfterReset()
	updated := readShownChats(t.opts.Store, t.chatRevision)
	updatedChats := updated.Chats
	openKey := t.selectedKey
	since := t.chatRevision
	if updated.Revision != t.chatRevision {
		openKey = followOpenChat(t.opts.Store, updated, t.selectedKey, t.chatRevision)
		t.pendingScrollChatKey = followKey(updated.Moves, t.pendingScrollChatKey)
		t.readUpToByKey = followReadMarks(t.readUpToByKey, t.unreadByKey, updated.Moves)
	}
	nextSelectedKey := openKey
	deletedByUser := false
	selfOpened := false
	requestedChatKey := strings.TrimSpace(t.pendingRequestedChatKey)
	switch {
	case requestedChatKey != "" && hasChat(updatedChats, requestedChatKey):
		nextSelectedKey = requestedChatKey
		t.pendingRequestedChatKey = ""
	case t.clearSelectionOnRefresh:
		nextSelectedKey = ""
		t.clearSelectionOnRefresh = false
		deletedByUser = true
	case nextSelectedKey == "" && !t.keepNoChatOpen && len(updatedChats) > 0:
		nextSelectedKey = updatedChats[0].Key
		selfOpened = true
	}
	// A chat that vanished while open is not replaced by another one.
	if nextSelectedKey != "" && !hasChat(updatedChats, nextSelectedKey) {
		nextSelectedKey = ""
		t.clearSelectionOnRefresh = false
	}
	// The open chat is gone: nothing may take its place under the user's hands.
	deleted := openKey != "" && nextSelectedKey == ""
	// A store that was emptied as a whole (Clear database) is no such case,
	// and chats open again when they come back.
	if deleted && (deletedByUser || updated.Revision != t.chatRevision || len(updatedChats) > 0) {
		t.keepNoChatOpen = true
	} else if deleted {
		// The emptied store will bring the chats back, the saved one among them.
		t.savedChatMissing = true
	}
	updatedMessages := t.buildMessages(updated.Messages(nextSelectedKey))
	// While the key, the revision and the messages are still those of the chat.
	if nextSelectedKey != openKey {
		t.leaveChat()
	}
	unchanged := updated.Revision == t.chatRevision
	t.shown, t.chatRevision = updated, updated.Revision
	if unchanged &&
		slices.Equal(t.chats, updatedChats) &&
		nextSelectedKey == t.selectedKey &&
		slices.EqualFunc(t.messages, updatedMessages, chatMessageData.equal) {
		// A second message within the second of the first leaves its chat as it
		// was, but not the row's preview.
		t.markOpenChatRead()
		if !slices.Equal(t.listItems(), t.drawnItems) {
			t.drawChats()
		}
		chatsLogger.Debug(
			"skipping chat refresh: store snapshot unchanged",
			"selected_chat", t.selectedKey,
			"chat_count", len(t.chats),
		)

		return
	}

	if !unchanged {
		t.moves = chatsTabMoves(t.opts.Store, updated, t.chats, since)
	}
	t.chats = updatedChats
	t.book.prune()
	t.drafts.prune()
	pruneReadIncomingByChat(t.readUpToByKey, t.chats)
	// The open chat is where its history has moved to.
	t.selectedKey = openKey
	switch {
	case nextSelectedKey == "":
		t.showNoChat()
	case nextSelectedKey == openKey:
		t.showChat(openKey, chatOpenKept, updatedMessages)
	case selfOpened:
		t.showChat(nextSelectedKey, chatOpenByItself, updatedMessages)
	default:
		t.showChat(nextSelectedKey, chatOpenRequested, updatedMessages)
	}
	t.scrollToSentMessage()
}

// pruneResending forgets the resends whose rows no longer have the failed
// packet. Until then the row can still be clicked, and must not send again.
func (t *chatsTab) pruneResending() {
	for packet, req := range t.resending {
		messages := t.opts.Store.Messages(t.book.keyNow(req.chatKey, req.revision))
		if !slices.ContainsFunc(messages, func(m domain.ChatMessage) bool { return m.DeviceMessageID == packet }) {
			delete(t.resending, packet)
		}
	}
}

// showNoChat shows that a refresh has left no chat open.
func (t *chatsTab) showNoChat() {
	t.selectedKey = ""
	t.messages = nil
	t.timeline.Open(nil)
	// Counts what has arrived in the chats, none of which is open.
	t.markOpenChatRead()
	t.pendingScrollChatKey = ""
	t.drawOpenChat()
}

func (t *chatsTab) scrollToSentMessage() {
	if t.pendingScrollChatKey == "" || t.selectedKey != t.pendingScrollChatKey ||
		!slices.ContainsFunc(t.messages, func(m chatMessageData) bool { return m.outgoing() && !t.pendingScrollSeen[m.Key] }) {
		return
	}
	chatsLogger.Debug(
		"auto-scrolling to latest message after send",
		"chat_key", t.selectedKey,
		"message_count", len(t.messages),
	)
	t.timeline.ScrollToEnd()
	t.pendingScrollChatKey = ""
}

// awaitSentMessage brings the end once a new own message is shown.
func (t *chatsTab) awaitSentMessage() {
	t.pendingScrollChatKey = t.selectedKey
	t.pendingScrollSeen = map[chatRowKey]bool{}
	for _, m := range t.messages {
		if m.outgoing() {
			t.pendingScrollSeen[m.Key] = true
		}
	}
}

func (t *chatsTab) showInitialChat() {
	if t.selectedKey != "" {
		t.openChat(t.selectedKey, chatOpenByItself)
	}
	// Once more when the tab is in the window.
	fyne.Do(func() {
		if t.selectedKey == "" {
			t.drawOpenChat()

			return
		}
		t.refreshReplyIndicator()
		t.applyComposerState()
		t.ensureReplyShortcut()
	})
}

func (t *chatsTab) refreshNodeLabels() {
	// Most node updates change nothing which is shown.
	if !t.nodeNames.changed() && !t.nodeKnownChanged() {
		// A peer may have become known, which gives its chat Node info.
		if !slices.Equal(t.listItems(), t.drawnItems) {
			t.drawChats()
		}

		return
	}
	// Names are part of the messages.
	t.messages = t.buildMessages(t.shown.Messages(t.selectedKey))
	t.timeline.Update(t.messages)
	t.drawChats()
	t.refreshReplyIndicator()
	t.refreshDetails()
}

// refreshWaypointLines follows which waypoints still exist.
func (t *chatsTab) refreshWaypointLines() {
	if t.opts.WaypointKnown == nil || !slices.ContainsFunc(t.messages, func(m chatMessageData) bool {
		return m.WaypointID != 0 && m.WaypointGone == t.opts.WaypointKnown(m.WaypointID)
	}) {
		return
	}
	t.messages = t.buildMessages(t.shown.Messages(t.selectedKey))
	t.timeline.Update(t.messages)
}

func (t *chatsTab) showWaypoint(data chatMessageData) {
	// The menu may be older than the row.
	if t.opts.OnShowWaypoint == nil || data.WaypointID == 0 || data.WaypointGone {
		return
	}
	t.opts.OnShowWaypoint(data.WaypointID)
}

// nodeKnownChanged reports whether a sender has come to have a node overview, or
// has lost it.
func (t *chatsTab) nodeKnownChanged() bool {
	if t.opts.NodeKnown == nil {
		return false
	}

	return slices.ContainsFunc(t.messages, func(m chatMessageData) bool {
		return !m.outgoing() && m.SenderID != "" && m.Actions.NodeInfo != t.opts.NodeKnown(m.SenderID)
	})
}

// newChatDayTicks is how often a tab looks for a new day. Tests replace it.
var newChatDayTicks = func() <-chan time.Time { return time.Tick(time.Minute) }

// listen follows the chat store, node names and requests to open a chat. The
// tab lives as long as the app, so the listeners are never stopped.
func (t *chatsTab) listen() {
	ticks := t.opts.DayTicks
	if ticks == nil {
		ticks = newChatDayTicks()
	}
	go onNewDays(ticks, time.Now(), func() {
		fyne.Do(func() {
			t.list.Refresh()
			t.timeline.relabelDays()
		})
	})
	t.opts.Activity.onActivated(func() { fyne.Do(t.checkRead) })
	chatsLogger.Debug("starting chat store change listener")
	go func() {
		for range t.opts.Store.Changes() {
			fyne.Do(t.refreshFromStore)
		}
	}()
	if t.opts.Bus != nil {
		chatsLogger.Debug("starting node change listener for chat labels")
		listenNodeStoreChanges(t.opts.Bus, t.refreshNodeLabels)
		// Catches a name that changed after it was read and before the subscription.
		t.refreshNodeLabels()
	}
	if t.opts.WaypointChanges != nil {
		go func() {
			for range t.opts.WaypointChanges {
				fyne.Do(t.refreshWaypointLines)
			}
		}()
	}
	if t.opts.OpenRequests != nil {
		chatsLogger.Debug("starting chat open request listener")
		go func() {
			for chatKey := range t.opts.OpenRequests {
				fyne.Do(func() {
					t.openRequestedChat(chatKey)
				})
			}
		}()
	}
}

func canvasForObject(obj fyne.CanvasObject) fyne.Canvas {
	if obj == nil {
		return nil
	}
	app := fyne.CurrentApp()
	if app == nil {
		return nil
	}

	return app.Driver().CanvasForObject(obj)
}

func hasChat(chats []domain.Chat, key string) bool {
	for _, c := range chats {
		if c.Key == key {
			return true
		}
	}

	return false
}

func chatIndexByKey(chats []domain.Chat, key string) int {
	if key == "" {
		return -1
	}
	for i, c := range chats {
		if c.Key == key {
			return i
		}
	}

	return -1
}
