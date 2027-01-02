package ui

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
)

const (
	// A smaller map has no room for the legend.
	mapLegendMinWidth  float32 = 500
	mapLegendMinHeight float32 = 360

	mapLegendSample float32 = 22
	mapLegendRowGap float32 = 2
)

// mapLegendRows are the classes of connections, from the best.
func mapLegendRows() []struct {
	style mapLinkStyle
	text  string
} {
	good, fair := float64(domain.SNRGood), float64(domain.SNRFair)

	return []struct {
		style mapLinkStyle
		text  string
	}{
		{mapLinkGood, fmt.Sprintf("SNR %g dB or more", good)},
		{mapLinkFair, fmt.Sprintf("SNR %g to %g dB", fair, good)},
		{mapLinkPoor, fmt.Sprintf("SNR below %g dB", fair)},
		{mapLinkUnknown, "No signal data"},
	}
}

// placeLinkLegend puts the legend above the scale bar while lines are drawn and
// the map is large enough. Lines outside of the view count, or the legend would
// come and go while the map moves.
func (t *mapTabWidget) placeLinkLegend(size fyne.Size) {
	legend := t.links.legend
	show := len(t.links.drawn) > 0 && size.Width >= mapLegendMinWidth && size.Height >= mapLegendMinHeight
	if show {
		box := legend.MinSize()
		legend.Resize(box)
		legend.Move(fyne.NewPos(mapEdgeGap, size.Height-mapEdgeGap-t.scaleBar.MinSize().Height-mapButtonGap-box.Height))
	}
	setShown(legend, show)
}

// mapLinkLegend tells what the colors and widths of the connections mean. It
// takes no input.
type mapLinkLegend struct {
	widget.BaseWidget
}

func newMapLinkLegend() *mapLinkLegend {
	l := &mapLinkLegend{}
	l.ExtendBaseWidget(l)

	return l
}

func (l *mapLinkLegend) CreateRenderer() fyne.WidgetRenderer {
	r := &mapLinkLegendRenderer{legend: l, face: canvas.NewRectangle(color.Transparent)}
	r.objects = []fyne.CanvasObject{r.face}
	for _, row := range mapLegendRows() {
		// The lines are made for light tiles, which the dark box isn't.
		back := canvas.NewRectangle(color.White)
		back.CornerRadius = 2
		line := canvas.NewLine(row.style.color)
		line.StrokeWidth = row.style.width
		text := canvas.NewText(row.text, color.Transparent)
		r.backs, r.lines, r.texts = append(r.backs, back), append(r.lines, line), append(r.texts, text)
		r.objects = append(r.objects, back, line, text)
	}
	r.Refresh()

	return r
}

type mapLinkLegendRenderer struct {
	legend  *mapLinkLegend
	face    *canvas.Rectangle
	backs   []*canvas.Rectangle
	lines   []*canvas.Line
	texts   []*canvas.Text
	objects []fyne.CanvasObject
}

func (r *mapLinkLegendRenderer) rowHeight() float32 {
	return r.texts[0].MinSize().Height
}

func (r *mapLinkLegendRenderer) MinSize() fyne.Size {
	var width float32
	for _, text := range r.texts {
		width = max(width, text.MinSize().Width)
	}
	rows := float32(len(r.texts))

	return fyne.NewSize(
		width+mapLegendSample+3*mapOverlayPadding,
		rows*r.rowHeight()+(rows-1)*mapLegendRowGap+2*mapOverlayPadding,
	)
}

func (r *mapLinkLegendRenderer) Layout(size fyne.Size) {
	r.face.Resize(size)
	height := r.rowHeight()
	for i, text := range r.texts {
		top := mapOverlayPadding + float32(i)*(height+mapLegendRowGap)
		middle := top + height/2
		r.backs[i].Move(fyne.NewPos(mapOverlayPadding, top+1))
		r.backs[i].Resize(fyne.NewSize(mapLegendSample, height-2))
		r.lines[i].Position1 = fyne.NewPos(mapOverlayPadding+2, middle)
		r.lines[i].Position2 = fyne.NewPos(mapOverlayPadding+mapLegendSample-2, middle)
		text.Move(fyne.NewPos(2*mapOverlayPadding+mapLegendSample, top))
		text.Resize(text.MinSize())
	}
}

func (r *mapLinkLegendRenderer) Refresh() {
	th := r.legend.Theme()
	fill, ink := mapOverlayColors(th)
	r.face.FillColor, r.face.CornerRadius = fill, mapOverlayRadius
	for _, text := range r.texts {
		text.Color, text.TextSize = ink, th.Size(theme.SizeNameCaptionText)
	}
	r.Layout(r.legend.Size())
	for _, object := range r.objects {
		object.Refresh()
	}
}

func (r *mapLinkLegendRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *mapLinkLegendRenderer) Destroy() {}
