package ui

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"fyne.io/fyne/v2"
)

func TestChatTimelineDayLabel(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 1, 0, 0, time.Local)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{now, "Today"},
		{time.Date(2026, 12, 26, 23, 59, 0, 0, time.Local), "Today"},
		{time.Date(2026, 12, 25, 23, 59, 0, 0, time.Local), "Yesterday"},
		{time.Date(2026, 12, 25, 0, 0, 0, 0, time.Local), "Yesterday"},
		{time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local), "24 December 2026"},
		{time.Date(2027, 1, 2, 12, 0, 0, 0, time.Local), "2 January 2027"},
	} {
		if got := chatTimelineDayLabel(tc.at, now); got != tc.want {
			t.Errorf("%v: expected %q, got %q", tc.at, tc.want, got)
		}
	}
}

func TestChatTimelineDayStarts(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.Local) }
	var messages []chatMessageData
	// Out of order and without a time.
	for _, at := range []time.Time{day(24), day(24), day(25), day(24), {}, day(24), day(26)} {
		var data chatMessageData
		data.Message.At = at
		messages = append(messages, data)
	}
	want := []bool{true, false, true, true, false, false, true}
	if got := chatTimelineDayStarts(messages); !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

// chatTimelineDated gives the messages times, perDay to a day of December.
func chatTimelineDated(messages []chatMessageData, perDay int) []chatMessageData {
	for i := range messages {
		n, _ := strconv.Atoi(string(messages[i].Key))
		messages[i].Message.At = time.Date(2026, 12, 1+n/perDay, 12, 0, 0, 0, time.Local)
	}

	return messages
}

// separators are the labels in view.
func (r *chatTimelineRig) separators() []string {
	var out []string
	for _, object := range r.timeline.body.Objects {
		if text, ok := object.(*themedText); ok {
			out = append(out, text.Text)
		}
	}

	return out
}

func TestChatTimelineSeparatesDays(t *testing.T) {
	r := newChatTimelineRig(t)
	now := time.Date(2026, 12, 3, 23, 0, 0, 0, time.Local)
	r.window.Resize(fyne.NewSize(600, 800))
	r.timeline.now = func() time.Time { return now }
	messages := chatTimelineDated(chatTimelineTestMessages(0, 9), 3)
	for i := range messages {
		messages[i].Message.Body = "short"
	}
	r.timeline.Open(messages)
	if got, want := r.separators(), []string{"1 December 2026", "Yesterday", "Today"}; !slices.Equal(got, want) {
		t.Fatalf("expected %q, got %q", want, got)
	}
	chatTimelineAssertLaidOut(t, r.timeline)

	// The next update after midnight moves the labels on.
	now = now.Add(2 * time.Hour)
	r.timeline.Update(slices.Clone(messages))
	if got, want := r.separators(), []string{"1 December 2026", "2 December 2026", "Yesterday"}; !slices.Equal(got, want) {
		t.Fatalf("expected %q, got %q", want, got)
	}

	// The first message of a new day brings its separator.
	r.timeline.Update(append(messages, chatTimelineDated(chatTimelineTestMessages(9, 1), 3)...))
	if got := r.separators(); len(got) != 4 || got[3] != "Today" || !r.timeline.AtEnd() {
		t.Fatalf("expected a new day, got %q", got)
	}
}

func TestChatTimelineKeepsItsPlaceAroundSeparators(t *testing.T) {
	r := newChatTimelineRig(t)
	// 133 is the first of a day.
	messages := chatTimelineDated(chatTimelineTestMessages(100, 200), 7)
	r.timeline.Open(messages)
	r.timeline.ShowOriginal("133")
	i := r.timeline.index("133")
	if r.timeline.lead(i) == 0 {
		t.Fatalf("expected a day to start at 133")
	}
	// Onto the separator: the view starts above its message.
	r.wheel(r.timeline.scroll.Offset.Y - (r.timeline.tops[i] - 10))
	at := func() float32 { return r.timeline.tops[r.timeline.index("133")] - r.timeline.scroll.Offset.Y }
	if got := at(); got != 10 {
		t.Fatalf("expected the message 10 below the top, got %v", got)
	}
	check := func(change string) {
		t.Helper()
		chatTimelineAssertLaidOut(t, r.timeline)
		if got := at(); got != 10 {
			t.Fatalf("after %s: expected the message to stay, got %v", change, got)
		}
	}
	r.timeline.Update(append(chatTimelineDated(chatTimelineTestMessages(50, 50), 7), messages...))
	check("older days")
	r.timeline.Update(messages[33:])
	check("losing all before it")
	// Its separator goes with a message of the same day before it.
	joined := slices.Clone(messages)
	joined[32].Message.At = joined[33].Message.At
	r.timeline.Update(joined)
	check("losing the separator")
	r.window.Resize(fyne.NewSize(600, 450))
	check("a lower window")

	r.timeline.Update(messages)
	r.window.Canvas().Focus(r.timeline)
	r.key(fyne.KeyHome)
	if r.timeline.scroll.Offset.Y != 0 || len(r.separators()) == 0 {
		t.Fatalf("expected the first separator at the top")
	}
}
