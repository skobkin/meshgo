package widgets

import (
	"image/color"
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
