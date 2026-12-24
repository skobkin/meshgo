package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func TestDefaultReactionEmojis_ListContract(t *testing.T) {
	// The picker exposes a curated 10-emoji strip; the exact set is
	// part of the UI contract, not just a stylistic choice. Locking the
	// count and the two emoji swaps requested in the issue thread
	// (🫡 replaces ✨, 🤷‍♂️ replaces ❓) prevents accidental drift.
	if got, want := len(defaultReactionEmojis), 10; got != want {
		t.Fatalf("expected %d emojis, got %d (%v)", want, got, defaultReactionEmojis)
	}

	seen := make(map[string]struct{}, len(defaultReactionEmojis))
	for _, emoji := range defaultReactionEmojis {
		if emoji == "" {
			t.Fatalf("defaultReactionEmojis contains an empty entry")
		}
		if _, dup := seen[emoji]; dup {
			t.Fatalf("defaultReactionEmojis contains duplicate entry %q", emoji)
		}
		seen[emoji] = struct{}{}
	}

	for _, must := range []string{"🫡", "🤷‍♂️"} {
		if _, ok := seen[must]; !ok {
			t.Fatalf("expected defaultReactionEmojis to include %q", must)
		}
	}
	for _, banned := range []string{"✨", "❓"} {
		if _, ok := seen[banned]; ok {
			t.Fatalf("defaultReactionEmojis must not include %q (replaced per issue #51)", banned)
		}
	}
}

func TestNewReactionPickerContent_TenButtons(t *testing.T) {
	content := newReactionPickerContent(nil)

	cont, ok := content.(*fyne.Container)
	if !ok {
		t.Fatalf("expected *fyne.Container, got %T", content)
	}
	if got, want := len(cont.Objects), len(defaultReactionEmojis); got != want {
		t.Fatalf("expected %d children, got %d", want, got)
	}
	for i, child := range cont.Objects {
		btn, ok := child.(*widget.Button)
		if !ok {
			t.Fatalf("child %d: expected *widget.Button, got %T", i, child)
		}
		if btn.Text != defaultReactionEmojis[i] {
			t.Fatalf("child %d: expected text %q, got %q", i, defaultReactionEmojis[i], btn.Text)
		}
		if btn.Importance != widget.LowImportance {
			t.Fatalf("child %d: expected LowImportance, got %v", i, btn.Importance)
		}
	}
}

func TestNewReactionPickerContent_InvokesCallbackWithEmoji(t *testing.T) {
	var picked []string
	content := newReactionPickerContent(func(emoji string) {
		picked = append(picked, emoji)
	})

	cont, ok := content.(*fyne.Container)
	if !ok {
		t.Fatalf("expected *fyne.Container, got %T", content)
	}

	for i, child := range cont.Objects {
		btn := child.(*widget.Button)
		// Invoke the registered tap closure directly. This is the
		// same callback Fyne dispatches for a real click.
		btn.OnTapped()
		if got := picked[len(picked)-1]; got != defaultReactionEmojis[i] {
			t.Fatalf("button %d: expected callback to receive %q, got %q", i, defaultReactionEmojis[i], got)
		}
	}
	if got, want := len(picked), len(defaultReactionEmojis); got != want {
		t.Fatalf("expected %d picks, got %d", want, got)
	}
}

func TestNewReactionPickerContent_NilCallback(t *testing.T) {
	// Constructing the picker with a nil callback must not panic, and
	// tapping a button afterwards must be a no-op.
	content := newReactionPickerContent(nil)
	cont := content.(*fyne.Container)
	for _, child := range cont.Objects {
		btn := child.(*widget.Button)
		btn.OnTapped() // should not panic
	}
}

func TestShowReactionPicker_NilCanvasIsNoOp(t *testing.T) {
	// A nil canvas must not panic and must not invoke the callback.
	called := false
	showReactionPicker(nil, fyne.NewPos(0, 0), func(string) {
		called = true
	})
	if called {
		t.Fatalf("expected callback not to fire with nil canvas")
	}
}

func TestReactionPickerPosition(t *testing.T) {
	edge := theme.Padding()
	canvasSize := fyne.NewSize(800, 600)
	pickerSize := fyne.NewSize(300, 50)

	tests := []struct {
		name   string
		anchor fyne.Position
		picker fyne.Size
		want   fyne.Position
	}{
		{name: "fits at anchor", anchor: fyne.NewPos(100, 200), picker: pickerSize, want: fyne.NewPos(100, 200)},
		{name: "clamps right edge", anchor: fyne.NewPos(700, 200), picker: pickerSize, want: fyne.NewPos(800-300-edge, 200)},
		{name: "clamps bottom edge", anchor: fyne.NewPos(100, 590), picker: pickerSize, want: fyne.NewPos(100, 600-50-edge)},
		{name: "clamps left and top", anchor: fyne.NewPos(-40, -10), picker: pickerSize, want: fyne.NewPos(edge, edge)},
		{name: "keeps margin at origin", anchor: fyne.NewPos(0, 0), picker: pickerSize, want: fyne.NewPos(edge, edge)},
		{name: "wider than canvas", anchor: fyne.NewPos(100, 200), picker: fyne.NewSize(900, 50), want: fyne.NewPos(0, 200)},
		{name: "taller than canvas", anchor: fyne.NewPos(100, 200), picker: fyne.NewSize(300, 700), want: fyne.NewPos(100, 0)},
		{name: "no room for margins", anchor: fyne.NewPos(100, 200), picker: fyne.NewSize(798, 50), want: fyne.NewPos(2, 200)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reactionPickerPosition(tt.anchor, tt.picker, canvasSize); got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

func TestShowReactionPicker_StaysInsideCanvas(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	defer app.Quit()
	window := fynetest.NewTempWindow(t, widget.NewLabel("chat"))
	window.Resize(fyne.NewSize(800, 600))
	fyneCanvas := window.Canvas()

	showReactionPicker(fyneCanvas, fyne.NewPos(790, 590), nil)

	// The overlay is an internal Fyne container; its only object is the pop-up.
	overlay, ok := fyneCanvas.Overlays().Top().(fyne.Widget)
	if !ok {
		t.Fatalf("expected an overlay widget, got %T", fyneCanvas.Overlays().Top())
	}
	popup, ok := fynetest.WidgetRenderer(overlay).Objects()[0].(*widget.PopUp)
	if !ok {
		t.Fatalf("expected the overlay to hold a *widget.PopUp")
	}
	pos, size, canvasSize := popup.Content.Position(), popup.Content.MinSize(), fyneCanvas.Size()
	popupPos := popup.Position()
	right := popupPos.X + pos.X + size.Width
	bottom := popupPos.Y + pos.Y + size.Height
	if right > canvasSize.Width || bottom > canvasSize.Height {
		t.Fatalf("picker overflows canvas %v: right=%v bottom=%v", canvasSize, right, bottom)
	}
}
