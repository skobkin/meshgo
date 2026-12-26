package ui

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
)

// chatTimelineAssertLaidOut checks that rows and separators follow each other
// without overlap or gap, cover the view and that the offset is in range.
func chatTimelineAssertLaidOut(t testing.TB, timeline *chatTimeline) {
	t.Helper()
	offset, size := timeline.scroll.Offset.Y, timeline.Size()
	last := max(timeline.total()-size.Height, 0)
	if offset < 0 || offset > last+0.01 {
		t.Fatalf("offset %v outside 0..%v", offset, last)
	}
	if timeline.atEnd && offset < last-0.01 {
		t.Fatalf("at the end, but at %v of %v", offset, last)
	}
	objects := timeline.body.Objects
	if len(timeline.messages) == 0 {
		if len(objects) != 0 {
			t.Fatalf("expected nothing for no messages")
		}

		return
	}
	if len(objects) == 0 {
		t.Fatalf("no rows")
	}
	for i := 1; i < len(objects); i++ {
		want := objects[i-1].Position().Y + objects[i-1].Size().Height + chatRowGap
		if d := objects[i].Position().Y - want; d > 0.05 || d < -0.05 {
			t.Fatalf("item %d is off by %v from the one before", i, d)
		}
	}
	top, end := objects[0], objects[len(objects)-1]
	if top.Position().Y > offset+chatRowGap+0.01 {
		t.Fatalf("hole above: %v below %v", top.Position().Y, offset)
	}
	bottom := end.Position().Y + end.Size().Height
	if bottom+chatRowGap+0.01 < min(offset+size.Height, timeline.total()) {
		t.Fatalf("hole below: %v above %v", bottom, offset+size.Height)
	}
}

type chatTimelinePlaced struct {
	key chatRowKey
	y   float32
}

// chatTimelinePlaces are the messages which start in view, with where.
func chatTimelinePlaces(timeline *chatTimeline) []chatTimelinePlaced {
	var out []chatTimelinePlaced
	for i, m := range timeline.messages {
		y := timeline.tops[i] - timeline.scroll.Offset.Y
		// Fractions of a unit above the edge count as in view.
		if y >= -chatEndSlack && y < timeline.Size().Height {
			out = append(out, chatTimelinePlaced{m.Key, y})
		}
	}

	return out
}

func TestChatTimelineRandomOperations(t *testing.T) {
	for seed := range uint64(40) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			// The same sequences every run.
			chatTimelineRunRandom(t, rand.New(rand.NewPCG(seed, 7))) //nolint:gosec // Not for secrets.
		})
	}
}

func chatTimelineRunRandom(t *testing.T, random *rand.Rand) {
	r := newChatTimelineRig(t)
	timeline := r.timeline
	next := 0
	message := func(day int) chatMessageData {
		data := chatTimelineTestMessages(next, 1)[0]
		next++
		words := random.IntN(20)
		if random.IntN(15) == 0 {
			words = 200 + random.IntN(300)
		}
		data.Message.Body = strings.Repeat("some words here ", words) + "x"
		data.Message.At = time.Date(2026, 12, 1+day, 12, 0, 0, 0, time.Local)

		return data
	}
	day := 0
	fresh := func() []chatMessageData {
		var out []chatMessageData
		for range random.IntN(60) {
			if random.IntN(6) == 0 {
				day = max(day+random.IntN(3)-1, 0)
			}
			out = append(out, message(day))
		}

		return out
	}
	messages := fresh()
	timeline.Open(messages)
	r.window.Canvas().Focus(timeline)

	keys := []fyne.KeyName{fyne.KeyUp, fyne.KeyDown, fyne.KeyPageUp, fyne.KeyPageDown, fyne.KeyHome, fyne.KeyEnd, fyne.KeyReturn}
	var done []string
	for step := range 150 {
		places := chatTimelinePlaces(timeline)
		wasAtEnd := timeline.atEnd
		kept := false
		name := ""
		switch random.IntN(10) {
		case 0:
			name, kept = "append", true
			for range 1 + random.IntN(5) {
				if random.IntN(5) == 0 {
					day++
				}
				messages = append(slices.Clone(messages), message(day))
			}
			timeline.Update(messages)
		case 1:
			name, kept = "remove", true
			if len(messages) > 0 {
				from := random.IntN(len(messages))
				to := min(from+1+random.IntN(8), len(messages))
				messages = append(slices.Clone(messages[:from]), messages[to:]...)
			}
			timeline.Update(messages)
		case 2:
			name, kept = "change", true
			messages = slices.Clone(messages)
			for i := range messages {
				if random.IntN(8) == 0 {
					messages[i].Message.Body = strings.Repeat("grown ", random.IntN(60))
				}
			}
			messages = append([]chatMessageData{message(0)}, messages...)
			timeline.Update(messages)
		case 3:
			name, kept = "height", true
			r.window.Resize(fyne.NewSize(timeline.Size().Width, 150+float32(random.IntN(600))))
		case 4:
			name = "width"
			r.window.Resize(fyne.NewSize(450+float32(random.IntN(400)), timeline.Size().Height))
		case 5:
			name = "wheel"
			amount := []float32{0.4, 17, 90, 700, 20000}[random.IntN(5)]
			if random.IntN(2) == 0 {
				amount = -amount
			}
			r.wheel(amount)
		case 6:
			name = "key"
			chatTimelinePressKey(timeline, keys[random.IntN(len(keys))])
		case 7:
			name = "original"
			if len(messages) > 0 {
				timeline.ShowOriginal(messages[random.IntN(len(messages))].Key)
			}
		case 8:
			name = "button"
			if timeline.jumpBack.Visible() && random.IntN(2) == 0 {
				r.tapButton(t, timeline.jumpBack)
			} else if timeline.jumpLatest.Visible() {
				r.tapButton(t, timeline.jumpLatest)
			}
		case 9:
			name = "pointer"
			r.move(fyne.NewPos(float32(random.IntN(400)), float32(random.IntN(int(timeline.Size().Height)))))
			if random.IntN(20) == 0 {
				name, messages = "open", fresh()
				timeline.Open(messages)
			}
		}
		done = append(done, name)
		func() {
			defer func() {
				if t.Failed() {
					t.Logf("step %d after %v", step, done[max(len(done)-8, 0):])
				}
			}()
			chatTimelineAssertLaidOut(t, timeline)
			if got := r.actionRows(); len(got) > 1 {
				t.Fatalf("two rows show actions: %v", got)
			}
			if len(timeline.messages) > 0 && timeline.atEnd == timeline.jumpLatest.Visible() {
				t.Fatalf("the jump button does not match the end")
			}
			if !kept || wasAtEnd || timeline.atEnd {
				return
			}
			// At the very top there may be less room above than before.
			if timeline.scroll.Offset.Y == 0 {
				return
			}
			// The first message which started in view and is left stays.
			for _, was := range places {
				i := timeline.index(was.key)
				if i < 0 {
					continue
				}
				if got := timeline.tops[i] - timeline.scroll.Offset.Y; got < was.y-0.05 || got > was.y+0.05 {
					t.Fatalf("%s moved from %v to %v", was.key, was.y, got)
				}

				return
			}
		}()
	}
}
