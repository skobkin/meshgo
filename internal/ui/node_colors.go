package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// Color names of the node views, all shared window colors. Only nodeThemeColor
// knows them, so they don't work with Fyne's widgets.
const (
	nodeColorGood  = widgets.WindowColorGood
	nodeColorFair  = widgets.WindowColorWarn
	nodeColorBad   = widgets.WindowColorBad
	nodeColorMuted = widgets.WindowColorMuted
)

// nodeThemeColor resolves a node or window color name, or one of Fyne's.
func nodeThemeColor(th fyne.Theme, name fyne.ThemeColorName) color.Color {
	if own, ok := widgets.WindowColor(th, name); ok {
		return own
	}

	return th.Color(name, currentThemeVariant())
}

// nodeSignalColorName replaces a signal color name by the node view's one.
func nodeSignalColorName(name fyne.ThemeColorName) fyne.ThemeColorName {
	switch name {
	case theme.ColorNameSuccess:
		return nodeColorGood
	case theme.ColorNameWarning:
		return nodeColorFair
	case theme.ColorNameError:
		return nodeColorBad
	default:
		return name
	}
}

// nodeLook is what the theme contributes to a node widget's drawing. A widget
// compares it with the last one drawn, because a theme change doesn't reach
// widgets that are out of the tree.
type nodeLook struct {
	first, second color.NRGBA
	textSize      float32
}
