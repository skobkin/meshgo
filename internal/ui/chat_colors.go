package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
)

func chatBubbleFillColor(direction domain.MessageDirection) color.Color {
	app := fyne.CurrentApp()
	if app == nil {
		if direction == domain.MessageDirectionOut {
			return color.NRGBA{R: 72, G: 92, B: 123, A: 255}
		}

		return color.NRGBA{R: 48, G: 48, B: 48, A: 255}
	}

	th := app.Settings().Theme()
	variant := app.Settings().ThemeVariant()
	base := toNRGBA(th.Color(theme.ColorNameInputBackground, variant))
	incoming := colorWithContrastOffset(base)
	if direction != domain.MessageDirectionOut {
		return incoming
	}

	primary := toNRGBA(th.Color(theme.ColorNamePrimary, variant))
	if isDarkColor(incoming) {
		return mixNRGBA(incoming, primary, 0.25)
	}

	return mixNRGBA(incoming, primary, 0.18)
}

func toNRGBA(c color.Color) color.NRGBA {
	nrgba, ok := color.NRGBAModel.Convert(c).(color.NRGBA)
	if ok {
		return nrgba
	}

	return color.NRGBA{}
}

func mixNRGBA(a, b color.NRGBA, bWeight float32) color.NRGBA {
	if bWeight < 0 {
		bWeight = 0
	}
	if bWeight > 1 {
		bWeight = 1
	}
	aWeight := 1 - bWeight

	return color.NRGBA{
		R: uint8(float32(a.R)*aWeight + float32(b.R)*bWeight),
		G: uint8(float32(a.G)*aWeight + float32(b.G)*bWeight),
		B: uint8(float32(a.B)*aWeight + float32(b.B)*bWeight),
		A: uint8(float32(a.A)*aWeight + float32(b.A)*bWeight),
	}
}

func colorWithContrastOffset(c color.NRGBA) color.NRGBA {
	if isDarkColor(c) {
		return mixNRGBA(c, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, 0.08)
	}

	return mixNRGBA(c, color.NRGBA{R: 0, G: 0, B: 0, A: 255}, 0.06)
}

func isDarkColor(c color.NRGBA) bool {
	return colorLuma(c) < 0.5
}

func colorLuma(c color.NRGBA) float32 {
	return (0.299*float32(c.R) + 0.587*float32(c.G) + 0.114*float32(c.B)) / 255
}

func horizontalSpacer(width float32) fyne.CanvasObject {
	if width < 0 {
		width = 0
	}
	rect := canvas.NewRectangle(color.Transparent)
	rect.SetMinSize(fyne.NewSize(width, 1))

	return rect
}
