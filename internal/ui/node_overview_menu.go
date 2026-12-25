package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
)

type overviewMenuEntry struct {
	label  string
	action NodeAction
	icon   func(fyne.ThemeColorName) fyne.Resource
}

func overviewGlyphIcon(glyph resources.Glyph) func(fyne.ThemeColorName) fyne.Resource {
	return func(color fyne.ThemeColorName) fyne.Resource { return newNodeGlyph(glyph, color) }
}

// Fyne grays a themed icon of a disabled item itself.
func overviewThemeIcon(icon func() fyne.Resource) func(fyne.ThemeColorName) fyne.Resource {
	return func(fyne.ThemeColorName) fyne.Resource { return icon() }
}

var overviewRequestEntries = []overviewMenuEntry{
	{"User info", NodeActionRequestUserInfo, overviewThemeIcon(theme.InfoIcon)},
	{"Device metrics", NodeActionRequestDeviceMetrics, overviewGlyphIcon(resources.GlyphBoard)},
	{"Power", NodeActionRequestPower, overviewGlyphIcon(resources.GlyphPower)},
	{"Environment", NodeActionRequestEnvironment, overviewGlyphIcon(resources.GlyphThermometer)},
	{"Air quality", NodeActionRequestAirQuality, overviewGlyphIcon(resources.GlyphWind)},
}

var overviewLogEntries = []overviewMenuEntry{
	{"Telemetry", NodeActionTelemetryLog, overviewThemeIcon(theme.HistoryIcon)},
	{"Position", NodeActionPositionLog, overviewGlyphIcon(resources.GlyphPin)},
	{"Identity", NodeActionIdentityLog, overviewThemeIcon(theme.InfoIcon)},
}

// overviewMenu builds a menu of actions. choose runs the one picked.
func overviewMenu(entries []overviewMenuEntry, allowed func(NodeAction) bool, choose func(NodeAction)) *fyne.Menu {
	items := make([]*fyne.MenuItem, 0, len(entries))
	for _, entry := range entries {
		item := fyne.NewMenuItem(entry.label, func() {
			// The menu may be older than what it was built from.
			if allowed(entry.action) {
				choose(entry.action)
			}
		})
		item.Disabled = !allowed(entry.action)
		item.Icon = entry.icon(theme.ColorNameForeground)
		items = append(items, item)
	}

	return fyne.NewMenu("", items...)
}

// showOverviewMenu opens the menu at a button, above it or below it, and
// inside the canvas.
func showOverviewMenu(menu *fyne.Menu, button fyne.CanvasObject, above bool) {
	driver := fyne.CurrentApp().Driver()
	canvas := driver.CanvasForObject(button)
	if canvas == nil {
		return
	}
	popUp := widget.NewPopUpMenu(menu, canvas)
	_, area := canvas.InteractiveArea()
	size := popUp.MinSize()
	if size.Height > area.Height {
		size.Height = area.Height
		popUp.Resize(size)
	}
	at := driver.AbsolutePositionForObject(button)
	if above {
		at.Y = max(0, at.Y-size.Height-theme.Padding())
	} else {
		at.Y += button.Size().Height + theme.Padding()
	}
	popUp.ShowAtPosition(at)
}
