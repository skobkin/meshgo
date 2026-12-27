package ui

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

var testThemeVariants = map[string]fyne.ThemeVariant{"dark": theme.VariantDark, "light": theme.VariantLight}

// settingsSpy lets a test change the theme variant, which the test app can't.
type settingsSpy struct {
	fyne.Settings
	variant   fyne.ThemeVariant
	listeners []func(fyne.Settings)
}

func (s *settingsSpy) ThemeVariant() fyne.ThemeVariant { return s.variant }

func (s *settingsSpy) AddListener(listener func(fyne.Settings)) {
	s.listeners = append(s.listeners, listener)
}

func (s *settingsSpy) change(variant fyne.ThemeVariant) {
	s.variant = variant
	for _, listener := range s.listeners {
		listener(s)
	}
}

// iconAppSpy records the icons which the app, its windows and the tray get.
type iconAppSpy struct {
	*trayAppSpy
	lifecycle fyne.Lifecycle
	icon      fyne.Resource
	windows   []*iconWindowSpy
	settings  *settingsSpy
	run       func()
}

type iconWindowSpy struct {
	fyne.Window
	icon fyne.Resource
}

func (w *iconWindowSpy) SetIcon(icon fyne.Resource) { w.icon = icon }

type iconDriverSpy struct {
	fyne.Driver
	app *iconAppSpy
}

func (d iconDriverSpy) AllWindows() []fyne.Window {
	windows := make([]fyne.Window, len(d.app.windows))
	for i, window := range d.app.windows {
		windows[i] = window
	}

	return windows
}

func newIconAppSpy(t *testing.T) *iconAppSpy {
	t.Helper()
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)

	return &iconAppSpy{
		trayAppSpy: &trayAppSpy{App: base},
		lifecycle:  &lifecycleSpy{},
		settings:   &settingsSpy{Settings: base.Settings(), variant: base.Settings().ThemeVariant()},
	}
}

func (a *iconAppSpy) SetIcon(icon fyne.Resource) { a.icon = icon }
func (a *iconAppSpy) Icon() fyne.Resource        { return a.icon }
func (a *iconAppSpy) Settings() fyne.Settings    { return a.settings }
func (a *iconAppSpy) Lifecycle() fyne.Lifecycle  { return a.lifecycle }
func (a *iconAppSpy) Driver() fyne.Driver {
	return iconDriverSpy{Driver: a.trayAppSpy.Driver(), app: a}
}
func (a *iconAppSpy) Run() {
	if a.run != nil {
		a.run()
	}
}

func (a *iconAppSpy) NewWindow(title string) fyne.Window {
	window := &iconWindowSpy{Window: a.trayAppSpy.NewWindow(title), icon: a.icon}
	a.windows = append(a.windows, window)

	return window
}

// assertIconInUse checks what the app, all windows and the tray show.
func (a *iconAppSpy) assertIconInUse(t *testing.T, icon config.ApplicationIcon, variant fyne.ThemeVariant) {
	t.Helper()
	want := appIconImage(icon, variant)
	if a.icon != want {
		t.Errorf("app icon = %v, want %q", resourceName(a.icon), want.Name())
	}
	if len(a.windows) == 0 {
		t.Error("no windows")
	}
	for i, window := range a.windows {
		if window.icon != want {
			t.Errorf("icon of window %d = %v, want %q", i, resourceName(window.icon), want.Name())
		}
	}
	if tray := resources.TrayIconResource(icon, variant); a.trayIcon != tray {
		t.Errorf("tray icon = %v, want %q", resourceName(a.trayIcon), tray.Name())
	}
}

func resourceName(res fyne.Resource) string {
	if res == nil {
		return "none"
	}

	return res.Name()
}

func decodeAppIcon(t *testing.T, res fyne.Resource) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(res.Content()))
	if err != nil {
		t.Fatalf("decode %q: %v", res.Name(), err)
	}

	return img
}

// assertIconPicture checks the size, the transparency around the artwork and that
// the artwork fills the picture instead of sitting in a part of it.
func assertIconPicture(t *testing.T, res fyne.Resource) {
	t.Helper()
	img := decodeAppIcon(t, res)
	if img.Bounds() != image.Rect(0, 0, appIconSize, appIconSize) {
		t.Fatalf("%q: bounds %v", res.Name(), img.Bounds())
	}
	drawn := image.Rectangle{}
	for y := range appIconSize {
		for x := range appIconSize {
			if _, _, _, alpha := img.At(x, y).RGBA(); alpha != 0 {
				drawn = drawn.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	for _, corner := range []image.Point{{0, 0}, {appIconSize - 1, 0}, {0, appIconSize - 1}, {appIconSize - 1, appIconSize - 1}} {
		if _, _, _, alpha := img.At(corner.X, corner.Y).RGBA(); alpha != 0 {
			t.Errorf("%q: corner %v is not transparent", res.Name(), corner)
		}
	}
	if drawn.Dx() < appIconSize*3/4 || drawn.Dy() < appIconSize*3/4 {
		t.Errorf("%q: artwork only covers %v", res.Name(), drawn)
	}
}

func TestAppIconImage(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	seen := map[string]string{}
	for _, info := range config.ApplicationIcons() {
		for background, variant := range testThemeVariants {
			res := appIconImage(info.ID, variant)
			want := "app-" + string(info.ID) + "-" + background + ".png"
			if res.Name() != want {
				t.Errorf("name = %q, want %q", res.Name(), want)
			}
			if appIconImage(info.ID, variant) != res {
				t.Errorf("%q is rendered again", want)
			}
			assertIconPicture(t, res)
			if other, ok := seen[string(res.Content())]; ok {
				t.Errorf("%q looks like %q", want, other)
			}
			seen[string(res.Content())] = want
		}
	}
}

func TestRenderPNGFailsWithoutPicture(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	empty := fyne.NewStaticResource("empty.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"/>`))
	if _, err := renderPNG(empty, appIconSize); err == nil {
		t.Error("expected an error for an SVG which draws nothing")
	}
}

func TestAppIconImageFallsBackToSVG(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	previous := renderAppIcon
	t.Cleanup(func() { renderAppIcon = previous })

	for _, info := range config.ApplicationIcons() {
		for background, variant := range testThemeVariants {
			name := "app-" + string(info.ID) + "-" + background + ".png"
			appIconImages.Delete(name)
			renderAppIcon = func(fyne.Resource, int) ([]byte, error) { return nil, errors.New("boom") }

			if got, want := appIconImage(info.ID, variant), resources.AppIconResource(info.ID, variant); got != want {
				t.Errorf("%s: got %q, want the SVG", name, resourceName(got))
			}
			// A failure is not kept.
			renderAppIcon = previous
			if got := appIconImage(info.ID, variant); got.Name() != name {
				t.Errorf("got %q after the failure, want %q", got.Name(), name)
			}
		}
	}
}

func TestThemeRuntimeLeavesIconsAfterLoopEnded(t *testing.T) {
	app := newIconAppSpy(t)
	window := app.NewWindow("main")
	runtime := newThemeRuntime(app, sidebarLayout{applyTheme: func(fyne.ThemeVariant) {}}, nil, nil, nil)
	runtime.SetTrayIconSetter(configureSystemTray(app, window, config.DefaultApplicationIcon, theme.VariantDark, func() {}))
	runtime.Apply(theme.VariantDark)

	ui := newUIRuntime(app, nil, nil, nil, nil, nil)
	runtime.SetLoopEnded(ui.loopEnded.Load)
	ui.Run(false)

	runtime.SetApplicationIcon(otherIcons()[0])
	app.assertIconInUse(t, config.DefaultApplicationIcon, theme.VariantDark)
	runtime.Apply(theme.VariantLight)
	app.assertIconInUse(t, config.DefaultApplicationIcon, theme.VariantDark)
}

func TestThemeRuntimeSetApplicationIcon(t *testing.T) {
	for background, variant := range testThemeVariants {
		t.Run(background, func(t *testing.T) {
			app := newIconAppSpy(t)
			window := app.NewWindow("main")
			app.NewWindow("other")
			runtime := newThemeRuntime(app, sidebarLayout{applyTheme: func(fyne.ThemeVariant) {}}, nil, nil, nil)
			holder := newAppIconHolder(nil)
			runtime.BindAppIcon(config.DefaultApplicationIcon, holder)
			runtime.SetTrayIconSetter(configureSystemTray(app, window, config.DefaultApplicationIcon, variant, func() {}))
			runtime.Apply(variant)

			for _, info := range config.ApplicationIcons() {
				runtime.SetApplicationIcon(info.ID)
				app.assertIconInUse(t, info.ID, variant)
				if holder.Get() != app.icon {
					t.Errorf("%s: notifications get %q", info.ID, resourceName(holder.Get()))
				}
			}
		})
	}
}

func TestThemeRuntimeThemeChangeKeepsSavedIcon(t *testing.T) {
	for _, info := range config.ApplicationIcons() {
		app := newIconAppSpy(t)
		window := app.NewWindow("main")
		runtime := newThemeRuntime(app, sidebarLayout{applyTheme: func(fyne.ThemeVariant) {}}, nil, nil, nil)
		var hooked []fyne.ThemeVariant
		runtime.SetSettingsTheme(func(variant fyne.ThemeVariant) { hooked = append(hooked, variant) })
		runtime.BindAppIcon(info.ID, newAppIconHolder(nil))
		runtime.SetTrayIconSetter(configureSystemTray(app, window, info.ID, theme.VariantDark, func() {}))

		for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
			runtime.Apply(variant)
			app.assertIconInUse(t, info.ID, variant)
		}
		if len(hooked) != 2 || hooked[1] != theme.VariantLight {
			t.Errorf("settings theme hook calls: %v", hooked)
		}
	}
}
