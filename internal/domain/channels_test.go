package domain

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

// The firmware's public key (defaultpsk in src/mesh/Channels.h), "AQ==" in apps.
const testDefaultKeyBase64 = "1PG7OiApB1nwvP+rz05pAQ=="

func testDefaultKey(t *testing.T) []byte {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(testDefaultKeyBase64)
	if err != nil {
		t.Fatalf("decode default key: %v", err)
	}

	return key
}

func TestEffectiveChannelKey(t *testing.T) {
	def := testDefaultKey(t)
	shifted := bytes.Clone(def)
	shifted[len(shifted)-1] += 2
	seq := func(n int) []byte {
		out := make([]byte, n)
		for i := range out {
			out[i] = byte(i + 1)
		}

		return out
	}
	padded := func(in []byte, n int) []byte {
		out := make([]byte, n)
		copy(out, in)

		return out
	}
	tests := []struct {
		name       string
		key        []byte
		primary    bool
		primaryKey []byte
		want       []byte
	}{
		{name: "empty primary is none", primary: true},
		{name: "zero byte is none", key: []byte{0}, primary: true},
		{name: "one is the default key", key: []byte{1}, want: def},
		{name: "n shifts the last byte", key: []byte{3}, want: shifted},
		{name: "two bytes pad to 16", key: seq(2), want: padded(seq(2), 16)},
		{name: "15 bytes pad to 16", key: seq(15), want: padded(seq(15), 16)},
		{name: "16 bytes stay", key: seq(16), want: seq(16)},
		{name: "17 bytes pad to 32", key: seq(17), want: padded(seq(17), 32)},
		{name: "31 bytes pad to 32", key: seq(31), want: padded(seq(31), 32)},
		{name: "32 bytes stay", key: seq(32), want: seq(32)},
		{name: "empty secondary takes the primary key", primaryKey: seq(16), want: seq(16)},
		{name: "empty secondary expands the primary alias", primaryKey: []byte{1}, want: def},
		{name: "empty secondary of an open primary is none"},
		{name: "secondary zero byte stays none", key: []byte{0}, primaryKey: seq(16)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := EffectiveChannelKey(tc.key, tc.primary, tc.primaryKey)
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("got %x, want %x", got, tc.want)
			}
		})
	}
}

func TestChannelToken(t *testing.T) {
	key := []byte("0123456789abcdef")
	token := ChannelToken("Family", key)
	if len(token) != 32 {
		t.Fatalf("unexpected token %q", token)
	}
	if token != ChannelToken("Family", bytes.Clone(key)) {
		t.Fatalf("token is not stable")
	}
	if strings.Contains(token, hex.EncodeToString(key)) {
		t.Fatalf("token exposes the key")
	}
	if token == ChannelToken("family", key) || token == ChannelToken("Family", nil) {
		t.Fatalf("token ignores a part of the identity")
	}
	if ChannelToken("ab", []byte("c")) == ChannelToken("a", []byte("bc")) {
		t.Fatalf("name and key are not delimited")
	}
}

func TestNewChannelSet(t *testing.T) {
	def := testDefaultKey(t)
	set := NewChannelSet([]ChannelConfig{
		{Index: 2, Name: "Other"},
		{Index: 0, Primary: true, Key: []byte{1}},
	}, "LongFast")
	want := ChannelSet{Comparable: true, Slots: []ChannelSlot{
		{Index: 0, Title: "LongFast", Token: ChannelToken("LongFast", def)},
		{Index: 2, Title: "Other", Token: ChannelToken("Other", def)},
	}}
	if !reflect.DeepEqual(set, want) {
		t.Fatalf("got %+v, want %+v", set, want)
	}

	explicit := NewChannelSet([]ChannelConfig{{Index: 0, Primary: true, Name: "LongFast", Key: def}}, "LongSlow")
	if explicit.Slots[0].Token != set.Slots[0].Token {
		t.Fatalf("spelled out name and key must have the same identity")
	}

	unnamed := NewChannelSet([]ChannelConfig{{Index: 1, Key: []byte{1}}}, "")
	if unnamed.Comparable || unnamed.Slots[0].Title != "Channel 1" {
		t.Fatalf("unnamed channel under unknown preset: %+v", unnamed)
	}
	if !NewChannelSet([]ChannelConfig{{Index: 0, Primary: true, Name: "A"}}, "").Comparable {
		t.Fatalf("named channels do not depend on the preset")
	}
}

func testSlots(names ...string) []ChannelSlot {
	var out []ChannelSlot
	for i, name := range names {
		if name != "" {
			out = append(out, ChannelSlot{Index: i, Title: name, Token: ChannelToken(name, nil)})
		}
	}

	return out
}

func testRetired(name string) string {
	return ChatKeyForRetired(ChannelToken(name, nil))
}

func testMove(from, to, title string) ChatKeyMove {
	return ChatKeyMove{From: from, To: to, Title: title}
}

func TestPlanChannelMoves(t *testing.T) {
	ch := ChatKeyForChannel
	chats := func(keys ...string) []Chat {
		var out []Chat
		for _, key := range keys {
			out = append(out, Chat{Key: key, Title: "old " + key})
		}

		return out
	}
	tests := []struct {
		name  string
		known []ChannelSlot
		now   []ChannelSlot
		chats []Chat
		want  []ChatKeyMove
	}{
		{
			name:  "unchanged",
			known: testSlots("A", "B"), now: testSlots("A", "B"), chats: chats(ch(0), ch(1), "dm:!00000001"),
		},
		{
			name:  "swap",
			known: testSlots("A", "B"), now: testSlots("B", "A"),
			want: []ChatKeyMove{testMove(ch(0), ch(1), "A"), testMove(ch(1), ch(0), "B")},
		},
		{
			name:  "removal",
			known: testSlots("A", "B"), now: testSlots("A"),
			want: []ChatKeyMove{testMove(ch(1), testRetired("B"), "B")},
		},
		{
			name:  "replaced in place",
			known: testSlots("A", "B"), now: testSlots("A", "C"),
			want: []ChatKeyMove{testMove(ch(1), testRetired("B"), "B")},
		},
		{
			name:  "return",
			known: testSlots("A"), now: testSlots("A", "", "B"), chats: chats(testRetired("B")),
			want: []ChatKeyMove{testMove(testRetired("B"), ch(2), "B")},
		},
		{
			name:  "duplicate channels retired twice",
			known: testSlots("A", "B", "B"), now: testSlots("A"),
			want: []ChatKeyMove{testMove(ch(1), testRetired("B"), "B"), testMove(ch(2), testRetired("B"), "B")},
		},
		{
			name:  "surplus duplicate merges into the lowest slot",
			known: testSlots("B", "B", "B"), now: testSlots("B", "", "B"),
			want: []ChatKeyMove{testMove(ch(1), ch(0), "B")},
		},
		{
			name:  "duplicates pair one to one",
			known: testSlots("A", "A"), now: testSlots("", "", "A", "A"),
			want: []ChatKeyMove{testMove(ch(0), ch(2), "A"), testMove(ch(1), ch(3), "A")},
		},
		{
			name:  "titled chat of an unlisted slot does not pass to another channel",
			known: testSlots("A"), now: testSlots("A", "Y"), chats: []Chat{{Key: ch(1), Title: "X"}},
			want: []ChatKeyMove{testMove(ch(1), ChatKeyForRetired(legacyChannelToken(1, "X")), "X")},
		},
		{
			name:  "chat of an unlisted slot stays with the channel of its title",
			known: testSlots("A"), now: testSlots("A", "Y"), chats: []Chat{{Key: ch(1), Title: "Y"}},
		},
		{
			name:  "chat made by an early message stays with a new channel",
			known: testSlots("A"), now: testSlots("A", "Y"), chats: []Chat{{Key: ch(1), Title: ch(1)}},
		},
		{
			name:  "unchanged slot claims itself first",
			known: testSlots("B", "B"), now: testSlots("C", "B"),
			want: []ChatKeyMove{testMove(ch(0), ch(1), "B")},
		},
		{
			name:  "half finished swap, first half",
			known: testSlots("A", "B"), now: testSlots("B", "B"),
			want: []ChatKeyMove{testMove(ch(0), testRetired("A"), "A")},
		},
		{
			name:  "half finished swap, second half",
			known: testSlots("B", "B"), now: testSlots("B", "A"), chats: chats(testRetired("A")),
			want: []ChatKeyMove{testMove(ch(1), ch(0), "B"), testMove(testRetired("A"), ch(1), "A")},
		},
		{
			name: "first run retires chats without a slot",
			now:  testSlots("A"), chats: chats(ch(0), ch(3), "dm:!00000001"),
			want: []ChatKeyMove{testMove(ch(3), ChatKeyForRetired(legacyChannelToken(3, "old channel:3")), "old channel:3")},
		},
		{
			name:  "stray chat without a slot is retired later too",
			known: testSlots("A"), now: testSlots("A"), chats: chats(ch(5)),
			want: []ChatKeyMove{testMove(ch(5), ChatKeyForRetired(legacyChannelToken(5, "old channel:5")), "old channel:5")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan := PlanChannelMoves(tc.known, ChannelSet{Slots: tc.now, Comparable: true}, tc.chats)
			if !reflect.DeepEqual(plan.Moves, tc.want) {
				t.Fatalf("moves:\n got %+v\nwant %+v", plan.Moves, tc.want)
			}
			if !plan.Rename || !reflect.DeepEqual(plan.Chats, tc.now) || !reflect.DeepEqual(plan.Known, tc.now) {
				t.Fatalf("unexpected plan: %+v", plan)
			}
		})
	}
}

func TestPlanChannelMovesPresetChange(t *testing.T) {
	channels := []ChannelConfig{{Index: 0, Primary: true, Key: []byte{1}}, {Index: 1, Name: "Named"}}
	before := NewChannelSet(channels, "LongFast")
	after := NewChannelSet(channels, "LongSlow")

	plan := PlanChannelMoves(before.Slots, after, nil)

	want := []ChatKeyMove{testMove("channel:0", ChatKeyForRetired(before.Slots[0].Token), "LongFast")}
	if !reflect.DeepEqual(plan.Moves, want) {
		t.Fatalf("got %+v, want %+v", plan.Moves, want)
	}
}

func TestPlanChannelMovesNotComparable(t *testing.T) {
	known := testSlots("A", "B")
	now := NewChannelSet([]ChannelConfig{{Index: 0, Primary: true}, {Index: 1, Name: "A"}}, "")

	for _, last := range [][]ChannelSlot{known, nil} {
		plan := PlanChannelMoves(last, now, []Chat{{Key: "channel:4"}})
		if len(plan.Moves) != 0 || plan.Rename {
			t.Fatalf("nothing may move or be renamed: %+v", plan)
		}
		if !reflect.DeepEqual(plan.Chats, now.Slots) || !reflect.DeepEqual(plan.Known, last) {
			t.Fatalf("expected missing chats and the old list: %+v", plan)
		}
	}
}
