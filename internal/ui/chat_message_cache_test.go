package ui

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
)

// Whatever is done to a chat, its data must be what a first build would give.
func TestChatsTabCachedMessageDataIsFresh(t *testing.T) {
	nodeID := func(i int) string { return fmt.Sprintf("!%08x", 1+i) }
	for seed := range uint64(20) {
		random := rand.New(rand.NewPCG(seed, 174)) //nolint:gosec // Not for secrets.
		nodes := domain.NewNodeStore()
		localID := ""
		input := func(messages []domain.ChatMessage) chatMessageInput {
			return chatMessageInput{
				Messages:    messages,
				NodeName:    resolveNodeDisplayName(nodes),
				RelayNames:  resolveRelayNodeDisplayNames(nodes),
				LocalNodeID: func() string { return localID },
				NodeKnown:   chatTestNodeKnown(nodes),
			}
		}
		plain := input(nil)
		tab := newChatsTabState(chatsTabOptions{
			Store: domain.NewChatStore(), Bus: bus.New(nil),
			NodeName: plain.NodeName, RelayNames: plain.RelayNames,
			LocalNodeID: plain.LocalNodeID, NodeKnown: plain.NodeKnown,
		})
		history := chatBenchHistory(60)
		chats := [][]domain.ChatMessage{slices.Clone(history[:30]), slices.Clone(history[30:])}
		open, next := 0, 1000
		for step := range 200 {
			messages := chats[open]
			at := 0
			if len(messages) > 0 {
				at = random.IntN(len(messages))
			}
			switch op := random.IntN(10); {
			case op == 0:
				next++
				msg := history[random.IntN(len(history))]
				msg.DeviceMessageID = strconv.Itoa(next)
				if len(messages) > 0 {
					msg.ReplyToDeviceMessageID = messages[at].DeviceMessageID
					if random.IntN(2) == 0 {
						msg.Body, msg.Emoji = []string{"👍", "🔥"}[random.IntN(2)], 1
					}
				}
				// An older one may arrive late.
				chats[open] = slices.Insert(messages, random.IntN(len(messages)+1), msg)
			case op == 1 && len(messages) > 0:
				chats[open] = slices.Delete(messages, at, at+1)
			case op == 2 && len(messages) > 0:
				messages[at].Status = domain.MessageStatus(1 + random.IntN(4))
				messages[at].StatusReason = []string{"", "TIMEOUT", "NO_CHANNEL"}[random.IntN(3)]
			case op == 3:
				// Senders and relays of the history are among these.
				nodes.Upsert(domain.Node{NodeID: nodeID(random.IntN(40)), LongName: "Name " + strconv.Itoa(step)})
			case op == 4:
				// A second node with the same last byte makes a relay unknown.
				nodes.Upsert(domain.Node{NodeID: fmt.Sprintf("!%08x", 0x101+random.IntN(40)), LongName: "Twin"})
			case op == 5:
				localID = []string{"", nodeID(0), nodeID(1)}[random.IntN(3)]
			case op == 6:
				for i := range messages {
					messages[i].ChatKey, messages[i].ChatRevision = "channel:1", uint64(step)
				}
			case op == 7 && len(messages) > 0:
				other := history[random.IntN(len(history))]
				messages[at].MetaJSON = []string{"", "{", other.MetaJSON}[random.IntN(3)]
			case op == 8:
				open = 1 - open
			case op == 9:
				nodes.Reset()
			}
			messages = chats[open]

			got, want := tab.buildMessages(messages), buildChatMessageData(input(messages))

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d, step %d: cached and fresh data differ", seed, step)
			}
			if len(tab.metas.last) != len(messages) {
				t.Fatalf("seed %d, step %d: %d entries for %d messages", seed, step, len(tab.metas.last), len(messages))
			}
		}
	}
}

// Unchanged metadata is not parsed again, wherever the message has got to.
func TestChatMetaCacheReuses(t *testing.T) {
	var cache chatMetaCache
	messages := chatBenchHistory(5)
	first := cache.read(messages)

	moved := slices.Delete(slices.Insert(slices.Clone(messages), 1, chatBenchHistory(6)[5]), 3, 4)
	second := cache.read(moved)

	for i, was := range []int{0, -1, 1, 3, 4} {
		if was >= 0 && second[i] != first[was] {
			t.Errorf("expected entry %d to be that of message %d", i, was)
		}
	}
	if got := len(cache.last); got != len(moved) {
		t.Fatalf("expected %d entries, got %d", len(moved), got)
	}
}

// A closed or deleted chat leaves no parsed metadata.
func TestChatsTabForgetsMetadataOfAClosedChat(t *testing.T) {
	for name, leave := range map[string]func(*gateTestTab){
		"closed":  func(h *gateTestTab) { h.parts().closeChat() },
		"deleted": func(h *gateTestTab) { h.parts().showNoChat(true) },
	} {
		h := newGateTestTab(t)
		h.ready()
		if len(h.parts().metas.last) == 0 {
			t.Fatalf("%s: expected the metadata of the open chat", name)
		}

		leave(h)

		if got := len(h.parts().metas.last); got != 0 {
			t.Errorf("%s: %d entries left", name, got)
		}
	}
}

// A field which equal forgot would leave a row with old data.
func TestChatMessageDataEqualSeesEveryField(t *testing.T) {
	// fill gives every field a value, so that each of them can be changed.
	var fill func(v reflect.Value)
	fill = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem())
		case reflect.Slice:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			fill(v.Index(0))
		case reflect.Struct:
			if v.Type() == reflect.TypeFor[time.Time]() {
				v.Set(reflect.ValueOf(time.Unix(1, 0)))

				return
			}
			for i := range v.NumField() {
				fill(v.Field(i))
			}
		}
	}
	var data, same chatMessageData
	fill(reflect.ValueOf(&data).Elem())
	fill(reflect.ValueOf(&same).Elem())
	if !data.equal(same) {
		t.Fatal("expected two of the same to be equal")
	}
	// seen changes one value, expects equal to notice, and puts it back.
	seen := func(path string, v reflect.Value) {
		was := reflect.ValueOf(v.Interface())
		switch v.Kind() {
		case reflect.String:
			v.SetString("other")
		case reflect.Bool:
			v.SetBool(!v.Bool())
		case reflect.Int, reflect.Int64:
			v.SetInt(v.Int() + 1)
		case reflect.Uint32, reflect.Uint64:
			v.SetUint(v.Uint() + 1)
		case reflect.Float64:
			v.SetFloat(v.Float() + 1)
		case reflect.Pointer, reflect.Slice:
			v.SetZero()
		case reflect.Struct:
			v.Set(reflect.ValueOf(time.Unix(2, 0)))
		default:
			t.Fatalf("%s: unexpected kind %v", path, v.Kind())
		}
		if data.equal(same) {
			t.Errorf("%s: expected the change to be seen", path)
		}
		v.Set(was)
	}
	var walk func(path string, v reflect.Value)
	walk = func(path string, v reflect.Value) {
		switch {
		case v.Kind() == reflect.Pointer:
			walk(path, v.Elem())
			seen(path+" nil", v)
		case v.Kind() == reflect.Slice:
			walk(path+"[0]", v.Index(0))
			seen(path+" empty", v)
		case v.Kind() == reflect.Struct && v.Type() != reflect.TypeFor[time.Time]():
			for i := range v.NumField() {
				walk(path+"."+v.Type().Field(i).Name, v.Field(i))
			}
		default:
			seen(path, v)
		}
	}
	walk("data", reflect.ValueOf(&same).Elem())
}

func chatTestNodeKnown(nodes *domain.NodeStore) func(string) bool {
	return func(nodeID string) bool {
		_, ok := nodes.Get(nodeID)

		return ok
	}
}

// chatBenchHistory is a channel as the radio records it: many senders and
// relays, a tenth of own messages, and some replies and reactions.
func chatBenchHistory(size int) []domain.ChatMessage {
	at := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	out := make([]domain.ChatMessage, size)
	for i := range out {
		from := fmt.Sprintf("!%08x", 1+i%300)
		meta, err := json.Marshal(map[string]any{
			"codec": "meshtastic-proto", "portnum": "TEXT_MESSAGE_APP", "from": from, "to": "!ffffffff",
			"channel": 0, "packet_id": i + 1, "transport": "TRANSPORT_LORA",
			"hops": 1 + i%5, "hop_start": 7, "hop_limit": 6 - i%5,
			"relay_node": 1 + i%200, "rx_rssi": -100 - i%20, "rx_snr": -5.5,
		})
		if err != nil {
			panic(err)
		}
		msg := domain.ChatMessage{
			LocalID: int64(i + 1), DeviceMessageID: strconv.Itoa(i + 1), ChatKey: "channel:0",
			Direction: domain.MessageDirectionIn, Body: "a message of the usual length, or so",
			At: at.Add(time.Duration(i) * time.Second), MetaJSON: string(meta),
		}
		if i%10 == 9 {
			msg.Direction, msg.Status = domain.MessageDirectionOut, domain.MessageStatusAcked
		}
		if i%12 == 11 {
			msg.ReplyToDeviceMessageID = strconv.Itoa(i)
			if i%24 == 23 {
				msg.Body, msg.Emoji = "👍", 1
			}
		}
		out[i] = msg
	}

	return out
}

// BenchmarkChatMessageRefresh is what a change of the store costs the UI thread
// for the open chat: its data built again and compared.
func BenchmarkChatMessageRefresh(b *testing.B) {
	nodes := domain.NewNodeStore()
	for i := range 2000 {
		nodes.Upsert(domain.Node{NodeID: fmt.Sprintf("!%08x", 1+i), LongName: "Node " + strconv.Itoa(i), ShortName: "N"})
	}
	for _, size := range []int{200, 5000, 20000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			tab := newChatsTabState(chatsTabOptions{
				Store:       domain.NewChatStore(),
				Bus:         bus.New(nil),
				NodeName:    resolveNodeDisplayName(nodes),
				RelayNames:  resolveRelayNodeDisplayNames(nodes),
				LocalNodeID: func() string { return "!00000001" },
				NodeKnown:   chatTestNodeKnown(nodes),
			})
			messages := chatBenchHistory(size)
			shown := tab.buildMessages(messages)
			b.Run("build", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					tab.buildMessages(messages)
				}
			})
			b.Run("compare", func(b *testing.B) {
				built := tab.buildMessages(messages)
				for b.Loop() {
					if !slices.EqualFunc(shown, built, chatMessageData.equal) {
						b.Fatal("expected the same data")
					}
				}
			})
		})
	}
}
