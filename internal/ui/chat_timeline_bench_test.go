package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

// BenchmarkChatTimeline works on a long session with a separator every 40
// messages. rows/op are the measured ones.
func BenchmarkChatTimeline(b *testing.B) {
	if raceDetectorEnabled {
		b.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(b)
	refreshFyneCacheClock()
	messages := fakeTimelineMessages(0, 5000)
	for i := range messages {
		messages[i].Message.At = time.Date(2026, 1, 1+i/40, 12, 0, 0, 0, time.Local)
	}
	measured := 0
	timeline := newChatTimeline(chatRowKind{
		New: func() chatRowView {
			row := &fakeChatRow{}
			row.ExtendBaseWidget(row)

			return row
		},
		Height: func(data chatMessageData, width float32) float32 {
			measured++

			return 24 + 20*float32(len(wrapChatText(data.Message.Body, width*0.8, 14, fyne.TextStyle{})))
		},
	}, chatTimelineEvents{}, nil)
	window := fynetest.NewTempWindow(b, timeline)
	window.SetPadded(false)
	window.Resize(fyne.NewSize(600, 500))

	run := func(name string, step func(n int)) {
		b.Run(name, func(b *testing.B) {
			measured = 0
			n := 0
			for b.Loop() {
				step(n)
				n++
			}
			b.ReportMetric(float64(measured)/float64(n), "rows/op")
		})
	}
	run("open", func(int) { timeline.Open(messages) })
	run("resize", func(n int) { window.Resize(fyne.NewSize(600-float32(n%2)*100, 500)) })
	run("wheel", func(n int) {
		dy := float32(40)
		if n/100%2 == 1 {
			dy = -40
		}
		fynetest.Scroll(window.Canvas(), fyne.NewPos(100, 100), 0, dy)
	})
	run("update", func(int) { timeline.Update(messages) })
}
