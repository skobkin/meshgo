package domain

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func channelTestStore(t *testing.T, chats ...string) *ChatStore {
	t.Helper()
	store := NewChatStore()
	for i, name := range chats {
		if name == "" {
			continue
		}
		key := ChatKeyForChannel(i)
		store.UpsertChat(Chat{Key: key, Title: name, Type: ChatTypeChannel, UpdatedAt: time.Unix(int64(i+1), 0)})
		store.AppendMessage(ChatMessage{ChatKey: key, DeviceMessageID: name + "-1", Body: name, At: time.Unix(int64(i+1), 0)})
	}

	return store
}

func chatBodies(store *ChatStore, key string) []string {
	var out []string
	for _, msg := range store.Messages(key) {
		if msg.ChatKey != key {
			return []string{"wrong key on " + msg.Body}
		}
		out = append(out, msg.Body)
	}

	return out
}

func assertChat(t *testing.T, store *ChatStore, key, title string, bodies ...string) {
	t.Helper()
	chat, ok := store.ChatByKey(key)
	if !ok || chat.Title != title {
		t.Fatalf("chat %s: got %+v (found %v), want title %q", key, chat, ok, title)
	}
	if got := chatBodies(store, key); !slices.Equal(got, bodies) {
		t.Fatalf("messages of %s: got %v, want %v", key, got, bodies)
	}
}

func applyChannels(store *ChatStore, known []ChannelSlot, names ...string) []ChannelSlot {
	plan := PlanChannelMoves(known, ChannelSet{Slots: testSlots(names...)}, store.ChatListSorted())
	store.ApplyChannelPlan(plan)

	return plan.Chats
}

func TestChatStoreApplyChannelPlanSwapAndSnapshot(t *testing.T) {
	store := channelTestStore(t, "A", "B")

	known := applyChannels(store, testSlots("A", "B"), "B", "A")

	assertChat(t, store, "channel:0", "B", "B")
	assertChat(t, store, "channel:1", "A", "A")
	snapshot := store.Snapshot(0)
	if snapshot.Revision != 1 || !reflect.DeepEqual(snapshot.Moves, map[string]string{"channel:0": "channel:1", "channel:1": "channel:0"}) {
		t.Fatalf("snapshot: %+v", snapshot)
	}
	if !reflect.DeepEqual(snapshot.Chats, store.ChatListSorted()) {
		t.Fatalf("snapshot chats differ: %+v", snapshot.Chats)
	}
	if got := store.Snapshot(1); len(got.Moves) != 0 || got.Revision != 1 {
		t.Fatalf("up to date snapshot: %+v", got)
	}

	applyChannels(store, known, "B", "A")
	if got := store.Snapshot(1).Revision; got != 1 {
		t.Fatalf("second run raised the revision to %d", got)
	}
}

func TestChatStoreSnapshotComposesRevisions(t *testing.T) {
	store := channelTestStore(t, "A", "B", "C")

	known := applyChannels(store, testSlots("A", "B", "C"), "B", "A", "C")
	known = applyChannels(store, known, "B", "C", "A")
	applyChannels(store, known, "B", "C")

	want := map[string]string{"channel:0": testRetired("A"), "channel:1": "channel:0", "channel:2": "channel:1"}
	if got := store.Snapshot(0); got.Revision != 3 || !reflect.DeepEqual(got.Moves, want) {
		t.Fatalf("moves since 0: %+v", got)
	}
	want = map[string]string{"channel:1": testRetired("A"), "channel:2": "channel:1"}
	if got := store.Snapshot(1); !reflect.DeepEqual(got.Moves, want) {
		t.Fatalf("moves since 1: %+v", got)
	}
}

func TestChatStoreSnapshotDropsKeysThatCameBack(t *testing.T) {
	store := channelTestStore(t, "A", "B")

	known := applyChannels(store, testSlots("A", "B"), "B", "A")
	applyChannels(store, known, "A", "B")

	if got := store.Snapshot(0); got.Revision != 2 || len(got.Moves) != 0 {
		t.Fatalf("snapshot: %+v", got)
	}
}

func TestChatStoreApplyChannelPlanRemovalAndReturn(t *testing.T) {
	store := channelTestStore(t, "A", "B")
	store.UpsertChat(Chat{Key: "channel:2", Title: "Empty", Type: ChatTypeChannel})

	known := applyChannels(store, testSlots("A", "B", "Empty"), "A", "C")

	assertChat(t, store, testRetired("B"), "B", "B")
	assertChat(t, store, "channel:1", "C")
	if _, ok := store.ChatByKey(testRetired("Empty")); ok {
		t.Fatalf("a removed channel without messages left a chat")
	}
	if _, ok := store.ChatByKey("channel:2"); ok {
		t.Fatalf("old slot kept its chat")
	}

	applyChannels(store, known, "A", "C", "B")

	assertChat(t, store, "channel:2", "B", "B")
	if _, ok := store.ChatByKey(testRetired("B")); ok {
		t.Fatalf("returned channel is still listed as removed")
	}
}

func TestChatStoreApplyChannelPlanMerges(t *testing.T) {
	store := channelTestStore(t, "B", "B2")
	store.AppendMessage(ChatMessage{ChatKey: "channel:1", DeviceMessageID: "B-1", Body: "duplicate", At: time.Unix(5, 0)})
	store.AppendMessage(ChatMessage{ChatKey: "channel:1", Direction: MessageDirectionOut, Body: "mine", At: time.Unix(9, 0)})

	applyChannels(store, testSlots("B", "B"), "B")

	assertChat(t, store, "channel:0", "B", "B", "B2", "mine")
	chat, _ := store.ChatByKey("channel:0")
	if !chat.UpdatedAt.Equal(time.Unix(9, 0)) || !chat.LastSentByMeAt.Equal(time.Unix(9, 0)) {
		t.Fatalf("newest timestamps were lost: %+v", chat)
	}
}

func TestChatStoreApplyChannelPlanKeepsStrayInTargetSlot(t *testing.T) {
	store := channelTestStore(t, "A")
	// A chat made by an early message is titled with its key.
	store.AppendMessage(ChatMessage{ChatKey: "channel:1", Body: "stray", At: time.Unix(2, 0)})

	applyChannels(store, testSlots("A"), "", "A")

	assertChat(t, store, "channel:1", "A", "A", "stray")
}

func TestChatStoreApplyChannelPlanKeepsHistoryThroughAnUnknownPreset(t *testing.T) {
	store := channelTestStore(t, "LongFast")
	var known []ChannelSlot
	apply := func(preset string) {
		plan := PlanChannelMoves(known, testList(preset, ChannelConfig{}), store.ChatListSorted())
		store.ApplyChannelPlan(plan)
		known = plan.Chats
	}
	apply("LongFast")

	apply("")
	assertChat(t, store, "channel:0", "Unknown (channel 0)", "LongFast")

	apply("LongSlow")
	assertChat(t, store, "channel:0", "LongSlow", "LongFast")
	if got := store.Revision(); got != 0 {
		t.Fatalf("revision grew to %d without a move", got)
	}
}

func TestChatStoreResetKeepsRevision(t *testing.T) {
	store := channelTestStore(t, "A", "B")
	applyChannels(store, testSlots("A", "B"), "B", "A")

	store.Reset()

	if got := store.Snapshot(0); got.Revision != 1 || len(got.Chats) != 0 {
		t.Fatalf("snapshot after reset: %+v", got)
	}
}

func TestChatStoreApplyChannelPlanNotifies(t *testing.T) {
	store := NewChatStore()

	applyChannels(store, nil, "A")

	select {
	case <-store.Changes():
	default:
		t.Fatalf("new channel chat was not announced")
	}
}

// The reproduction of a channel added by a list with an unnamed channel under an
// unknown preset.
func TestChatStoreApplyChannelPlanDoesNotPassHistoryToAnotherChannel(t *testing.T) {
	store := channelTestStore(t, "A")
	unknown := NewChannelSet([]ChannelConfig{{Index: 0, Primary: true}, {Index: 1, Name: "X"}}, "")
	plan := PlanChannelMoves(testSlots("A"), unknown, store.ChatListSorted())
	store.ApplyChannelPlan(plan)
	store.AppendMessage(ChatMessage{ChatKey: "channel:1", Body: "for X", At: time.Unix(5, 0)})

	applyChannels(store, plan.Chats, "A", "Y")

	assertChat(t, store, "channel:1", "Y")
	assertChat(t, store, testRetired("X"), "X", "for X")
}

func TestChatStoreUnknownPresetNamesPlaceholderChats(t *testing.T) {
	store := channelTestStore(t, "A")
	store.AppendMessage(ChatMessage{ChatKey: "channel:1", Body: "early", At: time.Unix(2, 0)})
	unknown := NewChannelSet([]ChannelConfig{{Index: 0, Primary: true}, {Index: 1, Name: "X"}}, "")

	store.ApplyChannelPlan(PlanChannelMoves(testSlots("A"), unknown, store.ChatListSorted()))

	assertChat(t, store, "channel:0", "Unknown (channel 0)")
	assertChat(t, store, testRetired("A"), "A", "A")
	assertChat(t, store, "channel:1", "X", "early")
}

// late is a message that was decoded before the plans applied after revision.
func late(key string, revision uint64) ChatMessage {
	return ChatMessage{ChatKey: key, ChatRevision: revision, DeviceMessageID: "late", Body: "late", At: time.Unix(100, 0)}
}

func TestChatStoreResolvesLateMessages(t *testing.T) {
	tests := []struct {
		name  string
		known []string
		plans [][]string
		key   string
		// want
		to     string
		title  string
		bodies []string
	}{
		{
			name: "swap", known: []string{"A", "B"}, plans: [][]string{{"B", "A"}},
			key: "channel:0", to: "channel:1", title: "A", bodies: []string{"A", "late"},
		},
		{
			name: "removed channel with messages", known: []string{"A", "B"}, plans: [][]string{{"A", "C"}},
			key: "channel:1", to: testRetired("B"), title: "B", bodies: []string{"B", "late"},
		},
		{
			name: "removed channel without messages", known: []string{"A", "quiet"}, plans: [][]string{{"A"}},
			key: "channel:1", to: testRetired("quiet"), title: "quiet", bodies: []string{"late"},
		},
		{
			name: "two moves", known: []string{"A", "B", "C"}, plans: [][]string{{"B", "A", "C"}, {"B", "C", "A"}},
			key: "channel:0", to: "channel:2", title: "A", bodies: []string{"A", "late"},
		},
		{
			name: "removed and back without a chat", known: []string{"A", "quiet"}, plans: [][]string{{"A"}, {"A", "", "quiet"}},
			key: "channel:1", to: "channel:2", title: "quiet", bodies: []string{"late"},
		},
		{
			name: "direct message", known: []string{"A", "B"}, plans: [][]string{{"B", "A"}},
			key: "dm:!00000001", to: "dm:!00000001", title: "dm:!00000001", bodies: []string{"late"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			names := slices.Clone(tc.known)
			for i, name := range names {
				if name == "quiet" {
					names[i] = ""
				}
			}
			store := channelTestStore(t, names...)
			known := testSlots(tc.known...)
			for _, plan := range tc.plans {
				known = applyChannels(store, known, plan...)
			}

			key, _ := store.ResolveChatKey(tc.key, 0)
			if key != tc.to {
				t.Fatalf("resolved to %q, want %q", key, tc.to)
			}
			store.AppendMessage(late(tc.key, 0))

			assertChat(t, store, tc.to, tc.title, tc.bodies...)
		})
	}
}

func TestChatStoreRevisions(t *testing.T) {
	store := channelTestStore(t, "A", "B")
	if got := store.ApplyChannelPlan(PlanChannelMoves(testSlots("A", "B"), ChannelSet{Slots: testSlots("B", "A")}, nil)); got != 1 {
		t.Fatalf("revision after a swap: %d", got)
	}
	if got := store.ApplyChannelPlan(ChannelPlan{}); got != 1 {
		t.Fatalf("revision after an empty plan: %d", got)
	}

	// What the store hands out is valid at the current revision.
	msg := store.Messages("channel:1")[0]
	if key, title := store.ResolveChatKey(msg.ChatKey, msg.ChatRevision); msg.ChatRevision != 1 || key != "channel:1" || title != "A" {
		t.Fatalf("message %+v resolved to %q %q", msg, key, title)
	}
	store.AppendMessage(late("channel:1", 1))
	assertChat(t, store, "channel:1", "A", "A", "late")
}
