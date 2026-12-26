package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type chatMessageView struct {
	Timeline                  []domain.ChatMessage
	ByDeviceID                map[string]*domain.ChatMessage
	ReactionsByTargetDeviceID map[string][]reactionChip
}

type reactionChip struct {
	Emoji   string
	Senders []string
}

func buildChatMessageView(
	messages []domain.ChatMessage,
	nodeNameByID func(string) string,
	localNodeID func() string,
) chatMessageView {
	view := chatMessageView{
		Timeline:                  make([]domain.ChatMessage, 0, len(messages)),
		ByDeviceID:                make(map[string]*domain.ChatMessage),
		ReactionsByTargetDeviceID: make(map[string][]reactionChip),
	}
	reactionSenderSetByTargetAndEmoji := make(map[string]map[string]map[string]string)
	reactionEmojiOrderByTarget := make(map[string][]string)
	for _, msg := range messages {
		if isReactionMessage(msg) {
			targetID := strings.TrimSpace(msg.ReplyToDeviceMessageID)
			if targetID == "" {
				continue
			}
			emoji := strings.TrimSpace(msg.Body)
			if emoji == "" {
				continue
			}
			meta, hasMeta := parseMessageMeta(msg.MetaJSON)
			senderKey, senderLabel := reactionSenderKeyAndLabel(msg, meta, hasMeta, nodeNameByID, localNodeID)
			targetMap, ok := reactionSenderSetByTargetAndEmoji[targetID]
			if !ok {
				targetMap = make(map[string]map[string]string)
				reactionSenderSetByTargetAndEmoji[targetID] = targetMap
			}
			senderSet, ok := targetMap[emoji]
			if !ok {
				senderSet = make(map[string]string)
				targetMap[emoji] = senderSet
				reactionEmojiOrderByTarget[targetID] = append(reactionEmojiOrderByTarget[targetID], emoji)
			}
			if senderKey == "" {
				senderKey = senderLabel
			}
			if senderKey == "" {
				senderKey = "unknown"
				senderLabel = "someone"
			}
			senderSet[senderKey] = senderLabel

			continue
		}

		view.Timeline = append(view.Timeline, msg)
	}
	for i := range view.Timeline {
		deviceID := strings.TrimSpace(view.Timeline[i].DeviceMessageID)
		if deviceID == "" {
			continue
		}
		view.ByDeviceID[deviceID] = &view.Timeline[i]
	}
	for targetID, byEmoji := range reactionSenderSetByTargetAndEmoji {
		emojiOrder := reactionEmojiOrderByTarget[targetID]
		chips := make([]reactionChip, 0, len(byEmoji))
		for _, emoji := range emojiOrder {
			senderSet := byEmoji[emoji]
			if len(senderSet) == 0 {
				continue
			}
			senders := make([]string, 0, len(senderSet))
			for _, sender := range senderSet {
				senders = append(senders, sender)
			}
			sort.Strings(senders)
			chips = append(chips, reactionChip{Emoji: emoji, Senders: senders})
		}
		if len(chips) > 0 {
			view.ReactionsByTargetDeviceID[targetID] = chips
		}
	}

	return view
}

func isReactionMessage(message domain.ChatMessage) bool {
	return strings.TrimSpace(message.ReplyToDeviceMessageID) != "" && message.Emoji != 0
}

func canReplyToMessage(message domain.ChatMessage) bool {
	// Nothing can be sent to a removed channel, so no reply or reaction either.
	if isReactionMessage(message) || domain.IsRetiredKey(message.ChatKey) {
		return false
	}

	return strings.TrimSpace(message.DeviceMessageID) != ""
}

// canReactToMessage reports whether a reaction can be attached to the given
// message. Mirrors canReplyToMessage but additionally rejects outgoing
// messages that have not yet been acknowledged — reacting to our own
// un-sent bubble would point at a packet id the radio has not assigned yet.
func canReactToMessage(message domain.ChatMessage) bool {
	if isReactionMessage(message) {
		return false
	}
	if !canReplyToMessage(message) {
		return false
	}
	if message.Direction == domain.MessageDirectionOut && message.Status == domain.MessageStatusPending {
		return false
	}

	return true
}

func latestReplyTarget(messages []domain.ChatMessage) *domain.ChatMessage {
	for i := len(messages) - 1; i >= 0; i-- {
		if !canReplyToMessage(messages[i]) {
			continue
		}
		target := messages[i]

		return &target
	}

	return nil
}

func latestNonReactionMessage(messages []domain.ChatMessage) (domain.ChatMessage, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		if isReactionMessage(messages[i]) {
			continue
		}

		return messages[i], true
	}

	return domain.ChatMessage{}, false
}

func messageReactionWidgets(
	targetDeviceMessageID string,
	reactionsByTarget map[string][]reactionChip,
	tooltipManager *widgets.HoverTooltipManager,
) []fyne.CanvasObject {
	targetDeviceMessageID = strings.TrimSpace(targetDeviceMessageID)
	if targetDeviceMessageID == "" {
		return nil
	}
	chips := reactionsByTarget[targetDeviceMessageID]
	if len(chips) == 0 {
		return nil
	}
	objects := make([]fyne.CanvasObject, 0, len(chips))
	for _, chip := range chips {
		segments := reactionChipSegments(chip)
		tooltip := []widget.RichTextSegment{
			&widget.TextSegment{
				Text:  strings.Join(chip.Senders, "\n"),
				Style: widget.RichTextStyleInline,
			},
		}
		objects = append(objects, widgets.NewTooltipRichText(segments, tooltip, tooltipManager))
	}

	return objects
}

func reactionChipSegments(chip reactionChip) []widget.RichTextSegment {
	emojiStyle := widget.RichTextStyleInline
	emojiStyle.SizeName = theme.SizeNameHeadingText
	segments := []widget.RichTextSegment{
		&widget.TextSegment{Text: chip.Emoji, Style: emojiStyle},
	}
	if len(chip.Senders) > 1 {
		segments = append(segments,
			&widget.TextSegment{Text: " ", Style: widget.RichTextStyleInline},
			&widget.TextSegment{Text: fmt.Sprintf("%d", len(chip.Senders)), Style: widget.RichTextStyleInline},
		)
	}

	return segments
}

func reactionSenderKeyAndLabel(
	message domain.ChatMessage,
	meta messageMeta,
	hasMeta bool,
	nodeNameByID func(string) string,
	localNodeID func() string,
) (string, string) {
	if hasMeta {
		if sender := domain.NormalizeNodeID(meta.From); sender != "" {
			return sender, displaySender(sender, nodeNameByID)
		}
	}
	if message.Direction == domain.MessageDirectionOut {
		if localNodeID != nil {
			if local := domain.NormalizeNodeID(localNodeID()); local != "" {
				return local, displaySender(local, nodeNameByID)
			}
		}

		return "you", "you"
	}

	return "someone", "someone"
}

func reactionMapEqual(a, b map[string][]reactionChip) bool {
	if len(a) != len(b) {
		return false
	}
	for key, left := range a {
		right, ok := b[key]
		if !ok {
			return false
		}
		if len(left) != len(right) {
			return false
		}
		for i := range left {
			if left[i].Emoji != right[i].Emoji {
				return false
			}
			if !slices.Equal(left[i].Senders, right[i].Senders) {
				return false
			}
		}
	}

	return true
}
