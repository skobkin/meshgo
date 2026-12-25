package ui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

type tracerouteDialogTest struct {
	*tracerouteDialog
	ui     *uiQueue
	driver *tracerouteSpyDriver
	closed int
}

// tracerouteSpyDriver keeps track of running animations and repainted objects,
// which widgets don't expose.
type tracerouteSpyDriver struct {
	fyne.Driver

	mu        sync.Mutex
	running   map[*fyne.Animation]bool
	refreshed []fyne.CanvasObject
}

func (d *tracerouteSpyDriver) StartAnimation(animation *fyne.Animation) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.running[animation] = true
}

func (d *tracerouteSpyDriver) StopAnimation(animation *fyne.Animation) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.running, animation)
}

// CanvasForObject is how a repaint finds its canvas.
func (d *tracerouteSpyDriver) CanvasForObject(object fyne.CanvasObject) fyne.Canvas {
	d.mu.Lock()
	d.refreshed = append(d.refreshed, object)
	d.mu.Unlock()

	return d.Driver.CanvasForObject(object)
}

func (d *tracerouteSpyDriver) animations() int {
	d.mu.Lock()
	defer d.mu.Unlock()

	return len(d.running)
}

type tracerouteSpyApp struct {
	fyne.App

	driver *tracerouteSpyDriver
}

func (a tracerouteSpyApp) Driver() fyne.Driver { return a.driver }

type tracerouteDialogOptions struct {
	bus       bus.MessageBus
	store     *domain.NodeStore
	textScale float32
}

// openTracerouteDialog builds a dialog at its default size, without a window.
// Its clock shows the fixture's last update, and callbacks wait in the queue.
func openTracerouteDialog(t *testing.T, initial busmsg.TracerouteUpdate, opts tracerouteDialogOptions) *tracerouteDialogTest {
	t.Helper()
	ui := useQueuedUI(t)
	driver := &tracerouteSpyDriver{Driver: fyne.CurrentApp().Driver(), running: map[*fyne.Animation]bool{}}
	// The cleanup of useQueuedUI restores the previous app.
	fyne.SetCurrentApp(tracerouteSpyApp{App: fyne.CurrentApp(), driver: driver})
	if opts.textScale == 0 {
		opts.textScale = 1
	}
	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: opts.textScale})
	if opts.store == nil {
		opts.store = tracerouteFixtureStore()
	}

	test := &tracerouteDialogTest{ui: ui, driver: driver}
	now := initial.UpdatedAt
	test.tracerouteDialog = newTracerouteDialog(
		opts.bus,
		opts.store,
		tracerouteFixtureLocalID,
		domain.Node{NodeID: tracerouteFixtureTargetID},
		initial,
		func() time.Time { return now },
		func() { test.closed++ },
	)
	t.Cleanup(test.close)
	test.frame.Resize(fyne.NewSize(tracerouteDialogWidth, tracerouteDialogHeight))

	return test
}

func tracerouteFixtureUpdate(name string) busmsg.TracerouteUpdate {
	for _, fixture := range tracerouteFixtures() {
		if fixture.name == name {
			return fixture.update
		}
	}

	panic("unknown traceroute fixture " + name)
}

// running turns a fixture into an update of a trace that isn't over.
func runningTracerouteUpdate(name string) busmsg.TracerouteUpdate {
	update := tracerouteFixtureUpdate(name)
	update.Status = busmsg.TracerouteStatusProgress
	update.Error = ""
	update.UpdatedAt = update.StartedAt.Add(12 * time.Second)

	return update
}

func TestTracerouteDialogStates(t *testing.T) {
	th := theme.DefaultTheme()
	success := th.Color(theme.ColorNameSuccess, theme.VariantDark)
	warning := th.Color(theme.ColorNameWarning, theme.VariantDark)
	failure := th.Color(theme.ColorNameError, theme.VariantDark)
	waiting := traceroutePaletteDark.outbound
	cases := []struct {
		status          busmsg.TracerouteStatus
		text, elapsed   string
		color           color.Color
		finished, check bool
	}{
		{status: busmsg.TracerouteStatusStarted, text: "Waiting", elapsed: "30 / 60 s", color: waiting},
		{status: busmsg.TracerouteStatusProgress, text: "Waiting", elapsed: "30 / 60 s", color: waiting},
		{status: busmsg.TracerouteStatusCompleted, text: "Complete", elapsed: "12.0 s", color: success, finished: true, check: true},
		{status: busmsg.TracerouteStatusFailed, text: "Failed", elapsed: "12.0 s", color: failure, finished: true},
		{status: busmsg.TracerouteStatusTimedOut, text: "Timed out", elapsed: "12.0 s", color: warning, finished: true},
	}
	for _, tc := range cases {
		t.Run(string(tc.status), func(t *testing.T) {
			dialog := openTracerouteDialog(t, runningTracerouteUpdate("01-asymmetric"), tracerouteDialogOptions{})
			if got := dialog.driver.animations(); got != 1 {
				t.Fatalf("%d animations while waiting", got)
			}
			// The last update is older than the moment it is shown.
			update := runningTracerouteUpdate("01-asymmetric")
			update.Status = tc.status
			dialog.now = func() time.Time { return update.StartedAt.Add(30 * time.Second) }
			dialog.applyUpdate(update)

			if dialog.status.Text != tc.text || dialog.elapsed.Text != tc.elapsed {
				t.Errorf("status %q, elapsed %q", dialog.status.Text, dialog.elapsed.Text)
			}
			if dialog.status.Color != tc.color {
				t.Errorf("status color %v, want %v", dialog.status.Color, tc.color)
			}
			if dialog.copyButton.Disabled() == tc.finished {
				t.Errorf("copy disabled: %v", dialog.copyButton.Disabled())
			}
			want := 1
			if tc.finished {
				want = 0
			}
			if got := dialog.driver.animations(); got != want || dialog.spinner.Visible() == tc.finished {
				t.Errorf("%d animations, spinner visible: %v", got, dialog.spinner.Visible())
			}
			if dialog.statusIcon.Visible() != tc.check {
				t.Errorf("check icon visible: %v", dialog.statusIcon.Visible())
			}
		})
	}
}

func TestTracerouteDialogTicks(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("01-asymmetric"), tracerouteDialogOptions{})
	scheduled := make(chan func(), 1)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		dialog.runTicker(time.Millisecond, func(f func()) {
			select {
			case scheduled <- f:
			default:
			}
		})
	}()
	tick := receiveWithin(t, scheduled, "a tick")
	dialog.now = func() time.Time { return dialog.update.StartedAt.Add(30 * time.Second) }
	// A full update would overwrite this.
	dialog.status.Text = "untouched"
	dialog.driver.refreshed = nil

	tick()

	if dialog.elapsed.Text != "30 / 60 s" || dialog.status.Text != "untouched" {
		t.Errorf("elapsed %q, status %q", dialog.elapsed.Text, dialog.status.Text)
	}
	if !slices.Equal(dialog.driver.refreshed, []fyne.CanvasObject{dialog.elapsed}) {
		t.Errorf("repainted %d objects, want only the time", len(dialog.driver.refreshed))
	}
	dialog.close()
	receiveWithin(t, returned, "the ticker to stop")
}

func TestTracerouteDialogStartsTicker(t *testing.T) {
	interval := tracerouteTickInterval
	tracerouteTickInterval = time.Millisecond
	t.Cleanup(func() { tracerouteTickInterval = interval })
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{})
	dialog.now = func() time.Time { return dialog.update.StartedAt.Add(30 * time.Second) }

	dialog.ui.waitFor(t, func() bool { return dialog.elapsed.Text == "30 / 60 s" })
}

func TestTracerouteDialogTicksMoveNothing(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("01-asymmetric"), tracerouteDialogOptions{})
	objects := fynetest.TempWidgetRenderer(t, dialog.frame).Objects()
	var want []tracerouteRect
	for _, seconds := range []time.Duration{9, 10, 59, 60} {
		dialog.now = func() time.Time { return dialog.update.StartedAt.Add(seconds * time.Second) }
		dialog.tick()
		// Any later layout must not move anything either.
		dialog.frame.Refresh()

		var got []tracerouteRect
		for _, object := range objects {
			got = append(got, tracerouteRectOf(object))
		}
		if want != nil && !slices.Equal(got, want) {
			t.Errorf("objects moved at %d s", seconds)
		}
		want = got
	}
}

func TestTracerouteElapsedTextStaysInRange(t *testing.T) {
	update := runningTracerouteUpdate("05-waiting")
	for elapsed, want := range map[time.Duration]string{-time.Second: "0 / 60 s", 2 * time.Minute: "60 / 60 s"} {
		if got := tracerouteElapsedText(update, update.StartedAt.Add(elapsed)); got != want {
			t.Errorf("%v: got %q, want %q", elapsed, got, want)
		}
	}
}

func TestTracerouteErrorText(t *testing.T) {
	cases := []struct{ reason, want string }{
		{reason: "", want: ""},
		{reason: app.TracerouteTimeoutMessage, want: ""},
		{reason: "MAX_RETRANSMIT", want: "No acknowledgement after all retries (MAX_RETRANSMIT)"},
		{reason: "NO_ROUTE", want: "Your node has no route to the destination (NO_ROUTE)"},
		{reason: "PKI_FAILED", want: "PKI_FAILED"},
		{reason: "connection changed to disconnected", want: "connection changed to disconnected"},
	}
	for _, tc := range cases {
		if got := tracerouteErrorText(tc.reason); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.reason, got, tc.want)
		}
	}
	for code := range tracerouteErrorExplanations {
		if !strings.HasSuffix(tracerouteErrorText(code), "("+code+")") {
			t.Errorf("the code %s is lost", code)
		}
	}
}

func TestTracerouteDialogShowsError(t *testing.T) {
	update := tracerouteFixtureUpdate("06-partial-timeout")
	dialog := openTracerouteDialog(t, update, tracerouteDialogOptions{})
	if dialog.errorScroll.Visible() {
		t.Errorf("the generic timeout is repeated: %q", dialog.errorLabel.Text)
	}

	dialog = openTracerouteDialog(t, runningTracerouteUpdate("06-partial-timeout"), tracerouteDialogOptions{})
	update.Status, update.Error = busmsg.TracerouteStatusFailed, "NO_RESPONSE"
	dialog.applyUpdate(update)

	if !dialog.errorScroll.Visible() || !strings.Contains(dialog.errorLabel.Text, "(NO_RESPONSE)") {
		t.Fatalf("error not shown: %q", dialog.errorLabel.Text)
	}
	if bottom := dialog.errorScroll.Position().Y + dialog.errorScroll.Size().Height; bottom > dialog.scroll.Position().Y {
		t.Errorf("the error overlaps the diagram: %v > %v", bottom, dialog.scroll.Position().Y)
	}
}

func TestTracerouteDialogMissingDirection(t *testing.T) {
	both := runningTracerouteUpdate("01-asymmetric")
	outbound, returning := both, both
	outbound.ReturnRoute, outbound.ReturnSNR = nil, nil
	returning.ForwardRoute, returning.ForwardSNR = nil, nil

	cases := []struct {
		name      string
		update    busmsg.TracerouteUpdate
		status    busmsg.TracerouteStatus
		direction tracerouteDirection
		note      string
	}{
		{"waiting for return", outbound, busmsg.TracerouteStatusProgress, tracerouteReturn, "Waiting for return route…"},
		{"no return", outbound, busmsg.TracerouteStatusTimedOut, tracerouteReturn, "No return route received"},
		{"waiting for outbound", returning, busmsg.TracerouteStatusProgress, tracerouteForward, "Waiting for outbound route…"},
		{"no outbound", returning, busmsg.TracerouteStatusFailed, tracerouteForward, "No outbound route received"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.update.Status = tc.status
			dialog := openTracerouteDialog(t, tc.update, tracerouteDialogOptions{})

			missing, present := dialog.legend[tc.direction], dialog.legend[1-tc.direction]
			if missing.name.Visible() || missing.note.Text != tc.note || !missing.note.Visible() {
				t.Errorf("missing side shows %q", missing.note.Text)
			}
			if !present.name.Visible() || present.note.Text != "3 hops" {
				t.Errorf("present side shows %q %q", present.name.Text, present.note.Text)
			}
			if !dialog.scroll.Visible() || dialog.messageTitle.Visible() {
				t.Error("the partial route is not shown")
			}
		})
	}
}

func TestTracerouteDialogHopCount(t *testing.T) {
	dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("04-direct"), tracerouteDialogOptions{})

	if got := dialog.legend[tracerouteForward].note.Text; got != "1 hop" {
		t.Errorf("got %q", got)
	}
}

func TestTracerouteDialogWithoutRoute(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{})

	if dialog.scroll.Visible() || dialog.legend[0].note.Visible() || dialog.legend[1].note.Visible() {
		t.Error("diagram or legend shown without a route")
	}
	if dialog.messageTitle.Text != tracerouteWaitingReplyText || dialog.messageDetail.Text != "Request sent to [omv] omavel" {
		t.Errorf("messages %q, %q", dialog.messageTitle.Text, dialog.messageDetail.Text)
	}
	if y := dialog.spinner.Position().Y; y < tracerouteHeaderHeight || y > dialog.messageTitle.Position().Y {
		t.Errorf("the spinner is not above the message: %v", y)
	}

	partial := runningTracerouteUpdate("06-partial-timeout")
	dialog.applyUpdate(partial)
	if !dialog.spinner.Visible() || dialog.spinner.Position().Y > tracerouteHeaderHeight || dialog.messageTitle.Visible() {
		t.Errorf("the spinner didn't move to the header: %v", dialog.spinner.Position())
	}

	dialog = openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{})
	timedOut := runningTracerouteUpdate("05-waiting")
	timedOut.Status = busmsg.TracerouteStatusTimedOut
	dialog.applyUpdate(timedOut)
	if !dialog.messageTitle.Visible() || dialog.messageTitle.Text != tracerouteNoRouteText || dialog.messageDetail.Visible() {
		t.Errorf("unexpected terminal message %q", dialog.messageTitle.Text)
	}
	if dialog.spinner.Visible() {
		t.Error("the spinner is still shown")
	}
}

func TestTracerouteDialogIgnoresOtherAndLateUpdates(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{})

	other := tracerouteFixtureUpdate("01-asymmetric")
	other.RequestID = 2
	dialog.applyUpdate(other)
	if dialog.status.Text != "Waiting" || dialog.scroll.Visible() {
		t.Fatal("an update of another request was applied")
	}

	dialog.applyUpdate(tracerouteFixtureUpdate("06-partial-timeout"))
	cards := slices.Clone(dialog.diagram.cards)
	dialog.applyUpdate(runningTracerouteUpdate("01-asymmetric"))
	dialog.applyUpdate(tracerouteFixtureUpdate("01-asymmetric"))

	if dialog.status.Text != "Timed out" || !slices.Equal(dialog.diagram.cards, cards) {
		t.Errorf("a finished trace changed: %q", dialog.status.Text)
	}
}

func TestTracerouteDialogRebuildsOnlyOnRouteChange(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("06-partial-timeout"), tracerouteDialogOptions{})
	cards := slices.Clone(dialog.diagram.cards)
	now := dialog.update.StartedAt.Add(30 * time.Second)
	dialog.now = func() time.Time { return now }

	dialog.tick()
	if dialog.elapsed.Text != "30 / 60 s" || !slices.Equal(dialog.diagram.cards, cards) {
		t.Errorf("after a tick: %q", dialog.elapsed.Text)
	}
	dialog.applyUpdate(runningTracerouteUpdate("06-partial-timeout"))
	if !slices.Equal(dialog.diagram.cards, cards) {
		t.Error("the same routes rebuilt the diagram")
	}
	dialog.applyUpdate(runningTracerouteUpdate("01-asymmetric"))
	if len(dialog.diagram.cards) != 5 {
		t.Errorf("the new routes are not shown: %d cards", len(dialog.diagram.cards))
	}
}

func TestTracerouteDialogTickAfterFinish(t *testing.T) {
	dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("01-asymmetric"), tracerouteDialogOptions{})
	dialog.now = func() time.Time { return dialog.update.StartedAt.Add(time.Minute) }

	dialog.tick()

	if dialog.elapsed.Text != "4.4 s" {
		t.Errorf("the time moved: %q", dialog.elapsed.Text)
	}
}

func TestTracerouteDialogFollowsNodeStore(t *testing.T) {
	store := tracerouteFixtureStore()
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("01-asymmetric"),
		tracerouteDialogOptions{store: store, bus: messageBus})
	cards := slices.Clone(dialog.diagram.cards)

	store.Upsert(domain.Node{NodeID: "!00000099", LongName: "unrelated"})
	dialog.refreshNodes()
	if !slices.Equal(dialog.diagram.cards, cards) {
		t.Fatal("cards were replaced")
	}

	store.Upsert(domain.Node{NodeID: tracerouteFixtureTargetID, LongName: "renamed"})
	messageBus.Publish(bus.TopicNodeStoreChanged, struct{}{})
	dialog.ui.waitFor(t, func() bool { return dialog.name.Text == "[omv] renamed" })
	if !slices.Equal(dialog.diagram.cards, cards) {
		t.Error("cards were replaced")
	}
	target := slices.IndexFunc(dialog.diagram.graph.nodes, func(n tracerouteGraphNode) bool { return n.isTarget })
	if got := cards[target].view.title; got != "[omv] renamed" {
		t.Errorf("the target's card shows %q", got)
	}
}

func TestTracerouteDialogBurstEndsFinished(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{bus: messageBus})

	for range 500 {
		messageBus.Publish(bus.TopicTracerouteUpdate, runningTracerouteUpdate("06-partial-timeout"))
	}
	messageBus.Publish(bus.TopicTracerouteUpdate, tracerouteFixtureUpdate("01-asymmetric"))

	dialog.ui.waitFor(t, func() bool { return dialog.status.Text == "Complete" })
}

// unsubscribeSpy records the topics that were unsubscribed.
type unsubscribeSpy struct {
	bus.MessageBus

	mu     sync.Mutex
	topics []string
}

func (s *unsubscribeSpy) Unsubscribe(sub bus.Subscription, topics ...string) {
	s.MessageBus.Unsubscribe(sub, topics...)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.topics = append(s.topics, topics...)
}

func (s *unsubscribeSpy) unsubscribed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Sorted(slices.Values(s.topics))
}

func TestTracerouteDialogClose(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	spy := &unsubscribeSpy{MessageBus: messageBus}
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{bus: spy})

	messageBus.Publish(bus.TopicTracerouteUpdate, tracerouteFixtureUpdate("01-asymmetric"))
	// The update is queued on the UI thread when the dialog closes.
	queued := func() int {
		dialog.ui.mu.Lock()
		defer dialog.ui.mu.Unlock()

		return len(dialog.ui.pending)
	}
	waitForTraceroute(t, func() bool { return queued() > 0 })
	dialog.closeButton.OnTapped()
	dialog.close()
	dialog.ui.run()
	dialog.now = func() time.Time { return dialog.update.StartedAt.Add(30 * time.Second) }
	dialog.tick()
	dialog.refreshNodes()

	if got := dialog.driver.animations(); got != 0 {
		t.Errorf("%d animations still run", got)
	}
	if dialog.closed != 1 {
		t.Errorf("closed %d times", dialog.closed)
	}
	if dialog.status.Text != "Waiting" || dialog.elapsed.Text != "12 / 60 s" {
		t.Errorf("a closed dialog changed: %q %q", dialog.status.Text, dialog.elapsed.Text)
	}
	receiveWithin(t, dialog.tickerDone, "the ticker to stop")
	want := []string{bus.TopicNodeStoreChanged, bus.TopicTracerouteUpdate}
	slices.Sort(want)
	waitForTraceroute(t, func() bool { return slices.Equal(spy.unsubscribed(), want) })
}

// waitForTraceroute polls without using the UI thread.
func waitForTraceroute(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(nodeStoreListenerTimeout)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met before timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTracerouteDialogCopy(t *testing.T) {
	update := tracerouteFixtureUpdate("06-partial-timeout")
	store := tracerouteFixtureStore()
	dialog := openTracerouteDialog(t, update, tracerouteDialogOptions{store: store})

	dialog.copyButton.OnTapped()

	if got := fyne.CurrentApp().Clipboard().Content(); got != formatTracerouteResults(update, store) {
		t.Errorf("unexpected clipboard: %q", got)
	}
}

func TestTracerouteDialogFollowsTheme(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("01-asymmetric"), tracerouteDialogOptions{})

	for variant, palette := range map[fyne.ThemeVariant]traceroutePalette{
		theme.VariantLight: traceroutePaletteLight,
		theme.VariantDark:  traceroutePaletteDark,
	} {
		th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1}
		fyne.CurrentApp().Settings().SetTheme(th)
		dialog.frame.Refresh()

		if dialog.legend[tracerouteReturn].name.Color != palette.returning || dialog.status.Color != palette.outbound {
			t.Errorf("variant %d: legend %v, status %v",
				variant, dialog.legend[tracerouteReturn].name.Color, dialog.status.Color)
		}
		if dialog.name.Color != th.Color(theme.ColorNameForeground, variant) {
			t.Errorf("variant %d: target color %v", variant, dialog.name.Color)
		}
	}
}

func TestTracerouteDialogFitsReferenceRoutes(t *testing.T) {
	for _, name := range []string{"01-asymmetric", "02-unequal", "03-symmetric", "04-direct"} {
		t.Run(name, func(t *testing.T) {
			dialog := openTracerouteDialog(t, tracerouteFixtureUpdate(name), tracerouteDialogOptions{})

			minSize, view := dialog.diagram.MinSize(), dialog.scroll.Size()
			if minSize.Width > view.Width || minSize.Height > view.Height {
				t.Errorf("the diagram %v scrolls in %v", minSize, view)
			}
		})
	}
}

// checkTracerouteDialogLayout checks that the fixed parts are inside the dialog
// and don't cover each other.
func checkTracerouteDialogLayout(t *testing.T, dialog *tracerouteDialogTest) {
	t.Helper()
	size := dialog.frame.Size()
	bounds := tracerouteRect{0, 0, size.Width, size.Height}
	header := []fyne.CanvasObject{dialog.status, dialog.statusDivider, dialog.elapsed}
	for _, text := range []*canvas.Text{dialog.title, dialog.name} {
		if text.Visible() {
			header = append(header, text)
		}
	}
	if dialog.statusIcon.Visible() {
		header = append(header, dialog.statusIcon)
	}
	if dialog.spinner.Visible() && dialog.scroll.Visible() {
		header = append(header, dialog.spinner)
	}
	fixed := append(slices.Clone(header), dialog.copyButton, dialog.closeButton)
	for i, object := range fixed {
		if !bounds.contains(tracerouteRectOf(object)) {
			t.Errorf("object %d is outside the dialog: %v in %v", i, tracerouteRectOf(object), size)
		}
		for j, other := range fixed[i+1:] {
			if tracerouteRectOf(object).overlaps(tracerouteRectOf(other)) {
				t.Errorf("objects %d and %d overlap", i, i+1+j)
			}
		}
	}
	for _, object := range []fyne.CanvasObject{dialog.status, dialog.elapsed} {
		if object.Size().Width < object.MinSize().Width {
			t.Errorf("status or time is squeezed: %v", object.Size())
		}
	}
	if dialog.scroll.Visible() && (dialog.scroll.Size().Height <= 0 ||
		dialog.scroll.Position().Y+dialog.scroll.Size().Height > dialog.footerLine.Position().Y) {
		t.Errorf("the diagram area %v at %v runs into the footer", dialog.scroll.Size(), dialog.scroll.Position())
	}
}

func TestTracerouteDialogSizes(t *testing.T) {
	longName := tracerouteFixtureStore()
	longName.Upsert(domain.Node{NodeID: tracerouteFixtureTargetID, LongName: strings.Repeat("very long name ", 10)})

	cases := []struct {
		name      string
		textScale float32
		size      fyne.Size
	}{
		{"default", 1, fyne.NewSize(tracerouteDialogWidth, tracerouteDialogHeight)},
		{"small window", 1, fyne.NewSize(400, 300)},
		{"larger text", 1.6, fyne.NewSize(tracerouteDialogWidth, tracerouteDialogHeight)},
		{"minimum", 1, fyne.Size{}},
	}
	for _, tc := range cases {
		for _, update := range []busmsg.TracerouteUpdate{
			tracerouteFixtureUpdate("01-asymmetric"), runningTracerouteUpdate("06-partial-timeout"),
		} {
			t.Run(tc.name+" "+string(update.Status), func(t *testing.T) {
				dialog := openTracerouteDialog(t, update,
					tracerouteDialogOptions{store: longName, textScale: tc.textScale})
				dialog.frame.Resize(tc.size.Max(dialog.frame.MinSize()))

				if tc.size.Width > 0 && dialog.frame.Size() != tc.size {
					t.Errorf("the dialog can't shrink to %v: %v", tc.size, dialog.frame.Size())
				}
				if !strings.HasSuffix(dialog.name.Text, "…") {
					t.Errorf("the long name is not truncated: %q", dialog.name.Text)
				}
				if tc.name == "default" && !dialog.title.Visible() {
					t.Error("the title is hidden at the default size")
				}
				checkTracerouteDialogLayout(t, dialog)
			})
		}
	}
}

func TestTracerouteDialogTinyWindow(t *testing.T) {
	cases := []struct {
		textScale float32
		size      fyne.Size
		// reason is the error of a failed trace, if it failed.
		reason string
	}{
		{textScale: 1, size: fyne.NewSize(300, 200), reason: "NO_CHANNEL"},
		{textScale: 1.6, size: fyne.NewSize(400, 300), reason: "NO_CHANNEL"},
		{textScale: 1, size: fyne.NewSize(360, 420), reason: "NO_CHANNEL"},
		{textScale: 1.6, size: fyne.NewSize(tracerouteDialogWidth, tracerouteDialogHeight), reason: "NO_CHANNEL"},
		// Without the error line the legend has room, but not for all its text.
		{textScale: 1.6, size: fyne.NewSize(400, 300)},
	}
	for _, tc := range cases {
		update := tracerouteFixtureUpdate("06-partial-timeout")
		if tc.reason != "" {
			update.Status, update.Error = busmsg.TracerouteStatusFailed, tc.reason
		}
		dialog := openTracerouteDialog(t, update, tracerouteDialogOptions{textScale: tc.textScale})
		dialog.frame.Resize(tc.size.Max(dialog.frame.MinSize()))
		footer := dialog.footerLine.Position().Y

		if bottom := dialog.errorScroll.Position().Y + dialog.errorScroll.Size().Height; tc.reason != "" && bottom > footer {
			t.Errorf("%v: the error reaches %v, past the footer at %v", tc.size, bottom, footer)
		}
		var halves []tracerouteRect
		for _, lane := range dialog.legend {
			half := tracerouteRectOf(lane.note)
			if lane.name.Visible() {
				half.left = lane.arrow[1].Position1.X
			}
			halves = append(halves, half)
			if lane.name.Visible() && half.left < 0 {
				t.Errorf("%v: the legend's arrow is at %v", tc.size, half.left)
			}
			if tc.reason == "" && !lane.name.Visible() && !lane.note.Visible() {
				t.Errorf("%v: the legend is hidden", tc.size)
			}
			for _, text := range []*canvas.Text{lane.name, lane.note} {
				rect := tracerouteRectOf(text)
				if text.Visible() && (rect.bottom > footer || rect.left < 0 || rect.right > dialog.frame.Size().Width) {
					t.Errorf("%v: legend %q at %v is out of its area", tc.size, text.Text, rect)
				}
			}
		}
		if dialog.legend[0].note.Visible() && halves[1].left-halves[0].right < tracerouteLegendGap {
			t.Errorf("%v: the legend halves touch: %v", tc.size, halves)
		}
	}
}

func TestTracerouteDialogNarrowHeader(t *testing.T) {
	small := fyne.NewSize(420, 320)
	for _, update := range []busmsg.TracerouteUpdate{
		tracerouteFixtureUpdate("01-asymmetric"), tracerouteFixtureUpdate("06-partial-timeout"),
		runningTracerouteUpdate("06-partial-timeout"), runningTracerouteUpdate("05-waiting"),
	} {
		dialog := openTracerouteDialog(t, update, tracerouteDialogOptions{textScale: 2})
		dialog.frame.Resize(small)

		checkTracerouteDialogLayout(t, dialog)
		// The dialog's own word gives way to the target's name.
		if dialog.title.Visible() || !dialog.name.Visible() || dialog.name.Text == "…" {
			t.Errorf("%s: title shown %v, name %q", update.Status, dialog.title.Visible(), dialog.name.Text)
		}

		dialog.frame.Resize(fyne.NewSize(900, tracerouteDialogHeight))
		if !dialog.title.Visible() {
			t.Errorf("%s: the title didn't come back", update.Status)
		}
	}
}

func TestTracerouteDialogKeepsTitleBesideShortName(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: tracerouteFixtureTargetID, LongName: "x"})
	dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("01-asymmetric"),
		tracerouteDialogOptions{store: store, textScale: 2})
	wide := fyne.NewSize(900, tracerouteDialogHeight)
	dialog.frame.Resize(wide)

	// Leave the name just its own width, which is less than a stub of a long one.
	nameWidth := fyne.MeasureText("x", dialog.name.TextSize, dialog.name.TextStyle).Width
	room := dialog.statusIcon.Position().X - tracerouteStatusGap - dialog.name.Position().X
	dialog.frame.Resize(fyne.NewSize(wide.Width-room+nameWidth+1, wide.Height))

	if !dialog.title.Visible() || dialog.name.Text != "x" {
		t.Errorf("title shown %v, name %q", dialog.title.Visible(), dialog.name.Text)
	}
	checkTracerouteDialogLayout(t, dialog)
}

func TestTracerouteDialogLegendLeavesRoomForTheDiagram(t *testing.T) {
	update := tracerouteFixtureUpdate("06-partial-timeout")
	update.Status, update.Error = busmsg.TracerouteStatusFailed, "NO_CHANNEL"
	dialog := openTracerouteDialog(t, update, tracerouteDialogOptions{textScale: 2})
	// As low as the main window goes.
	dialog.frame.Resize(fyne.NewSize(tracerouteDialogWidth, 332))

	if height := dialog.scroll.Size().Height; height < tracerouteLegendHeight {
		t.Errorf("the diagram is %v high", height)
	}
	checkTracerouteDialogLayout(t, dialog)
}

func TestTracerouteDialogLongError(t *testing.T) {
	reason := strings.Repeat("the connection to the radio was lost ", 8)
	for _, textScale := range []float32{1, 1.3, 2} {
		for _, name := range []string{"06-partial-timeout", "05-waiting"} {
			update := tracerouteFixtureUpdate(name)
			update.Status, update.Error = busmsg.TracerouteStatusFailed, reason
			dialog := openTracerouteDialog(t, update, tracerouteDialogOptions{textScale: textScale})
			dialog.frame.Resize(fyne.NewSize(420, 320))
			footer := dialog.footerLine.Position().Y

			checkTracerouteDialogLayout(t, dialog)
			bottom := dialog.errorScroll.Position().Y + dialog.errorScroll.Size().Height
			// The rest of a long error is reached by scrolling.
			if !dialog.errorScroll.Visible() || dialog.errorLabel.MinSize().Height <= dialog.errorScroll.Size().Height ||
				bottom >= footer {
				t.Errorf("%s at %v: the error area ends at %v, footer at %v", name, textScale, bottom, footer)
			}
			below := fyne.CanvasObject(dialog.scroll)
			if !dialog.scroll.Visible() {
				below = dialog.messageTitle
			}
			rect := tracerouteRectOf(below)
			if rect.top < bottom || rect.bottom > footer || rect.bottom <= rect.top {
				t.Errorf("%s at %v: the body %v isn't between %v and %v", name, textScale, rect, bottom, footer)
			}
		}
	}
}

func TestTracerouteDialogWaitingInSmallWindow(t *testing.T) {
	dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{textScale: 2})
	dialog.frame.Resize(fyne.NewSize(420, 320))

	for _, object := range []fyne.CanvasObject{dialog.spinner, dialog.messageTitle, dialog.messageDetail} {
		rect := tracerouteRectOf(object)
		if object.Visible() && (rect.top < dialog.headerLine.Position().Y || rect.bottom > dialog.footerLine.Position().Y) {
			t.Errorf("%T at %v leaves the body", object, rect)
		}
	}
	if !dialog.messageTitle.Visible() {
		t.Error("the message is gone")
	}

	dialog.frame.Resize(fyne.NewSize(900, 700))
	if !dialog.spinner.Visible() || !dialog.messageDetail.Visible() {
		t.Errorf("shown again: spinner %v, detail %v", dialog.spinner.Visible(), dialog.messageDetail.Visible())
	}
}

func TestTracerouteDialogDropsHopCountThatDoesNotFit(t *testing.T) {
	dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("01-asymmetric"), tracerouteDialogOptions{textScale: 2})
	dialog.frame.Resize(fyne.NewSize(420, tracerouteDialogHeight))
	for _, lane := range dialog.legend {
		if !lane.name.Visible() || lane.note.Visible() {
			t.Errorf("narrow: name %v, count %v %q", lane.name.Visible(), lane.note.Visible(), lane.note.Text)
		}
	}

	dialog.frame.Resize(fyne.NewSize(900, tracerouteDialogHeight))
	for _, lane := range dialog.legend {
		if !lane.note.Visible() || lane.note.Text != "3 hops" {
			t.Errorf("wide: count %v %q", lane.note.Visible(), lane.note.Text)
		}
	}
}

func TestTracerouteDialogCentersFirstRoute(t *testing.T) {
	small := fyne.NewSize(420, 320)
	centered := func(dialog *tracerouteDialogTest) float32 {
		return (dialog.diagram.MinSize().Width - dialog.scroll.Size().Width) / 2
	}

	t.Run("route known at opening", func(t *testing.T) {
		dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("01-asymmetric"), tracerouteDialogOptions{textScale: 1.6})

		if got, want := dialog.scroll.Offset.X, centered(dialog); want <= 0 || got != want {
			t.Errorf("offset %v, want %v", got, want)
		}
	})

	t.Run("route arrives later", func(t *testing.T) {
		dialog := openTracerouteDialog(t, runningTracerouteUpdate("05-waiting"), tracerouteDialogOptions{})
		dialog.frame.Resize(small)
		dialog.applyUpdate(runningTracerouteUpdate("01-asymmetric"))

		if got, want := dialog.scroll.Offset.X, centered(dialog); want <= 0 || got != want {
			t.Fatalf("offset %v, want %v", got, want)
		}
		dialog.scroll.ScrollToOffset(fyne.NewPos(10, 0))
		dialog.applyUpdate(runningTracerouteUpdate("02-unequal"))
		dialog.frame.Refresh()
		if got := dialog.scroll.Offset.X; got != 10 {
			t.Errorf("the user's offset changed to %v", got)
		}
	})

	t.Run("second direction widens the diagram", func(t *testing.T) {
		dialog := openTracerouteDialog(t, runningTracerouteUpdate("06-partial-timeout"), tracerouteDialogOptions{})
		dialog.frame.Resize(small)
		if got := dialog.scroll.Offset.X; got != 0 {
			t.Fatalf("a diagram that fits is at %v", got)
		}
		dialog.applyUpdate(runningTracerouteUpdate("01-asymmetric"))

		if got, want := dialog.scroll.Offset.X, centered(dialog); want <= 0 || got != want {
			t.Errorf("offset %v, want %v", got, want)
		}
	})

	t.Run("window shrinks after opening", func(t *testing.T) {
		dialog := openTracerouteDialog(t, tracerouteFixtureUpdate("01-asymmetric"), tracerouteDialogOptions{})
		dialog.frame.Resize(small)

		if got, want := dialog.scroll.Offset.X, centered(dialog); want <= 0 || got != want {
			t.Errorf("offset %v, want %v", got, want)
		}
		dialog.scroll.ScrollToOffset(fyne.NewPos(10, 0))
		dialog.frame.Resize(fyne.NewSize(400, 320))
		if got := dialog.scroll.Offset.X; got != 10 {
			t.Errorf("the user's offset changed to %v", got)
		}
	})
}

// longTracerouteUpdate has more hops than fit the dialog.
func longTracerouteUpdate(hops int) busmsg.TracerouteUpdate {
	update := runningTracerouteUpdate("05-waiting")
	update.ForwardRoute = []string{tracerouteFixtureLocalID}
	for i := range hops - 1 {
		update.ForwardRoute = append(update.ForwardRoute, fmt.Sprintf("!%08x", i+1))
	}
	update.ForwardRoute = append(update.ForwardRoute, tracerouteFixtureTargetID)

	return update
}

func TestTracerouteDialogKeepsScrollPosition(t *testing.T) {
	dialog := openTracerouteDialog(t, longTracerouteUpdate(8), tracerouteDialogOptions{})
	dialog.scroll.ScrollToOffset(fyne.NewPos(0, 200))

	dialog.applyUpdate(longTracerouteUpdate(10))
	if got := dialog.scroll.Offset.Y; got != 200 {
		t.Errorf("offset %v after the route grew", got)
	}
	if got, want := dialog.diagram.Size().Height, dialog.diagram.MinSize().Height; got != want {
		t.Errorf("the diagram is %v high, want %v", got, want)
	}

	dialog.scroll.ScrollToOffset(fyne.NewPos(0, 10000))
	dialog.applyUpdate(longTracerouteUpdate(6))
	if got, limit := dialog.scroll.Offset.Y, dialog.diagram.MinSize().Height-dialog.scroll.Size().Height; got != limit {
		t.Errorf("offset %v, want it clamped to %v", got, limit)
	}
}

func TestTracerouteDialogScrollsToFocusedCard(t *testing.T) {
	store := tracerouteFixtureStore()
	store.Upsert(domain.Node{NodeID: "!00000005", LongName: "five"})
	dialog := openTracerouteDialog(t, longTracerouteUpdate(8), tracerouteDialogOptions{store: store})
	inView := func(card *tracerouteNodeCard) bool {
		top := card.Position().Y - dialog.scroll.Offset.Y

		return top >= 0 && top+card.Size().Height <= dialog.scroll.Size().Height
	}

	for _, i := range []int{len(dialog.diagram.cards) - 1, 0, 5} {
		card := dialog.diagram.cards[i]
		card.FocusGained()
		card.FocusLost()
		if !inView(card) {
			t.Errorf("card %d is out of view at offset %v", i, dialog.scroll.Offset)
		}
	}
}

// topPopUp returns the pop-up of the topmost overlay.
func topPopUp(t *testing.T, cnv fyne.Canvas) *widget.PopUp {
	t.Helper()
	if overlay, ok := cnv.Overlays().Top().(fyne.Widget); ok {
		for _, object := range fynetest.TempWidgetRenderer(t, overlay).Objects() {
			if popup, ok := object.(*widget.PopUp); ok {
				return popup
			}
		}
	}
	t.Fatal("no dialog shown")

	return nil
}

func TestShowTracerouteModal(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	newTracerouteTestApp(t, 1)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))

	for _, size := range []fyne.Size{fyne.NewSize(900, 700), fyne.NewSize(500, 360)} {
		window.Resize(size)
		showTracerouteModal(window, nil, tracerouteFixtureStore(), tracerouteFixtureLocalID,
			domain.Node{NodeID: tracerouteFixtureTargetID}, tracerouteFixtureUpdate("01-asymmetric"), nil)

		popup := topPopUp(t, window.Canvas())
		want := fyne.NewSize(tracerouteDialogWidth, tracerouteDialogHeight).Min(window.Canvas().Size())
		if got := popup.Content.Size(); got != want {
			t.Errorf("dialog size %v, want %v", got, want)
		}
		frame, ok := popup.Content.(*tracerouteDialogFrame)
		if !ok {
			t.Fatalf("unexpected content %T", popup.Content)
		}
		view := frame.dialog.scroll.Size().Width
		offset := max((frame.dialog.diagram.MinSize().Width-view)/2, 0)
		if got := frame.dialog.scroll.Offset.X; got != offset {
			t.Errorf("horizontal offset %v, want %v", got, offset)
		}
		fynetest.Tap(frame.dialog.closeButton)
		if window.Canvas().Overlays().Top() != nil {
			t.Error("the dialog is still open")
		}
	}
}

func TestListenTracerouteUpdates(t *testing.T) {
	messageBus := newListenerTestBus()
	defer messageBus.Close()
	scheduled := make(chan func(), 1000)
	var got []int64
	stop := listenTracerouteUpdatesOn(messageBus, func(f func()) { scheduled <- f }, 1,
		func(update busmsg.TracerouteUpdate) { got = append(got, update.DurationMS) })

	// Nothing runs while publishing, which must not block the bus.
	var want []int64
	for i := range int64(300) {
		messageBus.Publish(bus.TopicTracerouteUpdate, busmsg.TracerouteUpdate{RequestID: 2, DurationMS: i})
		messageBus.Publish(bus.TopicTracerouteUpdate, busmsg.TracerouteUpdate{RequestID: 1, DurationMS: i})
		want = append(want, i)
	}
	for range want {
		receiveWithin(t, scheduled, "a scheduled update")()
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %d updates out of order or incomplete", len(got))
	}

	messageBus.Publish(bus.TopicTracerouteUpdate, busmsg.TracerouteUpdate{RequestID: 1})
	queued := receiveWithin(t, scheduled, "a scheduled update")
	stop()
	stop()
	queued()
	if len(got) != len(want) {
		t.Error("an update arrived after stop")
	}
}

func TestListenTracerouteUpdatesStopWhilePublishing(t *testing.T) {
	messageBus := newListenerTestBus()
	release := make(chan struct{})
	stop := listenTracerouteUpdatesOn(messageBus, func(func()) { <-release }, 1, func(busmsg.TracerouteUpdate) {})

	var published atomic.Int64
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for range 1000 {
			messageBus.Publish(bus.TopicTracerouteUpdate, busmsg.TracerouteUpdate{RequestID: 1})
			published.Add(1)
		}
	}()
	// The listener is busy with the first update, its buffer of 128 is full and
	// the bus holds one more, so that the next publish waits.
	waitForTraceroute(t, func() bool { return published.Load() >= 130 })
	stop()
	close(release)

	receiveWithin(t, finished, "publishing to a stopped listener")
	// Only reached if the bus isn't stuck, where closing it would hang.
	messageBus.Close()
}

func TestListenTracerouteUpdatesStopAfterBusCloseDoesNotBlock(t *testing.T) {
	messageBus := newListenerTestBus()
	stop := listenTracerouteUpdates(messageBus, 1, func(busmsg.TracerouteUpdate) {})
	messageBus.Close()

	stopped := make(chan struct{})
	go func() {
		stop()
		stop()
		close(stopped)
	}()
	receiveWithin(t, stopped, "stop after bus close")

	listenTracerouteUpdates(nil, 1, func(busmsg.TracerouteUpdate) {})()
}
