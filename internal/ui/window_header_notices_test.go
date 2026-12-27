package ui

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type fakeNoticeLog struct {
	mu      sync.Mutex
	notices []meshapp.FirmwareNotice // the newest first
	read    []uint64
	cleared []uint64
	// madeAt has the Seq which made an entry, by the Seq of its latest repeat.
	madeAt map[uint64]uint64
	// found is signalled when a reader has got notices.
	found chan struct{}
}

func (l *fakeNoticeLog) Notices() []meshapp.FirmwareNotice {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.notices) > 0 {
		select {
		case l.found <- struct{}{}:
		default:
		}
	}

	return slices.Clone(l.notices)
}

func (l *fakeNoticeLog) add(notice meshapp.FirmwareNotice) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.notices = append([]meshapp.FirmwareNotice{notice}, l.notices...)
}

// repeat gives the entry with the given Seq a new one.
func (l *fakeNoticeLog) repeat(seq, next uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	i := slices.IndexFunc(l.notices, func(n meshapp.FirmwareNotice) bool { return n.Seq == seq })
	notice := l.notices[i]
	notice.Seq, notice.Count, notice.Unread = next, notice.Count+1, true
	l.notices = append([]meshapp.FirmwareNotice{notice}, slices.Delete(l.notices, i, i+1)...)
	l.madeAt = map[uint64]uint64{next: seq}
}

func (l *fakeNoticeLog) ReleaseAlerts() {}

func (l *fakeNoticeLog) MarkRead(upTo uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.read = append(l.read, upTo)
	for i := range l.notices {
		if l.notices[i].Seq <= upTo {
			l.notices[i].Unread = false
		}
	}
}

func (l *fakeNoticeLog) Clear(upTo uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.cleared = append(l.cleared, upTo)
	l.notices = slices.DeleteFunc(l.notices, func(n meshapp.FirmwareNotice) bool {
		made, repeated := l.madeAt[n.Seq]
		if !repeated {
			made = n.Seq
		}

		return made <= upTo
	})
}

func testNotices() *fakeNoticeLog {
	at := time.Date(2026, 12, 27, 10, 30, 0, 0, time.Local)

	return &fakeNoticeLog{notices: []meshapp.FirmwareNotice{
		{Seq: 7, Text: "Duty cycle limit exceeded. You can send again in 4 mins", Time: at, Count: 12, Unread: true},
		{Seq: 3, Text: "TraceRoute can only be sent once every 30 seconds", Time: at.Add(-time.Hour), Count: 1},
	}}
}

// newNoticeHeaderWindow is newHeaderWindow with a notice log.
func newNoticeHeaderWindow(t *testing.T, log FirmwareNoticeLog) (*windowHeader, *widget.Entry, fyne.Window) {
	t.Helper()
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1})

	entry := widget.NewEntry()
	window := fynetest.NewTempWindow(t, entry)
	window.SetPadded(false)
	actions := (&headerCalls{}).actions()
	actions.Notices = log
	layer := container.NewWithoutLayout()
	header := newWindowHeader(window, widgets.NewHoverTooltipManager(layer), actions)
	window.SetContent(container.NewStack(container.NewVBox(header, entry), layer))
	window.Resize(fyne.NewSize(998, 500))
	t.Cleanup(header.stop)
	t.Cleanup(func() { header.tooltips.Hide(nil) })

	return header, entry, window
}

func withNotices(state windowHeaderState, notices, unread int) windowHeaderState {
	state.notices, state.unread = notices, unread

	return state
}

func TestDescribeWindowHeaderNotices(t *testing.T) {
	for _, tt := range []struct {
		notices, unread int
		count, text     string
	}{
		{notices: 1, unread: 1, count: "1", text: "1 notice from the node, 1 unread"},
		{notices: 2, count: "", text: "2 notices from the node"},
		{notices: 9, unread: 9, count: "9", text: "9 notices from the node, 9 unread"},
		{notices: 20, unread: 12, count: "9+", text: "20 notices from the node, 9+ unread"},
	} {
		// The notices are kept also while there is no connection.
		state := describeWindowHeader(windowHeaderInput{
			Conn:    headerConn(busmsg.ConnectionStateDisconnected, "x"),
			Notices: tt.notices, Unread: tt.unread,
		})
		if state.unreadText() != tt.count || state.noticesText() != tt.text {
			t.Errorf("%d, %d: got %q and %q", tt.notices, tt.unread, state.unreadText(), state.noticesText())
		}
	}
}

func TestWindowHeaderBell(t *testing.T) {
	header, _, _ := newNoticeHeaderWindow(t, testNotices())
	header.Resize(fyne.NewSize(998, headerHeight))

	header.SetState(headerReadyState("Demo Node"))
	if header.bell.Visible() || header.bellArea.Visible() || header.unreadText.Visible() {
		t.Fatalf("expected no bell without notices")
	}
	header.SetState(withNotices(headerReadyState("Demo Node"), 2, 12))
	if !header.bell.Visible() || !header.bellArea.Visible() || header.unreadText.Text != "9+" {
		t.Fatalf("expected a counted bell, got %q", header.unreadText.Text)
	}
	unread := header.bell.Resource.Name()
	if label := header.bellArea.AccessibilityLabel(); !strings.HasPrefix(label, "Node notices: 2 notices") {
		t.Fatalf("unexpected label %q", label)
	}
	header.SetState(withNotices(headerReadyState("Demo Node"), 2, 0))
	if !header.bell.Visible() || header.unreadText.Visible() || header.bell.Resource.Name() == unread {
		t.Fatalf("expected a muted bell without a count")
	}
}

// Every click area ends before the next one, and what is drawn is inside its own.
func TestWindowHeaderAreasWithBellDoNotOverlap(t *testing.T) {
	header, _, _ := newNoticeHeaderWindow(t, testNotices())
	for _, state := range allHeaderStates() {
		for _, unread := range []int{0, 1, 12} {
			header.SetState(withNotices(state, 12, unread))
			for width := headerMinWidth; width <= 1200; width += 7 {
				header.Resize(fyne.NewSize(width, headerHeight))
				if !header.bellArea.Visible() || !header.bell.Visible() {
					t.Fatalf("width %v, %q: the bell is gone", width, state.text)
				}
				end := float32(0)
				for _, area := range []*headerArea{
					header.statusArea, header.cloudArea, header.bellArea, header.nodeArea, header.retryArea,
				} {
					if !area.Visible() {
						continue
					}
					x := area.Position().X
					if x < end || x+area.Size().Width > width {
						t.Fatalf("width %v, %q: an area from %v overlaps the one ending at %v", width, state.text, x, end)
					}
					end = x + area.Size().Width
				}
				right := header.bell.Position().X + header.bell.Size().Width
				if header.unreadText.Visible() {
					right = header.unreadText.Position().X + header.unreadText.Size().Width
				}
				if header.bell.Position().X < header.bellArea.Position().X ||
					right > header.bellArea.Position().X+header.bellArea.Size().Width {
					t.Fatalf("width %v, %q: the bell is outside of its area", width, state.text)
				}
			}
		}
	}
}

func TestWindowHeaderBellFocus(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, entry, window := newNoticeHeaderWindow(t, testNotices())
	canvas := window.Canvas()
	header.SetState(withNotices(headerReadyState("Demo Node"), 2, 1))

	for i, want := range []fyne.Focusable{header.statusArea, header.bellArea, header.nodeArea, entry} {
		canvas.FocusNext()
		if canvas.Focused() != want {
			t.Fatalf("step %d: unexpected focus %T", i, canvas.Focused())
		}
	}
	canvas.Focus(header.bellArea)
	header.SetState(headerReadyState("Demo Node"))
	if canvas.Focused() != header.statusArea {
		t.Fatalf("expected the focus rescued, got %T", canvas.Focused())
	}
}

func TestWindowHeaderBellTooltip(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window := newNoticeHeaderWindow(t, testNotices())
	header.SetState(withNotices(headerReadyState("Demo Node"), 2, 1))

	header.bellArea.MouseIn(&desktop.MouseEvent{})
	if got := headerTooltip(window); got != "2 notices from the node, 1 unread" {
		t.Fatalf("unexpected tooltip %q", got)
	}
	header.SetState(withNotices(headerReadyState("Demo Node"), 3, 2))
	if got := headerTooltip(window); got != "3 notices from the node, 2 unread" {
		t.Fatalf("expected the tooltip to follow, got %q", got)
	}
	header.SetState(headerReadyState("Demo Node"))
	if got := headerTooltip(window); got != "" {
		t.Fatalf("expected no tooltip without a bell, got %q", got)
	}
}

func TestWindowHeaderNoticesDialog(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	log := testNotices()
	header, _, window := newNoticeHeaderWindow(t, log)
	header.SetState(withNotices(headerReadyState("Demo Node"), 2, 1))
	canvas := window.Canvas()
	overlays := canvas.Overlays()

	canvas.Focus(header.bellArea)
	pressHeaderKey(canvas, fyne.KeyReturn)
	top := overlays.Top()
	if top == nil {
		t.Fatalf("expected the notices")
	}
	var texts []string
	for _, object := range fynetest.LaidOutObjects(top) {
		switch object := object.(type) {
		case *widget.Label:
			texts = append(texts, object.Text)
		case *themedText:
			texts = append(texts, object.Text)
		}
	}
	want := []string{
		headerNoticesTitle,
		"27 Dec 2026 · 10:30 · ×12", "Duty cycle limit exceeded. You can send again in 4 mins",
		"27 Dec 2026 · 09:30", "TraceRoute can only be sent once every 30 seconds",
	}
	for _, text := range want {
		if !slices.Contains(texts, text) {
			t.Fatalf("expected %q among %q", text, texts)
		}
	}
	if slices.Index(texts, want[2]) > slices.Index(texts, want[4]) {
		t.Fatalf("expected the newest first, got %q", texts)
	}
	if !slices.Equal(log.read, []uint64{7}) {
		t.Fatalf("expected the shown ones read, got %v", log.read)
	}

	// What is new while the dialog is open survives Clear, a repeat of a shown
	// one doesn't.
	log.repeat(7, 8)
	log.add(meshapp.FirmwareNotice{Seq: 9, Text: "new", Unread: true})
	canvas.FocusNext()
	pressHeaderKey(canvas, fyne.KeySpace)
	if overlays.Top() != nil || overviewEscapes[canvas] != nil {
		t.Fatalf("expected Clear to close the dialog")
	}
	if left := log.Notices(); !slices.Equal(log.cleared, []uint64{7}) || len(left) != 1 || left[0].Seq != 9 {
		t.Fatalf("cleared %v, left %v", log.cleared, left)
	}
	if canvas.Focused() != header.bellArea {
		t.Fatalf("expected the focus on the bell, got %T", canvas.Focused())
	}

	// Close and Escape keep the notices.
	for range 2 {
		fynetest.Tap(header.bellArea)
		pressHeaderKey(canvas, fyne.KeyEscape)
		if overlays.Top() != nil {
			canvas.OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
		}
		if overlays.Top() != nil {
			t.Fatalf("expected Escape to close the dialog")
		}
	}
	if len(log.cleared) != 1 {
		t.Fatalf("expected nothing more cleared, got %v", log.cleared)
	}
}

func TestPresentationListenersShowNotices(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)

	log := &fakeNoticeLog{found: make(chan struct{}, 1)}
	dep := RuntimeDependencies{Data: DataDependencies{Bus: messageBus, FirmwareNotices: log}}
	window := app.NewWindow("")
	header := newWindowHeader(window, widgets.NewHoverTooltipManager(container.NewWithoutLayout()), windowHeaderActions{Notices: log})
	presenter := newConnectionStatusPresenter(dep, window, widget.NewLabel(""), header)
	stopUI, stopUpdates := bindPresentationListeners(dep, presenter, nil, nil, nil, nil)
	defer stopUpdates()
	stop := sync.OnceFunc(stopUI)
	defer stop()

	log.add(meshapp.FirmwareNotice{Seq: 1, Text: "new", Unread: true})
	messageBus.Publish(bus.TopicFirmwareNotices, meshapp.FirmwareNoticesChanged{})
	select {
	case <-log.found:
	case <-time.After(5 * time.Second):
		t.Fatal("expected the listener to read the notices")
	}
	// The test driver runs the update on the listener's goroutine. Stopping
	// waits for it, so the header can be read then.
	stop()
	if state := header.State(); state.notices != 1 || state.unread != 1 {
		t.Fatalf("expected the notice in the header, got %d, %d unread", state.notices, state.unread)
	}
}
