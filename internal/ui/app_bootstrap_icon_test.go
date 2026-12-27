package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

// The test app has a theme variant which is neither dark nor light.
const bootstrapVariant = fyne.ThemeVariant(2)

// iconRun runs the real UI with a saved icon, and next is another one to save.
type iconRun struct {
	spy        *iconAppSpy
	dep        RuntimeDependencies
	stored     config.AppConfig
	icon, next config.ApplicationIcon
}

func newIconRun(t *testing.T, icon config.ApplicationIcon) *iconRun {
	t.Helper()
	stubSelfUpdate(t, updatableSetup(noCleanup))
	r := &iconRun{spy: newIconAppSpy(t), dep: bootstrapDeps(t), icon: icon, next: otherIcons()[0]}
	if r.next == icon {
		r.next = config.DefaultApplicationIcon
	}
	r.stored = r.dep.Data.Config
	r.stored.UI.ApplicationIcon = icon
	r.dep.Data.Config = r.stored
	r.dep.UIHooks = synchronousUIHooks()
	r.dep.Data.CurrentConfig = func() config.AppConfig { return r.stored }
	r.dep.Actions.OnSave = func(cfg config.AppConfig) error {
		r.stored = cfg

		return nil
	}

	return r
}

// settings is the settings tab. Other tabs have Save buttons of their own.
func (r *iconRun) settings(t *testing.T) *settingsTabWidget {
	t.Helper()

	return mustFindObject[*settingsTabWidget](t, r.spy.windows[0].Content())
}

func (r *iconRun) run(t *testing.T) {
	t.Helper()
	if _, err := runWithApp(r.dep, r.spy); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestRunRecolorsHiddenSettingsPages(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	r := newIconRun(t, otherIcons()[0])
	r.spy.run = func() {
		tab := r.settings(t)
		mustSelectAppTabByText(t, tab, "Connection")
		for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
			r.spy.settings.change(variant)

			r.spy.assertIconInUse(t, r.icon, variant)
			logo := mustFindObject[*aboutLogo](t, tab)
			mark := fynetest.WidgetRenderer(logo).(*aboutLogoRenderer).mark
			if want := resources.AppIconResource(r.icon, variant); mark.Resource != want {
				t.Errorf("About shows %q, want %q", resourceName(mark.Resource), want.Name())
			}
			for _, tile := range mustFindObject[*appIconPicker](t, tab).tiles {
				preview := tileRenderer(tile).preview.Resource
				if want := resources.AppIconResource(tile.info.ID, variant); preview != want {
					t.Errorf("preview %q, want %q", resourceName(preview), want.Name())
				}
			}
		}
	}
	r.run(t)
}

func TestRunSaveFinishingAfterTheLoop(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	r := newIconRun(t, config.DefaultApplicationIcon)
	hooks, finish := heldUIHooks()
	r.dep.UIHooks = hooks
	r.spy.run = func() {
		tab := r.settings(t)
		tapTile(t, mustFindObject[*appIconPicker](t, tab), r.next)
		fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
	}
	r.run(t)
	finish()

	if r.stored.UI.ApplicationIcon != r.next {
		t.Fatalf("stored %q", r.stored.UI.ApplicationIcon)
	}
	r.spy.assertIconInUse(t, r.icon, bootstrapVariant)
}

// Quitting closes the tray's D-Bus connection while the loop still runs what is
// queued, and setting the tray icon then panics.
func TestRunSaveFinishingDuringQuit(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	r := newIconRun(t, config.DefaultApplicationIcon)
	hooks, finish := heldUIHooks()
	r.dep.UIHooks = hooks
	r.spy.run = func() {
		tab := r.settings(t)
		tapTile(t, mustFindObject[*appIconPicker](t, tab), r.next)
		fynetest.Tap(mustFindButtonByText(t, tab, "Save"))
		quit := r.spy.trayMenu.Items[len(r.spy.trayMenu.Items)-1]
		if quit.Label != "Quit" {
			t.Fatalf("last tray menu item is %q", quit.Label)
		}
		quit.Action()
		finish()
	}
	r.run(t)

	if r.stored.UI.ApplicationIcon != r.next {
		t.Fatalf("stored %q", r.stored.UI.ApplicationIcon)
	}
	r.spy.assertIconInUse(t, r.icon, bootstrapVariant)
}

func TestRunAppliesApplicationIcon(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	for _, info := range config.ApplicationIcons() {
		for _, startHidden := range []bool{false, true} {
			name := info.Name
			if startHidden {
				name += " hidden"
			}
			t.Run(name, func(t *testing.T) {
				r := newIconRun(t, info.ID)
				r.dep.Launch.StartHidden = startHidden
				spy, next := r.spy, r.next
				spy.run = func() {
					spy.assertIconInUse(t, info.ID, bootstrapVariant)
					assertIconPicture(t, spy.icon)
					spy.NewWindow("another")

					content := r.settings(t)
					picker := mustFindObject[*appIconPicker](t, content)
					assertPickerShows(t, picker, info.ID)
					tapTile(t, picker, next)
					spy.assertIconInUse(t, info.ID, bootstrapVariant)
					fynetest.Tap(mustFindButtonByText(t, content, "Save"))

					spy.assertIconInUse(t, next, bootstrapVariant)
					assertIconPicture(t, spy.icon)
				}

				r.run(t)
				if r.stored.UI.ApplicationIcon != next {
					t.Fatalf("stored %q", r.stored.UI.ApplicationIcon)
				}
			})
		}
	}
}
