package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/domain"
)

func chatTestMessage(id string, direction domain.MessageDirection, body string, meta messageMeta) domain.ChatMessage {
	raw, err := json.Marshal(meta)
	if err != nil {
		panic(err)
	}

	return domain.ChatMessage{
		ChatKey: "channel:0", DeviceMessageID: id, Direction: direction, Body: body,
		At: time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local), MetaJSON: string(raw),
	}
}

// chatTestReaction is a reaction to the message "1". With a status it is ours.
func chatTestReaction(id, emoji, from string, status domain.MessageStatus) domain.ChatMessage {
	direction := domain.MessageDirectionIn
	if status != 0 {
		direction = domain.MessageDirectionOut
	}
	msg := chatTestMessage(id, direction, emoji, messageMeta{From: from})
	msg.ReplyToDeviceMessageID, msg.Emoji, msg.Status = "1", 1, status

	return msg
}

func chatTestInput(messages ...domain.ChatMessage) chatMessageInput {
	names := map[string]string{"!0000000a": "Alice", "!0000000b": "Bob", "!00000001": "Me"}

	return chatMessageInput{
		Messages:    messages,
		NodeName:    func(id string) string { return names[id] },
		LocalNodeID: func() string { return "!00000001" },
	}
}

func TestBuildChatMessageDataRowKeys(t *testing.T) {
	noID := chatTestMessage("", domain.MessageDirectionIn, "twice", messageMeta{})
	stored := noID
	stored.LocalID = 7
	data := buildChatMessageData(chatTestInput(
		chatTestMessage("5", domain.MessageDirectionIn, "a", messageMeta{From: "!0000000a"}),
		chatTestMessage("5", domain.MessageDirectionIn, "b", messageMeta{From: "!0000000b"}),
		stored, noID, noID,
		chatTestMessage("9", domain.MessageDirectionOut, "mine", messageMeta{}),
	))

	keys := make(map[chatRowKey]bool)
	for _, entry := range data {
		keys[entry.Key] = true
	}
	if len(data) != 6 || len(keys) != 6 {
		t.Fatalf("expected six distinct rows, got %d of %d", len(keys), len(data))
	}

	// A channel move and a local node which becomes known keep the keys.
	moved := chatTestMessage("9", domain.MessageDirectionOut, "mine", messageMeta{})
	moved.ChatKey, moved.ChatRevision = "channel:1", 3
	in := chatTestInput(moved)
	in.LocalNodeID = nil
	if got := buildChatMessageData(in)[0].Key; got != data[5].Key {
		t.Fatalf("expected the key to stay, got %q and %q", data[5].Key, got)
	}
}

func TestBuildChatMessageDataSenderAndMetadata(t *testing.T) {
	data := buildChatMessageData(chatTestInput(
		chatTestMessage("1", domain.MessageDirectionIn, "direct", messageMeta{
			From: "!0000000a", Hops: ptrInt(0), RxRSSI: ptrInt(-100), Transport: "TRANSPORT_LORA",
		}),
		chatTestMessage("2", domain.MessageDirectionIn, "relayed", messageMeta{
			From: "!0000000b", Hops: ptrInt(4), RelayNode: ptrUint32(0x49),
		}),
		chatTestMessage("3", domain.MessageDirectionIn, "bridged", messageMeta{ViaMQTT: true, Hops: ptrInt(0)}),
		chatTestMessage("4", domain.MessageDirectionOut, "mine", messageMeta{}),
	))

	direct, relayed, bridged, mine := data[0], data[1], data[2], data[3]
	if !direct.Direct || direct.Transport != chatTransportRadio || direct.SenderName != "Alice" ||
		direct.RSSI == nil || direct.SNR != nil || direct.Relay != "" {
		t.Fatalf("unexpected direct message: %+v", direct)
	}
	if relayed.Direct || relayed.Hops != 4 || relayed.RelayByte != 0x49 || relayed.Relay != "0x49" || relayed.RelayResolved {
		t.Fatalf("unexpected relayed message: %+v", relayed)
	}
	if bridged.Direct || bridged.Transport != chatTransportMQTT || bridged.SenderID != "" || bridged.SenderName != "" {
		t.Fatalf("unexpected bridged message: %+v", bridged)
	}
	// Who sent a message which does not record it is not guessed from today's
	// local node.
	if mine.Transport != chatTransportNotRecorded || mine.SenderID != "" || mine.SenderName != "You" || mine.HopsKnown {
		t.Fatalf("unexpected own message: %+v", mine)
	}
}

func TestBuildChatMessageDataSigned(t *testing.T) {
	data := buildChatMessageData(chatTestInput(
		chatTestMessage("1", domain.MessageDirectionIn, "signed", messageMeta{From: "!0000000a", XeddsaSigned: true}),
		chatTestMessage("2", domain.MessageDirectionIn, "unsigned", messageMeta{From: "!0000000a"}),
		chatTestMessage("3", domain.MessageDirectionOut, "mine", messageMeta{From: "!00000001", XeddsaSigned: true}),
	))

	if !data[0].Signed || data[1].Signed || data[2].Signed {
		t.Fatalf("only the received signed message counts: %t %t %t", data[0].Signed, data[1].Signed, data[2].Signed)
	}
	unsigned := data[0]
	unsigned.Signed = false
	if data[0].equal(unsigned) {
		t.Fatalf("expected a change of the signature to be noticed")
	}
}

func TestBuildChatMessageDataTransport(t *testing.T) {
	zero := ptrInt(0)
	tests := []struct {
		name   string
		meta   messageMeta
		want   chatTransport
		raw    string
		direct bool
	}{
		{name: "radio", meta: messageMeta{Transport: "TRANSPORT_LORA", Hops: zero}, want: chatTransportRadio, direct: true},
		{name: "second radio", meta: messageMeta{Transport: "TRANSPORT_LORA_ALT1", Hops: zero}, want: chatTransportRadio, direct: true},
		{name: "radio of unknown hops", meta: messageMeta{Transport: "TRANSPORT_LORA"}, want: chatTransportRadio},
		{name: "MQTT", meta: messageMeta{Transport: "TRANSPORT_MQTT", Hops: zero}, want: chatTransportMQTT},
		{name: "over MQTT on the way", meta: messageMeta{Transport: "TRANSPORT_LORA", ViaMQTT: true, Hops: zero}, want: chatTransportMQTT},
		// Firmware which does not tell the transport leaves the default, and
		// such messages have always shown their signal.
		{
			name: "old firmware with a signal", meta: messageMeta{Transport: "TRANSPORT_INTERNAL", Hops: zero, RxSNR: new(5.0)},
			want: chatTransportNotRecorded, direct: true,
		},
		{name: "nothing recorded", meta: messageMeta{Hops: zero}, want: chatTransportNotRecorded},
		{
			name: "network", meta: messageMeta{Transport: "TRANSPORT_MULTICAST_UDP", Hops: zero, RxRSSI: ptrInt(-90)},
			want: chatTransportOther, raw: "TRANSPORT_MULTICAST_UDP",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.meta.From, tc.meta.RelayNode = "!0000000a", ptrUint32(0x0a)
			data := buildChatMessageData(chatTestInput(chatTestMessage("1", domain.MessageDirectionIn, "x", tc.meta)))[0]
			if data.Transport != tc.want || data.TransportName != tc.raw || data.Direct != tc.direct {
				t.Fatalf("got transport %d %q, direct %t", data.Transport, data.TransportName, data.Direct)
			}
			if tc.direct != (data.Relay == "" && data.RelayByte == 0) {
				t.Fatalf("a direct message has no relay, got %q", data.Relay)
			}
		})
	}
}

func TestBuildChatMessageDataResolvesEachRelayOnce(t *testing.T) {
	var messages []domain.ChatMessage
	for i := range 20 {
		messages = append(messages, chatTestMessage(strconv.Itoa(i+1), domain.MessageDirectionIn, "x", messageMeta{
			From: "!0000000a", Hops: ptrInt(2), RelayNode: ptrUint32(0x40 + uint32(i%2)),
		}))
	}
	in := chatTestInput(messages...)
	calls := 0
	in.RelayNames = func(relayBytes []uint32) map[uint32]string {
		calls++
		names := make(map[uint32]string)
		for _, relayByte := range relayBytes {
			names[relayByte] = fmt.Sprintf("relay %x", relayByte)
		}

		return names
	}

	for range 2 {
		data := buildChatMessageData(in)
		if data[0].Relay != "relay 40" || data[19].Relay != "relay 41" {
			t.Fatalf("unexpected relays: %q and %q", data[0].Relay, data[19].Relay)
		}
	}

	if calls != 2 {
		t.Fatalf("expected one look-up per build, got %d", calls)
	}
}

func TestBuildChatMessageDataQuote(t *testing.T) {
	reply := chatTestMessage("2", domain.MessageDirectionIn, "yes", messageMeta{From: "!0000000b"})
	reply.ReplyToDeviceMessageID = "1"
	orphan := chatTestMessage("3", domain.MessageDirectionIn, "what", messageMeta{From: "!0000000b"})
	orphan.ReplyToDeviceMessageID = "99"
	data := buildChatMessageData(chatTestInput(
		chatTestMessage("1", domain.MessageDirectionIn, "two\n  lines", messageMeta{From: "!0000000a"}),
		reply, orphan,
	))

	want := chatQuote{
		Available: true, Target: data[0].Key, TargetID: "1",
		SenderID: "!0000000a", Sender: "Alice", Text: "two\n  lines", Excerpt: "two lines",
	}
	if data[0].Quote != nil || data[1].Quote == nil || *data[1].Quote != want {
		t.Fatalf("unexpected quote: %+v", data[1].Quote)
	}
	if got := data[2].Quote; got == nil || *got != (chatQuote{TargetID: "99"}) {
		t.Fatalf("expected an unavailable original, got %+v", got)
	}
	if !data[1].Actions.ShowOriginal || data[2].Actions.ShowOriginal {
		t.Fatalf("expected only the loaded original to be shown")
	}
}

func TestBuildChatMessageDataReactions(t *testing.T) {
	target := chatTestMessage("1", domain.MessageDirectionIn, "hello", messageMeta{From: "!0000000a"})
	failed := chatTestReaction("12", "👍", "!00000001", domain.MessageStatusFailed)
	failed.StatusReason = "No  acknowledgment"

	tests := []struct {
		name     string
		messages []domain.ChatMessage
		want     chatReaction
	}{
		{
			name: "failure next to another vote",
			messages: []domain.ChatMessage{
				chatTestReaction("11", "👍", "!0000000b", 0), failed,
			},
			want: chatReaction{
				Emoji: "👍", Voters: []chatVoter{{ID: "!0000000b", Name: "Bob"}},
				Attempt: chatReactionAttempt{Status: domain.MessageStatusFailed, Reason: "No acknowledgment", PacketID: "12"},
			},
		},
		{
			name: "pending is no vote yet",
			messages: []domain.ChatMessage{
				chatTestReaction("11", "🔥", "!00000001", domain.MessageStatusPending),
			},
			want: chatReaction{
				Emoji:   "🔥",
				Attempt: chatReactionAttempt{Status: domain.MessageStatusPending, PacketID: "11"},
			},
		},
		{
			name: "a later success ends the attempt",
			messages: []domain.ChatMessage{
				failed, chatTestReaction("13", "👍", "!00000001", domain.MessageStatusAcked),
				chatTestReaction("14", "👍", "!0000000a", 0),
			},
			want: chatReaction{
				Emoji: "👍", Own: true,
				Voters: []chatVoter{{ID: "!0000000a", Name: "Alice"}, {ID: "!00000001", Name: "Me"}},
			},
		},
		{
			name: "an earlier success stays next to a later failure",
			messages: []domain.ChatMessage{
				chatTestReaction("11", "👍", "!00000001", domain.MessageStatusSent), failed,
			},
			want: chatReaction{
				Emoji: "👍", Own: true, Voters: []chatVoter{{ID: "!00000001", Name: "Me"}},
				Attempt: chatReactionAttempt{Status: domain.MessageStatusFailed, Reason: "No acknowledgment", PacketID: "12"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := buildChatMessageData(chatTestInput(append([]domain.ChatMessage{target}, tc.messages...)...))
			if len(data) != 1 || len(data[0].Reactions) != 1 {
				t.Fatalf("expected one message with one emoji, got %+v", data)
			}
			got := data[0].Reactions[0]
			if got.Emoji != tc.want.Emoji || got.Own != tc.want.Own || got.Attempt != tc.want.Attempt ||
				!slices.Equal(got.Voters, tc.want.Voters) {
				t.Fatalf("expected %+v, got %+v", tc.want, got)
			}
		})
	}
}

// A message from before the sender was recorded may be of another device.
func TestBuildChatMessageDataNamesNoNodeForUnknownOwnMessages(t *testing.T) {
	unknown := chatTestReaction("11", "👍", "", domain.MessageStatusSent)
	in := chatTestInput(
		chatTestMessage("1", domain.MessageDirectionOut, "mine", messageMeta{}),
		chatTestMessage("2", domain.MessageDirectionOut, "of Me", messageMeta{From: "!00000001"}),
		chatTestMessage("3", domain.MessageDirectionIn, "answer", messageMeta{From: "!0000000a"}),
		chatTestMessage("4", domain.MessageDirectionIn, "answer", messageMeta{From: "!0000000a"}),
		unknown, chatTestReaction("12", "👍", "!00000001", domain.MessageStatusSent),
	)
	in.Messages[2].ReplyToDeviceMessageID = "1"
	in.Messages[3].ReplyToDeviceMessageID = "2"
	names := in.NodeName
	in.NodeName = func(id string) string {
		if id == "!0000000c" {
			return "New device"
		}

		return names(id)
	}
	for _, local := range []string{"!00000001", "!0000000c", ""} {
		in.LocalNodeID = func() string { return local }

		data := buildChatMessageData(in)

		if data[0].SenderName != "You" || data[1].SenderName != "Me" {
			t.Fatalf("%q: unexpected senders %q and %q", local, data[0].SenderName, data[1].SenderName)
		}
		if got := data[2].Quote; got.Sender != "You" || got.SenderID != "" {
			t.Fatalf("%q: unexpected quote %+v", local, got)
		}
		if got := data[3].Quote; got.Sender != "Me" || got.SenderID != "!00000001" {
			t.Fatalf("%q: unexpected quote %+v", local, got)
		}
		reaction := data[0].Reactions[0]
		want := []chatVoter{{ID: "!00000001", Name: "Me"}, {ID: "you", Name: "You"}}
		if !reaction.Own || !slices.Equal(reaction.Voters, want) {
			t.Fatalf("%q: unexpected reaction %+v", local, reaction)
		}
		tooltip := chatMessageTooltipTestText(chatMessageTooltipChip(data[0], "👍", false))
		if tooltip != "👍 2\nMe\nYou\nIncluding you" {
			t.Fatalf("%q: unexpected tooltip %q", local, tooltip)
		}
	}
}

func TestChatMessageDataEqualNoticesChanges(t *testing.T) {
	build := func(change func(in *chatMessageInput)) chatMessageData {
		in := chatTestInput(
			chatTestMessage("1", domain.MessageDirectionOut, "hello", messageMeta{}),
			chatTestReaction("2", "👍", "!00000001", domain.MessageStatusFailed),
			chatTestReaction("3", "👍", "!0000000b", 0),
		)
		if change != nil {
			change(&in)
		}

		return buildChatMessageData(in)[0]
	}
	base := build(nil)
	if !base.equal(build(nil)) {
		t.Fatalf("expected equal data from the same snapshot")
	}
	changes := map[string]func(in *chatMessageInput){
		"status":          func(in *chatMessageInput) { in.Messages[0].Status = domain.MessageStatusAcked },
		"reason":          func(in *chatMessageInput) { in.Messages[0].StatusReason = "lost" },
		"reaction reason": func(in *chatMessageInput) { in.Messages[1].StatusReason = "lost" },
		"names": func(in *chatMessageInput) {
			in.NodeName = func(string) string { return "Renamed" }
		},
		"reactions": func(in *chatMessageInput) { in.Messages = in.Messages[:2] },
	}
	for name, change := range changes {
		if base.equal(build(change)) {
			t.Errorf("expected a change of %s to be noticed", name)
		}
	}
}

func TestChatMessageActions(t *testing.T) {
	in := chatTestInput(
		chatTestMessage("1", domain.MessageDirectionIn, "in", messageMeta{From: "!0000000a"}),
		chatTestMessage("", domain.MessageDirectionIn, "no id", messageMeta{}),
	)
	in.NodeKnown = func(string) bool { return false }
	data := buildChatMessageData(in)
	if want := (chatMessageActions{CopyText: true, Details: true, React: true, Reply: true, ShowOnMap: true}); data[0].Actions != want {
		t.Fatalf("unexpected actions: %+v", data[0].Actions)
	}
	if want := (chatMessageActions{CopyText: true, Details: true}); data[1].Actions != want {
		t.Fatalf("unexpected actions without packet ID: %+v", data[1].Actions)
	}
}

func TestNewChatMessageMenu(t *testing.T) {
	reply := chatTestMessage("2", domain.MessageDirectionIn, "yes", messageMeta{From: "!0000000b"})
	reply.ReplyToDeviceMessageID = "1"
	data := buildChatMessageData(chatTestInput(reply))[0]
	labels := func(handlers chatMessageMenuHandlers, data chatMessageData, blocked bool) (all, disabled []string) {
		for _, item := range newChatMessageMenu(data, blocked, handlers).Items {
			all = append(all, item.Label)
			if item.Disabled {
				disabled = append(disabled, item.Label)
			}
		}

		return all, disabled
	}
	var got []chatRowKey
	handle := func(d chatMessageData) { got = append(got, d.Key) }
	every := chatMessageMenuHandlers{
		Reply: handle, React: handle, CopyText: handle, Details: handle, ShowOriginal: handle, NodeInfo: handle,
	}

	all, disabled := labels(every, data, true)
	if want := []string{"Reply", "Add reaction", "Copy text", "Packet details", "Show original", "Sender's node info"}; !slices.Equal(all, want) {
		t.Fatalf("unexpected entries: %v", all)
	}
	if want := []string{"Add reaction", "Show original"}; !slices.Equal(disabled, want) {
		t.Fatalf("unexpected disabled entries: %v", disabled)
	}

	// Entries without a handler are left out.
	if all, _ = labels(chatMessageMenuHandlers{CopyText: handle}, data, false); !slices.Equal(all, []string{"Copy text"}) {
		t.Fatalf("unexpected entries: %v", all)
	}
	newChatMessageMenu(data, false, chatMessageMenuHandlers{CopyText: handle}).Items[0].Action()
	if !slices.Equal(got, []chatRowKey{data.Key}) {
		t.Fatalf("expected the handler to get the message, got %v", got)
	}

	// An own message which is no reply has neither sender nor original.
	own := buildChatMessageData(chatTestInput(chatTestMessage("3", domain.MessageDirectionOut, "x", messageMeta{})))[0]
	if all, _ = labels(every, own, false); !slices.Equal(all, []string{"Reply", "Add reaction", "Copy text", "Packet details"}) {
		t.Fatalf("unexpected entries: %v", all)
	}
}

func TestChatMenuTitleCutsBetweenCharacters(t *testing.T) {
	// A flag is two runes.
	if got, want := chatMenuTitle(strings.Repeat("🇷🇸", 20)), strings.Repeat("🇷🇸", 15)+"…"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
	got := chatMenuTitle("Проверяю, как работает связь в центре города")
	if want := "Проверяю, как работает связь в …"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

// A relay which is the sender or the addressee needs no lookup by its byte.
func TestBuildChatMessageDataRelayIsAnEnd(t *testing.T) {
	for _, meta := range []messageMeta{
		{From: "!1234abcd", Hops: ptrInt(2), RelayNode: ptrUint32(0xcd)},
		{From: "!00000001", To: "!1234abcd", Hops: ptrInt(2), RelayNode: ptrUint32(0xcd)},
	} {
		data := buildChatMessageData(chatMessageInput{
			Messages: []domain.ChatMessage{chatTestMessage("1", domain.MessageDirectionIn, "hi", meta)},
			NodeName: func(nodeID string) string {
				if nodeID == "!1234abcd" {
					return "Alice"
				}

				return nodeID
			},
		})
		if data[0].Relay != "Alice" || !data[0].RelayResolved {
			t.Fatalf("expected the relay to be named, got %q", data[0].Relay)
		}
	}
}
