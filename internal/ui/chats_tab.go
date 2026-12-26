package ui

import (
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	chatlayout "github.com/skobkin/meshgo/internal/ui/widgets/layout"
)

var chatsLogger = slog.With("component", "ui.chats")

// messageRowMeasureEpsilon filters sub-pixel measurement jitter so list item
// heights are updated only on meaningful size changes.
const messageRowMeasureEpsilon float32 = 0.5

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
}

// chatsTab owns the state of the chats tab. Use it from the UI thread only.
type chatsTab struct {
	opts chatsTabOptions

	nodeNames               *chatNodeNames
	nodeName                func(string) string
	relayNodeNameByLastByte func(uint32) string

	// Everything on screen comes from shown, so it belongs to one revision.
	shown         shownChats
	chats         []domain.Chat
	chatRevision  uint64
	previewsByKey map[string]string
	selectedKey   string
	readUpToByKey map[string]time.Time
	unreadByKey   map[string]bool
	messageView   chatMessageView
	// The saved chat can be missing only because the store is not filled yet, as
	// after "Clear database". A chat opened by itself must not replace it then.
	savedChatMissing bool

	pendingScrollChatKey    string
	pendingScrollMinCount   int
	replyToDeviceMessageID  string
	hoveredReplyTargetID    string
	replyShortcutRegistered bool
	pendingRequestedChatKey string
	messageItemHeightByID   map[widget.ListItemID]float32
	messageItemWidthByID    map[widget.ListItemID]float32
	clearSelectionOnRefresh bool
	// Keeps a store refresh from opening a chat by itself after the user closed
	// the open one, or after it was deleted or removed. Not saved, so a restart
	// opens the last chat.
	keepNoChatOpen bool
	// Set while a refresh selects the row of the chat that is already open.
	reselectingOpenChat bool
	// Set while the tab opens a chat the user did not ask for.
	openingByItself bool
	isSending       bool
	// The status line keeps the text set last while it shows why sending is
	// blocked.
	sendStatusText  string
	sendStatusCause error

	root            *fyne.Container
	chatList        *escList
	messageList     *escList
	chatTitle       *widget.Label
	entry           *escEntry
	sendButton      *widget.Button
	counterLabel    *widget.Label
	sendStatusLabel *widget.Label
	replyLabel      *widget.Label
	replyIndicator  *fyne.Container
	// removedNotice says why the composer is disabled.
	removedNotice  *widget.Label
	tooltipManager *widgets.HoverTooltipManager
	statusTooltips messageStatusTooltipCache
}

func newChatsTab(opts chatsTabOptions) fyne.CanvasObject {
	t := newChatsTabState(opts)
	content := t.build()
	t.showInitialChat()
	t.root = content
	t.listen()

	return t.root
}

// newChatsTabState reads the store and picks the chat to open.
func newChatsTabState(opts chatsTabOptions) *chatsTab {
	t := &chatsTab{
		opts:                    opts,
		nodeName:                opts.NodeName,
		relayNodeNameByLastByte: singleRelayName(opts.RelayNames),
		messageItemHeightByID:   make(map[widget.ListItemID]float32),
		messageItemWidthByID:    make(map[widget.ListItemID]float32),
	}
	// Without a bus the node store cannot report changes, so nothing is tracked.
	if opts.Bus != nil {
		t.nodeNames = newChatNodeNames(opts.NodeName, opts.RelayNames, opts.LocalNodeID)
		t.nodeName = t.nodeNames.nameByID
		t.relayNodeNameByLastByte = t.nodeNames.relayNameByLastByte
	}
	// The saved key may be from before a move, so the moves since then are read too.
	t.shown = readShownChats(opts.Store, opts.SelectedRevision)
	t.chats = t.shown.Chats
	t.chatRevision = t.shown.Revision
	t.previewsByKey = chatPreviewByKey(t.shown, t.chats, t.nodeName)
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
	t.messageView = t.buildView(t.shown.Messages(t.selectedKey))

	return t
}

func (t *chatsTab) buildView(messages []domain.ChatMessage) chatMessageView {
	return buildChatMessageView(messages, t.nodeName, t.opts.LocalNodeID)
}

func (t *chatsTab) markOpenChatRead() {
	markChatRead(t.shown, t.readUpToByKey, t.selectedKey)
	t.unreadByKey = chatUnreadByKey(t.shown, t.chats, t.readUpToByKey)
}

func (t *chatsTab) build() *fyne.Container {
	t.chatList = newEscList(
		func() int { return len(t.chats) },
		newChatListRow,
		t.bindChatRow,
	)
	t.chatList.OnSelected = t.onChatSelected

	t.chatTitle = widget.NewLabel("No chat selected")
	if t.selectedKey != "" {
		t.chatTitle.SetText(chatTitleByKey(t.chats, t.selectedKey, t.nodeName))
	}
	t.statusTooltips = newMessageStatusTooltipCache()
	tooltipLayer := container.NewWithoutLayout()
	t.tooltipManager = widgets.NewHoverTooltipManager(tooltipLayer)

	t.messageList = newEscList(
		func() int { return len(t.messageView.Timeline) },
		t.newMessageRow,
		t.bindMessageRow,
	)
	// For example a shorter window or the reply line takes room from the messages.
	t.messageList.keepEnd = true

	t.entry = newEscEntry()
	t.entry.SetPlaceHolder("Type message (max 200 bytes)")
	t.counterLabel = widget.NewLabel("0/200 bytes")
	t.sendStatusLabel = widget.NewLabel("")
	t.sendStatusLabel.Truncation = fyne.TextTruncateEllipsis
	t.sendButton = widget.NewButton("Send", nil)
	t.replyLabel = widget.NewLabel("")
	t.replyLabel.Truncation = fyne.TextTruncateEllipsis
	replyCancelButton := widget.NewButton("Cancel", func() {
		t.clearReplyTarget()
		focusEntry(t.entry)
	})
	t.replyIndicator = container.NewBorder(
		nil,
		nil,
		nil,
		replyCancelButton,
		t.replyLabel,
	)
	t.replyIndicator.Hide()
	t.entry.OnChanged = t.updateCounter

	t.removedNotice = widget.NewLabel(removedChannelNotice)
	t.removedNotice.Wrapping = fyne.TextWrapWord
	t.removedNotice.Hide()

	if t.opts.SendGate != nil {
		// The tab lives as long as the app, like the gate.
		t.opts.SendGate.onChange = t.onSendGateChange
	}

	t.entry.onEscape = t.handleEscape
	t.chatList.onEscape = t.handleEscape
	t.messageList.onEscape = t.handleEscape
	if t.opts.Window != nil {
		addCanvasEscapeHandler(t.opts.Window.Canvas(), t.handleEscape)
	}

	t.entry.OnSubmitted = func(_ string) { t.sendCurrent() }
	t.sendButton.OnTapped = t.sendCurrent

	composer := container.NewBorder(nil, nil, nil, t.sendButton, t.entry)
	// The status truncates, so it needs all the width the counter leaves.
	t.sendStatusLabel.Alignment = fyne.TextAlignTrailing
	composerStatusRow := container.NewBorder(nil, nil, t.counterLabel, nil, t.sendStatusLabel)
	right := container.NewBorder(
		t.chatTitle,
		container.NewVBox(t.removedNotice, t.replyIndicator, composerStatusRow, composer),
		nil,
		nil,
		t.messageList,
	)

	split := container.NewHSplit(
		container.NewBorder(nil, nil, nil, nil, t.chatList),
		right,
	)
	split.Offset = 0.32

	return container.New(layout.NewStackLayout(), split, tooltipLayer)
}

func newChatListRow() fyne.CanvasObject {
	unreadLabel := widget.NewLabel("●")
	titleLabel := widget.NewLabel("chat")
	titleLabel.TextStyle = fyne.TextStyle{Bold: true}
	typeLabel := widget.NewLabel("type")
	previewLabel := widget.NewLabel("preview")

	return newChatRowItem(container.NewVBox(
		container.NewHBox(unreadLabel, titleLabel, layout.NewSpacer(), typeLabel),
		previewLabel,
	))
}

func (t *chatsTab) bindChatRow(id widget.ListItemID, obj fyne.CanvasObject) {
	if id < 0 || id >= len(t.chats) {
		return
	}
	chat := t.chats[id]
	rowItem, ok := obj.(*chatRowItem)
	if !ok {
		return
	}
	rowItem.onPrimaryTap = func() {
		t.chatList.Select(id)
	}
	rowItem.onSecondary = func(position fyne.Position) {
		t.showChatMenu(rowItem, position, chat)
	}
	root := rowItem.content.(*fyne.Container)
	line1 := root.Objects[0].(*fyne.Container)
	unreadLabel := line1.Objects[0].(*widget.Label)
	titleLabel := line1.Objects[1].(*widget.Label)
	typeLabel := line1.Objects[3].(*widget.Label)
	previewLabel := root.Objects[1].(*widget.Label)

	unreadLabel.SetText(chatUnreadMarker(t.unreadByKey[chat.Key]))
	titleLabel.SetText(chatDisplayTitle(chat, t.nodeName))
	typeLabel.SetText(chatTypeLabel(chat))
	if preview, ok := t.previewsByKey[chat.Key]; ok {
		previewLabel.SetText(preview)
	} else {
		previewLabel.SetText("No messages yet")
	}
}

func (t *chatsTab) showChatMenu(rowItem *chatRowItem, position fyne.Position, chat domain.Chat) {
	// The menu may outlive the revision its chat was taken from.
	menuRevision := t.chatRevision
	showChatListContextMenu(canvasForObject(rowItem), position, chat, func(selected domain.Chat, action chatListAction) {
		switch action {
		case chatListActionShare:
			if t.opts.OnShareChannel != nil {
				t.opts.OnShareChannel(selected, menuRevision)
			}
		case chatListActionDelete:
			t.confirmDeleteChat(selected)
		}
	})
}

// confirmDeleteChat asks before it deletes a DM or a removed channel.
func (t *chatsTab) confirmDeleteChat(selected domain.Chat) {
	removed := domain.IsRetiredKey(selected.Key)
	if (!domain.IsDMChat(selected) && !removed) || t.opts.OnDeleteChat == nil {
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
		if chatKey == t.selectedKey {
			t.clearSelectionOnRefresh = false
		}
		chatsLogger.Warn("delete chat failed", "chat_key", chatKey, "error", err)
		dialog.ShowError(err, t.opts.Window)
	}
}

func (t *chatsTab) onChatSelected(id widget.ListItemID) {
	if id < 0 || id >= len(t.chats) {
		return
	}
	chat := t.chats[id]
	chatsLogger.Debug(
		"chat selected",
		"index", id,
		"chat_key", chat.Key,
		"chat_title", chat.Title,
	)
	t.tooltipManager.Hide(nil)
	// A refresh selects the open chat again when its row has moved.
	if chat.Key != t.selectedKey {
		t.replyToDeviceMessageID = ""
	}
	t.selectedKey = chat.Key
	t.keepNoChatOpen = false
	t.markOpenChatRead()
	// Only a choice of the user is saved, and a redraw is none. Whoever moves
	// the channels moves the saved selection too.
	keepSaved := t.reselectingOpenChat || (t.openingByItself && t.savedChatMissing)
	if !keepSaved {
		t.savedChatMissing = false
		if t.opts.OnChatSelected != nil {
			t.opts.OnChatSelected(t.selectedKey, t.chatRevision)
		}
	}
	t.messageView = t.buildView(t.shown.Messages(t.selectedKey))
	t.hoveredReplyTargetID = ""
	clear(t.messageItemHeightByID)
	clear(t.messageItemWidthByID)
	t.refreshReplyIndicator()
	t.applyComposerState()
	t.chatList.Refresh()
	t.messageList.Refresh()
	t.chatTitle.SetText(chatDisplayTitle(chat, t.nodeName))
	t.ensureReplyShortcut()
	// The user did nothing when only the open chat's row moved.
	if !t.reselectingOpenChat {
		scrollMessageListToEnd(&t.messageList.List, len(t.messageView.Timeline))
		focusEntry(t.entry)
	}
}

func (t *chatsTab) newMessageRow() fyne.CanvasObject {
	quoteText := widget.NewRichTextWithText("")
	quoteText.Wrapping = fyne.TextWrapWord
	quoteBar := canvas.NewRectangle(color.NRGBA{R: 120, G: 120, B: 120, A: 255})
	quoteBar.SetMinSize(fyne.NewSize(3, 1))
	quoteLine := container.NewBorder(
		nil,
		nil,
		container.NewHBox(
			quoteBar,
			horizontalSpacer(theme.Padding()/2),
		),
		nil,
		quoteText,
	)
	quoteLine.Hide()

	transportBadge := widgets.NewTooltipLabel("", "", t.tooltipManager)
	messageText := widget.NewRichTextWithText("message")
	messageText.Wrapping = fyne.TextWrapWord
	messageLine := container.NewBorder(
		nil,
		nil,
		nil,
		container.NewHBox(horizontalSpacer(theme.Padding()), transportBadge, horizontalSpacer(theme.Padding())),
		messageText,
	)
	metaParts := container.NewHBox(widget.NewRichTextWithText("meta"))
	statusBadge := widgets.NewTooltipLabel("", "", t.tooltipManager)
	timeLabel := widget.NewLabel("time")
	reactionsRow := container.NewHBox()
	reactionsRow.Hide()
	row := container.NewVBox(
		quoteLine,
		messageLine,
		container.NewHBox(
			metaParts,
			layout.NewSpacer(),
			container.NewHBox(statusBadge, horizontalSpacer(theme.Padding()/2), timeLabel, horizontalSpacer(0)),
		),
		reactionsRow,
	)
	bubbleBg := canvas.NewRectangle(chatBubbleFillColor(domain.MessageDirectionIn))
	bubbleBg.CornerRadius = 10
	bubble := container.NewStack(bubbleBg, container.NewPadded(row))

	return newChatMessageRowItem(container.New(chatlayout.NewChatRowLayout(false), bubble))
}

func (t *chatsTab) bindMessageRow(id widget.ListItemID, obj fyne.CanvasObject) {
	if id < 0 || id >= len(t.messageView.Timeline) {
		return
	}
	msg := t.messageView.Timeline[id]
	meta, hasMeta := parseMessageMeta(msg.MetaJSON)
	rowItem, ok := obj.(*chatMessageRowItem)
	if !ok {
		return
	}
	message := msg
	rowItem.onSecondary = func(position fyne.Position) {
		t.showMessageMenu(rowItem, position, message)
	}
	rowItem.onHoverChange = func(hovered bool) {
		if hovered {
			if canReplyToMessage(message) {
				t.hoveredReplyTargetID = message.DeviceMessageID
			}

			return
		}
		if t.hoveredReplyTargetID == message.DeviceMessageID {
			t.hoveredReplyTargetID = ""
		}
	}
	rowContainer, ok := rowItem.content.(*fyne.Container)
	if !ok {
		return
	}
	rowLayout, ok := rowContainer.Layout.(*chatlayout.ChatRowLayout)
	if ok {
		rowLayout.SetAlignRight(msg.Direction == domain.MessageDirectionOut)
	}
	bubble := rowContainer.Objects[0].(*fyne.Container)
	bubbleBg := bubble.Objects[0].(*canvas.Rectangle)
	bubbleBg.FillColor = chatBubbleFillColor(msg.Direction)
	bubbleBg.Refresh()
	box := bubble.Objects[1].(*fyne.Container).Objects[0].(*fyne.Container)
	quoteLine := box.Objects[0].(*fyne.Container)
	quoteText := quoteLine.Objects[0].(*widget.RichText)
	replyID := strings.TrimSpace(msg.ReplyToDeviceMessageID)
	if replyID != "" {
		if original, ok := t.messageView.ByDeviceID[replyID]; ok {
			quoteText.Segments = quoteSegments(*original, t.nodeName, t.opts.LocalNodeID)
		} else {
			quoteText.Segments = []widget.RichTextSegment{
				&widget.TextSegment{Text: "Original message unavailable", Style: widget.RichTextStyleInline},
			}
		}
		quoteText.Refresh()
		quoteLine.Show()
	} else {
		quoteLine.Hide()
	}
	messageLine := box.Objects[1].(*fyne.Container)
	messageText := messageLine.Objects[0].(*widget.RichText)
	transportSlot := messageLine.Objects[1].(*fyne.Container)
	transportBadge := transportSlot.Objects[1].(*widgets.TooltipWidget)
	messageText.Segments = messageTextSegments(msg, meta, hasMeta, t.nodeName, t.opts.LocalNodeID)
	messageText.Wrapping = fyne.TextWrapWord
	messageText.Refresh()
	transportBadge.SetBadge(messageTransportBadge(msg, meta, hasMeta))
	metaRow := box.Objects[2].(*fyne.Container)
	metaParts := metaRow.Objects[0].(*fyne.Container)
	widgets.HideTooltipWidgets(metaParts.Objects)
	metaParts.Objects = messageMetaWidgets(msg, meta, hasMeta, t.nodeName, t.relayNodeNameByLastByte, t.tooltipManager)
	metaParts.Refresh()
	metaRight := metaRow.Objects[2].(*fyne.Container)
	statusBadge := metaRight.Objects[0].(*widgets.TooltipWidget)
	statusText, statusTooltip := messageStatusBadge(msg)
	if statusTooltipContent := messageStatusTooltipContent(msg, t.statusTooltips); statusTooltipContent != nil {
		statusBadge.SetBadgeWithContent(statusText, statusTooltipContent)
	} else {
		statusBadge.SetBadge(statusText, statusTooltip)
	}
	metaRight.Objects[2].(*widget.Label).SetText(messageTimeLabel(msg.At))
	reactionsRow := box.Objects[3].(*fyne.Container)
	widgets.HideTooltipWidgets(reactionsRow.Objects)
	reactionsRow.Objects = messageReactionWidgets(
		msg.DeviceMessageID,
		t.messageView.ReactionsByTargetDeviceID,
		t.tooltipManager,
	)
	if len(reactionsRow.Objects) == 0 {
		reactionsRow.Hide()
	} else {
		reactionsRow.Show()
		reactionsRow.Refresh()
	}

	t.updateMessageRowHeight(id, rowContainer)
	rowContainer.Refresh()
}

func (t *chatsTab) updateMessageRowHeight(id widget.ListItemID, rowContainer *fyne.Container) {
	// During early startup refreshes list width can still be zero. Skip height
	// caching in that state to avoid overestimating wrapped row height.
	if t.messageList.Size().Width <= 1 || rowContainer.Size().Width <= 1 {
		return
	}

	// Chat rows can have different heights (e.g. multiline message text or
	// reaction rows). Update item height when meaningful change is observed.
	rowHeight := rowContainer.MinSize().Height
	rowWidth := rowContainer.Size().Width
	prevHeight, hasPrev := t.messageItemHeightByID[id]
	prevWidth := t.messageItemWidthByID[id]
	if shouldUpdateMessageItemHeight(hasPrev, prevHeight, prevWidth, rowHeight, rowWidth) {
		t.messageItemHeightByID[id] = rowHeight
		t.messageItemWidthByID[id] = rowWidth
		t.messageList.SetItemHeight(id, rowHeight)
	}
}

func (t *chatsTab) showMessageMenu(rowItem *chatMessageRowItem, position fyne.Position, message domain.ChatMessage) {
	fyneCanvas := canvasForObject(rowItem)
	blocked := t.opts.SendGate.Reason(message.ChatKey) != ""
	showChatMessageContextMenu(fyneCanvas, position, message, blocked, func(message domain.ChatMessage, action ChatAction) {
		switch action {
		case ChatActionReply:
			_ = t.setReplyTarget(&message)
		case ChatActionReact:
			openReactionPicker(fyneCanvas, rowItem, message, t.opts.Sender, t.setSendStatus, chatsLogger)
		}
	})
}

func (t *chatsTab) refreshReplyIndicator() {
	replyID := strings.TrimSpace(t.replyToDeviceMessageID)
	if replyID == "" {
		t.replyIndicator.Hide()
		t.replyLabel.SetText("")
		t.replyIndicator.Refresh()

		return
	}
	t.replyLabel.SetText("Replying to message: original message unavailable")
	if original, ok := t.messageView.ByDeviceID[replyID]; ok {
		meta, hasMeta := parseMessageMeta(original.MetaJSON)
		sender, _, hasSender := messageTextParts(*original, meta, hasMeta, t.nodeName, t.opts.LocalNodeID)
		body := compactWhitespace(original.Body)
		if body == "" {
			body = "(empty)"
		}
		if hasSender {
			t.replyLabel.SetText(fmt.Sprintf("Replying to %s: %s", sender, body))
		} else {
			t.replyLabel.SetText(fmt.Sprintf("Replying to message: %s", body))
		}
	}
	t.replyIndicator.Show()
	t.replyIndicator.Refresh()
}

func (t *chatsTab) clearReplyTarget() {
	t.replyToDeviceMessageID = ""
	t.refreshReplyIndicator()
}

func (t *chatsTab) setReplyTarget(message *domain.ChatMessage) bool {
	// A message menu can outlive the channel, so the open chat is checked too.
	if message == nil || !canReplyToMessage(*message) || domain.IsRetiredKey(t.selectedKey) {
		t.setSendStatus("Reply unavailable for this message", nil)

		return false
	}
	t.replyToDeviceMessageID = strings.TrimSpace(message.DeviceMessageID)
	t.refreshReplyIndicator()
	focusEntry(t.entry)

	return true
}

func (t *chatsTab) replyFromShortcut() {
	if !t.entry.Visible() {
		return
	}
	if hoveredID := strings.TrimSpace(t.hoveredReplyTargetID); hoveredID != "" {
		if hovered, ok := t.messageView.ByDeviceID[hoveredID]; ok {
			if t.setReplyTarget(hovered) {
				return
			}
		}
	}
	if latest := latestReplyTarget(t.messageView.Timeline); latest != nil {
		_ = t.setReplyTarget(latest)
	}
}

func (t *chatsTab) ensureReplyShortcut() {
	if t.replyShortcutRegistered {
		return
	}
	fyneCanvas := canvasForObject(t.entry)
	if fyneCanvas == nil {
		return
	}
	shortcut := &desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl}
	fyneCanvas.AddShortcut(shortcut, func(fyne.Shortcut) {
		t.replyFromShortcut()
	})
	t.replyShortcutRegistered = true
}

func (t *chatsTab) updateCounter(text string) {
	t.counterLabel.SetText(fmt.Sprintf("%d/200 bytes", t.prepare(text).byteCount))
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
	fyneCanvas := canvasForObject(t.entry)

	return fyneCanvas == nil || fyneCanvas.Overlays().Top() == nil
}

func (t *chatsTab) renderSendStatus() {
	reason := ""
	// No chat and a removed channel can't be sent to for reasons of their own.
	if t.selectedKey != "" && !domain.IsRetiredKey(t.selectedKey) {
		reason = t.opts.SendGate.Reason(t.selectedKey)
	}
	if reason != "" {
		t.sendStatusLabel.SetText(reason)

		return
	}
	t.sendStatusLabel.SetText(t.sendStatusText)
}

func (t *chatsTab) setSendStatus(text string, cause error) {
	t.sendStatusText, t.sendStatusCause = text, cause
	t.renderSendStatus()
}

func (t *chatsTab) applyComposerState() {
	removed := domain.IsRetiredKey(t.selectedKey)
	if removed {
		t.removedNotice.Show()
	} else {
		t.removedNotice.Hide()
	}
	canSend := !t.isSending && t.selectedKey != "" && !removed && t.opts.Sender != nil
	// A blocked chat keeps the entry, so that typing and the focus stay.
	if canSend {
		t.entry.Enable()
	} else {
		t.entry.Disable()
	}
	if canSend && t.opts.SendGate.Reason(t.selectedKey) == "" {
		t.sendButton.Enable()
	} else {
		t.sendButton.Disable()
	}
	t.renderSendStatus()
}

func (t *chatsTab) onSendGateChange() {
	// Such a failure is out of date once the channel list is there.
	if t.opts.SendGate.channelReason() == "" && errors.Is(t.sendStatusCause, radio.ErrChannelsUnknown) {
		t.sendStatusText, t.sendStatusCause = "", nil
	}
	t.applyComposerState()
}

func (t *chatsTab) setSending(inFlight bool) {
	t.isSending = inFlight
	t.applyComposerState()
}

func (t *chatsTab) sendCurrent() {
	prepared := t.prepare(t.entry.Text)
	if t.selectedKey == "" {
		chatsLogger.Debug("send ignored: no selected chat")

		return
	}
	// Enter sends too, so the disabled button is not enough.
	if reason := t.opts.SendGate.Reason(t.selectedKey); reason != "" {
		chatsLogger.Info("send blocked", "chat_key", t.selectedKey, "reason", reason)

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

	chatsLogger.Info("sending chat message", "chat_key", t.selectedKey, "bytes", prepared.byteCount)
	t.pendingScrollChatKey = t.selectedKey
	t.pendingScrollMinCount = len(t.messageView.Timeline) + 1
	t.setSendStatus("", nil)
	opts := radio.TextSendOptions{
		ReplyToDeviceMessageID: strings.TrimSpace(t.replyToDeviceMessageID),
		ChatRevision:           t.chatRevision,
	}
	t.setSending(true)
	go func(chatKey, body string, sendOpts radio.TextSendOptions) {
		res := <-t.opts.Sender.SendText(chatKey, body, sendOpts)
		fyne.Do(func() { t.finishSend(chatKey, body, res.Err) })
	}(t.selectedKey, prepared.body, opts)
}

func (t *chatsTab) finishSend(chatKey, body string, err error) {
	if err != nil {
		chatsLogger.Warn("chat message send failed", "chat_key", chatKey, "bytes", len([]byte(body)), "error", err)
		// Not compared with chatKey: the chat may have moved since.
		t.pendingScrollChatKey = ""
		t.pendingScrollMinCount = 0
		t.setSendStatus("Send failed: "+err.Error(), err)
		t.setSending(false)

		return
	}
	chatsLogger.Info("chat message sent", "chat_key", chatKey, "bytes", len([]byte(body)))
	t.setSendStatus("", nil)
	t.entry.SetText("")
	t.clearReplyTarget()
	t.setSending(false)
	// The button took the focus away from the composer.
	if t.selectedKey == chatKey && t.inFront() {
		focusEntry(t.entry)
	}
}

func (t *chatsTab) closeChat() {
	chatsLogger.Debug("closing chat", "chat_key", t.selectedKey)
	t.tooltipManager.Hide(nil)
	t.keepNoChatOpen = true
	t.selectedKey = ""
	t.pendingRequestedChatKey = ""
	t.pendingScrollChatKey = ""
	t.pendingScrollMinCount = 0
	t.hoveredReplyTargetID = ""
	t.messageView = t.buildView(nil)
	clear(t.messageItemHeightByID)
	clear(t.messageItemWidthByID)
	t.chatTitle.SetText(chatTitleByKey(t.chats, t.selectedKey, t.nodeName))
	t.setSendStatus("", nil)
	t.applyComposerState()
	// Without this the list would ignore the next tap on the same row.
	t.chatList.UnselectAll()
	t.chatList.Refresh()
	t.messageList.Refresh()
	if fyneCanvas := canvasForObject(t.entry); fyneCanvas != nil {
		fyneCanvas.Unfocus()
	}
}

func (t *chatsTab) handleEscape() {
	if !t.inFront() || t.selectedKey == "" {
		return
	}
	if t.replyToDeviceMessageID != "" {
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
	if selectedIndex := chatIndexByKey(t.chats, requested); selectedIndex >= 0 {
		t.chatList.Select(selectedIndex)
		t.pendingRequestedChatKey = ""
		focusEntry(t.entry)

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
	updated := readShownChats(t.opts.Store, t.chatRevision)
	updatedChats := updated.Chats
	openKey := t.selectedKey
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
	updatedView := t.buildView(updated.Messages(nextSelectedKey))
	unchanged := updated.Revision == t.chatRevision
	t.shown, t.chatRevision = updated, updated.Revision
	if unchanged &&
		slices.Equal(t.chats, updatedChats) &&
		nextSelectedKey == t.selectedKey &&
		slices.Equal(t.messageView.Timeline, updatedView.Timeline) &&
		reactionMapEqual(t.messageView.ReactionsByTargetDeviceID, updatedView.ReactionsByTargetDeviceID) {
		chatsLogger.Debug(
			"skipping chat refresh: store snapshot unchanged",
			"selected_chat", t.selectedKey,
			"chat_count", len(t.chats),
		)

		return
	}

	t.tooltipManager.Hide(nil)
	t.chats = updatedChats
	pruneReadIncomingByChat(t.readUpToByKey, t.chats)
	t.previewsByKey = chatPreviewByKey(t.shown, t.chats, t.nodeName)
	if nextSelectedKey != openKey {
		t.replyToDeviceMessageID = ""
		t.hoveredReplyTargetID = ""
	}
	t.selectedKey = nextSelectedKey
	t.messageView = updatedView
	clear(t.messageItemHeightByID)
	clear(t.messageItemWidthByID)
	t.markOpenChatRead()
	t.redrawOpenChat(deleted)
	t.reselectOpenRow(nextSelectedKey == openKey, selfOpened)
	t.scrollToSentMessage()
}

// redrawOpenChat shows the chat which a refresh has left open. deleted tells
// that the one open before is gone.
func (t *chatsTab) redrawOpenChat(deleted bool) {
	if t.selectedKey == "" {
		t.chatTitle.SetText("No chat selected")
		// A closed chat keeps its draft, only a deleted one loses it.
		if deleted {
			t.entry.SetText("")
			t.setSendStatus("", nil)
		}
		t.pendingScrollChatKey = ""
		t.pendingScrollMinCount = 0
	} else {
		t.chatTitle.SetText(chatTitleByKey(t.chats, t.selectedKey, t.nodeName))
	}
	if t.replyToDeviceMessageID != "" {
		if _, ok := t.messageView.ByDeviceID[t.replyToDeviceMessageID]; !ok || domain.IsRetiredKey(t.selectedKey) {
			t.replyToDeviceMessageID = ""
		}
	}
	t.refreshReplyIndicator()
	t.applyComposerState()
	t.chatList.Refresh()
	t.messageList.Refresh()
	t.ensureReplyShortcut()
}

func (t *chatsTab) reselectOpenRow(sameChat, selfOpened bool) {
	selectedIndex := chatIndexByKey(t.chats, t.selectedKey)
	if selectedIndex < 0 {
		t.chatList.UnselectAll()

		return
	}
	t.reselectingOpenChat = sameChat
	t.openingByItself = selfOpened
	// Another chat may have taken the row of the open one, and the list
	// ignores a selection of the row it has selected.
	if !t.reselectingOpenChat {
		t.chatList.UnselectAll()
	}
	t.chatList.Select(selectedIndex)
	t.reselectingOpenChat, t.openingByItself = false, false
}

func (t *chatsTab) scrollToSentMessage() {
	if t.pendingScrollChatKey == "" ||
		t.selectedKey != t.pendingScrollChatKey ||
		len(t.messageView.Timeline) < t.pendingScrollMinCount {
		return
	}
	chatsLogger.Debug(
		"auto-scrolling to latest message after send",
		"chat_key", t.selectedKey,
		"message_count", len(t.messageView.Timeline),
	)
	scrollMessageListToEnd(&t.messageList.List, len(t.messageView.Timeline))
	t.pendingScrollChatKey = ""
	t.pendingScrollMinCount = 0
}

func (t *chatsTab) showInitialChat() {
	t.openingByItself = true
	defer func() { t.openingByItself = false }()

	index := chatIndexByKey(t.chats, t.selectedKey)
	if index < 0 && len(t.chats) > 0 {
		index = 0
	}
	if index < 0 {
		fyne.Do(func() {
			t.applyComposerState()
			t.refreshReplyIndicator()
			t.messageList.Refresh()
		})

		return
	}
	t.chatList.Select(index)
	fyne.Do(func() {
		t.refreshReplyIndicator()
		t.applyComposerState()
		t.ensureReplyShortcut()
		t.messageList.Refresh()
	})
}

func (t *chatsTab) refreshNodeLabels() {
	// Most node updates change no name, and redrawing closes open tooltips.
	if !t.nodeNames.changed() {
		return
	}
	t.tooltipManager.Hide(nil)
	t.previewsByKey = chatPreviewByKey(t.shown, t.chats, t.nodeName)
	// Reaction sender names are resolved when the view is built.
	t.messageView.ReactionsByTargetDeviceID = t.buildView(t.shown.Messages(t.selectedKey)).ReactionsByTargetDeviceID
	t.chatTitle.SetText(chatTitleByKey(t.chats, t.selectedKey, t.nodeName))
	t.refreshReplyIndicator()
	t.chatList.Refresh()
	t.messageList.Refresh()
}

// listen follows the chat store, node names and requests to open a chat. The
// tab lives as long as the app, so the listeners are never stopped.
func (t *chatsTab) listen() {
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

func focusEntry(entry *escEntry) {
	if entry == nil {
		return
	}
	app := fyne.CurrentApp()
	if app == nil {
		return
	}
	fyneCanvas := app.Driver().CanvasForObject(entry)
	if fyneCanvas == nil {
		return
	}
	fyneCanvas.Focus(entry)
}

func scrollMessageListToEnd(list *widget.List, length int) {
	if list == nil || length <= 0 {
		return
	}
	list.ScrollTo(length - 1)
	list.ScrollToBottom()
}

func shouldUpdateMessageItemHeight(hasPrev bool, prevHeight, prevWidth, rowHeight, rowWidth float32) bool {
	if !hasPrev {
		return true
	}
	if rowHeight > prevHeight+messageRowMeasureEpsilon {
		return true
	}
	if rowHeight < prevHeight-messageRowMeasureEpsilon {
		if rowWidth > prevWidth+messageRowMeasureEpsilon {
			return true
		}
	}

	return false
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
