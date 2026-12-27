package ui

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/software"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

// Size of the app and window icon in pixels, the one Fyne gives window icons.
const appIconSize = 256

var (
	// appIconImages keeps the rendered icons by their name.
	appIconImages sync.Map
	renderAppIcon = renderPNG
)

// appIconImage is the app and window icon as a PNG. Notifications write the raw
// bytes of the app icon to a .png file, ours on Linux and Fyne's on Windows. It
// falls back to the SVG if that can't be rendered. UI thread only.
func appIconImage(icon config.ApplicationIcon, variant fyne.ThemeVariant) fyne.Resource {
	background := "dark"
	if variant == theme.VariantLight {
		background = "light"
	}
	name := "app-" + string(config.NormalizeApplicationIcon(icon)) + "-" + background + ".png"
	if cached, ok := appIconImages.Load(name); ok {
		return cached.(fyne.Resource)
	}

	source := resources.AppIconResource(icon, variant)
	content, err := renderAppIcon(source, appIconSize)
	if err != nil {
		appLogger.Warn("render app icon, using the SVG", slog.String("icon", source.Name()), "error", err)

		return source
	}
	rendered := fyne.NewStaticResource(name, content)
	appIconImages.Store(name, fyne.Resource(rendered))

	return rendered
}

// renderPNG draws the image into a square of size pixels with a transparent background.
func renderPNG(source fyne.Resource, size int) ([]byte, error) {
	target := software.NewTransparentCanvas()
	target.SetPadded(false)
	target.SetContent(canvas.NewImageFromResource(source))
	target.Resize(fyne.NewSquareSize(float32(size)))

	shot := target.Capture()
	if isBlank(shot) {
		return nil, errors.New("nothing was drawn")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, shot); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func isBlank(img image.Image) bool {
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, alpha := img.At(x, y).RGBA(); alpha != 0 {
				return false
			}
		}
	}

	return true
}

// appIconHolder hands the app icon to goroutines, which must not read App.Icon.
type appIconHolder struct {
	value atomic.Pointer[fyne.Resource]
}

func newAppIconHolder(icon fyne.Resource) *appIconHolder {
	h := &appIconHolder{}
	h.Set(icon)

	return h
}

func (h *appIconHolder) Set(icon fyne.Resource) { h.value.Store(&icon) }

func (h *appIconHolder) Get() fyne.Resource {
	if icon := h.value.Load(); icon != nil {
		return *icon
	}

	return nil
}
