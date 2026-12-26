package widgets

import (
	"fmt"
	"image/color"
	"math"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

type backgroundTheme struct {
	fyne.Theme
	background color.Color
}

func (t backgroundTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameBackground {
		return t.background
	}

	return t.Theme.Color(name, variant)
}

func TestWindowColor(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	dark := backgroundTheme{Theme: theme.DefaultTheme(), background: color.NRGBA{R: 0x19, G: 0x1f, B: 0x27, A: 0xff}}
	light := backgroundTheme{Theme: theme.DefaultTheme(), background: color.NRGBA{R: 0xfc, G: 0xfd, B: 0xff, A: 0xff}}
	if !IsDarkTheme(dark) || IsDarkTheme(light) {
		t.Fatalf("unexpected brightness check")
	}

	rgb := func(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
	for _, tc := range []struct {
		name        fyne.ThemeColorName
		dark, light color.NRGBA
	}{
		{WindowColorHeader, rgb(0x20, 0x2a, 0x35), rgb(0xef, 0xf4, 0xfa)},
		{WindowColorSidebar, rgb(0x14, 0x1a, 0x21), rgb(0xf3, 0xf6, 0xfb)},
		{WindowColorDivider, rgb(0x30, 0x3e, 0x4e), rgb(0xcb, 0xd6, 0xe2)},
		{WindowColorText, rgb(0xed, 0xf3, 0xfa), rgb(0x15, 0x28, 0x3b)},
		{WindowColorMuted, rgb(0xa2, 0xb5, 0xca), rgb(0x4c, 0x64, 0x7c)},
		{WindowColorAccent, rgb(0x79, 0xba, 0xff), rgb(0x16, 0x5f, 0xa8)},
		{WindowColorSelected, rgb(0x1e, 0x30, 0x45), rgb(0xdc, 0xec, 0xff)},
		{WindowColorHover, rgb(0x20, 0x2a, 0x35), rgb(0xe9, 0xf0, 0xf7)},
		{WindowColorDisabled, rgb(0x59, 0x68, 0x78), rgb(0x9a, 0xaa, 0xba)},
		{WindowColorFocusBorder, rgb(0x79, 0xba, 0xff), rgb(0x16, 0x5f, 0xa8)},
		{WindowColorButton, rgb(0x1e, 0x30, 0x45), rgb(0xdc, 0xec, 0xff)},
		{WindowColorButtonBorder, rgb(0x41, 0x66, 0x88), rgb(0x9d, 0xbd, 0xe0)},
		{WindowColorProgressTrack, rgb(0x42, 0x51, 0x65), rgb(0xcb, 0xd6, 0xe2)},
		{WindowColorGood, rgb(0x56, 0xe4, 0xae), rgb(0x08, 0x70, 0x4e)},
		{WindowColorWarn, rgb(0xff, 0xc1, 0x65), rgb(0x92, 0x50, 0x00)},
		{WindowColorBad, rgb(0xff, 0x88, 0x86), rgb(0xae, 0x34, 0x34)},
	} {
		for _, variant := range []struct {
			th   fyne.Theme
			want color.NRGBA
		}{{dark, tc.dark}, {light, tc.light}} {
			got, ok := WindowColor(variant.th, tc.name)
			if !ok || got != variant.want {
				t.Errorf("%s: got %v (%t), want %v", tc.name, got, ok, variant.want)
			}
		}
	}

	if got, ok := WindowColor(dark, theme.ColorNameForeground); ok {
		t.Errorf("expected no color for a name of Fyne's, got %v", got)
	}
}

func TestChatAuthorColor(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	if ChatAuthorColor("!a1b2c3d4") != ChatAuthorColor(" !A1B2C3D4 ") {
		t.Fatalf("expected the color not to depend on how the ID is written")
	}
	used := make(map[fyne.ThemeColorName]bool)
	for i := range 64 {
		used[ChatAuthorColor(fmt.Sprintf("!%08x", i))] = true
	}
	if len(used) != 4 {
		t.Fatalf("expected the nodes to share four colors, got %v", used)
	}
	for name := range used {
		if _, ok := WindowColor(theme.DefaultTheme(), name); !ok {
			t.Fatalf("%s is not a known color", name)
		}
	}
}

// Every text of the chat views must stay readable on what it is drawn on.
func TestChatTextContrast(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	author := []fyne.ThemeColorName{ChatColorAuthor1, ChatColorAuthor2, ChatColorAuthor3, ChatColorAuthor4}
	tones := []fyne.ThemeColorName{WindowColorText, WindowColorMuted, WindowColorAccent, WindowColorGood, WindowColorWarn, WindowColorBad}
	all := append(append([]fyne.ThemeColorName(nil), tones...), author...)
	outgoing := append(append([]fyne.ThemeColorName(nil), all...), ChatColorMetaOut)
	surfaces := map[fyne.ThemeColorName][]fyne.ThemeColorName{
		ChatColorBackground:   all,
		ChatColorBubbleIn:     all,
		ChatColorBubbleOut:    outgoing,
		ChatColorQuoteIn:      all,
		ChatColorQuoteOut:     outgoing,
		ChatColorChip:         all,
		ChatColorInput:        all,
		ChatColorNotice:       all,
		ChatColorTooltip:      all,
		ChatColorDialog:       all,
		ChatColorDialogButton: all,
		WindowColorSelected:   outgoing,
	}
	for _, variant := range []struct {
		name string
		th   fyne.Theme
	}{
		{"dark", backgroundTheme{Theme: theme.DefaultTheme(), background: color.Black}},
		{"light", backgroundTheme{Theme: theme.DefaultTheme(), background: color.White}},
	} {
		for surface, texts := range surfaces {
			for _, name := range texts {
				if got := contrast(t, variant.th, name, surface); got < 4.5 {
					t.Errorf("%s: %s on %s has a contrast of %.2f", variant.name, name, surface, got)
				}
			}
		}
	}
}

// contrast is the contrast ratio of two window colors as WCAG defines it.
func contrast(t *testing.T, th fyne.Theme, first, second fyne.ThemeColorName) float64 {
	t.Helper()
	luminance := func(name fyne.ThemeColorName) float64 {
		value, ok := WindowColor(th, name)
		if !ok {
			t.Fatalf("%s is not a known color", name)
		}
		r, g, b, _ := value.RGBA()
		channel := func(v uint32) float64 {
			c := float64(v) / 0xffff
			if c <= 0.04045 {
				return c / 12.92
			}

			return math.Pow((c+0.055)/1.055, 2.4)
		}

		return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(b)
	}
	a, b := luminance(first), luminance(second)

	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
}
