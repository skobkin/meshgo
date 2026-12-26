package resources

import (
	"bytes"
	"embed"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
)

//go:embed ui/app_icons/*/*.svg
var appIconFiles embed.FS

type appIconSet struct {
	app      map[fyne.ThemeVariant]fyne.Resource
	tray     map[fyne.ThemeVariant]fyne.Resource
	launcher []byte
}

var appIconSets = loadAppIconSets()

func loadAppIconSets() map[config.ApplicationIcon]appIconSet {
	sets := map[config.ApplicationIcon]appIconSet{}
	for _, icon := range config.ApplicationIcons() {
		path := func(file string) string {
			return "ui/app_icons/" + string(icon.ID) + "/" + file + ".svg"
		}
		read := func(file string) []byte {
			content, err := appIconFiles.ReadFile(path(file))
			if err != nil {
				// The files are embedded, so only an incomplete icon folder gets here.
				panic(fmt.Sprintf("application icon %q: %v", icon.ID, err))
			}

			return content
		}
		// Fyne caches rendered images by name.
		resource := func(file string) fyne.Resource {
			return fyne.NewStaticResource("resources/"+path(file), read(file))
		}
		// The suffix names the background the artwork is drawn for.
		sets[icon.ID] = appIconSet{
			app: map[fyne.ThemeVariant]fyne.Resource{
				theme.VariantDark:  resource("app-dark"),
				theme.VariantLight: resource("app-light"),
			},
			tray: map[fyne.ThemeVariant]fyne.Resource{
				theme.VariantDark:  resource("tray-dark"),
				theme.VariantLight: resource("tray-light"),
			},
			launcher: read("launcher"),
		}
	}

	return sets
}

// AppIconResource returns the icon shown in windows.
func AppIconResource(icon config.ApplicationIcon, variant fyne.ThemeVariant) fyne.Resource {
	return themedAppIcon(appIconSets[config.NormalizeApplicationIcon(icon)].app, variant)
}

// TrayIconResource returns the icon of the system tray, drawn for small sizes.
func TrayIconResource(icon config.ApplicationIcon, variant fyne.ThemeVariant) fyne.Resource {
	return themedAppIcon(appIconSets[config.NormalizeApplicationIcon(icon)].tray, variant)
}

// LauncherIconSVG returns the theme-independent artwork for menus and packages.
func LauncherIconSVG(icon config.ApplicationIcon) []byte {
	return bytes.Clone(appIconSets[config.NormalizeApplicationIcon(icon)].launcher)
}

func themedAppIcon(icons map[fyne.ThemeVariant]fyne.Resource, variant fyne.ThemeVariant) fyne.Resource {
	if res, ok := icons[variant]; ok {
		return res
	}

	return icons[theme.VariantDark]
}
