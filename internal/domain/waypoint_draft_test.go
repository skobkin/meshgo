package domain

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestWaypointDraftValidate(t *testing.T) {
	now := time.Unix(int64(waypointNow), 0)
	for name, tc := range map[string]struct {
		change func(*WaypointDraft)
		want   error
	}{
		"empty":                   {change: func(*WaypointDraft) {}},
		"full name":               {change: func(d *WaypointDraft) { d.Name = strings.Repeat("a", 29) }},
		"long name":               {change: func(d *WaypointDraft) { d.Name = strings.Repeat("a", 30) }, want: ErrWaypointNameTooLong},
		"bytes, not characters":   {change: func(d *WaypointDraft) { d.Name = strings.Repeat("я", 15) }, want: ErrWaypointNameTooLong},
		"full description":        {change: func(d *WaypointDraft) { d.Description = strings.Repeat("a", 99) }},
		"long description":        {change: func(d *WaypointDraft) { d.Description = strings.Repeat("a", 100) }, want: ErrWaypointDescriptionTooLong},
		"bad text":                {change: func(d *WaypointDraft) { d.Name = "\xff" }, want: ErrWaypointText},
		"edge of the map":         {change: func(d *WaypointDraft) { d.Latitude, d.Longitude = -90, 180 }},
		"latitude":                {change: func(d *WaypointDraft) { d.Latitude = 90.1 }, want: ErrWaypointCoordinates},
		"longitude":               {change: func(d *WaypointDraft) { d.Longitude = -180.1 }, want: ErrWaypointCoordinates},
		"not a number":            {change: func(d *WaypointDraft) { d.Latitude = math.NaN() }, want: ErrWaypointCoordinates},
		"later":                   {change: func(d *WaypointDraft) { d.Expire = now.Add(time.Hour) }},
		"past":                    {change: func(d *WaypointDraft) { d.Expire = now }, want: ErrWaypointExpiry},
		"too late":                {change: func(d *WaypointDraft) { d.Expire = time.Unix(math.MaxInt32, 0) }, want: ErrWaypointExpiry},
		"icon":                    {change: func(d *WaypointDraft) { d.Icon = 0x26fa }},
		"icon which is no symbol": {change: func(d *WaypointDraft) { d.Icon = 0xd800 }, want: ErrWaypointIcon},
	} {
		t.Run(name, func(t *testing.T) {
			draft := WaypointDraft{}
			tc.change(&draft)
			if err := draft.Validate(now); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestWaypointChatLine(t *testing.T) {
	meta := WithWaypointID(`{"from":"!00000002","packet_id":4294967295}`, 4294967295)
	if id, ok := WaypointIDFromMeta(meta); !ok || id != 4294967295 {
		t.Fatalf("got %d %v from %s", id, ok, meta)
	}
	if !strings.Contains(meta, `"packet_id":4294967295`) || !strings.Contains(meta, `"from":"!00000002"`) {
		t.Fatalf("lost metadata: %s", meta)
	}
	for _, text := range []string{"", `{"from":"!00000002"}`, `{"from":"waypoint_id"}`} {
		if _, ok := WaypointIDFromMeta(text); ok {
			t.Fatalf("expected no waypoint in %q", text)
		}
	}
	got := WaypointChatBody(Waypoint{Name: "Camp", Description: "Tents", Icon: 0x26fa})
	if got != "⛺ Camp\nTents" {
		t.Fatalf("unexpected body %q", got)
	}
	for _, name := range []string{"", "  ", "\u200b\u202e"} {
		if got := WaypointChatBody(Waypoint{Icon: 7, Name: name}); got != "📍 Waypoint" {
			t.Fatalf("unexpected body %q of the name %q", got, name)
		}
	}
}

func TestHasVisibleText(t *testing.T) {
	for text, want := range map[string]bool{
		"":                     false,
		" \t\u00a0":            false,
		"\u200b\u202e":         false,
		"\u3164":               false, // Hangul filler
		"\u2800":               false, // empty Braille pattern
		"\ufe0f":               false, // variation selector
		"\u034f":               false, // combining grapheme joiner
		"\u0301":               false, // a mark with nothing under it
		"\U000e0041":           false, // tag character
		"Camp":                 true,
		"7":                    true,
		"e\u0301":              true,
		"\u0915\u093f":         true, // a letter with a vowel sign
		"\u26fa\ufe0f":         true, // an emoji with its selector
		"\U0001f1e9\U0001f1ea": true, // a flag
		"1\ufe0f\u20e3":        true, // a keycap
		"\u3164 a":             true,
	} {
		if got := HasVisibleText(text); got != want {
			t.Errorf("%+q: %v", text, got)
		}
	}
}

func TestChatStoreOwnWaypointLine(t *testing.T) {
	s := NewChatStore()
	at := time.Unix(int64(waypointNow), 0)
	for i, m := range []ChatMessage{
		{ChatKey: "channel:0", DeviceMessageID: "1", Direction: MessageDirectionOut, MetaJSON: WithWaypointID("", 7)},
		{ChatKey: "channel:1", DeviceMessageID: "2", Direction: MessageDirectionOut, MetaJSON: WithWaypointID("", 7)},
		{ChatKey: "channel:1", DeviceMessageID: "3", Direction: MessageDirectionIn, MetaJSON: WithWaypointID("", 7)},
		{ChatKey: "channel:1", DeviceMessageID: "4", Direction: MessageDirectionOut, MetaJSON: WithWaypointID("", 8)},
	} {
		m.At = at.Add(time.Duration(i) * time.Second)
		s.AppendMessage(m)
	}

	if got, ok := s.OwnWaypointLine(7); !ok || got.DeviceMessageID != "2" || got.ChatKey != "channel:1" {
		t.Fatalf("unexpected line: %+v %v", got, ok)
	}
	if _, ok := s.OwnWaypointLine(9); ok {
		t.Fatal("expected no line")
	}
}
