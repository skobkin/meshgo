package ui

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/mqttproxy"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// shownDetails are the texts of the open dialog's rows, as they are drawn.
func shownDetails(t *testing.T, header *windowHeader) string {
	t.Helper()
	if header.details == nil {
		t.Fatal("expected an open dialog")
	}
	objects := header.details.rows.Objects
	var lines []string
	for i := 0; i+1 < len(objects); i += 2 {
		value := ""
		switch object := objects[i+1].(type) {
		case *widget.Label:
			value = object.Text
		case *themedText:
			value = object.Text
		}
		lines = append(lines, objects[i].(*themedText).Text+": "+value)
	}

	return strings.Join(lines, "\n")
}

// detailsButton is a button of the open dialog; the cross has no text.
func detailsButton(t *testing.T, window fyne.Window, text string) *headerDialogButton {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
		if button, ok := object.(*headerDialogButton); ok && button.Text == text {
			return button
		}
	}
	t.Fatalf("the dialog has no button %q", text)

	return nil
}

func copiedDetails(t *testing.T, window fyne.Window) string {
	t.Helper()
	fynetest.Tap(detailsButton(t, window, headerDetailsCopy))

	return fyne.CurrentApp().Clipboard().Content()
}

func TestNodeDetailsRows(t *testing.T) {
	failing := headerConn(busmsg.ConnectionStateReconnecting, "demo_0001")
	failing.Err = "open:\nrefused"
	for name, tt := range map[string]struct {
		state windowHeaderState
		want  []string
	}{
		"loading": {headerNodesState(45, 120), []string{
			"Status: Connected", "Transport: Bluetooth LE", "Device: demo_0001",
			"Local node: Demo Node · !abcd0001", "Stage: Loading nodes · 45 / 120", "Channels: Not ready",
		}},
		"recovering": {
			describeWindowHeader(windowHeaderInput{Conn: failing, FailedBefore: true}),
			[]string{"Status: Reconnecting", "Transport: Bluetooth LE", "Device: demo_0001", "Error: open:\nrefused"},
		},
		"not configured": {
			describeWindowHeader(windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateConnecting, TransportName: "ip",
			}}),
			[]string{"Status: Not configured", "Transport: IP"},
		},
		"serial": {
			describeWindowHeader(windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateDisconnected, TransportName: "serial", Target: "/dev/ttyTEST0",
			}}),
			[]string{"Status: Disconnected", "Transport: Serial", "Port: /dev/ttyTEST0"},
		},
	} {
		var got []string
		for _, row := range nodeDetails(tt.state).rows {
			got = append(got, row.label+": "+row.value)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: expected %q, got %q", name, tt.want, got)
		}
	}
}

func TestMQTTProxyDetailsRows(t *testing.T) {
	status := func(change func(*busmsg.MQTTProxyStatus)) busmsg.MQTTProxyStatus {
		s := headerProxyStatus(busmsg.MQTTProxyConnected)
		change(&s)

		return s
	}
	head := []string{"Broker: broker.example.invalid:8883", "TLS: Enabled", "Root topic: msh/demo"}
	with := func(word string, more ...string) []string {
		return append(append([]string{"Status: " + word}, head...), more...)
	}
	for name, tt := range map[string]struct {
		status busmsg.MQTTProxyStatus
		want   []string
	}{
		"downlink off": {
			status(func(*busmsg.MQTTProxyStatus) {}),
			with("Connected", "Downlink: Off · No subscriptions"),
		},
		"subscribed": {
			status(func(s *busmsg.MQTTProxyStatus) { s.Subscriptions = 3 }),
			with("Connected", "Downlink: 3 subscriptions accepted"),
		},
		"partly refused and skipped": {
			status(func(s *busmsg.MQTTProxyStatus) { s.Subscriptions, s.Refused, s.Skipped = 2, 1, 1 }),
			with("Connected, downlink limited",
				"Downlink: 2 subscriptions accepted · 1 subscription refused by the broker",
				"Skipped: 1 channel can't be received because of its name"),
		},
		"all refused": {
			status(func(s *busmsg.MQTTProxyStatus) { s.Refused = 2 }),
			with("Connected, downlink limited", "Downlink: 2 subscriptions refused by the broker"),
		},
		"all skipped": {
			status(func(s *busmsg.MQTTProxyStatus) { s.Skipped = 2 }),
			with("Connected, downlink limited", "Downlink: No subscriptions",
				"Skipped: 2 channels can't be received because of their names"),
		},
		"connecting": {
			status(func(s *busmsg.MQTTProxyStatus) { s.State = busmsg.MQTTProxyConnecting }),
			with("Connecting"),
		},
		"retrying": {
			status(func(s *busmsg.MQTTProxyStatus) {
				s.State, s.TLS = busmsg.MQTTProxyRetrying, busmsg.MQTTProxyTLSOff
				s.Cause, s.Err = busmsg.MQTTProxyCauseLookup, "lookup broker.example.invalid on 192.0.2.53:53: no such host"
			}),
			[]string{
				"Status: Retrying", "Broker: broker.example.invalid:8883", "TLS: Disabled", "Root topic: msh/demo",
				"Problem: Can't connect to broker.example.invalid:8883, trying again: " +
					"the broker's name can't be looked up",
				"Retries: Continuing automatically",
			},
		},
		"login": {
			status(func(s *busmsg.MQTTProxyStatus) {
				s.State, s.Problem, s.Err = busmsg.MQTTProxyFailed, busmsg.MQTTProxyProblemLogin, "raw"
			}),
			with("Failed", "Problem: broker.example.invalid:8883 refused the login. Check the username and password "+
				"in the node's MQTT settings. If you change them on the broker instead, reconnect to the node",
				"Retries: Stopped"),
		},
		"invalid settings": {
			busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyFailed, Problem: busmsg.MQTTProxyProblemAddress},
			[]string{
				"Status: Failed", "Broker: Unknown", "TLS: Unknown", "Root topic: Unknown",
				"Problem: The broker address in the node's MQTT settings is not valid", "Retries: Stopped",
			},
		},
	} {
		var got []string
		for _, row := range mqttProxyDetails(headerProxyState(tt.status)).rows {
			got = append(got, row.label+": "+row.value)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: expected %q, got %q", name, tt.want, got)
		}
	}
}

func TestWindowHeaderCloud(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, entry, window, calls := newHeaderWindow(t)
	canvas := window.Canvas()
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))

	for i, want := range []fyne.Focusable{header.statusArea, header.cloudArea, header.nodeArea, entry} {
		canvas.FocusNext()
		if canvas.Focused() != want {
			t.Fatalf("step %d: unexpected focus %T", i, canvas.Focused())
		}
	}
	if got := header.cloudArea.AccessibilityLabel(); got != "MQTT Proxy: Connected. Show details" {
		t.Fatalf("unexpected label %q", got)
	}
	// A broker failure leaves the node as it is.
	node := header.State()
	header.cloudArea.MouseIn(&desktop.MouseEvent{})
	if got := headerTooltip(window); got != "MQTT Proxy: Connected" {
		t.Fatalf("unexpected tooltip %q", got)
	}
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyFailed)))
	if got := headerTooltip(window); got != "MQTT Proxy: Failed" {
		t.Fatalf("expected the tooltip to follow, got %q", got)
	}
	if got := header.State(); got.glyph != node.glyph || got.stage != node.stage || got.tone != node.tone {
		t.Fatalf("expected the node unchanged, got %+v", got)
	}
	header.SetState(headerReadyState("Demo Node"))
	if got := headerTooltip(window); got != "" || header.cloudArea.Visible() || header.cloud.Visible() {
		t.Fatalf("expected the cloud and its tooltip gone, got %q", got)
	}
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))

	for _, key := range headerActivationKeys {
		canvas.Focus(header.cloudArea)
		pressHeaderKey(canvas, key)
		if header.details == nil || !header.details.cloud {
			t.Fatalf("%s: expected the MQTT dialog", key)
		}
		canvas.OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
		if header.details != nil || canvas.Overlays().Top() != nil || overviewEscapes[canvas] != nil {
			t.Fatalf("%s: expected Escape to close it", key)
		}
		if canvas.Focused() != header.cloudArea {
			t.Fatalf("%s: expected the focus on the cloud, got %T", key, canvas.Focused())
		}
	}
	// The cross, Close and Escape on a button, after a click.
	for _, text := range []string{"", headerDetailsClose, headerDetailsCopy} {
		canvas.Focus(entry)
		header.cloudArea.MouseDown(&desktop.MouseEvent{})
		canvas.Unfocus()
		fynetest.Tap(header.cloudArea)
		button := detailsButton(t, window, text)
		if text == "" && button.AccessibilityLabel() != headerDetailsClose {
			t.Fatalf("expected the cross to be named, got %q", button.AccessibilityLabel())
		}
		if text == headerDetailsCopy {
			canvas.Focus(button)
			pressHeaderKey(canvas, fyne.KeyEscape)
		} else {
			fynetest.Tap(button)
		}
		if header.details != nil || canvas.Focused() != entry {
			t.Fatalf("%q: expected the dialog closed and the entry focused, got %T", text, canvas.Focused())
		}
	}
	if len(calls.opened) != 0 || calls.retries != 0 {
		t.Fatalf("expected no action, got %v and %d retries", calls.opened, calls.retries)
	}
}

func TestWindowHeaderDetailsFollowTheState(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	window.Resize(fyne.NewSize(360, 260))
	canvas := window.Canvas()
	status := headerProxyStatus(busmsg.MQTTProxyRetrying)
	header.SetState(headerProxyState(status))
	fynetest.Tap(header.cloudArea)
	d := header.details

	copyButton := detailsButton(t, window, headerDetailsCopy)
	canvas.Focus(copyButton)
	d.scroll.ScrollToOffset(fyne.NewPos(0, 40))
	if d.scroll.Offset.Y != 40 {
		t.Fatalf("expected rows which scroll, got offset %v", d.scroll.Offset.Y)
	}
	root := d.cells["Root topic"].value

	status.Root = "msh/other"
	header.SetState(headerProxyState(status))
	if header.details != d || d.cells["Root topic"].value != root {
		t.Fatal("expected the same dialog with the same rows")
	}
	if canvas.Focused() != copyButton || d.scroll.Offset.Y != 40 {
		t.Fatalf("expected the focus and the scroll position kept, got %T and %v", canvas.Focused(), d.scroll.Offset.Y)
	}
	if got := shownDetails(t, header); !strings.Contains(got, "Root topic: msh/other") {
		t.Fatalf("expected the new root, got %q", got)
	}
	if got := copiedDetails(t, window); got != shownDetails(t, header) {
		t.Fatalf("expected the shown rows copied, got %q", got)
	}

	// Another set of rows, which Copy follows.
	status.State = busmsg.MQTTProxyConnected
	header.SetState(headerProxyState(status))
	got := copiedDetails(t, window)
	if got != shownDetails(t, header) || strings.Contains(got, "Retries") || !strings.Contains(got, "Downlink: Off") {
		t.Fatalf("expected the rows of a connection, got %q", got)
	}
}

func TestWindowHeaderDetailsCloseOnAnotherSession(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	proxy := headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected))
	otherNode := proxy
	otherNode.nodeID, otherNode.nodeName = "!abcd0002", "Other Node"
	otherTarget := proxy
	otherTarget.target = "demo_0002"
	otherTransport := proxy
	otherTransport.transport, otherTransport.transportName = "IP", "IP"
	lost := describeWindowHeader(windowHeaderInput{
		Conn: headerConn(busmsg.ConnectionStateReconnecting, "demo_0001"), FailedBefore: true,
	})

	for name, tt := range map[string]struct {
		cloud bool
		next  []windowHeaderState
		open  bool
	}{
		"node: another node":      {next: []windowHeaderState{otherNode}},
		"node: another target":    {next: []windowHeaderState{otherTarget}},
		"node: another transport": {next: []windowHeaderState{otherTransport}},
		"node: another node after a loss": {
			next: []windowHeaderState{lost, otherNode},
		},
		"node: a lost connection":   {next: []windowHeaderState{lost}, open: true},
		"node: the same node again": {next: []windowHeaderState{lost, proxy}, open: true},
		"mqtt: another node":        {cloud: true, next: []windowHeaderState{otherNode}},
		"mqtt: another target":      {cloud: true, next: []windowHeaderState{otherTarget}},
		"mqtt: no cloud":            {cloud: true, next: []windowHeaderState{headerReadyState("Demo Node")}},
		"mqtt: a lost connection":   {cloud: true, next: []windowHeaderState{lost}},
	} {
		t.Run(name, func(t *testing.T) {
			header, _, window, _ := newHeaderWindow(t)
			canvas := window.Canvas()
			header.SetState(proxy)
			area := header.statusArea
			if tt.cloud {
				area = header.cloudArea
			}
			canvas.Focus(area)
			pressHeaderKey(canvas, fyne.KeyReturn)
			if header.details == nil {
				t.Fatal("expected a dialog")
			}
			for _, state := range tt.next {
				header.SetState(state)
			}
			if tt.open {
				if header.details == nil || canvas.Overlays().Top() == nil {
					t.Fatal("expected the dialog to stay")
				}

				return
			}
			if header.details != nil || canvas.Overlays().Top() != nil || overviewEscapes[canvas] != nil {
				t.Fatal("expected the dialog gone")
			}
			// The cloud's focus goes to the node's area if the cloud is gone.
			want := area
			if !area.Visible() {
				want = header.statusArea
			}
			if canvas.Focused() != want {
				t.Fatalf("unexpected focus %T", canvas.Focused())
			}
		})
	}
}

// A prompt which came up over the dialog stays when the dialog closes.
func TestWindowHeaderDetailsKeepWhatIsAbove(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	canvas := window.Canvas()
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))
	fynetest.Tap(header.cloudArea)
	field := widget.NewEntry()
	prompt := widget.NewModalPopUp(field, canvas)
	prompt.Show()
	canvas.Focus(field)

	above := canvas.Overlays().Top()
	header.SetState(headerReadyState("Demo Node"))
	if header.details != nil || !slices.Equal(canvas.Overlays().List(), []fyne.CanvasObject{above}) {
		t.Fatalf("expected the prompt alone, got %v", canvas.Overlays().List())
	}
	if canvas.Focused() != field {
		t.Fatalf("expected the prompt's focus kept, got %T", canvas.Focused())
	}
	prompt.Hide()
	if canvas.Overlays().Top() != nil {
		t.Fatal("expected the prompt to close as before")
	}
}

func TestWindowHeaderDetailsThemeAndTextSize(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	window.Resize(fyne.NewSize(1000, 700))
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))
	fynetest.Tap(header.cloudArea)
	d := header.details
	dark, size := d.icon.Resource, d.popup.Content.Size()

	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantLight, textScale: 1.5})
	header.ApplyTheme()
	if d.icon.Resource == dark {
		t.Fatal("expected the light icon")
	}
	want, _ := widgets.WindowColor(header.Theme(), widgets.WindowColorGood)
	status := d.cells["Status"].value.(*themedText)
	if status.drawn.first != toNRGBA(want) {
		t.Fatalf("expected the light color, got %v", status.drawn.first)
	}
	d.close()

	fynetest.Tap(header.cloudArea)
	larger := header.details.popup.Content.Size()
	if larger.Width <= size.Width || larger.Height <= size.Height {
		t.Fatalf("expected a larger dialog, got %v after %v", larger, size)
	}
	header.details.close()
}

// newProxyListenerHeader is a header of a connected node which follows the bus,
// with a proxy whose status is read from the given function.
func newProxyListenerHeader(
	t *testing.T, ui *uiQueue, messageBus bus.MessageBus, proxy func() busmsg.MQTTProxyStatus,
) (*windowHeader, *connectionStatusPresenter, fyne.Window) {
	t.Helper()
	dep := RuntimeDependencies{Data: DataDependencies{Bus: messageBus, CurrentMQTTProxyStatus: proxy}}
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	header := newWindowHeader(window, widgets.NewHoverTooltipManager(container.NewWithoutLayout()), windowHeaderActions{})
	window.SetContent(header)
	window.Resize(fyne.NewSize(700, 500))
	presenter := newConnectionStatusPresenter(dep, window, widget.NewLabel(""), header)
	// Without a saved status the binding reads the proxy only once.
	presenter.SetConnection(headerConn(busmsg.ConnectionStateConnected, "demo_0001"))
	stopUI, stopUpdates := bindPresentationListeners(dep, presenter, nil, nil, nil, nil)
	t.Cleanup(func() {
		stopUI()
		stopUpdates()
	})
	ui.run()

	return header, presenter, window
}

func TestPresentationListenersShowTheProxy(t *testing.T) {
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)

	connecting := headerProxyStatus(busmsg.MQTTProxyConnecting)
	connected := headerProxyStatus(busmsg.MQTTProxyConnected)
	failed := headerProxyStatus(busmsg.MQTTProxyFailed)
	var current atomic.Pointer[busmsg.MQTTProxyStatus]
	current.Store(&connecting)
	var reads atomic.Int64
	header, presenter, _ := newProxyListenerHeader(t, ui, messageBus, func() busmsg.MQTTProxyStatus {
		status := *current.Load()
		// The status changes right after the first read of the binding, which
		// must not be lost. The read before it is the presenter's own.
		if reads.Add(1) == 2 {
			current.Store(&connected)
			messageBus.Publish(bus.TopicMQTTProxyStatus, busmsg.MQTTProxyStatusChanged{})
		}

		return status
	})
	ui.waitFor(t, func() bool { return header.State().proxy == connected })

	current.Store(&failed)
	messageBus.Publish(bus.TopicMQTTProxyStatus, busmsg.MQTTProxyStatusChanged{})
	ui.waitFor(t, func() bool { return header.State().proxy == failed })

	// Disconnected, the proxy is hidden whatever it says.
	presenter.SetConnection(headerConn(busmsg.ConnectionStateDisconnected, "demo_0001"))
	if got := header.State(); got.cloud != "" || header.cloudArea.Visible() {
		t.Fatalf("expected no cloud, got %q", got.cloud)
	}
}

// A root topic which changes without subscriptions reaches an open dialog.
func TestMQTTProxyDialogFollowsTheRootTopic(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)

	var current atomic.Pointer[busmsg.MQTTProxyStatus]
	status := headerProxyStatus(busmsg.MQTTProxyConnected)
	current.Store(&status)
	header, _, window := newProxyListenerHeader(t, ui, messageBus, func() busmsg.MQTTProxyStatus {
		return *current.Load()
	})
	fynetest.Tap(header.cloudArea)

	changed := status
	changed.Root = "msh/other"
	current.Store(&changed)
	messageBus.Publish(bus.TopicMQTTProxyStatus, busmsg.MQTTProxyStatusChanged{})
	ui.waitFor(t, func() bool { return strings.Contains(shownDetails(t, header), "Root topic: msh/other") })
	if got := copiedDetails(t, window); !strings.Contains(got, "Root topic: msh/other") {
		t.Fatalf("expected the new root copied, got %q", got)
	}
}

// A login in the node's settings reaches neither the dialog nor the clipboard.
func TestMQTTProxyDialogShowsNoLogin(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	messageBus := newListenerTestBus()
	t.Cleanup(messageBus.Close)
	proxy := mqttproxy.NewService(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, true)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	proxy.Start(ctx, messageBus)
	header, _, window := newProxyListenerHeader(t, ui, messageBus, proxy.Status)

	messageBus.Publish(bus.TopicConnStatus, headerConn(busmsg.ConnectionStateConnected, "demo_0001"))
	config := &generated.ModuleConfig_MQTTConfig{ //nolint:gosec // not a real login
		Enabled: true, ProxyToClientEnabled: true,
		Address:  "mqtt://demo_user:demo_secret@broker.example.invalid",
		Username: "demo_user", Password: "demo_secret",
	}
	messageBus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{
		MQTTProxySetup: &radio.MQTTProxySetup{NodeNum: 1, Config: config},
	})
	ui.waitFor(t, func() bool { return header.State().cloud != "" })

	fynetest.Tap(header.cloudArea)
	for _, text := range []string{shownDetails(t, header), copiedDetails(t, window), header.State().fullText()} {
		if strings.Contains(text, "demo_secret") || strings.Contains(text, "demo_user") {
			t.Fatalf("a login is shown: %q", text)
		}
	}
	if got := shownDetails(t, header); !strings.Contains(got, "address in the node's MQTT settings is not valid") {
		t.Fatalf("unexpected dialog %q", got)
	}
}

// wholeRows tells whether the dialog is as high as its rows.
func wholeRows(t *testing.T, header *windowHeader) {
	t.Helper()
	d := header.details
	got, want := d.scroll.Size().Height, d.rows.MinSize().Height
	if got < want-0.01 || got > want+1 {
		t.Fatalf("expected rows of height %v shown whole, got %v", want, got)
	}
}

func TestWindowHeaderDetailsFitTheirRows(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	window.Resize(fyne.NewSize(700, 900))
	status := headerProxyStatus(busmsg.MQTTProxyConnected)
	header.SetState(headerProxyState(status))
	fynetest.Tap(header.cloudArea)
	wholeRows(t, header)
	first := header.details.rows.MinSize().Height

	// The same rows with a longer value.
	status.Root = "msh/" + strings.Repeat("demo/", 40)
	header.SetState(headerProxyState(status))
	wholeRows(t, header)
	longer := header.details.rows.MinSize().Height
	if longer <= first {
		t.Fatalf("expected a wrapped value, got height %v after %v", longer, first)
	}

	// More rows, and fewer again.
	status.Skipped = 2
	header.SetState(headerProxyState(status))
	wholeRows(t, header)
	status.Skipped, status.Root = 0, "msh/demo"
	header.SetState(headerProxyState(status))
	wholeRows(t, header)
}

func TestWindowHeaderDetailsFollowTheTextSize(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	open := func(scale float32) (*windowHeader, func()) {
		header, _, window, _ := newHeaderWindow(t)
		window.Resize(fyne.NewSize(1100, 900))
		apply := func() {
			fyne.CurrentApp().Settings().SetTheme(
				tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: scale})
			header.ApplyTheme()
		}

		return header, apply
	}
	// Geometry of an open dialog whose text size changes, against that of one
	// opened with the new size.
	geometry := func(header *windowHeader) []fyne.Size {
		d := header.details
		label := d.fixed[1]

		return []fyne.Size{d.popup.Content.Size(), label.Size(), d.icon.Size(), d.scroll.Size()}
	}
	header, apply := open(1.5)
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))
	fynetest.Tap(header.cloudArea)
	apply()
	changed := geometry(header)
	header.details.close()
	fynetest.Tap(header.cloudArea)
	if opened := geometry(header); !slices.Equal(changed, opened) {
		t.Fatalf("expected %v, got %v", opened, changed)
	}
	header.details.close()
}

func TestWindowHeaderDetailsActions(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	canvas := window.Canvas()
	header.SetState(headerReadyState("Demo Node"))
	runs, ranFor := 0, ""
	header.showDetails(headerStatusTitle, false, func(state windowHeaderState) headerDetailsView {
		view := nodeDetails(state)
		if state.connected {
			view.actions = []headerDetailAction{{
				text: "Act", tone: widgets.WindowColorText, run: func() { runs, ranFor = runs+1, state.nodeName },
			}}
		}

		return view
	}, header.statusArea)
	d := header.details

	action := detailsButton(t, window, "Act")
	fynetest.Tap(action)
	canvas.Focus(action)
	pressHeaderKey(canvas, fyne.KeySpace)
	if runs != 2 {
		t.Fatalf("expected two runs, got %d", runs)
	}
	if d.buttons.Objects[0].Position().X >= d.fixed[1].Position().X {
		t.Fatal("expected the button on the left")
	}
	// The button stays, and does what the new state says.
	header.SetState(headerReadyState("New Name"))
	fynetest.Tap(action)
	if detailsButton(t, window, "Act") != action || ranFor != "New Name" {
		t.Fatalf("expected the new action to run, ran for %q", ranFor)
	}

	lost := describeWindowHeader(windowHeaderInput{
		Conn: headerConn(busmsg.ConnectionStateReconnecting, "demo_0001"), FailedBefore: true,
	})
	// A button of Fyne drops the focus when it is pressed.
	canvas.Focus(action)
	header.SetState(lost)
	if header.details != d || len(d.buttons.Objects) != len(d.fixed) {
		t.Fatal("expected the same dialog without the button")
	}
	if canvas.Focused() != d.copyButton {
		t.Fatalf("expected the focus on Copy, got %T", canvas.Focused())
	}
	header.SetState(headerReadyState("Demo Node"))
	if detailsButton(t, window, "Act") != action || canvas.Focused() != d.copyButton {
		t.Fatal("expected the button back and the focus where it was")
	}
}

// A dialog opened before the node is known belongs to the node which appears.
func TestWindowHeaderDetailsAdoptTheNode(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, _, _ := newHeaderWindow(t)
	unknown := describeWindowHeader(windowHeaderInput{Conn: headerConn(busmsg.ConnectionStateConnected, "demo_0001")})
	header.SetState(unknown)
	fynetest.Tap(header.statusArea)
	known := headerReadyState("Demo Node")
	header.SetState(known)
	if header.details == nil {
		t.Fatal("expected the dialog to stay")
	}
	other := known
	other.nodeID, other.nodeName = "!abcd0002", "Other Node"
	header.SetState(other)
	if header.details != nil {
		t.Fatal("expected the dialog gone with another node")
	}
}

// The values of a dialog have the color of the header's text.
func TestWindowHeaderDetailsTextColor(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	status := headerProxyStatus(busmsg.MQTTProxyConnected)
	header.SetState(headerProxyState(status))
	fynetest.Tap(header.cloudArea)
	// A row which comes later has it as well.
	status.Skipped = 1
	header.SetState(headerProxyState(status))
	added := header.details.cells["Skipped"].value.(*widget.Label)
	text, _ := widgets.WindowColor(header.Theme(), widgets.WindowColorText)
	if got := added.Theme().Color(theme.ColorNameForeground, theme.VariantDark); got != text {
		t.Fatalf("new row: expected %v, got %v", text, got)
	}
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		fyne.CurrentApp().Settings().SetTheme(
			tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1})
		header.ApplyTheme()
		want, _ := widgets.WindowColor(header.Theme(), widgets.WindowColorText)
		for _, label := range []string{"Broker", "Skipped"} {
			value := header.details.cells[label].value.(*widget.Label)
			if got := value.Theme().Color(theme.ColorNameForeground, variant); got != want {
				t.Fatalf("%s: expected %v, got %v", label, want, got)
			}
		}
		cross := detailsButton(t, window, "")
		if got := cross.Theme().Color(theme.ColorNameForeground, variant); got != want {
			t.Fatalf("cross: expected %v, got %v", want, got)
		}
	}
}

func TestWindowHeaderHidesTheCloudTooltip(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerProxyState(headerProxyStatus(busmsg.MQTTProxyConnected)))
	header.cloudArea.MouseIn(&desktop.MouseEvent{})
	fynetest.Tap(header.cloudArea)
	if got := headerTooltip(window); header.details == nil || got != "" {
		t.Fatalf("expected the dialog without a tooltip, got %q", got)
	}
}

// topicCounter counts the subscriptions of a bus which are still open.
type topicCounter struct {
	bus.MessageBus
	open atomic.Int64
}

func (b *topicCounter) Subscribe(topics ...string) bus.Subscription {
	if slices.Contains(topics, bus.TopicMQTTProxyStatus) {
		b.open.Add(1)
	}

	return b.MessageBus.Subscribe(topics...)
}

func (b *topicCounter) Unsubscribe(sub bus.Subscription, topics ...string) {
	if slices.Contains(topics, bus.TopicMQTTProxyStatus) {
		b.open.Add(-1)
	}
	b.MessageBus.Unsubscribe(sub, topics...)
}

func TestPresentationListenersLeaveTheProxy(t *testing.T) {
	messageBus := &topicCounter{MessageBus: newListenerTestBus()}
	t.Cleanup(messageBus.Close)
	dep := RuntimeDependencies{Data: DataDependencies{
		Bus:                    messageBus,
		CurrentMQTTProxyStatus: func() busmsg.MQTTProxyStatus { return busmsg.MQTTProxyStatus{} },
	}}
	stopUI, stopUpdates := bindPresentationListeners(dep, nil, nil, nil, nil, nil)
	defer stopUpdates()
	if got := messageBus.open.Load(); got != 1 {
		t.Fatalf("expected a subscription, got %d", got)
	}
	stopUI()
	deadline := time.Now().Add(5 * time.Second)
	for messageBus.open.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("still subscribed after the shutdown")
		}
		time.Sleep(time.Millisecond)
	}
}
