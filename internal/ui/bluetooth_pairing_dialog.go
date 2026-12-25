package ui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/transport"
)

const (
	passkeyLength        = 6
	pairingDialogWidth   = 420
	passkeyCountdownStep = 200 * time.Millisecond
)

// bluetoothPairingPrompter asks about Bluetooth pairing in dialogs. Its methods
// are called outside of the UI thread. They must not wait for the UI thread,
// because closing the connection there waits for them.
type bluetoothPairingPrompter struct {
	window  func() fyne.Window
	runOnUI func(func())
}

var _ transport.BluetoothPrompter = (*bluetoothPairingPrompter)(nil)

func newBluetoothPairingPrompter(dep RuntimeDependencies) *bluetoothPairingPrompter {
	runOnUI := dep.UIHooks.RunOnUI
	if runOnUI == nil {
		runOnUI = fyne.Do
	}

	return &bluetoothPairingPrompter{
		window:  func() fyne.Window { return currentRuntimeWindow(dep) },
		runOnUI: runOnUI,
	}
}

func (p *bluetoothPairingPrompter) RequestPasskey(
	ctx context.Context, node transport.BluetoothNode, deadline time.Time,
) (uint32, error) {
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	answers := make(chan string, 1)
	var passkeyDialog *passkeyDialog
	p.runOnUI(func() {
		window := p.window()
		if window == nil || ctx.Err() != nil {
			cancel()

			return
		}
		passkeyDialog = newPasskeyDialog(node, window, func(answer string) { answers <- answer })
		passkeyDialog.setTimeLeft(time.Until(deadline))
		passkeyDialog.show()
	})
	defer p.runOnUI(func() {
		if passkeyDialog != nil {
			passkeyDialog.hide()
		}
	})

	ticker := time.NewTicker(passkeyCountdownStep)
	defer ticker.Stop()
	for {
		select {
		case answer := <-answers:
			passkey, ok := parsePasskey(answer)
			if !ok {
				return 0, transport.ErrPairingCanceled
			}

			return passkey, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-ticker.C:
			p.runOnUI(func() {
				if passkeyDialog != nil {
					passkeyDialog.setTimeLeft(time.Until(deadline))
				}
			})
		}
	}
}

func (p *bluetoothPairingPrompter) ConfirmForget(ctx context.Context, node transport.BluetoothNode) error {
	answers := make(chan bool, 1)
	var confirm dialog.Dialog
	p.runOnUI(func() {
		window := p.window()
		if window == nil {
			answers <- false

			return
		}
		if ctx.Err() != nil {
			return
		}
		confirm = newForgetPairingDialog(node, window, func(ok bool) {
			// Fyne also calls this when the dialog is hidden, so only the first call counts.
			select {
			case answers <- ok:
			default:
			}
		})
		confirm.Show()
	})

	select {
	case ok := <-answers:
		if !ok {
			return transport.ErrPairingCanceled
		}

		return nil
	case <-ctx.Done():
		p.runOnUI(func() {
			if confirm != nil {
				confirm.Hide()
			}
		})

		return ctx.Err()
	}
}

// passkeyDialog asks for the PIN shown by the node.
type passkeyDialog struct {
	dialog   *dialog.CustomDialog
	window   fyne.Window
	entry    *widget.Entry
	pair     *widget.Button
	timeLeft *widget.Label
	answered bool
}

// newPasskeyDialog calls onAnswer once, with an empty string if the user cancels.
func newPasskeyDialog(node transport.BluetoothNode, window fyne.Window, onAnswer func(string)) *passkeyDialog {
	d := &passkeyDialog{
		window:   window,
		entry:    widget.NewEntry(),
		timeLeft: widget.NewLabel(""),
	}
	answer := func(passkey string) {
		if d.answered {
			return
		}
		d.answered = true
		d.hide()
		onAnswer(passkey)
	}
	submit := func() {
		if _, ok := parsePasskey(d.entry.Text); ok {
			answer(d.entry.Text)
		}
	}

	d.pair = widget.NewButton("Pair", submit)
	d.pair.Importance = widget.HighImportance
	d.pair.Disable()
	d.entry.SetPlaceHolder("6-digit PIN")
	d.entry.OnChanged = func(text string) {
		if clean := cleanPasskey(text); clean != text {
			d.entry.SetText(clean)

			return
		}
		if len(text) == passkeyLength {
			d.pair.Enable()
		} else {
			d.pair.Disable()
		}
	}
	d.entry.OnSubmitted = func(string) { submit() }

	question := widget.NewLabel(fmt.Sprintf("Enter the PIN shown by %s.", bluetoothNodeTitle(node)))
	question.Wrapping = fyne.TextWrapWord
	d.dialog = dialog.NewCustomWithoutButtons(
		"Pair with the node",
		container.NewVBox(question, d.entry, d.timeLeft),
		window,
	)
	d.dialog.SetButtons([]fyne.CanvasObject{
		widget.NewButton("Cancel", func() { answer("") }),
		d.pair,
	})
	d.dialog.Resize(fyne.NewSize(pairingDialogWidth, 0))

	return d
}

func (d *passkeyDialog) show() {
	d.dialog.Show()
	d.window.Canvas().Focus(d.entry)
}

func (d *passkeyDialog) hide() {
	d.dialog.Hide()
}

func (d *passkeyDialog) setTimeLeft(left time.Duration) {
	seconds := max(0, int(math.Ceil(left.Seconds())))
	d.timeLeft.SetText(fmt.Sprintf("Time left: %d s", seconds))
}

func newForgetPairingDialog(node transport.BluetoothNode, window fyne.Window, onAnswer func(bool)) dialog.Dialog {
	message := widget.NewLabel(fmt.Sprintf(
		"The saved Bluetooth pairing with %s doesn't work. It may have been made without a PIN, or the node has been reset.\n\n"+
			"Forget it and pair again? This removes the pairing from the system.",
		bluetoothNodeTitle(node),
	))
	message.Wrapping = fyne.TextWrapWord
	confirm := dialog.NewCustomConfirm("Pairing doesn't work", "Forget and pair again", "Cancel", message, onAnswer, window)
	confirm.Resize(fyne.NewSize(pairingDialogWidth, 0))

	return confirm
}

func bluetoothNodeTitle(node transport.BluetoothNode) string {
	if name := strings.TrimSpace(node.Name); name != "" {
		return name
	}

	return node.Address
}

// cleanPasskey keeps what can be a part of a PIN, so that "123 456" can be pasted.
func cleanPasskey(text string) string {
	digits := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}

		return r
	}, text)

	return digits[:min(len(digits), passkeyLength)]
}

func parsePasskey(text string) (uint32, bool) {
	if len(text) != passkeyLength || cleanPasskey(text) != text {
		return 0, false
	}
	value, err := strconv.ParseUint(text, 10, 32)

	return uint32(value), err == nil
}
