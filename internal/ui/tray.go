package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

func configureSystemTray(
	fyApp fyne.App,
	window fyne.Window,
	initialIcon config.ApplicationIcon,
	initialVariant fyne.ThemeVariant,
	quit func(),
) func(config.ApplicationIcon, fyne.ThemeVariant) {
	setTrayIcon := func(config.ApplicationIcon, fyne.ThemeVariant) {}

	desk, ok := fyApp.(desktop.App)
	if !ok {
		return setTrayIcon
	}

	setTrayIcon = func(icon config.ApplicationIcon, variant fyne.ThemeVariant) {
		desk.SetSystemTrayIcon(resources.TrayIconResource(icon, variant))
	}
	setTrayIcon(initialIcon, initialVariant)
	// SetSystemTrayWindow (Fyne 2.7+) makes a left-click on the tray icon show
	// the main window directly on Windows / macOS / most Linux desktops, while
	// a right-click opens the menu below. Less-compliant Linux DEs ignore the
	// left-tap binding and fall back to opening the menu; in that case the
	// user has to relaunch without --start-hidden to reach the window.
	desk.SetSystemTrayWindow(window)
	desk.SetSystemTrayMenu(fyne.NewMenu("meshgo",
		fyne.NewMenuItem("Quit", func() {
			appLogger.Debug("system tray quit action invoked")
			quit()
		}),
	))

	return setTrayIcon
}
