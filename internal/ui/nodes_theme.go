package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// nodesTheme gives Fyne's widgets on the Nodes tab the window colors. All else
// comes from the app's current theme.
type nodesTheme struct {
	// list is the theme of the nodes list, whose rows touch each other. It only
	// reaches rows made before it was given, so the rows don't rely on it.
	list bool
}

var nodesThemeColors = map[fyne.ThemeColorName]fyne.ThemeColorName{
	theme.ColorNameForeground:          widgets.WindowColorText,
	theme.ColorNamePlaceHolder:         widgets.WindowColorMuted,
	theme.ColorNameInputBackground:     widgets.WindowColorSidebar,
	theme.ColorNameInputBorder:         widgets.WindowColorDivider,
	theme.ColorNameButton:              widgets.WindowColorHeader,
	theme.ColorNamePrimary:             widgets.WindowColorAccent,
	theme.ColorNameForegroundOnPrimary: widgets.WindowColorContent,
}

func (nodesTheme) base() fyne.Theme { return fyne.CurrentApp().Settings().Theme() }

func (t nodesTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	base := t.base()
	// The list ends at the window's edge, where a shadow would look like a line.
	if t.list && name == theme.ColorNameShadow {
		return color.Transparent
	}
	if own, ok := nodesThemeColors[name]; ok {
		name = own
	}
	if own, ok := widgets.WindowColor(base, name); ok {
		return own
	}

	return base.Color(name, variant)
}

func (t nodesTheme) Font(style fyne.TextStyle) fyne.Resource { return t.base().Font(style) }

func (t nodesTheme) Icon(name fyne.ThemeIconName) fyne.Resource { return t.base().Icon(name) }

func (t nodesTheme) Size(name fyne.ThemeSizeName) float32 {
	base := t.base()
	if t.list && name == theme.SizeNamePadding {
		return 0
	}
	switch name {
	case theme.SizeNameInputRadius, theme.SizeNameButtonRadius:
		return 6
	case theme.SizeNameSubHeadingText:
		return base.Size(theme.SizeNameText) * 20 / nodeBaseTextSize
	}

	return base.Size(name)
}

// newNodesSurface is the tab: the toolbar over the rest, in the tab's theme.
// Fyne drops the override of a widget which was hidden for a minute, so the
// view refreshes the surface when a part of it comes back.
func newNodesSurface(toolbar, rest fyne.CanvasObject) *container.ThemeOverride {
	return container.NewThemeOverride(container.New(nodesStackLayout{}, toolbar, rest), nodesTheme{})
}

// nodesStackLayout puts the second object under the first without a gap, and
// gives it all the height left.
type nodesStackLayout struct{}

func (nodesStackLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	top, rest := objects[0].MinSize(), objects[1].MinSize()

	return fyne.NewSize(max(top.Width, rest.Width), top.Height+rest.Height)
}

func (nodesStackLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	height := objects[0].MinSize().Height
	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(fyne.NewSize(size.Width, height))
	objects[1].Move(fyne.NewPos(0, height))
	objects[1].Resize(fyne.NewSize(size.Width, max(size.Height-height, 0)))
}
