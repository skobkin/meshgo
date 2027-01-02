package ui

import (
	"context"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/landiscovery"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// hasDisconnect tells whether the open dialog offers Disconnect.
func hasDisconnect(t *testing.T, window fyne.Window) bool {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
		if button, ok := object.(*headerDialogButton); ok && button.Text == headerDisconnect {
			return true
		}
	}

	return false
}

// Disconnect is there while there is something to disconnect.
func TestWindowHeaderDisconnectByState(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	conn := func(state busmsg.ConnectionState, target string) windowHeaderState {
		return describeWindowHeader(windowHeaderInput{Conn: headerConn(state, target)})
	}
	for name, tt := range map[string]struct {
		state windowHeaderState
		want  bool
	}{
		"connected":       {headerReadyState("Demo Node"), true},
		"syncing":         {headerNodesState(45, 120), true},
		"dialing":         {conn(busmsg.ConnectionStateConnecting, "demo_0001"), true},
		"waiting":         {conn(busmsg.ConnectionStateReconnecting, "demo_0001"), true},
		"not configured":  {conn(busmsg.ConnectionStateConnecting, ""), false},
		"failed":          {headerPausedState(busmsg.ConnectionPauseFailed), false},
		"canceled":        {headerPausedState(busmsg.ConnectionPauseCanceled), false},
		"manual":          {headerPausedState(busmsg.ConnectionPauseManual), false},
		"already offline": {conn(busmsg.ConnectionStateDisconnected, "demo_0001"), false},
		"unknown":         {windowHeaderState{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			header, _, window, _ := newHeaderWindow(t)
			header.SetState(tt.state)
			header.showStatus(nil)
			if got := hasDisconnect(t, window); got != tt.want {
				t.Fatalf("expected Disconnect: %t", tt.want)
			}
			header.details.close()

			header.actions.Disconnect = nil
			header.showStatus(nil)
			if hasDisconnect(t, window) {
				t.Fatal("expected no button without the action")
			}
			header.details.close()
		})
	}
}

func TestWindowHeaderDisconnectPress(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	for name, press := range map[string]func(fyne.Canvas, *headerDialogButton){
		"mouse": func(_ fyne.Canvas, button *headerDialogButton) { fynetest.Tap(button) },
		"keyboard": func(c fyne.Canvas, button *headerDialogButton) {
			c.Focus(button)
			pressHeaderKey(c, fyne.KeySpace)
		},
	} {
		t.Run(name, func(t *testing.T) {
			header, _, window, calls := newHeaderWindow(t)
			canvas := window.Canvas()
			header.SetState(headerReadyState("Demo Node"))
			open := true
			header.actions.Disconnect = func() {
				calls.disconnects++
				open = header.details != nil || canvas.Overlays().Top() != nil
			}
			canvas.Focus(header.statusArea)
			pressHeaderKey(canvas, fyne.KeyReturn)
			button := detailsButton(t, window, headerDisconnect)
			// Each button has a container of its own, so only the places on the canvas
			// tell where it is.
			position := fyne.CurrentApp().Driver().AbsolutePositionForObject
			copyButton := detailsButton(t, window, headerDetailsCopy)
			if position(button).X+button.Size().Width > position(copyButton).X {
				t.Fatalf("expected the button left of Copy, got %v and %v", position(button), position(copyButton))
			}
			press(canvas, button)
			if calls.disconnects != 1 || open {
				t.Fatalf("expected one disconnect after the dialog, got %d, dialog open: %t", calls.disconnects, open)
			}
			if canvas.Focused() != header.statusArea || overviewEscapes[canvas] != nil {
				t.Fatalf("expected the focus back, got %T", canvas.Focused())
			}
			// The header has no state of its own.
			if header.State() != headerReadyState("Demo Node") || calls.retries != 0 {
				t.Fatalf("expected the header unchanged, got %q", header.State().fullText())
			}
			// A button of a closed dialog does nothing.
			fynetest.Tap(button)
			if calls.disconnects != 1 {
				t.Fatalf("expected no other disconnect, got %d", calls.disconnects)
			}
		})
	}
}

func TestWindowHeaderDisconnectFollowsTheState(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, calls := newHeaderWindow(t)
	canvas := window.Canvas()
	header.SetState(headerPausedState(busmsg.ConnectionPauseManual))
	header.showStatus(header.statusArea)
	d := header.details
	if hasDisconnect(t, window) {
		t.Fatal("expected no button while offline")
	}

	header.SetState(describeWindowHeader(windowHeaderInput{
		Conn: headerConn(busmsg.ConnectionStateConnecting, "demo_0001"),
	}))
	button := detailsButton(t, window, headerDisconnect)
	canvas.Focus(button)
	header.SetState(headerReadyState("Demo Node"))
	if detailsButton(t, window, headerDisconnect) != button || canvas.Focused() != button {
		t.Fatalf("expected the same button with the focus, got %T", canvas.Focused())
	}
	header.SetState(headerPausedState(busmsg.ConnectionPauseFailed))
	if header.details != d || hasDisconnect(t, window) || canvas.Focused() != d.copyButton {
		t.Fatalf("expected the dialog without the button, focus on %T", canvas.Focused())
	}

	// Another node replaces the dialog's one, which closes it.
	header.SetState(headerReadyState("Demo Node"))
	button = detailsButton(t, window, headerDisconnect)
	other := headerReadyState("Other Node")
	other.nodeID = "!abcd0002"
	header.SetState(other)
	if header.details != nil {
		t.Fatal("expected the dialog gone")
	}
	fynetest.Tap(button)
	if calls.disconnects != 0 {
		t.Fatalf("expected no disconnect, got %d", calls.disconnects)
	}
}

func TestWindowHeaderDisconnectColor(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	header.SetState(headerReadyState("Demo Node"))
	header.showStatus(nil)
	button := detailsButton(t, window, headerDisconnect)
	want, _ := widgets.WindowColor(header.Theme(), widgets.WindowColorBad)
	if got := button.Theme().Color(theme.ColorNameForeground, theme.VariantDark); got != want {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

// While manually disconnected the settings offer Connect, and no dialog comes up.
func TestConnectionPauseNoticeWhileManuallyDisconnected(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	_, _, window, _ := newHeaderWindow(t)
	retries := 0
	notice := newConnectionPauseNotice(RuntimeDependencies{
		Actions: ActionDependencies{OnRetryConnection: func() { retries++ }},
		UIHooks: UIHooks{CurrentWindow: func() fyne.Window { return window }},
	})
	status := headerConn(busmsg.ConnectionStateDisconnected, "demo_0001")
	status.Paused = busmsg.ConnectionPauseManual
	notice.Update(status)
	if !notice.button.Visible() || window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected the button without a dialog")
	}
	fynetest.Tap(notice.button)
	if retries != 1 {
		t.Fatalf("expected one retry, got %d", retries)
	}
}

// Without an address there is nothing to connect to, which is not a failure.
func TestConnectionPauseNoticeWithoutAnAddress(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	_, _, window, _ := newHeaderWindow(t)
	notice := newConnectionPauseNotice(RuntimeDependencies{
		Actions: ActionDependencies{OnRetryConnection: func() {}},
		UIHooks: UIHooks{CurrentWindow: func() fyne.Window { return window }},
	})
	status := headerConn(busmsg.ConnectionStateDisconnected, "")
	status.Paused = busmsg.ConnectionPauseNotConfigured
	notice.Update(status)
	if notice.button.Visible() || window.Canvas().Overlays().Top() != nil {
		t.Fatal("expected neither a button nor a dialog")
	}
}

// Saving doesn't end a manual disconnect, so the settings must not promise that.
func TestSettingsTabTextsWhileManuallyDisconnected(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	for name, tt := range map[string]struct {
		pause         busmsg.ConnectionPause
		hint, confirm string
	}{
		"connected": {
			busmsg.ConnectionPauseNone, saveToConnectText,
			"Changing transport will clear the local database before reconnecting. Continue?",
		},
		"manual": {
			busmsg.ConnectionPauseManual, "Save the settings, then press Connect to use the node.",
			"Changing transport will clear the local database. Continue?",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, window, _ := newHeaderWindow(t)
			current := config.Default()
			current.Connection.Host = "192.0.2.10"
			current.Connection.SerialPort = "/dev/ttyUSB0"
			dep := RuntimeDependencies{
				Data: DataDependencies{
					Config: current,
					CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
						return busmsg.ConnectionStatus{Paused: tt.pause}, true
					},
				},
				UIHooks: synchronousUIHooks(),
			}
			dep.UIHooks.CurrentWindow = func() fyne.Window { return window }
			if got := chosenNodeText(dep); got != tt.hint {
				t.Fatalf("expected %q, got %q", tt.hint, got)
			}
			tab := newSettingsTab(dep, widget.NewLabel(""))
			window.SetContent(tab)
			mustFindSelectWithOption(t, tab, transportOptionFromType(config.TransportSerial)).
				SetSelected(transportOptionFromType(config.TransportSerial))
			fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
			top := window.Canvas().Overlays().Top()
			if top == nil {
				t.Fatal("expected the confirmation")
			}
			mustFindLabelByText(t, top, tt.confirm)
		})
	}
}

// bluetoothScannerFunc is a scanner made of a function.
type bluetoothScannerFunc func(context.Context, func(DiscoveredBluetoothDevice)) error

func (f bluetoothScannerFunc) Scan(ctx context.Context, _ string, onDevice func(DiscoveredBluetoothDevice)) error {
	return f(ctx, onDevice)
}

// A node chosen in a dialog while manually offline waits for Connect.
func TestSettingsTabChosenNodeWhileManuallyDisconnected(t *testing.T) {
	skipGUIUnderRace(t)
	for name, tt := range map[string]struct {
		transport config.TransportType
		find      string
	}{
		"network":   {config.TransportIP, findLANNodeText},
		"bluetooth": {config.TransportBluetooth, "Choose node..."},
	} {
		t.Run(name, func(t *testing.T) {
			current := config.Default()
			current.Connection.Transport = tt.transport
			current.Connection.BluetoothTestingEnabled = true
			window := fynetest.NewTempWindow(t, widget.NewLabel(""))
			ui := make(chan func(), 100)
			dep := RuntimeDependencies{
				Data: DataDependencies{
					Config: current,
					CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
						return busmsg.ConnectionStatus{Paused: busmsg.ConnectionPauseManual}, true
					},
				},
				Platform: PlatformDependencies{
					ScanLAN: func(_ context.Context, onNode func(landiscovery.Node)) error {
						onNode(firstLANNode)

						return nil
					},
					BluetoothScanner: bluetoothScannerFunc(
						func(_ context.Context, onDevice func(DiscoveredBluetoothDevice)) error {
							onDevice(nearNode)

							return nil
						}),
				},
				UIHooks: UIHooks{
					CurrentWindow: func() fyne.Window { return window },
					RunOnUI:       func(fn func()) { ui <- fn },
					RunAsync:      func(fn func()) { go fn() },
				},
			}
			tab := newSettingsTab(dep, widget.NewLabel(""))
			window.SetContent(tab)
			window.Resize(fyne.NewSize(800, 600))
			mustSelectAppTabByText(t, tab, "Connection")

			fynetest.Tap(mustFindButtonByText(t, tab, tt.find))
			var list *widget.List
			for list == nil {
				select {
				case fn := <-ui:
					fn()
				case <-time.After(5 * time.Second):
					t.Fatal("no results")
				}
				for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
					if l, ok := object.(*widget.List); ok && l.Length() == 1 {
						list = l
					}
				}
			}
			list.Select(0)
			tapInDialog(t, window, "Choose")

			mustFindLabelByPrefix(t, tab, "Save the settings, then press Connect to use the node.")
		})
	}
}

func mustFindLabelByText(t *testing.T, root fyne.CanvasObject, text string) {
	t.Helper()
	var texts []string
	for _, object := range fynetest.LaidOutObjects(root) {
		if label, ok := object.(*widget.Label); ok {
			if label.Text == text {
				return
			}
			texts = append(texts, label.Text)
		}
	}
	t.Fatalf("no label %q in %q", text, texts)
}

// The row of three buttons stays within the dialog in the narrowest window.
func TestWindowHeaderDisconnectFitsTheNarrowestWindow(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	header, _, window, _ := newHeaderWindow(t)
	window.Resize(fyne.NewSize(headerMinWidth, 420))
	header.SetState(headerReadyState("Demo Node"))
	header.showStatus(nil)
	popup := header.details.popup
	if got, limit := popup.Content.Size().Width, headerMinWidth-2*headerDetailsMargin; got > limit {
		t.Fatalf("expected the dialog within %v, got %v", limit, got)
	}
}
