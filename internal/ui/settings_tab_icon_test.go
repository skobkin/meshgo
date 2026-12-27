package ui

import (
	"errors"
	"net/url"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type iconSettings struct {
	tab     *settingsTabWidget
	picker  *appIconPicker
	logo    *aboutLogo
	applied []config.ApplicationIcon
}

func newIconSettings(t *testing.T, dep RuntimeDependencies) *iconSettings {
	t.Helper()
	s := &iconSettings{}
	dep.Actions.OnApplicationIconChanged = func(icon config.ApplicationIcon) { s.applied = append(s.applied, icon) }
	s.tab = newSettingsTab(dep, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, s.tab)
	s.picker = mustFindObject[*appIconPicker](t, s.tab)
	s.logo = mustFindObject[*aboutLogo](t, s.tab)

	return s
}

func (s *iconSettings) tap(t *testing.T, text string) {
	t.Helper()
	fynetest.Tap(mustFindButtonByText(t, s.tab, text))
}

func (s *iconSettings) assertAbout(t *testing.T, icon config.ApplicationIcon, variant fyne.ThemeVariant) {
	t.Helper()
	r := fynetest.WidgetRenderer(s.logo).(*aboutLogoRenderer)
	if want := resources.AppIconResource(icon, variant); r.mark.Resource != want {
		t.Errorf("About shows %q, want %q", resourceName(r.mark.Resource), want.Name())
	}
	if r.name.Text != "MeshGo" {
		t.Errorf("About name %q", r.name.Text)
	}
}

// otherIcons are those which are not the default.
func otherIcons() []config.ApplicationIcon {
	var icons []config.ApplicationIcon
	for _, info := range config.ApplicationIcons() {
		if info.ID != config.DefaultApplicationIcon {
			icons = append(icons, info.ID)
		}
	}

	return icons
}

func TestSettingsTabApplicationIconSaveAndRevert(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	for _, info := range config.ApplicationIcons() {
		t.Run(info.Name, func(t *testing.T) {
			var saved []config.AppConfig
			other := otherIcons()[0]
			if other == info.ID {
				other = config.DefaultApplicationIcon
			}
			s := newIconSettings(t, RuntimeDependencies{
				Data:    DataDependencies{Config: config.Default()},
				UIHooks: synchronousUIHooks(),
				Actions: ActionDependencies{OnSave: func(next config.AppConfig) error {
					saved = append(saved, next)

					return nil
				}},
			})

			tapTile(t, s.picker, info.ID)
			if len(saved) != 0 || len(s.applied) != 0 {
				t.Fatal("selecting has saved or applied the icon")
			}
			s.assertAbout(t, config.DefaultApplicationIcon, theme.VariantDark)

			s.tap(t, "Save")
			if len(saved) != 1 || saved[0].UI.ApplicationIcon != info.ID {
				t.Fatalf("saved %+v", saved)
			}
			if len(s.applied) != 1 || s.applied[0] != info.ID {
				t.Fatalf("applied %v", s.applied)
			}
			s.assertAbout(t, info.ID, theme.VariantDark)
			mustFindLabelByPrefix(t, s.tab, "Saved")
			if findLabelByPrefix(s.tab, "Saved. Later") != nil {
				t.Error("an unchanged form is reported as changed")
			}

			tapTile(t, s.picker, other)
			s.tap(t, "Revert")
			assertPickerShows(t, s.picker, info.ID)
		})
	}
}

func TestSettingsTabApplicationIconSaveResults(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	chosen := otherIcons()[0]
	tests := []struct {
		name string
		err  error
		// written is whether the stored config got the new icon.
		written bool
		// stored is whether there is a CurrentConfig.
		stored bool
		status string
	}{
		{name: "success", written: true, stored: true, status: "Saved"},
		{name: "write error", err: errors.New("disk full"), stored: true, status: "Save failed: disk full"},
		{name: "write error, nothing to ask", err: errors.New("disk full"), status: "Save failed: disk full"},
		{
			name: "failure after the write", err: errors.New("transport"),
			written: true, stored: true, status: "Save failed: transport",
		},
		{
			name: "autostart warning", err: &app.AutostartSyncWarning{Err: errors.New("denied")},
			written: true, stored: true, status: "Saved with warning:",
		},
		{
			name: "autostart warning, nothing to ask", err: &app.AutostartSyncWarning{Err: errors.New("denied")},
			written: true, status: "Saved with warning:",
		},
		{
			name: "dev build warning", err: &app.AutostartDevBuildSkipWarning{},
			written: true, stored: true, status: "Saved",
		},
		{
			name: "dev build warning, nothing to ask", err: &app.AutostartDevBuildSkipWarning{},
			written: true, status: "Saved",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stored := config.Default()
			dep := RuntimeDependencies{
				Data:    DataDependencies{Config: config.Default()},
				UIHooks: synchronousUIHooks(),
				Actions: ActionDependencies{OnSave: func(next config.AppConfig) error {
					if tt.written {
						stored = next
					}

					return tt.err
				}},
			}
			if tt.stored {
				dep.Data.CurrentConfig = func() config.AppConfig { return stored }
			}
			s := newIconSettings(t, dep)

			tapTile(t, s.picker, chosen)
			s.tap(t, "Save")

			want := config.DefaultApplicationIcon
			if tt.written {
				want = chosen
			}
			mustFindLabelByPrefix(t, s.tab, tt.status)
			s.assertAbout(t, want, theme.VariantDark)
			if len(s.applied) > 0 && s.applied[len(s.applied)-1] != want {
				t.Errorf("applied %v, want %q", s.applied, want)
			}
			if tt.written && len(s.applied) == 0 {
				t.Error("the stored icon was not applied")
			}
			if !tt.stored && !tt.written && len(s.applied) != 0 {
				t.Errorf("applied %v", s.applied)
			}
			// The selection stays, and Revert goes back to what is stored.
			assertPickerShows(t, s.picker, chosen)
			s.tap(t, "Revert")
			assertPickerShows(t, s.picker, want)
		})
	}
}

func TestSettingsTabApplicationIconEditedDuringSave(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	first, second := otherIcons()[0], otherIcons()[1]
	hooks, finish := heldUIHooks()
	stored := config.Default()
	s := newIconSettings(t, RuntimeDependencies{
		Data: DataDependencies{
			Config:        config.Default(),
			CurrentConfig: func() config.AppConfig { return stored },
		},
		UIHooks: hooks,
		Actions: ActionDependencies{OnSave: func(next config.AppConfig) error {
			stored = next

			return nil
		}},
	})

	tapTile(t, s.picker, first)
	s.tap(t, "Save")
	tapTile(t, s.picker, second)
	finish()

	mustFindLabelByPrefix(t, s.tab, "Saved. Later changes are not saved yet.")
	s.assertAbout(t, first, theme.VariantDark)
	assertPickerShows(t, s.picker, second)
	if len(s.applied) != 1 || s.applied[0] != first {
		t.Errorf("applied %v", s.applied)
	}
}

func TestSettingsTabApplicationIconThemeChangeKeepsDraft(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	saved, draft := otherIcons()[0], otherIcons()[1]
	cfg := config.Default()
	cfg.UI.ApplicationIcon = saved
	saves := 0
	s := newIconSettings(t, RuntimeDependencies{
		Data: DataDependencies{Config: cfg},
		Actions: ActionDependencies{OnSave: func(config.AppConfig) error {
			saves++

			return nil
		}},
	})
	assertPickerShows(t, s.picker, saved)
	tapTile(t, s.picker, draft)
	mustSelectAppTabByText(t, s.tab, "Connection")

	spy := newIconAppSpy(t)
	window := spy.NewWindow("main")
	runtime := newThemeRuntime(spy, sidebarLayout{applyTheme: func(fyne.ThemeVariant) {}}, nil, nil, nil)
	runtime.BindAppIcon(saved, newAppIconHolder(nil))
	runtime.SetSettingsTheme(s.tab.applyThemeVariant)
	runtime.SetTrayIconSetter(configureSystemTray(spy, window, saved, theme.VariantDark, func() {}))

	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		fyne.CurrentApp().Settings().SetTheme(nodesAppearanceTestTheme(variant))
		runtime.Apply(variant)

		spy.assertIconInUse(t, saved, variant)
		s.assertAbout(t, saved, variant)
		assertPickerShows(t, s.picker, draft)
		for _, tile := range s.picker.tiles {
			r := tileRenderer(tile)
			if want := resources.AppIconResource(tile.info.ID, variant); r.preview.Resource != want {
				t.Errorf("preview %q, want %q", resourceName(r.preview.Resource), want.Name())
			}
			if want := nodeThemeColor(tile.Theme(), widgets.WindowColorText); r.name.Color != want {
				t.Errorf("name color %v, want %v", r.name.Color, want)
			}
		}
		name := fynetest.WidgetRenderer(s.logo).(*aboutLogoRenderer).name
		if want := nodeThemeColor(s.logo.Theme(), widgets.WindowColorText); name.Color != want {
			t.Errorf("About name color %v, want %v", name.Color, want)
		}
	}
	if saves != 0 || len(s.applied) != 0 {
		t.Errorf("a theme change has saved %d times, applied %v", saves, s.applied)
	}
}

type openURLApp struct {
	fyne.App
	opened []string
}

func (a *openURLApp) OpenURL(u *url.URL) error {
	a.opened = append(a.opened, u.String())

	return nil
}

func TestSettingsTabAboutLogoOpensSources(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	previous := fyne.CurrentApp()
	spy := &openURLApp{App: fynetest.NewTempApp(t)}
	fyne.SetCurrentApp(spy)
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })
	s := newIconSettings(t, RuntimeDependencies{Data: DataDependencies{Config: config.Default()}})

	fynetest.Tap(s.logo)

	if len(spy.opened) != 1 || spy.opened[0] != app.SourceURL {
		t.Errorf("opened %v", spy.opened)
	}
}
