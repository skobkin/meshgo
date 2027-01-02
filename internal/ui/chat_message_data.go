package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/skobkin/meshgo/internal/domain"
)

// chatRowKey names a message across snapshots of its chat. It does not contain
// the chat key, so it stays the same when the channel moves.
type chatRowKey string

type chatTransport int

// The row shows the radio icon for chatTransportRadio and, as before the
// transport was looked at, for chatTransportNotRecorded; the cloud for MQTT and
// no icon for chatTransportOther. The packet details only name what was
// recorded.
const (
	// chatTransportNotRecorded is what outgoing messages have, and incoming
	// ones of firmware which does not tell.
	chatTransportNotRecorded chatTransport = iota
	chatTransportRadio
	chatTransportMQTT
	// chatTransportOther has its recorded name in TransportName.
	chatTransportOther
)

// chatMessageData is what one message row and the packet details show. It holds
// no widgets and belongs to the snapshot it was built from.
type chatMessageData struct {
	Key chatRowKey
	// Message has the raw identity and the stored values: chat key and revision,
	// packet ID, direction, body, time, delivery status and reason.
	Message domain.ChatMessage
	// SenderID is empty if the message does not record who sent it.
	SenderID string
	// SenderName is the resolved name, else the ID. An outgoing message which
	// does not record its sender has "You".
	SenderName string
	// Quote is nil if the message is no reply.
	Quote     *chatQuote
	Transport chatTransport
	// TransportName is set for chatTransportOther only.
	TransportName string
	Hops          int
	HopsKnown     bool
	// Direct is an incoming message which is known to have made no hop and to
	// have come by radio: its transport says so, or none is recorded and it has
	// a signal measurement. Only then RSSI and SNR describe the link to the
	// sender, else the last one.
	Direct bool
	RSSI   *int
	SNR    *float64
	// Signed is a received message whose signature the firmware has verified.
	// False says nothing: most senders and long packets are unsigned.
	Signed bool
	// RelayByte is zero if the last relay is unknown and for a direct message.
	// Relay is then empty, else it is the relay's name, or the byte as hex if it can't be told apart.
	RelayByte     uint32
	Relay         string
	RelayResolved bool
	Reactions     []chatReaction
	// WaypointID is set for the line of a waypoint whose place can be shown, and
	// WaypointGone if it was removed or has expired since.
	WaypointID   uint32
	WaypointGone bool
	Actions      chatMessageActions
}

// equal notices every change which a row shows or an action depends on. It
// compares field by field, because every change of the store compares the whole
// chat and reflection takes too long for that.
func (d chatMessageData) equal(o chatMessageData) bool {
	return d.Key == o.Key && d.Message == o.Message &&
		d.SenderID == o.SenderID && d.SenderName == o.SenderName &&
		equalValues(d.Quote, o.Quote) &&
		d.Transport == o.Transport && d.TransportName == o.TransportName &&
		d.Hops == o.Hops && d.HopsKnown == o.HopsKnown && d.Direct == o.Direct && d.Signed == o.Signed &&
		equalValues(d.RSSI, o.RSSI) && equalValues(d.SNR, o.SNR) &&
		d.RelayByte == o.RelayByte && d.Relay == o.Relay && d.RelayResolved == o.RelayResolved &&
		slices.EqualFunc(d.Reactions, o.Reactions, chatReaction.equal) &&
		d.WaypointID == o.WaypointID && d.WaypointGone == o.WaypointGone &&
		d.Actions == o.Actions
}

// equalValues compares what two pointers point to.
func equalValues[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

func (d chatMessageData) outgoing() bool {
	return d.Message.Direction == domain.MessageDirectionOut
}

// chatQuote is the message which a reply refers to.
type chatQuote struct {
	// Available is false if the original is not in the chat. Then only TargetID
	// is set.
	Available bool
	Target    chatRowKey
	TargetID  string
	SenderID  string
	Sender    string
	// Text is the whole body, Excerpt the same on one line.
	Text    string
	Excerpt string
}

// chatReaction is what one emoji has on a message.
type chatReaction struct {
	Emoji string
	// Voters are those whose reaction was not left pending or failed. It is
	// empty if there is only an attempt of ours.
	Voters []chatVoter
	// Own tells that one of the voters is the local node.
	Own bool
	// Attempt is our latest reaction with this emoji if it is pending or failed.
	// Its Status is zero otherwise.
	Attempt chatReactionAttempt
}

func (r chatReaction) equal(o chatReaction) bool {
	return r.Emoji == o.Emoji && r.Own == o.Own && r.Attempt == o.Attempt && slices.Equal(r.Voters, o.Voters)
}

type chatVoter struct {
	ID   string
	Name string
}

type chatReactionAttempt struct {
	Status   domain.MessageStatus
	Reason   string
	PacketID string
}

// chatMessageInput is what buildChatMessageData reads. All of it has to belong
// to one snapshot.
type chatMessageInput struct {
	// Messages are those of one chat, oldest first, reactions included.
	Messages []domain.ChatMessage
	// Metas is of the build before, nil for none.
	Metas *chatMetaCache
	// The functions may be nil.
	NodeName    func(string) string
	RelayNames  relayNamesResolver
	LocalNodeID func() string
	// NodeKnown tells whether a node overview can be opened. Without it every
	// identified sender has one.
	NodeKnown func(string) bool
	// WaypointKnown tells whether a waypoint exists. Without it the lines of
	// waypoints can't show their place.
	WaypointKnown func(uint32) bool
}

// buildChatMessageData returns one entry for every message of the timeline.
func buildChatMessageData(in chatMessageInput) []chatMessageData {
	metas := in.Metas.read(in.Messages)
	// Asked once for each node: a long chat has few, and every look-up of a relay
	// reads all nodes, so those are asked for together.
	in.NodeName = rememberAnswers(in.NodeName)
	in.NodeKnown = rememberAnswers(in.NodeKnown)
	relayName := relayNamesOf(in.RelayNames, metas)
	out := make([]chatMessageData, 0, len(in.Messages))
	seen := make(map[chatRowKey]int, len(in.Messages))
	byPacket := make(map[string]int, len(in.Messages))
	var reactions []int
	for i, msg := range in.Messages {
		if isReactionMessage(msg) {
			reactions = append(reactions, i)

			continue
		}
		data := in.message(msg, metas[i], relayName)
		if id, ok := domain.WaypointIDFromMeta(msg.MetaJSON); ok && in.WaypointKnown != nil {
			data.WaypointID, data.WaypointGone = id, !in.WaypointKnown(id)
		}
		seen[data.Key]++
		if n := seen[data.Key]; n > 1 {
			data.Key += chatRowKey("#" + strconv.Itoa(n))
		}
		if id := strings.TrimSpace(msg.DeviceMessageID); id != "" {
			byPacket[id] = len(out)
		}
		out = append(out, data)
	}

	for i := range out {
		targetID := strings.TrimSpace(out[i].Message.ReplyToDeviceMessageID)
		if targetID == "" {
			continue
		}
		quote := &chatQuote{TargetID: targetID}
		if at, ok := byPacket[targetID]; ok {
			original := out[at]
			quote.Available = true
			quote.Target = original.Key
			quote.SenderID, quote.Sender = original.SenderID, original.SenderName
			quote.Text = original.Message.Body
			quote.Excerpt = cmp.Or(compactWhitespace(original.Message.Body), "(empty)")
		}
		out[i].Quote = quote
	}
	in.addReactions(out, byPacket, metas, reactions)
	for i := range out {
		out[i].Actions = chatMessageActionsFor(out[i])
		if out[i].Actions.NodeInfo && in.NodeKnown != nil {
			out[i].Actions.NodeInfo = in.NodeKnown(out[i].SenderID)
		}
	}

	return out
}

// rememberAnswers asks only once for each ID.
func rememberAnswers[T any](ask func(string) T) func(string) T {
	if ask == nil {
		return nil
	}
	answers := make(map[string]T)

	return func(id string) T {
		answer, ok := answers[id]
		if !ok {
			answer = ask(id)
			answers[id] = answer
		}

		return answer
	}
}

// relayNamesOf resolves the relays of all messages at once.
func relayNamesOf(resolve relayNamesResolver, metas []*chatMeta) func(uint32) string {
	if resolve == nil {
		return nil
	}
	var seen [256]bool
	var relays []uint32
	for _, m := range metas {
		if m.meta.RelayNode == nil {
			continue
		}
		if relay := *m.meta.RelayNode & 0xff; relay != 0 && !seen[relay] {
			seen[relay] = true
			relays = append(relays, relay)
		}
	}
	var names map[uint32]string
	if len(relays) > 0 {
		names = resolve(relays)
	}

	return func(relay uint32) string { return names[relay] }
}

func (in chatMessageInput) message(
	msg domain.ChatMessage, parsed *chatMeta, relayName func(uint32) string,
) chatMessageData {
	meta, hasMeta := parsed.meta, parsed.ok
	data := chatMessageData{Key: newChatRowKey(msg, meta), Message: msg}
	sender, _, hasSender := messageTextParts(msg, meta, hasMeta, in.NodeName)
	if hasSender {
		data.SenderName = sender
	}
	data.SenderID = domain.NormalizeNodeID(meta.From)
	data.Hops, data.HopsKnown = messageHops(meta, hasMeta)
	data.RSSI, data.SNR = meta.RxRSSI, meta.RxSNR
	if !data.outgoing() {
		data.Transport, data.TransportName = messageTransport(meta, hasMeta)
		data.Signed = meta.XeddsaSigned
		measured := data.RSSI != nil || data.SNR != nil
		byRadio := data.Transport == chatTransportRadio || (data.Transport == chatTransportNotRecorded && measured)
		data.Direct = data.HopsKnown && data.Hops == 0 && byRadio
	}
	if data.Direct {
		return data
	}
	if data.Relay = resolveRelayNodeDisplay(meta, hasMeta, in.NodeName, relayName); data.Relay != "" {
		data.RelayByte = *meta.RelayNode & 0xff
		data.RelayResolved = data.Relay != relayHex(data.RelayByte)
	}

	return data
}

// messageTransport says how an incoming message came. TRANSPORT_INTERNAL is the
// default which firmware without this information leaves.
func messageTransport(meta messageMeta, hasMeta bool) (chatTransport, string) {
	if isMessageFromMQTT(meta, hasMeta) {
		return chatTransportMQTT, ""
	}
	switch name := strings.ToUpper(strings.TrimSpace(meta.Transport)); {
	case name == "" || name == "TRANSPORT_INTERNAL":
		return chatTransportNotRecorded, ""
	case strings.HasPrefix(name, "TRANSPORT_LORA"):
		return chatTransportRadio, ""
	default:
		return chatTransportOther, name
	}
}

// newChatRowKey uses only what is recorded with the message, so that a local
// node which becomes known later does not change keys. A message which was sent
// again keeps the key it had.
func newChatRowKey(msg domain.ChatMessage, meta messageMeta) chatRowKey {
	id := strings.TrimSpace(msg.DeviceMessageID)
	if first := msg.FirstDeviceMessageID; first != "" {
		id = first
		meta, _ = parseMessageMeta(msg.FirstMetaJSON)
	}
	if id != "" {
		return chatRowKey("p " + domain.NormalizeNodeID(meta.From) + " " + id)
	}
	if msg.LocalID != 0 {
		return chatRowKey("db " + strconv.FormatInt(msg.LocalID, 10))
	}

	return chatRowKey(fmt.Sprintf("t %d %d %s", msg.At.UnixNano(), msg.Direction, msg.Body))
}

func (in chatMessageInput) addReactions(
	out []chatMessageData, byPacket map[string]int, metas []*chatMeta, reactions []int,
) {
	localID := ""
	if in.LocalNodeID != nil {
		localID = domain.NormalizeNodeID(in.LocalNodeID())
	}
	for _, i := range reactions {
		msg := in.Messages[i]
		at, ok := byPacket[strings.TrimSpace(msg.ReplyToDeviceMessageID)]
		emoji := strings.TrimSpace(msg.Body)
		if !ok || emoji == "" {
			continue
		}
		index := slices.IndexFunc(out[at].Reactions, func(r chatReaction) bool { return r.Emoji == emoji })
		if index < 0 {
			index = len(out[at].Reactions)
			out[at].Reactions = append(out[at].Reactions, chatReaction{Emoji: emoji})
		}
		reaction := &out[at].Reactions[index]

		meta, hasMeta := metas[i].meta, metas[i].ok
		id, name := reactionSenderKeyAndLabel(msg, meta, hasMeta, in.NodeName)
		own := msg.Direction == domain.MessageDirectionOut || (localID != "" && id == localID)
		if msg.Direction == domain.MessageDirectionOut {
			reaction.Attempt = chatReactionAttempt{}
			if msg.Status == domain.MessageStatusPending || msg.Status == domain.MessageStatusFailed {
				reaction.Attempt = chatReactionAttempt{
					Status:   msg.Status,
					Reason:   compactWhitespace(msg.StatusReason),
					PacketID: strings.TrimSpace(msg.DeviceMessageID),
				}

				continue
			}
		}
		reaction.Own = reaction.Own || own
		voter := chatVoter{ID: id, Name: name}
		if i := slices.IndexFunc(reaction.Voters, func(v chatVoter) bool { return v.ID == id }); i >= 0 {
			reaction.Voters[i] = voter
		} else {
			reaction.Voters = append(reaction.Voters, voter)
		}
	}
	for i := range out {
		for _, reaction := range out[i].Reactions {
			slices.SortFunc(reaction.Voters, func(a, b chatVoter) int {
				return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
			})
		}
	}
}
