package ui

import (
	"image/color"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type chatButtonFixture struct {
	button    *chatButton
	entry     *widget.Entry
	window    fyne.Window
	layer     *fyne.Container
	activated []fyne.Focusable
}

func newChatButtonFixture(t *testing.T, look chatButtonLook) *chatButtonFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()

	f := &chatButtonFixture{entry: widget.NewEntry(), layer: container.NewWithoutLayout()}
	f.button = newChatButton("Search", look, func(restore fyne.Focusable) {
		f.activated = append(f.activated, restore)
	})
	f.button.SetTooltips(widgets.NewHoverTooltipManager(f.layer))
	f.window = fynetest.NewTempWindow(t, container.NewStack(
		container.NewVBox(container.NewHBox(f.button), f.entry), f.layer,
	))
	f.window.Resize(fyne.NewSize(300, 200))

	return f
}

// press sends what the GLFW driver sends for one press and release.
func (f *chatButtonFixture) press(name fyne.KeyName) {
	f.button.KeyDown(&fyne.KeyEvent{Name: name})
	f.button.TypedKey(&fyne.KeyEvent{Name: name})
	if name == fyne.KeySpace {
		f.button.TypedRune(' ')
	}
	f.button.KeyUp(&fyne.KeyEvent{Name: name})
}

func TestChatButtonActivates(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSearch})

	// A click gives back the focus which the mouse press took.
	f.window.Canvas().Focus(f.entry)
	f.button.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	f.window.Canvas().Unfocus()
	f.button.MouseUp(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
	fynetest.Tap(f.button)
	if len(f.activated) != 1 || f.activated[0] != fyne.Focusable(f.entry) {
		t.Fatalf("expected the entry to get the focus back, got %v", f.activated)
	}

	f.activated = nil
	f.window.Canvas().Focus(f.button)
	for _, name := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace} {
		f.press(name)
	}
	if len(f.activated) != 3 || f.activated[0] != fyne.Focusable(f.button) {
		t.Fatalf("expected three activations, got %v", f.activated)
	}
	// Repeats of a held key come without a KeyDown.
	for _, name := range []fyne.KeyName{fyne.KeySpace, fyne.KeyReturn} {
		f.activated = nil
		f.button.KeyDown(&fyne.KeyEvent{Name: name})
		for range 3 {
			f.button.TypedKey(&fyne.KeyEvent{Name: name})
			if name == fyne.KeySpace {
				f.button.TypedRune(' ')
			}
		}
		if len(f.activated) != 1 {
			t.Fatalf("expected one activation of a held %s, got %d", name, len(f.activated))
		}
	}
}

// GLFW sends the character of Space after its key event, to what has the focus
// then.
func TestChatButtonSpaceDoesNotReachWhatGetsTheFocus(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSearch})
	f.button.activate = func(fyne.Focusable) { f.window.Canvas().Focus(f.entry) }
	f.window.Canvas().Focus(f.button)
	space := &fyne.KeyEvent{Name: fyne.KeySpace}

	f.button.KeyDown(space)
	f.window.Canvas().Focused().TypedKey(space)
	f.window.Canvas().Focused().TypedRune(' ')

	if f.window.Canvas().Focused() != fyne.Focusable(f.entry) || f.entry.Text != "" {
		t.Fatalf("expected an empty entry with the focus, got %q", f.entry.Text)
	}
}

func TestChatButtonIgnoresKeysPressedElsewhere(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSearch})
	escaped := 0
	f.button.onEscape = func() { escaped++ }

	f.button.TypedRune(' ')
	f.button.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
	f.button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	f.button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if len(f.activated) != 0 || escaped != 0 {
		t.Fatalf("got %d activations and %d Escapes", len(f.activated), escaped)
	}

	f.button.KeyDown(&fyne.KeyEvent{Name: fyne.KeyEscape})
	for range 3 {
		f.button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	}
	if escaped != 1 {
		t.Fatalf("expected one Escape of a held key, got %d", escaped)
	}
}

func TestChatButtonPassesKeysOn(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSearch})
	// Without callbacks nothing happens.
	f.press(fyne.KeyEscape)
	f.press(fyne.KeyDown)

	var escaped int
	var keys []fyne.KeyName
	f.button.onEscape = func() { escaped++ }
	f.button.onKey = func(event *fyne.KeyEvent) { keys = append(keys, event.Name) }
	f.press(fyne.KeyEscape)
	f.press(fyne.KeyDown)

	if escaped != 1 || len(keys) != 1 || keys[0] != fyne.KeyDown || len(f.activated) != 0 {
		t.Fatalf("got %d Escapes and keys %v", escaped, keys)
	}
}

func TestChatButtonDisabled(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSend})
	f.window.Canvas().Focus(f.button)

	f.button.Disable()

	if f.window.Canvas().Focused() != nil {
		t.Fatalf("expected a disabled button to lose the focus")
	}
	f.window.Canvas().Focus(f.button)
	if f.window.Canvas().Focused() != nil {
		t.Fatalf("expected a disabled button to take no focus")
	}
	fynetest.Tap(f.button)
	f.press(fyne.KeyReturn)
	if len(f.activated) != 0 {
		t.Fatalf("expected no activation, got %d", len(f.activated))
	}
	f.button.MouseIn(&desktop.MouseEvent{})
	if len(f.layer.Objects) != 1 {
		t.Fatalf("expected the tooltip of a disabled button")
	}
	f.button.MouseOut()
	if len(f.layer.Objects) != 0 {
		t.Fatalf("expected the tooltip to close")
	}

	f.button.Enable()
	fynetest.Tap(f.button)
	if len(f.activated) != 1 {
		t.Fatalf("expected an enabled button to work")
	}
}

// A pop-up hides the focus of the window under it, so the button can't give it
// up when it is disabled.
func TestChatButtonDisabledUnderAPopupDoesNotKeepTheFocus(t *testing.T) {
	open := func(f *chatButtonFixture) func() {
		return openChatPopup(f.window.Canvas(), chatAnchor{}, false, func(chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
			return widget.NewLabel("details"), nil
		}, nil)
	}
	t.Run("a chat pop-up gives it up on closing", func(t *testing.T) {
		f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSend})
		f.window.Canvas().Focus(f.button)
		closePopup := open(f)
		f.button.Disable()

		closePopup()

		if f.window.Canvas().Focused() != nil {
			t.Fatalf("expected no focus, got %v", f.window.Canvas().Focused())
		}
	})
	t.Run("another overlay, at the first key", func(t *testing.T) {
		f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSend})
		f.window.Canvas().Focus(f.button)
		overlay := widget.NewLabel("menu")
		f.window.Canvas().Overlays().Add(overlay)
		f.button.Disable()
		f.window.Canvas().Overlays().Remove(overlay)

		f.button.KeyDown(&fyne.KeyEvent{Name: fyne.KeyEscape})

		if f.window.Canvas().Focused() != nil {
			t.Fatalf("expected no focus, got %v", f.window.Canvas().Focused())
		}
	})
}

func TestChatButtonSetTooltipAndLabel(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSend})
	f.window.Canvas().Focus(f.button)
	shown := func(text string) {
		t.Helper()
		if got := renderedTexts(f.layer); !slices.Equal(got, []string{text}) {
			t.Fatalf("expected the tooltip %q, got %v", text, got)
		}
	}

	f.button.SetTooltip("Not connected")
	shown("Not connected")
	f.button.SetTooltip("Waiting for the channel list")
	shown("Waiting for the channel list")
	f.button.SetTooltip("")
	if len(f.layer.Objects) != 0 {
		t.Fatalf("expected no tooltip")
	}

	// A label is the tooltip until another one is set.
	g := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSend})
	g.window.Canvas().Focus(g.button)
	g.button.SetLabel("Send now")
	if got := renderedTexts(g.layer); !slices.Equal(got, []string{"Send now"}) || g.button.AccessibilityLabel() != "Send now" {
		t.Fatalf("unexpected tooltip %v", got)
	}
}

func TestChatButtonShowsATooltipSetWhileThePointerRestsOnIt(t *testing.T) {
	for _, name := range []string{"pointer", "focus"} {
		t.Run(name, func(t *testing.T) {
			f := newChatButtonFixture(t, chatButtonLook{Text: "Send"})
			if name == "pointer" {
				f.button.MouseIn(&desktop.MouseEvent{})
			} else {
				f.window.Canvas().Focus(f.button)
			}

			f.button.SetTooltip("Sending is paused")

			if got := renderedTexts(f.layer); !slices.Equal(got, []string{"Sending is paused"}) {
				t.Fatalf("unexpected tooltip %v", got)
			}
		})
	}
}

func TestChatButtonTooltip(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSearch})

	f.window.Canvas().Focus(f.button)
	if !slices.Contains(renderedTexts(f.layer), "Search") {
		t.Fatalf("expected the tooltip on keyboard focus")
	}
	// The focus keeps it while the pointer comes and goes.
	f.button.MouseIn(&desktop.MouseEvent{})
	f.button.MouseOut()
	if len(f.layer.Objects) != 1 {
		t.Fatalf("expected the tooltip to stay")
	}
	f.window.Canvas().Unfocus()
	if len(f.layer.Objects) != 0 {
		t.Fatalf("expected the tooltip to close")
	}
	if f.button.AccessibilityLabel() != "Search" || f.button.AccessibilityRole() != fyne.AccessibleRoleButton {
		t.Fatalf("unexpected accessible name")
	}

	f.window.Canvas().Focus(f.button)
	f.button.Hide()
	if f.window.Canvas().Focused() != nil || len(f.layer.Objects) != 0 {
		t.Fatalf("expected a hidden button to drop focus and tooltip")
	}
}

func TestChatButtonMarksKeepItsGeometry(t *testing.T) {
	for name, look := range map[string]chatButtonLook{
		"glyph":  {Glyph: resources.GlyphSearch},
		"text":   {Text: "Retry"},
		"both":   {Text: "Copy details", Glyph: resources.GlyphCopy},
		"filled": {Glyph: resources.GlyphSend, Fill: widgets.ChatColorSend, Color: widgets.ChatColorSendIcon, Size: fyne.NewSquareSize(40)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newChatButtonFixture(t, look)
			geometry := func() []fyne.CanvasObject { return fynetest.WidgetRenderer(f.button).Objects() }
			type box struct {
				position fyne.Position
				size     fyne.Size
			}
			measure := func() (out []box) {
				out = append(out, box{size: f.button.MinSize()})
				for _, object := range geometry() {
					out = append(out, box{object.Position(), object.Size()})
				}

				return out
			}
			before := measure()

			f.button.MouseIn(&desktop.MouseEvent{})
			f.button.MouseDown(&desktop.MouseEvent{Button: desktop.MouseButtonPrimary})
			f.window.Canvas().Focus(f.button)

			after := measure()
			if len(before) != len(after) {
				t.Fatalf("objects changed")
			}
			for i := range before {
				if before[i] != after[i] {
					t.Fatalf("geometry changed: %v to %v", before[i], after[i])
				}
			}
			if look.Size != (fyne.Size{}) && f.button.MinSize() != look.Size {
				t.Fatalf("expected the size to be taken, got %v", f.button.MinSize())
			}
		})
	}
}

func TestChatButtonFollowsAThemeChangeWhileHidden(t *testing.T) {
	f := newChatButtonFixture(t, chatButtonLook{Glyph: resources.GlyphSearch, Text: "Find"})
	drawn := func() (image string, text *canvas.Text) {
		for _, object := range fynetest.WidgetRenderer(f.button).Objects() {
			switch o := object.(type) {
			case *canvas.Image:
				image = o.Resource.Name()
			case *canvas.Text:
				text = o
			}
		}

		return image, text
	}
	before, text := drawn()
	textColor := text.Color
	f.button.Hide()
	f.window.SetContent(widget.NewLabel("elsewhere"))

	fyne.CurrentApp().Settings().SetTheme(backgroundTheme{Theme: theme.DefaultTheme(), background: color.White})
	f.button.Show()

	if after, text := drawn(); after == before || text.Color == textColor {
		t.Fatalf("expected new colors, got %s and %v", after, text.Color)
	}
}
