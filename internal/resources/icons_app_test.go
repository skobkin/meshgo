package resources

import (
	"bytes"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
)

var appIconFileNames = []string{"app-dark.svg", "app-light.svg", "launcher.svg", "tray-dark.svg", "tray-light.svg"}

// Read from disk: the embed pattern would hide a stray file that isn't an SVG.
func TestAppIconFoldersMatchTable(t *testing.T) {
	root := os.DirFS("ui/app_icons")

	var want, got []string
	for _, icon := range config.ApplicationIcons() {
		want = append(want, string(icon.ID))
	}
	entries, err := fs.ReadDir(root, ".")
	if err != nil {
		t.Fatalf("read icons dir: %v", err)
	}
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("expected folders %v, got %v", want, got)
	}

	for _, dir := range got {
		files, err := fs.ReadDir(root, dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		var names []string
		for _, file := range files {
			names = append(names, file.Name())
		}
		if !slices.Equal(names, appIconFileNames) {
			t.Errorf("%s: expected files %v, got %v", dir, appIconFileNames, names)
		}
	}
}

func TestAppIconResources(t *testing.T) {
	artwork := func(icon config.ApplicationIcon, file string) []byte {
		content, err := fs.ReadFile(os.DirFS("ui/app_icons"), string(icon)+"/"+file)
		if err != nil {
			t.Fatalf("read artwork: %v", err)
		}

		return content
	}
	names := map[string]bool{}
	contents := map[string]string{}
	unique := func(content []byte, id string) {
		if other, ok := contents[string(content)]; ok {
			t.Errorf("%s has the same artwork as %s", id, other)
		}
		contents[string(content)] = id
	}
	resolvers := map[string]func(config.ApplicationIcon, fyne.ThemeVariant) fyne.Resource{
		"app":  AppIconResource,
		"tray": TrayIconResource,
	}
	variants := map[string]fyne.ThemeVariant{"dark": theme.VariantDark, "light": theme.VariantLight}

	for _, icon := range config.ApplicationIcons() {
		for purpose, resolve := range resolvers {
			for suffix, variant := range variants {
				file := purpose + "-" + suffix + ".svg"
				res := resolve(icon.ID, variant)
				if !bytes.Equal(res.Content(), artwork(icon.ID, file)) {
					t.Errorf("%s/%s: registered with other artwork", icon.ID, file)
				}
				unique(res.Content(), string(icon.ID)+"/"+file)

				name := res.Name()
				if names[name] {
					t.Errorf("name %q is used twice", name)
				}
				names[name] = true
				if !strings.HasSuffix(name, string(icon.ID)+"/"+file) {
					t.Errorf("%s/%s: unexpected name %q", icon.ID, file, name)
				}
				if resolve(icon.ID, variant) != res {
					t.Errorf("%s/%s: expected the same instance", icon.ID, file)
				}
			}
		}

		launcher := LauncherIconSVG(icon.ID)
		if !bytes.Equal(launcher, artwork(icon.ID, "launcher.svg")) {
			t.Errorf("%s: wrong launcher artwork", icon.ID)
		}
		unique(launcher, string(icon.ID)+"/launcher.svg")
	}
}

func TestAppIconResources_Fallbacks(t *testing.T) {
	const unknownVariant = fyne.ThemeVariant(99)

	for _, icon := range []config.ApplicationIcon{"", "unknown", "../" + config.DefaultApplicationIcon} {
		if AppIconResource(icon, theme.VariantLight) != AppIconResource(config.DefaultApplicationIcon, theme.VariantLight) {
			t.Errorf("%q: expected the default app icon", icon)
		}
		if TrayIconResource(icon, theme.VariantLight) != TrayIconResource(config.DefaultApplicationIcon, theme.VariantLight) {
			t.Errorf("%q: expected the default tray icon", icon)
		}
		if !bytes.Equal(LauncherIconSVG(icon), LauncherIconSVG(config.DefaultApplicationIcon)) {
			t.Errorf("%q: expected the default launcher icon", icon)
		}
	}

	for _, icon := range config.ApplicationIcons() {
		if AppIconResource(icon.ID, unknownVariant) != AppIconResource(icon.ID, theme.VariantDark) {
			t.Errorf("%s: expected the dark app icon for an unknown variant", icon.ID)
		}
		if TrayIconResource(icon.ID, unknownVariant) != TrayIconResource(icon.ID, theme.VariantDark) {
			t.Errorf("%s: expected the dark tray icon for an unknown variant", icon.ID)
		}
	}
}

func TestLauncherIconSVG_CallerCannotChangeArtwork(t *testing.T) {
	first := LauncherIconSVG(config.DefaultApplicationIcon)
	first[0] = 'x'

	if LauncherIconSVG(config.DefaultApplicationIcon)[0] == 'x' {
		t.Fatal("embedded artwork was changed")
	}
}

func TestPackagingIconIsTheDefaultLauncherIcon(t *testing.T) {
	got, err := fs.ReadFile(os.DirFS("../../packaging/linux"), "share/icons/hicolor/scalable/apps/meshgo.svg")
	if err != nil {
		t.Fatalf("read packaging icon: %v", err)
	}
	if !bytes.Equal(got, LauncherIconSVG(config.DefaultApplicationIcon)) {
		t.Fatal("packaging icon differs from the default launcher icon")
	}
}
