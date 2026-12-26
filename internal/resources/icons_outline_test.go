package resources

import (
	"bytes"
	"image"
	"math"
	"os"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/software"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
)

// Fyne doesn't scale stroke-width with the viewBox, so icons are stored as fills.
func TestAppIconsHaveNoStrokes(t *testing.T) {
	for _, icon := range config.ApplicationIcons() {
		for _, file := range appIconFileNames {
			path := string(icon.ID) + "/" + file
			content, err := appIconFiles.ReadFile("ui/app_icons/" + path)
			if err != nil {
				t.Fatalf("read artwork: %v", err)
			}
			if bytes.Contains(content, []byte("stroke")) {
				t.Errorf("%s has a stroke, run: sh internal/resources/outline-icons.sh internal/resources/ui/app_icons/%s",
					path, icon.ID)
			}
		}
	}
}

func TestAppIconsKeepTheirShapeAtAnySize(t *testing.T) {
	if os.Getenv("FYNE_SCALE") != "" {
		t.Skip("the rendered size depends on FYNE_SCALE")
	}
	test.NewTempApp(t)

	for _, icon := range config.ApplicationIcons() {
		for _, res := range []fyne.Resource{
			AppIconResource(icon.ID, theme.VariantDark),
			AppIconResource(icon.ID, theme.VariantLight),
			TrayIconResource(icon.ID, theme.VariantDark),
			TrayIconResource(icon.ID, theme.VariantLight),
			fyne.NewStaticResource(string(icon.ID)+"-launcher.svg", LauncherIconSVG(icon.ID)),
		} {
			small, large := paintedShare(t, res, 64), paintedShare(t, res, 512)
			if large == 0 || math.Abs(small-large)/large > 0.05 {
				t.Errorf("%s: painted share is %.3f at 64 px and %.3f at 512 px", res.Name(), small, large)
			}
		}
	}
}

// paintedShare renders a single-colour icon and returns how much of it is covered.
func paintedShare(t *testing.T, res fyne.Resource, size int) float64 {
	t.Helper()

	img := canvas.NewImageFromResource(res)
	img.SetMinSize(fyne.NewSquareSize(float32(size)))
	rendered := software.Render(img, theme.DefaultTheme())
	if rendered.Bounds() != image.Rect(0, 0, size, size) {
		t.Fatalf("%s: unexpected render size %v", res.Name(), rendered.Bounds())
	}

	// The corner is never painted, so the difference from it is the coverage.
	bgR, bgG, bgB, _ := rendered.At(0, 0).RGBA()
	var sum, full float64
	for y := range size {
		for x := range size {
			r, g, b, _ := rendered.At(x, y).RGBA()
			diff := math.Abs(float64(r)-float64(bgR)) + math.Abs(float64(g)-float64(bgG)) + math.Abs(float64(b)-float64(bgB))
			sum += diff
			full = max(full, diff)
		}
	}
	if full == 0 {
		return 0
	}

	return sum / full / float64(size*size)
}
