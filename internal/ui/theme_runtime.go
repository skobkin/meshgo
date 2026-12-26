package ui

import (
	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

type themeRuntime struct {
	fyApp           fyne.App
	sidebar         sidebarLayout
	updateIndicator *updateIndicator
	applyMapTheme   func(fyne.ThemeVariant)
	header          *windowHeader
	setTrayIcon     func(fyne.ThemeVariant)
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
		setTrayIcon:     func(fyne.ThemeVariant) {},
	}
}

func (r *themeRuntime) SetTrayIconSetter(setter func(fyne.ThemeVariant)) {
	if setter == nil {
		r.setTrayIcon = func(fyne.ThemeVariant) {}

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
	r.fyApp.SetIcon(resources.AppIconResource(config.DefaultApplicationIcon, variant))
	r.setTrayIcon(variant)
	r.sidebar.applyTheme(variant)
	if r.updateIndicator != nil {
		r.updateIndicator.ApplyTheme(variant)
	}
	r.applyMapTheme(variant)
	if r.header != nil {
		r.header.ApplyTheme()
	}
}
