package domain

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// ChannelSlot is a channel as it sits in one of the node's slots.
type ChannelSlot struct {
	Index int
	Title string
	// Token identifies the channel by its effective name and key.
	Token string
}

// ChannelConfig is a channel slot as the node reports it. Disabled slots are not listed.
type ChannelConfig struct {
	Index   int
	Primary bool
	Name    string
	Key     []byte
}

// ChannelSet is the node's whole channel list.
type ChannelSet struct {
	Slots []ChannelSlot
	// Comparable is false when some identity is unknown, so tokens must not be
	// compared with the ones of another list.
	Comparable bool
}

// ChatKeyMove hands the history of one chat key over to another.
type ChatKeyMove struct {
	From string
	To   string
	// Title names the channel whose history moves.
	Title string
}

// ChannelPlan describes how chats follow a new channel list.
type ChannelPlan struct {
	// Moves happen all at once: a key may be the source of one move and the target
	// of another. A target that already exists is merged with what arrives.
	Moves []ChatKeyMove
	// Chats are the current channels, each of which needs a chat.
	Chats []ChannelSlot
	// Rename makes existing channel chats take the titles of Chats.
	Rename bool
	// Known is the list to compare the next one with.
	Known []ChannelSlot
}

// EffectiveChannelKey is the key the firmware encrypts a channel with, or nil for
// no encryption. See Channels::getKey in the firmware.
func EffectiveChannelKey(key []byte, primary bool, primaryKey []byte) []byte {
	// A secondary channel without its own key borrows the one of the primary.
	if len(key) == 0 && !primary {
		key = primaryKey
	}
	switch n := len(key); {
	case n == 0:
		return nil
	case n == 1:
		if key[0] == 0 {
			return nil
		}
		// A single byte picks a variation of the public default key.
		out := bytes.Clone(defaultChannelKey)
		out[len(out)-1] += key[0] - 1

		return out
	case n < 16:
		return padChannelKey(key, 16)
	case n > 16 && n < 32:
		return padChannelKey(key, 32)
	default:
		return bytes.Clone(key)
	}
}

// defaultChannelKey is defaultpsk of the firmware.
var defaultChannelKey = []byte{
	0xd4, 0xf1, 0xbb, 0x3a, 0x20, 0x29, 0x07, 0x59,
	0xf0, 0xbc, 0xff, 0xab, 0xcf, 0x4e, 0x69, 0x01,
}

func padChannelKey(key []byte, size int) []byte {
	out := make([]byte, size)
	copy(out, key)

	return out
}

// ChannelToken identifies a channel by its effective name and key without
// keeping the key itself.
func ChannelToken(name string, key []byte) string {
	return hashToken([]byte(name), key)
}

// legacyChannelToken names the history of a slot recorded before channels had
// identities. It never equals a ChannelToken, so no channel takes it back.
func legacyChannelToken(index int, title string) string {
	return hashToken([]byte("legacy"), []byte(strconv.Itoa(index)), []byte(title))
}

func hashToken(parts ...[]byte) string {
	var data []byte
	for _, part := range parts {
		data = binary.AppendUvarint(data, uint64(len(part)))
		data = append(data, part...)
	}
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:16])
}

// NewChannelSet derives the identities of the node's channels. presetTitle is the
// name the modem preset gives to unnamed channels, empty for an unknown preset.
func NewChannelSet(channels []ChannelConfig, presetTitle string) ChannelSet {
	var primaryKey []byte
	for _, channel := range channels {
		if channel.Primary {
			primaryKey = channel.Key
		}
	}

	set := ChannelSet{Comparable: true}
	for _, channel := range channels {
		name := strings.TrimSpace(channel.Name)
		if name == "" {
			name = presetTitle
		}
		title := name
		if name == "" {
			set.Comparable = false
			title = fmt.Sprintf("Channel %d", channel.Index)
		}
		set.Slots = append(set.Slots, ChannelSlot{
			Index: channel.Index,
			Title: title,
			Token: ChannelToken(name, EffectiveChannelKey(channel.Key, channel.Primary, primaryKey)),
		})
	}
	slices.SortFunc(set.Slots, compareChannelSlots)

	return set
}

func compareChannelSlots(a, b ChannelSlot) int {
	return cmp.Compare(a.Index, b.Index)
}

// PlanChannelMoves decides where the history of every channel chat goes when the
// node's channel list changes from known to current. chats are the existing ones.
// An empty known list means that no list has been recorded yet.
func PlanChannelMoves(known []ChannelSlot, current ChannelSet, chats []Chat) ChannelPlan {
	slots := slices.Clone(current.Slots)
	slices.SortFunc(slots, compareChannelSlots)
	if !current.Comparable {
		return ChannelPlan{Chats: slots, Known: slices.Clone(known)}
	}
	plan := ChannelPlan{Chats: slots, Rename: true, Known: slices.Clone(slots)}

	// lowest holds the first slot of every identity, claimed the slots that
	// already have their history.
	lowest := make(map[string]int, len(slots))
	used := make(map[int]ChannelSlot, len(slots))
	for _, slot := range slots {
		if _, ok := lowest[slot.Token]; !ok {
			lowest[slot.Token] = slot.Index
		}
		used[slot.Index] = slot
	}
	last := slices.Clone(known)
	slices.SortFunc(last, compareChannelSlots)
	claimed := make(map[int]bool, len(slots))
	listed := make(map[int]bool, len(last))
	for _, old := range last {
		listed[old.Index] = true
		if used[old.Index].Token == old.Token {
			claimed[old.Index] = true
		}
	}

	for _, old := range last {
		if used[old.Index].Token == old.Token {
			continue
		}
		move := ChatKeyMove{From: ChatKeyForChannel(old.Index), Title: old.Title}
		free := slices.IndexFunc(slots, func(slot ChannelSlot) bool {
			return slot.Token == old.Token && !claimed[slot.Index]
		})
		if free >= 0 {
			claimed[slots[free].Index] = true
			move.To = ChatKeyForChannel(slots[free].Index)
		} else if index, ok := lowest[old.Token]; ok {
			move.To = ChatKeyForChannel(index)
		} else {
			move.To = ChatKeyForRetired(old.Token)
		}
		plan.Moves = append(plan.Moves, move)
	}

	titles := make(map[string]string, len(chats))
	for _, chat := range chats {
		titles[chat.Key] = chat.Title
	}
	for _, slot := range slots {
		from := ChatKeyForRetired(slot.Token)
		if _, ok := titles[from]; ok && lowest[slot.Token] == slot.Index {
			plan.Moves = append(plan.Moves, ChatKeyMove{From: from, To: ChatKeyForChannel(slot.Index), Title: slot.Title})
		}
	}

	// A chat of a slot that the last list does not know would be inherited by
	// whatever channel is there now or is put there later.
	for _, key := range slices.Sorted(maps.Keys(titles)) {
		index, ok := channelIndexFromKey(key)
		if !ok || listed[index] {
			continue
		}
		title := titles[key]
		// The slot's channel keeps a chat that can be its own: one made by an early
		// message, which has no title yet, or one with its title. Before the first
		// recorded list there is nothing to tell them apart by.
		slot, taken := used[index]
		if taken && (len(known) == 0 || title == "" || title == key || title == slot.Title) {
			continue
		}
		if title == "" {
			title = key
		}
		plan.Moves = append(plan.Moves, ChatKeyMove{From: key, To: ChatKeyForRetired(legacyChannelToken(index, title)), Title: title})
	}

	return plan
}
