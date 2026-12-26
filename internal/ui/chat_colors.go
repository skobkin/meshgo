package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
)

func toNRGBA(c color.Color) color.NRGBA {
	nrgba, ok := color.NRGBAModel.Convert(c).(color.NRGBA)
	if ok {
		return nrgba
	}

	return color.NRGBA{}
}

func horizontalSpacer(width float32) fyne.CanvasObject {
	if width < 0 {
		width = 0
	}
	rect := canvas.NewRectangle(color.Transparent)
	rect.SetMinSize(fyne.NewSize(width, 1))

	return rect
}
