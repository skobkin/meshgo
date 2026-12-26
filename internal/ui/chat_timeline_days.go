package ui

import (
	"time"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// chatTimelineDayStarts marks the messages of another local day than the one
// before. A message without a time stays with the day of the one before.
func chatTimelineDayStarts(messages []chatMessageData) []bool {
	starts := make([]bool, len(messages))
	previous := 0
	for i, m := range messages {
		if m.Message.At.IsZero() {
			continue
		}
		year, month, day := m.Message.At.Local().Date()
		if date := year*10000 + int(month)*100 + day; date != previous {
			starts[i], previous = true, date
		}
	}

	return starts
}

func chatTimelineDayLabel(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	same := func(other time.Time) bool {
		y1, m1, d1 := at.Date()
		y2, m2, d2 := other.Date()

		return y1 == y2 && m1 == m2 && d1 == d2
	}
	switch {
	case same(now):
		return "Today"
	// AddDate, because a day is not always 24 hours long.
	case same(now.AddDate(0, 0, -1)):
		return "Yesterday"
	default:
		return at.Format("2 January 2006")
	}
}

// day puts a separator above message i. The label is made each time, so that
// "Today" moves on after midnight.
func (t *chatTimeline) day(i int, width float32) fyne.CanvasObject {
	if t.usedDays == len(t.days) {
		text := newThemedText("", widgets.WindowColorMuted)
		text.SizeOffset = -2
		text.Alignment = fyne.TextAlignCenter
		t.days = append(t.days, text)
	}
	text := t.days[t.usedDays]
	t.usedDays++
	text.Move(fyne.NewPos(0, t.tops[i]-t.lead(i)))
	text.Resize(fyne.NewSize(width, t.dayHeight()))
	t.dayTimes = append(t.dayTimes[:t.usedDays-1], t.messages[i].Message.At)
	text.SetText(chatTimelineDayLabel(t.messages[i].Message.At, t.now()))

	return text
}

// relabelDays moves "Today" on without waiting for an update.
func (t *chatTimeline) relabelDays() {
	now := t.now()
	for i, at := range t.dayTimes[:t.usedDays] {
		t.days[i].SetText(chatTimelineDayLabel(at, now))
	}
}
