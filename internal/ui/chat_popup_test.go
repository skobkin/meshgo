package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

type chatPopupFixture struct {
	window   fyne.Window
	entry    *widget.Entry
	controls chatPopupControls
	button   *chatButton
	content  fyne.CanvasObject
	closed   int
	close    func()
	escaped  int // Escape which reached the window itself
}

func newChatPopupFixture(t *testing.T) *chatPopupFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()

	f := &chatPopupFixture{entry: widget.NewEntry()}
	f.window = fynetest.NewTempWindow(t, container.NewVBox(f.entry))
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(400, 300))
	f.window.Canvas().SetOnTypedKey(func(*fyne.KeyEvent) { f.escaped++ })
	f.window.Canvas().Focus(f.entry)

	return f
}

func (f *chatPopupFixture) open(at chatAnchor, takeFocus bool, size fyne.Size) {
	f.close = openChatPopup(f.window.Canvas(), at, takeFocus, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		f.controls = controls
		f.button = newChatButton("Close", chatButtonLook{Text: "Close"}, func(fyne.Focusable) { controls.Close() })
		f.button.onEscape = controls.Close
		space := canvas.NewRectangle(nil)
		space.SetMinSize(size)
		f.content = container.NewStack(space, container.NewVBox(f.button))

		return f.content, f.button
	}, func() { f.closed++ })
}

func (f *chatPopupFixture) overlays() int {
	return len(f.window.Canvas().Overlays().List())
}

// bounds is where the pop-up's face is on the canvas.
func (f *chatPopupFixture) bounds(t *testing.T) (fyne.Position, fyne.Size) {
	t.Helper()
	popup, ok := f.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		t.Fatalf("no pop-up")
	}

	return popup.frame.Position(), popup.frame.Size()
}

func (f *chatPopupFixture) assertClosed(t *testing.T) {
	t.Helper()
	if f.overlays() != 0 || f.closed != 1 {
		t.Fatalf("expected it closed once, got %d overlays and %d calls", f.overlays(), f.closed)
	}
	if f.window.Canvas().Focused() != fyne.Focusable(f.entry) {
		t.Fatalf("expected the focus under the pop-up again, got %v", f.window.Canvas().Focused())
	}
	f.close()
	f.close()
	if f.closed != 1 {
		t.Fatalf("expected one call, got %d", f.closed)
	}
}

var chatPopupTestAnchor = chatAnchor{Position: fyne.NewPos(100, 40), Size: fyne.NewSize(60, 20)}

func TestChatPopupClosesOnAClickOutside(t *testing.T) {
	f := newChatPopupFixture(t)
	f.open(chatPopupTestAnchor, false, fyne.NewSize(150, 80))
	position, size := f.bounds(t)

	// A click on the face itself keeps it open.
	fynetest.TapCanvas(f.window.Canvas(), position.AddXY(size.Width-3, size.Height-3))
	if f.overlays() != 1 || f.closed != 0 {
		t.Fatalf("a click inside closed the pop-up")
	}
	fynetest.TapCanvas(f.window.Canvas(), fyne.NewPos(390, 290))

	f.assertClosed(t)
}

func TestChatPopupClosesByEscape(t *testing.T) {
	t.Run("with nothing focused", func(t *testing.T) {
		f := newChatPopupFixture(t)
		f.open(chatPopupTestAnchor, false, fyne.NewSize(150, 80))
		if f.window.Canvas().Focused() != nil {
			t.Fatalf("expected the pop-up not to take the focus")
		}

		f.window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})

		f.assertClosed(t)
		// The window's own handler is back.
		f.window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
		if f.escaped != 1 {
			t.Fatalf("expected the window's handler, got %d", f.escaped)
		}
	})
	t.Run("with the focus inside", func(t *testing.T) {
		f := newChatPopupFixture(t)
		f.open(chatPopupTestAnchor, true, fyne.NewSize(150, 80))
		if f.window.Canvas().Focused() != fyne.Focusable(f.button) {
			t.Fatalf("expected the pop-up to take the focus, got %v", f.window.Canvas().Focused())
		}

		f.button.KeyDown(&fyne.KeyEvent{Name: fyne.KeyEscape})
		f.window.Canvas().Focused().TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})

		f.assertClosed(t)
		if f.button.focused {
			t.Fatalf("expected the button to have lost the focus")
		}
	})
}

// keyCanvas is a desktop canvas, which the test one is not.
type keyCanvas struct {
	fyne.Canvas

	down, up func(*fyne.KeyEvent)
}

func (c *keyCanvas) OnKeyDown() func(*fyne.KeyEvent)     { return c.down }
func (c *keyCanvas) SetOnKeyDown(f func(*fyne.KeyEvent)) { c.down = f }
func (c *keyCanvas) OnKeyUp() func(*fyne.KeyEvent)       { return c.up }
func (c *keyCanvas) SetOnKeyUp(f func(*fyne.KeyEvent))   { c.up = f }

var _ desktop.Canvas = (*keyCanvas)(nil)

// Repeats of a held Escape, which closed something else, must not close the
// pop-up.
func TestChatPopupActsOnAPressOfEscapeOnly(t *testing.T) {
	f := newChatPopupFixture(t)
	downs := 0
	window := &keyCanvas{Canvas: f.window.Canvas(), down: func(*fyne.KeyEvent) { downs++ }}
	closed := 0
	openChatPopup(window, chatPopupTestAnchor, false, func(chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		return widget.NewLabel("details"), nil
	}, func() { closed++ })
	escape := &fyne.KeyEvent{Name: fyne.KeyEscape}

	window.OnTypedKey()(escape)
	if closed != 0 {
		t.Fatalf("a repeat closed the pop-up")
	}

	window.down(escape)
	window.OnTypedKey()(escape)
	if closed != 1 || downs != 1 {
		t.Fatalf("expected it closed by a press, got %d calls; the window saw %d", closed, downs)
	}
	window.down(escape)
	if downs != 2 {
		t.Fatalf("expected the window's handler back")
	}
}

func TestChatPopupPadding(t *testing.T) {
	inset := func(padding float32) float32 {
		f := newChatPopupFixture(t)
		var content fyne.CanvasObject
		openChatPopup(f.window.Canvas(), chatPopupTestAnchor, false, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
			if padding > 0 {
				controls.SetPadding(padding)
			}
			content = widget.NewLabel("details")

			return content, nil
		}, nil)
		_, size := f.bounds(t)

		return (size.Width - content.Size().Width) / 2
	}

	if got := inset(0); got != theme.Padding() {
		t.Fatalf("expected a compact pop-up, got %v", got)
	}
	if got := inset(16); got != 16 {
		t.Fatalf("expected 16, got %v", got)
	}
}

func TestChatPopupClosesFromItsContentAndByTheOpener(t *testing.T) {
	f := newChatPopupFixture(t)
	f.open(chatPopupTestAnchor, false, fyne.NewSize(150, 80))
	fynetest.Tap(f.button)
	f.assertClosed(t)

	f = newChatPopupFixture(t)
	f.open(chatPopupTestAnchor, false, fyne.NewSize(150, 80))
	f.close()
	f.assertClosed(t)
}

func TestChatPopupTooltipsAreAboveIt(t *testing.T) {
	f := newChatPopupFixture(t)
	f.open(chatPopupTestAnchor, false, fyne.NewSize(150, 80))
	f.button.SetTooltip("Close it")
	f.button.SetTooltips(f.controls.Tooltips)

	f.window.Canvas().Focus(f.button)

	popup := f.window.Canvas().Overlays().Top().(*chatPopup)
	assertRenderedText(t, popup.layer, "Close it", true)
}

func TestChatPopupStaysInTheCanvas(t *testing.T) {
	tests := []struct {
		name    string
		at      fyne.Position
		content fyne.Size
		check   func(position fyne.Position, size fyne.Size, at fyne.Position) bool
	}{
		{name: "below", at: fyne.NewPos(100, 40), content: fyne.NewSize(150, 80), check: func(p fyne.Position, _ fyne.Size, at fyne.Position) bool {
			return p.Y >= at.Y+20 && p.X == at.X
		}},
		{name: "above", at: fyne.NewPos(100, 250), content: fyne.NewSize(150, 80), check: func(p fyne.Position, s fyne.Size, at fyne.Position) bool {
			return p.Y+s.Height <= at.Y
		}},
		{name: "at the right edge", at: fyne.NewPos(380, 40), content: fyne.NewSize(150, 80), check: func(p fyne.Position, s fyne.Size, _ fyne.Position) bool {
			return p.X+s.Width <= 400
		}},
		{name: "larger than the canvas", at: fyne.NewPos(200, 150), content: fyne.NewSize(900, 900), check: func(_ fyne.Position, s fyne.Size, _ fyne.Position) bool {
			return s.Width >= 350 && s.Height >= 250
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatPopupFixture(t)
			check := func(change string) {
				t.Helper()
				p, s := f.bounds(t)
				canvasSize := f.window.Canvas().Size()
				if p.X < 0 || p.Y < 0 || p.X+s.Width > canvasSize.Width || p.Y+s.Height > canvasSize.Height {
					t.Fatalf("%s: outside the canvas: %v %v", change, p, s)
				}
			}
			f.open(chatAnchor{Position: tc.at, Size: fyne.NewSize(60, 20)}, false, tc.content)
			check("opening")
			if p, s := f.bounds(t); !tc.check(p, s, tc.at) {
				t.Fatalf("unexpected place: %v %v", p, s)
			}
			f.window.Resize(fyne.NewSize(200, 150))
			check("a smaller window")
		})
	}
}

// The repeats of a held Escape, which closed a pop-up, reach the canvas. They
// must not go on to what is under it.
func TestCanvasEscapeFallbackActsOnAPressOnly(t *testing.T) {
	f := newChatPopupFixture(t)
	window := &keyCanvas{Canvas: f.window.Canvas()}
	fallbacks := 0
	addCanvasEscapeHandler(window, func() { fallbacks++ })
	t.Cleanup(func() { delete(escapePresses, window) })
	closed := 0
	openChatPopup(window, chatPopupTestAnchor, false, func(chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		return widget.NewLabel("details"), nil
	}, func() { closed++ })
	escape := &fyne.KeyEvent{Name: fyne.KeyEscape}

	window.down(escape)
	window.OnTypedKey()(escape)
	window.OnTypedKey()(escape)
	window.OnTypedKey()(escape)
	if closed != 1 || fallbacks != 0 || f.escaped != 2 {
		t.Fatalf("closed %d, fallback %d, window %d", closed, fallbacks, f.escaped)
	}

	window.down(escape)
	window.OnTypedKey()(escape)
	if fallbacks != 1 {
		t.Fatalf("expected a new press to reach the fallback, got %d", fallbacks)
	}
}

func TestChatPopupClosesThoseAboveIt(t *testing.T) {
	f := newChatPopupFixture(t)
	window := &keyCanvas{Canvas: f.window.Canvas()}
	var closed []string
	open := func(name string) func() {
		return openChatPopup(window, chatPopupTestAnchor, false, func(chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
			return widget.NewLabel(name), nil
		}, func() { closed = append(closed, name) })
	}
	closeA := open("A")
	closeB := open("B")

	closeA()
	if !slices.Equal(closed, []string{"B", "A"}) || f.overlays() != 0 {
		t.Fatalf("expected B and then A closed, got %v", closed)
	}

	open("C")
	closeB()
	escape := &fyne.KeyEvent{Name: fyne.KeyEscape}
	window.down(escape)
	window.OnTypedKey()(escape)
	if !slices.Equal(closed, []string{"B", "A", "C"}) || window.down != nil {
		t.Fatalf("expected C closed and the handlers restored, got %v", closed)
	}
}
