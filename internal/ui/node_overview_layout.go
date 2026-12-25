package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// The overview's layouts size an object in two steps, because a wrapped label
// knows its height only once it has a width.

// overviewHeightFor gives the object the width and returns the height it needs.
func overviewHeightFor(object fyne.CanvasObject, width float32) float32 {
	object.Resize(fyne.NewSize(width, object.MinSize().Height))

	return object.MinSize().Height
}

// overviewStackLayout is a column of objects, each as high as it needs.
type overviewStackLayout struct{ gap float32 }

func newOverviewStack(gap float32, objects ...fyne.CanvasObject) *fyne.Container {
	return container.New(overviewStackLayout{gap: gap}, objects...)
}

func (l overviewStackLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	shown := 0
	for _, object := range objects {
		if !object.Visible() {
			continue
		}
		least := object.MinSize()
		size.Width = max(size.Width, least.Width)
		size.Height += least.Height
		shown++
	}
	if shown > 1 {
		size.Height += float32(shown-1) * l.gap
	}

	return size
}

func (l overviewStackLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	var y float32
	for _, object := range objects {
		if !object.Visible() {
			continue
		}
		height := overviewHeightFor(object, size.Width)
		object.Move(fyne.NewPos(0, y))
		object.Resize(fyne.NewSize(size.Width, height))
		y += height + l.gap
	}
}

// overviewColumnsLayout puts objects in rows of weighted columns. The objects
// of a row get the same height.
type overviewColumnsLayout struct {
	weights     []float32
	gap, rowGap float32
}

func newOverviewColumns(gap, rowGap float32, weights []float32, objects ...fyne.CanvasObject) *fyne.Container {
	return container.New(overviewColumnsLayout{weights: weights, gap: gap, rowGap: rowGap}, objects...)
}

func overviewEvenWeights(columns int) []float32 {
	weights := make([]float32, columns)
	for i := range weights {
		weights[i] = 1
	}

	return weights
}

func (l overviewColumnsLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var height, rowHeight float32
	for i, object := range objects {
		least := object.MinSize()
		rowHeight = max(rowHeight, least.Height)
		if (i+1)%len(l.weights) == 0 || i == len(objects)-1 {
			height += rowHeight
			if i < len(objects)-1 {
				height += l.rowGap
			}
			rowHeight = 0
		}
	}
	// The cells take the width there is: their texts wrap or are cut. Asking for
	// more would make the body wider than its viewport.
	return fyne.NewSize(float32(len(l.weights)-1)*l.gap, height)
}

func (l overviewColumnsLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	var sum float32
	for _, weight := range l.weights {
		sum += weight
	}
	free := size.Width - float32(len(l.weights)-1)*l.gap
	var y float32
	for start := 0; start < len(objects); start += len(l.weights) {
		row := objects[start:min(start+len(l.weights), len(objects))]
		var height float32
		for i, object := range row {
			height = max(height, overviewHeightFor(object, free*l.weights[i]/sum))
		}
		var x float32
		for i, object := range row {
			width := free * l.weights[i] / sum
			object.Move(fyne.NewPos(x, y))
			object.Resize(fyne.NewSize(width, height))
			x += width + l.gap
		}
		y += height + l.rowGap
	}
}

// overviewInsetLayout insets one object and centers it at most maxWidth wide.
type overviewInsetLayout struct {
	side, top, bottom float32
	// maxWidth is zero for no limit.
	maxWidth float32
}

func (l overviewInsetLayout) width(total float32) float32 {
	if l.maxWidth > 0 {
		total = min(total, l.maxWidth)
	}

	return total - 2*l.side
}

func (l overviewInsetLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return objects[0].MinSize().AddWidthHeight(2*l.side, l.top+l.bottom)
}

func (l overviewInsetLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	width := l.width(size.Width)
	height := overviewHeightFor(objects[0], width)
	objects[0].Move(fyne.NewPos((size.Width-width)/2, l.top))
	objects[0].Resize(fyne.NewSize(width, height))
}

// overviewTightLayout removes the padding around a label, so that it lines up
// with plain text. The padding is transparent and may overlap neighbours.
type overviewTightLayout struct{}

func newOverviewTight(label fyne.CanvasObject) *fyne.Container {
	return container.New(overviewTightLayout{}, label)
}

func (overviewTightLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	padding := 2 * theme.InnerPadding()
	least := objects[0].MinSize()

	return fyne.NewSize(max(0, least.Width-padding), max(0, least.Height-padding))
}

func (overviewTightLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	padding := theme.InnerPadding()
	objects[0].Move(fyne.NewPos(-padding, -padding))
	objects[0].Resize(size.AddWidthHeight(2*padding, 2*padding))
}

// overviewHeaderLayout is the badge, the name and ID, and a control at the
// right. Its objects are in this order. The control moves below when they don't
// fit in one row, which its height has to know, so it remembers the last layout.
type overviewHeaderLayout struct {
	gap     float32
	stacked bool
}

func (l *overviewHeaderLayout) row(objects []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	for _, object := range objects {
		if !object.Visible() {
			continue
		}
		least := object.MinSize()
		size.Width += least.Width + l.gap
		size.Height = max(size.Height, least.Height)
	}

	return size.SubtractWidthHeight(l.gap, 0)
}

func (l *overviewHeaderLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	if !l.stacked {
		return l.row(objects)
	}
	top, below := l.row(objects[:2]), objects[2].MinSize()

	return fyne.NewSize(max(top.Width, below.Width), top.Height+l.gap+below.Height)
}

func (l *overviewHeaderLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	badge, text, trailing := objects[0], objects[1], objects[2]
	l.stacked = trailing.Visible() && l.row(objects).Width > size.Width
	line := size.Height
	var left, right float32
	if trailing.Visible() {
		least := trailing.MinSize()
		trailing.Resize(least)
		if l.stacked {
			line -= least.Height + l.gap
			trailing.Move(fyne.NewPos(0, line+l.gap))
		} else {
			trailing.Move(fyne.NewPos(size.Width-least.Width, (size.Height-least.Height)/2))
			right = least.Width + l.gap
		}
	}
	if badge.Visible() {
		least := badge.MinSize()
		badge.Resize(least)
		badge.Move(fyne.NewPos(0, (line-least.Height)/2))
		left = least.Width + l.gap
	}
	width := size.Width - left - right
	height := overviewHeightFor(text, width)
	text.Move(fyne.NewPos(left, (line-height)/2))
	text.Resize(fyne.NewSize(width, height))
}

// overviewTitleLayout keeps the marks right after a title which wraps when it
// is long. Its first object is the tight title label.
type overviewTitleLayout struct{ gap float32 }

func (l overviewTitleLayout) extras(objects []fyne.CanvasObject) (width, height float32) {
	for _, object := range objects[1:] {
		if object.Visible() {
			least := object.MinSize()
			width += least.Width + l.gap
			height = max(height, least.Height)
		}
	}

	return width, height
}

func (l overviewTitleLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	width, height := l.extras(objects)

	return fyne.NewSize(width+objects[0].MinSize().Width, max(height, objects[0].MinSize().Height))
}

func (l overviewTitleLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	extras, _ := l.extras(objects)
	width := size.Width - extras
	line := float32(0)
	if tight, ok := objects[0].(*fyne.Container); ok {
		if label, ok := tight.Objects[0].(*widget.Label); ok {
			textSize := label.Theme().Size(label.SizeName)
			natural := fyne.MeasureText(label.Text, textSize, label.TextStyle)
			// One unit more, so that rounding doesn't wrap a title that fits.
			width = min(width, natural.Width+1)
			line = natural.Height
		}
	}
	height := overviewHeightFor(objects[0], width)
	// A one-line title is centered with taller marks.
	top := max(0, (size.Height-height)/2)
	objects[0].Move(fyne.NewPos(0, top))
	objects[0].Resize(fyne.NewSize(width, height))
	x := width + l.gap
	for _, object := range objects[1:] {
		if !object.Visible() {
			continue
		}
		least := object.MinSize()
		object.Resize(least)
		object.Move(fyne.NewPos(x, top+(line-least.Height)/2))
		x += least.Width + l.gap
	}
}

// overviewKeyLayout is the key between its label and the Copy button, all
// centered. Its objects are in this order.
type overviewKeyLayout struct{ gap float32 }

func (l overviewKeyLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	for _, object := range objects {
		if object.Visible() {
			least := object.MinSize()
			size.Width += least.Width + l.gap
			size.Height = max(size.Height, least.Height)
		}
	}

	return size
}

func (l overviewKeyLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	label, key, button := objects[0], objects[1], objects[2]
	place := func(object fyne.CanvasObject, x float32, own fyne.Size) {
		object.Resize(own)
		object.Move(fyne.NewPos(x, (size.Height-own.Height)/2))
	}
	left := label.MinSize().Width + l.gap
	place(label, 0, label.MinSize())
	width := size.Width - left
	if button.Visible() {
		least := button.MinSize()
		place(button, size.Width-least.Width, least)
		width -= least.Width + l.gap
	}
	place(key, left, fyne.NewSize(width, overviewHeightFor(key, width)))
}

// overviewIDLayout keeps the ID line as low as its text; the copy button's
// padding may overlap the lines around it.
type overviewIDLayout struct{ gap float32 }

func (overviewIDLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	for i, object := range objects {
		least := object.MinSize()
		size.Width += least.Width
		if i == 0 {
			size.Height = least.Height + 4
		}
	}

	return size
}

func (l overviewIDLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	var x float32
	for _, object := range objects {
		least := object.MinSize()
		object.Resize(least)
		object.Move(fyne.NewPos(x, (size.Height-least.Height)/2))
		x += least.Width + l.gap
	}
}

// overviewIconLayout is an icon before a text which gets the rest.
type overviewIconLayout struct{}

func (overviewIconLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	size := objects[1].MinSize()
	if objects[0].Visible() {
		icon := objects[0].MinSize()
		size = fyne.NewSize(size.Width+icon.Width+overviewReadingGap, max(size.Height, icon.Height))
	}

	return size
}

func (overviewIconLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	var left float32
	if objects[0].Visible() {
		icon := objects[0].MinSize()
		objects[0].Resize(icon)
		objects[0].Move(fyne.NewPos(0, (size.Height-icon.Height)/2))
		left = icon.Width + overviewReadingGap
	}
	objects[1].Move(fyne.NewPos(left, 0))
	objects[1].Resize(fyne.NewSize(size.Width-left, size.Height))
}

// overviewPairLayout is a label with its value at the right. The label is cut
// when both don't fit.
type overviewPairLayout struct{ value *overviewReading }

func (overviewPairLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	label, value := objects[0].MinSize(), objects[1].MinSize()

	return fyne.NewSize(label.Width+value.Width, max(label.Height, value.Height))
}

func (l overviewPairLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	const gap = 8
	width := min(l.value.width(), size.Width)
	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(fyne.NewSize(max(0, size.Width-width-gap), size.Height))
	objects[1].Move(fyne.NewPos(size.Width-width, 0))
	objects[1].Resize(fyne.NewSize(width, size.Height))
}
