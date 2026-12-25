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
	want := []ChannelSlot{
		{Index: 0, Title: "LongFast", Token: ChannelToken("LongFast", def)},
		{Index: 2, Title: "Other", Token: ChannelToken("Other", def)},
	}
	if !reflect.DeepEqual(set.Slots, want) {
		t.Fatalf("got %+v, want %+v", set, want)
	}

	explicit := NewChannelSet([]ChannelConfig{{Index: 0, Primary: true, Name: "LongFast", Key: def}}, "LongSlow")
	if explicit.Slots[0].Token != set.Slots[0].Token {
		t.Fatalf("spelled out name and key must have the same identity")
	}

	unnamed := NewChannelSet([]ChannelConfig{{Index: 1, Key: []byte{1}}, {Index: 2, Key: []byte{1}}}, "", "LongFast")
	if unnamed.Slots[0].Title != "Unknown (channel 1)" || unnamed.Slots[1].Title != "Unknown (channel 2)" {
		t.Fatalf("unnamed channels under unknown preset: %+v", unnamed)
	}
	token := unnamed.Slots[0].Token
	for _, name := range []string{"", "LongFast", "Unknown", "unnamed"} {
		if token == ChannelToken(name, def) {
			t.Fatalf("the unknown name shares the identity of %q", name)
		}
	}
	if token == NewChannelSet([]ChannelConfig{{Index: 1, Key: []byte{2}}}, "").Slots[0].Token {
		t.Fatalf("the identity ignores the key")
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
			plan := PlanChannelMoves(tc.known, ChannelSet{Slots: tc.now}, tc.chats)
			if !reflect.DeepEqual(plan.Moves, tc.want) {
				t.Fatalf("moves:\n got %+v\nwant %+v", plan.Moves, tc.want)
			}
			if !reflect.DeepEqual(plan.Chats, tc.now) {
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

// testList is a node's list under a modem preset, empty for an unknown one. A
// channel is its name and key alias, the first one is the primary.
func testList(preset string, channels ...ChannelConfig) ChannelSet {
	for i := range channels {
		channels[i].Index = i
		channels[i].Primary = i == 0
	}

	return NewChannelSet(channels, preset, "LongFast", "LongSlow", "Custom")
}

func TestPlanChannelMovesUnnamedChannels(t *testing.T) {
	const fast, slow, unknown = "LongFast", "LongSlow", ""
	channel := func(name string, key byte) ChannelConfig { return ChannelConfig{Name: name, Key: []byte{key}} }
	bare, other := channel("", 1), channel("", 2)
	friends, ops := channel("Friends", 3), channel("Ops", 4)
	namedFast := channel("LongFast", 1)
	ch := ChatKeyForChannel
	retired := func(set ChannelSet, i int) string { return ChatKeyForRetired(set.Slots[i].Token) }
	tests := []struct {
		name        string
		before, now ChannelSet
		// want has the moves as from and to.
		want [][2]string
	}{
		{name: "preset becomes unknown", before: testList(fast, bare, friends), now: testList(unknown, bare, friends)},
		{name: "custom becomes unknown", before: testList("Custom", bare), now: testList(unknown, bare)},
		{name: "preset becomes known", before: testList(unknown, bare, friends), now: testList(slow, bare, friends)},
		{name: "unchanged under unknown preset", before: testList(unknown, bare, bare), now: testList(unknown, bare, bare)},
		{
			name:   "another known preset",
			before: testList(fast, bare), now: testList(slow, bare),
			want: [][2]string{{ch(0), retired(testList(fast, bare), 0)}},
		},
		{
			name:   "named channel renamed",
			before: testList(unknown, bare, friends), now: testList(unknown, bare, ops),
			want: [][2]string{{ch(1), retired(testList(unknown, bare, friends), 1)}},
		},
		{
			name:   "swap when the preset becomes unknown",
			before: testList(fast, bare, friends), now: testList(unknown, friends, bare),
			want: [][2]string{{ch(0), ch(1)}, {ch(1), ch(0)}},
		},
		{
			name:   "swap under unknown preset",
			before: testList(unknown, bare, friends), now: testList(unknown, friends, bare),
			want: [][2]string{{ch(0), ch(1)}, {ch(1), ch(0)}},
		},
		{
			name:   "swap when the preset becomes known",
			before: testList(unknown, bare, friends), now: testList(fast, friends, bare),
			want: [][2]string{{ch(0), ch(1)}, {ch(1), ch(0)}},
		},
		{
			name:   "another key",
			before: testList(fast, bare), now: testList(unknown, other),
			want: [][2]string{{ch(0), retired(testList(fast, bare), 0)}},
		},
		{
			name:   "another key under unknown preset",
			before: testList(unknown, bare), now: testList(unknown, other),
			want: [][2]string{{ch(0), retired(testList(unknown, bare), 0)}},
		},
		{name: "two with the same key", before: testList(fast, bare, bare), now: testList(unknown, bare, bare)},
		{
			name:   "two with different keys swapped",
			before: testList(fast, bare, other), now: testList(unknown, other, bare),
			want: [][2]string{{ch(0), ch(1)}, {ch(1), ch(0)}},
		},
		{
			name:   "surplus duplicate merges when the preset changes",
			before: testList(unknown, bare, bare), now: testList(fast, bare),
			want: [][2]string{{ch(1), ch(0)}},
		},
		{
			name:   "exact match wins",
			before: testList(fast, bare), now: testList(unknown, bare, namedFast),
			want: [][2]string{{ch(0), ch(1)}},
		},
		{name: "exact match leaves the other to the unnamed", before: testList(fast, bare, namedFast), now: testList(unknown, bare, namedFast)},
		{
			name:   "unnamed keeps its slot before a lower old one takes it",
			before: testList(fast, friends, channel("LongSlow", 1), bare), now: testList(unknown, friends, ops, bare),
			want: [][2]string{{ch(1), retired(testList(fast, friends, channel("LongSlow", 1)), 1)}},
		},
		{
			name:   "duplicate of an exact match does not follow the unnamed",
			before: testList(fast, bare, namedFast, namedFast), now: testList(unknown, bare, namedFast, ops),
			want: [][2]string{{ch(2), ch(1)}},
		},
		{name: "named and unnamed of an unknown preset become known", before: testList(unknown, bare, namedFast), now: testList(fast, bare, namedFast)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan := PlanChannelMoves(tc.before.Slots, tc.now, nil)

			var got [][2]string
			for _, move := range plan.Moves {
				got = append(got, [2]string{move.From, move.To})
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("moves:\n got %q\nwant %q", got, tc.want)
			}
			if !reflect.DeepEqual(plan.Chats, tc.now.Slots) {
				t.Fatalf("unexpected plan: %+v", plan)
			}
		})
	}
}

func TestPlanChannelMovesFirstRunUnderUnknownPreset(t *testing.T) {
	now := testList("", ChannelConfig{}, ChannelConfig{Name: "A"})
	chats := []Chat{{Key: "channel:0", Title: "LongFast"}}

	plan := PlanChannelMoves(nil, now, chats)

	if len(plan.Moves) != 0 || !reflect.DeepEqual(plan.Chats, now.Slots) {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if second := PlanChannelMoves(plan.Chats, now, chats); len(second.Moves) != 0 {
		t.Fatalf("second run moves: %+v", second.Moves)
	}
}
