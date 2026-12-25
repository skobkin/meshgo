package ui

import (
	"fmt"
	"image"
	"image/color"
	"maps"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
)

var nodeGlyphTestAll = []resources.Glyph{
	resources.GlyphPlug, resources.GlyphBoard, resources.GlyphPower, resources.GlyphAir, resources.GlyphPin,
	resources.GlyphThermometer, resources.GlyphWind, resources.GlyphSend, resources.GlyphLogs, resources.GlyphTrace,
	resources.GlyphExternalLink, resources.GlyphStar, resources.GlyphChats, resources.GlyphNodeSettings,
}

// nodeGlyphTestCheck fails unless the image drew something, all in the color.
func nodeGlyphTestCheck(t *testing.T, label string, img image.Image, want color.Color) {
	t.Helper()
	if img == nil {
		t.Errorf("%s: not rendered", label)

		return
	}
	wanted := color.NRGBAModel.Convert(want).(color.NRGBA)
	// Antialiased edges lose some precision, so only solid pixels are compared.
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 2 }
	solid := 0
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if got.A < 0xf0 {
				continue
			}
			solid++
			if !near(got.R, wanted.R) || !near(got.G, wanted.G) || !near(got.B, wanted.B) {
				t.Errorf("%s: pixel %v, want %v", label, got, wanted)

				return
			}
		}
	}
	if solid == 0 {
		t.Errorf("%s: nothing drawn", label)
	}
}

func TestNodeGlyphsRenderInThemeColor(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := newTracerouteTestApp(t, 1)
	colorName := theme.ColorNameForeground
	for _, glyph := range nodeGlyphTestAll {
		res := newNodeGlyph(glyph, colorName)
		if _, themed := any(res).(fyne.ThemedResource); themed {
			t.Fatal("Fyne would recolor a themed resource")
		}
		drawn := canvas.NewImageFromResource(res)
		icon := widget.NewIcon(res)
		window := fynetest.NewTempWindow(t, icon)
		window.Resize(fyne.NewSize(96, 96))
		iconImage, ok := fynetest.TempWidgetRenderer(t, icon).Objects()[0].(*canvas.Image)
		if !ok {
			t.Fatal("unexpected icon object")
		}
		drawn.Resize(fyne.NewSize(48, 48))

		var names []string
		for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight, theme.VariantDark} {
			th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1}
			app.Settings().SetTheme(th)
			drawn.Refresh()
			want := th.Color(colorName, variant)
			label := string(glyph) + " variant " + map[fyne.ThemeVariant]string{theme.VariantDark: "dark", theme.VariantLight: "light"}[variant]
			nodeGlyphTestCheck(t, label+", image", drawn.Image, want)
			// The window's icon is refreshed by the theme switch alone.
			nodeGlyphTestCheck(t, label+", icon", iconImage.Image, want)
			names = append(names, res.Name())
		}
		if names[0] == names[1] || names[0] != names[2] {
			t.Errorf("%s: names don't follow the color: %v", glyph, names)
		}
	}
}

func TestNodeGlyphUsesTheNamedColor(t *testing.T) {
	newTracerouteTestApp(t, 1)
	for _, name := range []fyne.ThemeColorName{theme.ColorNameForegroundOnPrimary, theme.ColorNameWarning, theme.ColorNamePrimary} {
		img := canvas.NewImageFromResource(newNodeGlyph(resources.GlyphStar, name))
		img.Resize(fyne.NewSize(48, 48))
		img.Refresh()
		nodeGlyphTestCheck(t, string(name), img.Image, theme.Color(name))
	}
}

// nodeGlyphTestSolid is the set of fully painted pixels.
func nodeGlyphTestSolid(img image.Image) map[image.Point]bool {
	out := map[image.Point]bool{}
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			if _, _, _, alpha := img.At(x, y).RGBA(); alpha >= 0xf000 {
				out[image.Pt(x, y)] = true
			}
		}
	}

	return out
}

func TestNodeButtonGlyphFollowsState(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := newTracerouteTestApp(t, 1)
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		th := tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1}
		app.Settings().SetTheme(th)
		for _, importance := range []widget.Importance{widget.MediumImportance, widget.HighImportance} {
			enabledName := theme.ColorNameForeground
			if importance == widget.HighImportance {
				enabledName = theme.ColorNameForegroundOnPrimary
			}
			for _, glyph := range nodeGlyphTestAll {
				button := widget.NewButton("Go", nil)
				button.Importance = importance
				setNodeButtonGlyph(button, glyph)
				window := fynetest.NewTempWindow(t, button)
				window.Resize(fyne.NewSize(120, 60))
				drawn := func() image.Image {
					for _, object := range fynetest.TempWidgetRenderer(t, button).Objects() {
						if img, ok := object.(*canvas.Image); ok {
							return img.Image
						}
					}
					t.Fatal("button has no icon")

					return nil
				}
				label := fmt.Sprintf("%s variant %d importance %d", glyph, variant, importance)

				enabled := drawn()
				nodeGlyphTestCheck(t, label+" enabled", enabled, th.Color(enabledName, variant))
				button.Disable()
				setNodeButtonGlyph(button, glyph)
				disabled := drawn()
				nodeGlyphTestCheck(t, label+" disabled", disabled, th.Color(theme.ColorNameDisabled, variant))
				// Filled shapes would add painted pixels.
				if !maps.Equal(nodeGlyphTestSolid(enabled), nodeGlyphTestSolid(disabled)) {
					t.Errorf("%s: disabled shape differs", label)
				}
				button.Enable()
				setNodeButtonGlyph(button, glyph)
				nodeGlyphTestCheck(t, label+" enabled again", drawn(), th.Color(enabledName, variant))
			}
		}
	}
}
