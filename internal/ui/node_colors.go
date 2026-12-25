package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// Color names of the node views, next to Fyne's own. Only nodeThemeColor knows
// them, so they work with this file's users and not with Fyne's widgets. In a
// dark theme they are the theme's colors; its light ones are too pale to read.
const (
	nodeColorGood  fyne.ThemeColorName = "meshgoNodeGood"
	nodeColorFair  fyne.ThemeColorName = "meshgoNodeFair"
	nodeColorBad   fyne.ThemeColorName = "meshgoNodeBad"
	nodeColorMuted fyne.ThemeColorName = "meshgoNodeMuted"
)

var nodeColors = map[fyne.ThemeColorName]struct {
	dark  fyne.ThemeColorName
	light color.NRGBA
}{
	nodeColorGood:  {theme.ColorNameSuccess, color.NRGBA{R: 0x07, G: 0x73, B: 0x52, A: 0xff}},
	nodeColorFair:  {theme.ColorNameWarning, color.NRGBA{R: 0x93, G: 0x50, B: 0x00, A: 0xff}},
	nodeColorBad:   {theme.ColorNameError, color.NRGBA{R: 0xb6, G: 0x34, B: 0x35, A: 0xff}},
	nodeColorMuted: {theme.ColorNamePlaceHolder, color.NRGBA{R: 0x52, G: 0x64, B: 0x7a, A: 0xff}},
}

// nodeThemeColor resolves a node or window color name, or one of Fyne's.
func nodeThemeColor(th fyne.Theme, name fyne.ThemeColorName) color.Color {
	if own, ok := widgets.WindowColor(th, name); ok {
		return own
	}
	if own, ok := nodeColors[name]; ok {
		if currentNodePalette(th) == nodePaletteLight {
			return own.light
		}
		name = own.dark
	}

	return th.Color(name, currentThemeVariant())
}

// nodeSignalColorName replaces a signal color name by the node view's one.
func nodeSignalColorName(name fyne.ThemeColorName) fyne.ThemeColorName {
	for own, colors := range nodeColors {
		if own != nodeColorMuted && colors.dark == name {
			return own
		}
	}

	return name
}

// nodeLook is what the theme contributes to a node widget's drawing. A widget
// compares it with the last one drawn, because a theme change doesn't reach
// widgets that are out of the tree.
type nodeLook struct {
	first, second color.NRGBA
	textSize      float32
}
