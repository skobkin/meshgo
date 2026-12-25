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
	plan := PlanChannelMoves(known, ChannelSet{Slots: testSlots(names...), Comparable: true}, store.ChatListSorted())
	store.ApplyChannelPlan(plan)

	return plan.Known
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
	store := channelTestStore(t, "A", "stray")

	applyChannels(store, testSlots("A"), "", "A")

	assertChat(t, store, "channel:1", "A", "A", "stray")
}

func TestChatStoreApplyChannelPlanNotComparableRenamesNothing(t *testing.T) {
	store := channelTestStore(t, "A")
	now := NewChannelSet([]ChannelConfig{{Index: 0, Primary: true}, {Index: 1}}, "")

	store.ApplyChannelPlan(PlanChannelMoves(testSlots("A"), now, store.ChatListSorted()))

	assertChat(t, store, "channel:0", "A", "A")
	assertChat(t, store, "channel:1", "Channel 1")
	if got := store.Snapshot(0).Revision; got != 0 {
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
