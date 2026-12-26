package widgets

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Color names of the shared window surfaces, next to Fyne's own. Only
// WindowColor knows them, so they don't work with Fyne's widgets.
const (
	WindowColorContent       fyne.ThemeColorName = "meshgoWindowContent"
	WindowColorHeader        fyne.ThemeColorName = "meshgoWindowHeader"
	WindowColorSidebar       fyne.ThemeColorName = "meshgoWindowSidebar"
	WindowColorDivider       fyne.ThemeColorName = "meshgoWindowDivider"
	WindowColorText          fyne.ThemeColorName = "meshgoWindowText"
	WindowColorMuted         fyne.ThemeColorName = "meshgoWindowMuted"
	WindowColorAccent        fyne.ThemeColorName = "meshgoWindowAccent"
	WindowColorSelected      fyne.ThemeColorName = "meshgoWindowSelected"
	WindowColorHover         fyne.ThemeColorName = "meshgoWindowHover"
	WindowColorDisabled      fyne.ThemeColorName = "meshgoWindowDisabled"
	WindowColorFocusBorder   fyne.ThemeColorName = "meshgoWindowFocusBorder"
	WindowColorButton        fyne.ThemeColorName = "meshgoWindowButton"
	WindowColorButtonBorder  fyne.ThemeColorName = "meshgoWindowButtonBorder"
	WindowColorProgressTrack fyne.ThemeColorName = "meshgoWindowProgressTrack"
	WindowColorGood          fyne.ThemeColorName = "meshgoWindowGood"
	WindowColorWarn          fyne.ThemeColorName = "meshgoWindowWarn"
	WindowColorBad           fyne.ThemeColorName = "meshgoWindowBad"
	WindowColorLocalBorder   fyne.ThemeColorName = "meshgoWindowLocalBorder"
)

var windowColors = map[fyne.ThemeColorName]struct{ dark, light color.NRGBA }{
	WindowColorContent:       {opaque(0x19, 0x1f, 0x27), opaque(0xfc, 0xfd, 0xff)},
	WindowColorHeader:        {opaque(0x20, 0x2a, 0x35), opaque(0xef, 0xf4, 0xfa)},
	WindowColorSidebar:       {opaque(0x14, 0x1a, 0x21), opaque(0xf3, 0xf6, 0xfb)},
	WindowColorDivider:       {opaque(0x30, 0x3e, 0x4e), opaque(0xcb, 0xd6, 0xe2)},
	WindowColorText:          {opaque(0xed, 0xf3, 0xfa), opaque(0x15, 0x28, 0x3b)},
	WindowColorMuted:         {opaque(0xa2, 0xb5, 0xca), opaque(0x4c, 0x64, 0x7c)},
	WindowColorAccent:        {opaque(0x79, 0xba, 0xff), opaque(0x16, 0x5f, 0xa8)},
	WindowColorSelected:      {opaque(0x1e, 0x30, 0x45), opaque(0xdc, 0xec, 0xff)},
	WindowColorHover:         {opaque(0x20, 0x2a, 0x35), opaque(0xe9, 0xf0, 0xf7)},
	WindowColorDisabled:      {opaque(0x59, 0x68, 0x78), opaque(0x9a, 0xaa, 0xba)},
	WindowColorFocusBorder:   {opaque(0x79, 0xba, 0xff), opaque(0x16, 0x5f, 0xa8)},
	WindowColorButton:        {opaque(0x1e, 0x30, 0x45), opaque(0xdc, 0xec, 0xff)},
	WindowColorButtonBorder:  {opaque(0x41, 0x66, 0x88), opaque(0x9d, 0xbd, 0xe0)},
	WindowColorProgressTrack: {opaque(0x42, 0x51, 0x65), opaque(0xcb, 0xd6, 0xe2)},
	WindowColorGood:          {opaque(0x56, 0xe4, 0xae), opaque(0x08, 0x70, 0x4e)},
	WindowColorWarn:          {opaque(0xff, 0xc1, 0x65), opaque(0x92, 0x50, 0x00)},
	WindowColorBad:           {opaque(0xff, 0x88, 0x86), opaque(0xae, 0x34, 0x34)},
	WindowColorLocalBorder:   {opaque(0x41, 0x67, 0x8f), opaque(0x9d, 0xbd, 0xe0)},
}

// WindowColor resolves a window color name; false means the name is not one.
func WindowColor(th fyne.Theme, name fyne.ThemeColorName) (color.Color, bool) {
	own, ok := windowColors[name]
	if !ok {
		return nil, false
	}
	if IsDarkTheme(th) {
		return own.dark, true
	}

	return own.light, true
}

// IsDarkTheme goes by the background's luminance, because a theme variant
// doesn't have to be either dark or light.
func IsDarkTheme(th fyne.Theme) bool {
	background := th.Color(theme.ColorNameBackground, fyne.CurrentApp().Settings().ThemeVariant())
	r, g, b, _ := background.RGBA()

	return 299*r+587*g+114*b < 1000*0x8000
}

func opaque(r, g, b uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: 0xff}
}
