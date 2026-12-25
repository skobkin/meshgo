package widgets

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

func newTestNavButton(t *testing.T, onTap func()) *IconNavButton {
	t.Helper()
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	icon := fyne.NewStaticResource("icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0h24" stroke="#a2b5ca"/></svg>`))
	button := NewIconNavButton(icon, onTap)
	button.Resize(button.MinSize())

	return button
}

func TestIconNavButtonHitTargetAndIconSizes(t *testing.T) {
	button := newTestNavButton(t, nil)

	if got := button.MinSize(); got != fyne.NewSquareSize(46) {
		t.Fatalf("expected a 46 unit target, got %v", got)
	}
	for _, object := range fynetest.WidgetRenderer(button).Objects() {
		if image, ok := object.(*canvas.Image); ok {
			if image.Size() != fyne.NewSquareSize(24) || image.Position() != fyne.NewPos(11, 11) {
				t.Fatalf("expected a centered 24 unit icon, got %v at %v", image.Size(), image.Position())
			}

			return
		}
	}
	t.Fatal("expected an icon")
}

func TestIconNavButtonStatesKeepGeometry(t *testing.T) {
	button := newTestNavButton(t, nil)
	geometry := func() []fyne.Position {
		out := []fyne.Position{fyne.NewPos(button.MinSize().Width, button.MinSize().Height)}
		for _, object := range fynetest.WidgetRenderer(button).Objects() {
			out = append(out, object.Position(), fyne.NewPos(object.Size().Width, object.Size().Height))
		}

		return out
	}
	want := geometry()

	states := map[string]func(){
		"hover":    func() { button.MouseIn(nil) },
		"selected": func() { button.SetSelected(true) },
		"focus":    button.FocusGained,
		"badge":    func() { button.SetBadge(true) },
		"label":    func() { button.SetLabel("a very long label that must not widen anything") },
		"disabled": button.Disable,
	}
	for name, apply := range states {
		apply()
		got := geometry()
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s changed geometry: %v, want %v", name, got, want)
			}
		}
	}
}

func TestIconNavButtonStatesLookDifferent(t *testing.T) {
	button := newTestNavButton(t, nil)
	renderer, ok := fynetest.WidgetRenderer(button).(*iconNavButtonRenderer)
	if !ok {
		t.Fatal("unexpected renderer")
	}

	if renderer.marker.Visible() || renderer.dot.Visible() || renderer.background.StrokeWidth != 0 {
		t.Fatal("expected a plain default state")
	}
	plain := renderer.background.FillColor

	button.MouseIn(nil)
	if renderer.background.FillColor == plain {
		t.Fatal("expected a hover surface")
	}
	button.MouseOut()

	button.FocusGained()
	if renderer.background.StrokeWidth == 0 {
		t.Fatal("expected a focus outline")
	}
	button.FocusLost()

	button.SetSelected(true)
	if !renderer.marker.Visible() || renderer.background.FillColor == plain {
		t.Fatal("expected a marker and tint when selected")
	}
	if left := renderer.marker.Position().X; left != -NavButtonInset {
		t.Fatalf("expected the marker at the sidebar edge, got x=%v", left)
	}
	button.SetSelected(false)

	button.SetBadge(true)
	if !renderer.dot.Visible() || renderer.marker.Visible() || renderer.background.FillColor == plain {
		t.Fatal("expected a tint and dot, without a marker")
	}
	button.SetBadge(false)

	content := func() string { return string(renderer.icon.Resource.Content()) }
	enabled := content()

	button.MouseIn(nil)
	hovered := content()
	button.MouseOut()
	button.FocusGained()
	focused := content()
	button.FocusLost()
	if hovered == enabled || focused != hovered || content() != enabled {
		t.Fatal("expected a brighter icon on hover and focus only")
	}

	button.SetSelected(true)
	button.MouseIn(nil)
	if content() != enabled {
		t.Fatal("expected the selected artwork to stay")
	}
	button.MouseOut()
	button.SetSelected(false)

	button.Disable()
	if content() == enabled || content() == hovered {
		t.Fatal("expected a disabled icon")
	}
}

func TestIconNavButtonStateColors(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	for _, background := range []color.Color{color.Black, color.White} {
		th := backgroundTheme{Theme: theme.DefaultTheme(), background: background}
		app.Settings().SetTheme(th)
		want := func(name fyne.ThemeColorName) color.Color {
			c, _ := WindowColor(th, name)

			return c
		}
		button := NewIconNavButton(nil, nil)
		renderer, ok := fynetest.WidgetRenderer(button).(*iconNavButtonRenderer)
		if !ok {
			t.Fatal("unexpected renderer")
		}
		// The test app applies a theme in the background, so draw again.
		refresh := renderer.Refresh

		button.MouseIn(nil)
		refresh()
		if renderer.background.FillColor != want(WindowColorHover) {
			t.Fatalf("hover surface %v", renderer.background.FillColor)
		}
		button.MouseOut()

		button.FocusGained()
		button.SetSelected(true)
		refresh()
		if renderer.background.StrokeColor != want(WindowColorFocusBorder) || renderer.background.StrokeWidth != 1 {
			t.Fatalf("focus outline %v %v", renderer.background.StrokeColor, renderer.background.StrokeWidth)
		}
		if renderer.background.FillColor != want(WindowColorSelected) {
			t.Fatalf("selected surface %v", renderer.background.FillColor)
		}
		if renderer.marker.FillColor != want(WindowColorAccent) {
			t.Fatalf("marker %v", renderer.marker.FillColor)
		}
		button.SetBadge(true)
		refresh()
		if renderer.dot.FillColor != want(WindowColorGood) {
			t.Fatalf("dot %v", renderer.dot.FillColor)
		}

		button.Disable()
		refresh()
		if renderer.background.StrokeWidth != 0 || renderer.background.FillColor != color.Transparent ||
			renderer.marker.Visible() || renderer.dot.Visible() {
			t.Fatalf("expected a disabled button without outline or selected look: %+v", renderer.background)
		}
	}
}

func TestIconNavButtonKeys(t *testing.T) {
	taps := 0
	button := newTestNavButton(t, func() { taps++ })

	button.FocusGained()
	button.FocusLost()
	if taps != 0 {
		t.Fatal("focus alone must not activate")
	}
	for i, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace} {
		button.TypedKey(&fyne.KeyEvent{Name: key})
		if taps != i+1 {
			t.Fatalf("expected %s to activate", key)
		}
	}
	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	button.TypedRune(' ')
	if taps != 3 {
		t.Fatalf("expected other input to be ignored, got %d taps", taps)
	}
}

func TestIconNavButtonDisabledIsInert(t *testing.T) {
	taps := 0
	button := newTestNavButton(t, func() { taps++ })
	button.Disable()

	button.Tapped(nil)
	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})

	if taps != 0 {
		t.Fatalf("expected no activation, got %d", taps)
	}
}

func TestIconNavButtonAccessible(t *testing.T) {
	button := newTestNavButton(t, nil)
	button.SetLabel("Node settings")

	var accessible fyne.Accessible = button
	if accessible.AccessibilityLabel() != "Node settings" {
		t.Fatalf("unexpected label %q", accessible.AccessibilityLabel())
	}
	if accessible.AccessibilityRole() != fyne.AccessibleRoleButton {
		t.Fatalf("unexpected role %v", accessible.AccessibilityRole())
	}
}
