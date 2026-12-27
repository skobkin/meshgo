package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestThemeRuntimeApplyInvokesThemeTargets(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	var sidebarCalls int
	var mapCalls int
	var trayCalls int
	indicator := &updateIndicator{button: widgets.NewIconNavButton(nil, nil)}
	header := newWindowHeader(nil, nil, windowHeaderActions{})
	header.SetState(windowHeaderState{glyph: resources.UIIconConnected, tone: widgets.WindowColorGood})
	header.glyph.Resource = nil

	runtime := newThemeRuntime(
		app,
		sidebarLayout{
			applyTheme: func(fyne.ThemeVariant) {
				sidebarCalls++
			},
		},
		indicator,
		func(fyne.ThemeVariant) {
			mapCalls++
		},
		header,
	)
	runtime.SetTrayIconSetter(func(config.ApplicationIcon, fyne.ThemeVariant) {
		trayCalls++
	})
	runtime.BindSettings()
	runtime.Apply(theme.VariantDark)

	if sidebarCalls != 1 {
		t.Fatalf("expected sidebar theme callback once, got %d", sidebarCalls)
	}
	if trayCalls != 1 {
		t.Fatalf("expected tray theme callback once, got %d", trayCalls)
	}
	if mapCalls != 1 {
		t.Fatalf("expected map theme callback once, got %d", mapCalls)
	}
	if indicator.button == nil {
		t.Fatalf("expected update indicator button to be initialized")
	}
	if header.glyph.Resource == nil {
		t.Fatalf("expected the header to redraw its glyph")
	}
}

func TestThemeRuntimeSetTrayIconSetterNilUsesNoop(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	runtime := newThemeRuntime(app, sidebarLayout{
		applyTheme: func(fyne.ThemeVariant) {},
	}, nil, nil, nil)
	runtime.SetTrayIconSetter(nil)
	runtime.Apply(theme.VariantLight)
}
