package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/transport"
)

var pairingTestNode = transport.BluetoothNode{Name: "Meshtastic_1a2b", Address: "AA:BB:CC:DD:EE:FF"}

func TestParsePasskey(t *testing.T) {
	tests := []struct {
		text string
		want uint32
		ok   bool
	}{
		{text: "123456", want: 123456, ok: true},
		{text: "000042", want: 42, ok: true},
		{text: "000000", want: 0, ok: true},
		{text: ""},
		{text: "12345"},
		{text: "1234567"},
		{text: "12 456"},
		{text: "+12345"},
		{text: "١٢٣٤٥٦"},
	}
	for _, tc := range tests {
		if got, ok := parsePasskey(tc.text); got != tc.want || ok != tc.ok {
			t.Errorf("parsePasskey(%q) = %d, %t, want %d, %t", tc.text, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCleanPasskey(t *testing.T) {
	for text, want := range map[string]string{"123 456": "123456", "a1b2": "12", "12345678": "123456", "": ""} {
		if got := cleanPasskey(text); got != want {
			t.Errorf("cleanPasskey(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestSentence(t *testing.T) {
	for text, want := range map[string]string{"": "", "pairing timed out": "Pairing timed out.", "Done.": "Done.", "я": "Я."} {
		if got := sentence(text); got != want {
			t.Errorf("sentence(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestPasskeyDialog(t *testing.T) {
	skipGUIUnderRace(t)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	var answers []string
	d := newPasskeyDialog(pairingTestNode, window, func(answer string) { answers = append(answers, answer) })
	d.show()

	d.entry.SetText("00 12")
	d.entry.OnSubmitted(d.entry.Text)
	if d.entry.Text != "0012" || !d.pair.Disabled() || len(answers) != 0 {
		t.Fatalf("incomplete PIN %q: button disabled %t, answers %v", d.entry.Text, d.pair.Disabled(), answers)
	}
	d.entry.SetText("001234")
	fynetest.Tap(d.pair)
	d.entry.OnSubmitted(d.entry.Text)
	if len(answers) != 1 || answers[0] != "001234" {
		t.Fatalf("unexpected answers: %v", answers)
	}
	d.setTimeLeft(-time.Second)
	if d.timeLeft.Text != "Time left: 0 s" {
		t.Fatalf("unexpected countdown: %q", d.timeLeft.Text)
	}
}

func TestBluetoothPairingPrompter(t *testing.T) {
	skipGUIUnderRace(t)
	tests := []struct {
		name    string
		timeout time.Duration
		button  string
		ask     func(ctx context.Context, p *bluetoothPairingPrompter) error
		want    error
	}{
		{name: "PIN canceled", button: "Cancel", want: transport.ErrPairingCanceled, ask: askPasskey(time.Minute)},
		{name: "PIN deadline", want: context.DeadlineExceeded, ask: askPasskey(50 * time.Millisecond)},
		{name: "PIN not needed anymore", timeout: 50 * time.Millisecond, want: context.DeadlineExceeded, ask: askPasskey(time.Minute)},
		{name: "forget confirmed", button: "Forget and pair again", ask: askForget},
		{name: "forget canceled", button: "Cancel", want: transport.ErrPairingCanceled, ask: askForget},
		{name: "forget not needed anymore", timeout: 50 * time.Millisecond, want: context.DeadlineExceeded, ask: askForget},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			window := fynetest.NewTempWindow(t, widget.NewLabel(""))
			// The test plays the UI thread.
			ui := make(chan func(), 100)
			prompter := &bluetoothPairingPrompter{
				window:  func() fyne.Window { return window },
				runOnUI: func(fn func()) { ui <- fn },
			}
			timeout := tc.timeout
			if timeout == 0 {
				timeout = 10 * time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- tc.ask(ctx, prompter) }()

			(<-ui)()
			if window.Canvas().Overlays().Top() == nil {
				t.Fatal("no dialog was shown")
			}
			if tc.button != "" {
				tapInDialog(t, window, tc.button)
			}
			if err := <-result; !errors.Is(err, tc.want) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			for len(ui) > 0 {
				(<-ui)()
			}
			if window.Canvas().Overlays().Top() != nil {
				t.Fatal("the dialog is still open")
			}
		})
	}
}

func askPasskey(limit time.Duration) func(context.Context, *bluetoothPairingPrompter) error {
	return func(ctx context.Context, p *bluetoothPairingPrompter) error {
		_, err := p.RequestPasskey(ctx, pairingTestNode, time.Now().Add(limit))

		return err
	}
}

func askForget(ctx context.Context, p *bluetoothPairingPrompter) error {
	return p.ConfirmForget(ctx, pairingTestNode)
}

func TestConnectionPauseNotice(t *testing.T) {
	skipGUIUnderRace(t)
	window := fynetest.NewTempWindow(t, widget.NewLabel(""))
	retries := 0
	notice := newConnectionPauseNotice(RuntimeDependencies{
		Actions: ActionDependencies{OnRetryConnection: func() { retries++ }},
		UIHooks: UIHooks{CurrentWindow: func() fyne.Window { return window }},
	})
	expect := func(step string, button, dialogShown bool) {
		t.Helper()
		if notice.button.Visible() != button || (window.Canvas().Overlays().Top() != nil) != dialogShown {
			t.Fatalf("%s: button visible %t, dialog shown %t", step, notice.button.Visible(), !dialogShown)
		}
	}
	expect("start", false, false)

	paused := busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateDisconnected, Err: "pairing timed out",
		Paused: busmsg.ConnectionPauseFailed, Timestamp: time.Now(),
	}
	notice.Update(paused)
	expect("paused", true, true)
	tapInDialog(t, window, "Close")
	notice.Update(paused)
	expect("same status again", true, false)
	fynetest.Tap(notice.button)

	notice.Update(busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting})
	expect("connecting", false, false)

	paused.Timestamp = paused.Timestamp.Add(time.Second)
	notice.Update(paused)
	tapInDialog(t, window, connectAgainText)
	if retries != 2 {
		t.Fatalf("retried %d times, want 2", retries)
	}

	paused.Paused = busmsg.ConnectionPauseCanceled
	paused.Timestamp = paused.Timestamp.Add(time.Second)
	notice.Update(paused)
	expect("canceled by the user", true, false)

	offered := busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateReconnecting, Err: "dropped", OfferRetry: true, Timestamp: time.Now(),
	}
	notice.Update(offered)
	expect("retry offered", true, false)
	fynetest.Tap(notice.button)
	if retries != 3 {
		t.Fatalf("retried %d times, want 3", retries)
	}
	notice.Update(busmsg.ConnectionStatus{State: busmsg.ConnectionStateReconnecting, Err: "out of range"})
	expect("nothing to offer", false, false)
}

func skipGUIUnderRace(t *testing.T) {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
}

// tapInDialog taps a button of the open dialog.
func tapInDialog(t *testing.T, window fyne.Window, text string) {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
		if button, ok := object.(*widget.Button); ok && button.Text == text {
			fynetest.Tap(button)

			return
		}
	}
	t.Fatalf("the dialog has no button %q", text)
}
