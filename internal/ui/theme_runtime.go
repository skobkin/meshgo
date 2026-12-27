package ui

import (
	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/config"
)

type themeRuntime struct {
	fyApp           fyne.App
	sidebar         sidebarLayout
	updateIndicator *updateIndicator
	applyMapTheme   func(fyne.ThemeVariant)
	header          *windowHeader
	setTrayIcon     func(config.ApplicationIcon, fyne.ThemeVariant)
	applySettings   func(fyne.ThemeVariant)
	stopping        func() bool
	// icon is the saved one, and variant the last applied.
	icon    config.ApplicationIcon
	variant fyne.ThemeVariant
	appIcon *appIconHolder
}

func newThemeRuntime(
	fyApp fyne.App,
	sidebar sidebarLayout,
	updateIndicator *updateIndicator,
	applyMapTheme func(fyne.ThemeVariant),
	header *windowHeader,
) *themeRuntime {
	if applyMapTheme == nil {
		applyMapTheme = func(fyne.ThemeVariant) {}
	}

	return &themeRuntime{
		fyApp:           fyApp,
		sidebar:         sidebar,
		updateIndicator: updateIndicator,
		applyMapTheme:   applyMapTheme,
		header:          header,
		setTrayIcon:     func(config.ApplicationIcon, fyne.ThemeVariant) {},
		applySettings:   func(fyne.ThemeVariant) {},
		stopping:        func() bool { return false },
		icon:            config.DefaultApplicationIcon,
		variant:         fyApp.Settings().ThemeVariant(),
		appIcon:         newAppIconHolder(fyApp.Icon()),
	}
}

// BindAppIcon sets the saved icon and who else is told about the app icon.
func (r *themeRuntime) BindAppIcon(icon config.ApplicationIcon, holder *appIconHolder) {
	r.icon, r.appIcon = icon, holder
}

// SetSettingsTheme sets the theme hook of the settings tab.
func (r *themeRuntime) SetSettingsTheme(apply func(fyne.ThemeVariant)) {
	if apply != nil {
		r.applySettings = apply
	}
}

// SetStopping tells whether the UI is quitting or Fyne's loop is over.
func (r *themeRuntime) SetStopping(stopping func() bool) {
	r.stopping = stopping
}

// SetApplicationIcon puts a newly saved icon into use. UI thread only.
func (r *themeRuntime) SetApplicationIcon(icon config.ApplicationIcon) {
	r.icon = icon
	r.applyIcon()
}

// applyIcon updates the app icon, the open windows, which read it only when
// they are created, and the tray.
func (r *themeRuntime) applyIcon() {
	// A save can finish during shutdown. Quitting closes the tray's D-Bus
	// connection, and setting its icon then panics. After the loop, when Fyne runs
	// the callback directly, so does a window icon, as GLFW is terminated.
	if r.stopping() {
		return
	}
	res := appIconImage(r.icon, r.variant)
	r.fyApp.SetIcon(res)
	r.appIcon.Set(res)
	for _, window := range r.fyApp.Driver().AllWindows() {
		window.SetIcon(res)
	}
	r.setTrayIcon(r.icon, r.variant)
}

func (r *themeRuntime) SetTrayIconSetter(setter func(config.ApplicationIcon, fyne.ThemeVariant)) {
	if setter == nil {
		r.setTrayIcon = func(config.ApplicationIcon, fyne.ThemeVariant) {}

		return
	}
	r.setTrayIcon = setter
}

func (r *themeRuntime) BindSettings() {
	r.fyApp.Settings().AddListener(func(_ fyne.Settings) {
		appLogger.Debug("theme settings changed")
		r.Apply(r.fyApp.Settings().ThemeVariant())
	})
}

func (r *themeRuntime) Apply(variant fyne.ThemeVariant) {
	appLogger.Debug("applying theme resources", "theme", variant)
	r.variant = variant
	r.applyIcon()
	r.applySettings(variant)
	r.sidebar.applyTheme(variant)
	if r.updateIndicator != nil {
		r.updateIndicator.ApplyTheme(variant)
	}
	r.applyMapTheme(variant)
	if r.header != nil {
		r.header.ApplyTheme()
	}
}
