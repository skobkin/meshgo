package ui

import (
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const textEllipsis = "…"

// themedText is a canvas.Text that follows the theme, without the padding of a
// label. Call Refresh after changing fields; the setters do it themselves.
type themedText struct {
	widget.BaseWidget

	Text      string
	ColorName fyne.ThemeColorName
	// SizeOffset is added to the theme's text size.
	SizeOffset float32
	Style      fyne.TextStyle
	Alignment  fyne.TextAlign
	// Truncate cuts the text to the widget's width. The minimum width is then
	// that of an ellipsis, so the parent has to give the widget its width.
	Truncate bool

	drawn nodeLook
}

func newThemedText(text string, colorName fyne.ThemeColorName) *themedText {
	t := &themedText{Text: text, ColorName: colorName}
	t.ExtendBaseWidget(t)

	return t
}

// SetText is cheap for the text already shown, as recycled rows need.
func (t *themedText) SetText(text string) {
	if t.Text == text {
		t.sync()

		return
	}
	t.Text = text
	t.Refresh()
}

func (t *themedText) SetColorName(name fyne.ThemeColorName) {
	if t.ColorName == name {
		t.sync()

		return
	}
	t.ColorName = name
	t.Refresh()
}

// sync redraws if the theme changed while the widget was out of the tree.
func (t *themedText) sync() {
	if t.drawn != t.look() {
		t.Refresh()
	}
}

func (t *themedText) look() nodeLook {
	th := t.Theme()
	name := t.ColorName
	if name == "" {
		name = theme.ColorNameForeground
	}

	return nodeLook{
		first:    toNRGBA(nodeThemeColor(th, name)),
		textSize: th.Size(theme.SizeNameText) + t.SizeOffset,
	}
}

func (t *themedText) CreateRenderer() fyne.WidgetRenderer {
	r := &themedTextRenderer{text: t, drawn: canvas.NewText("", nil)}
	r.apply()
	r.Layout(t.Size())

	return r
}

type themedTextRenderer struct {
	text  *themedText
	drawn *canvas.Text
}

func (r *themedTextRenderer) Destroy() {}

func (r *themedTextRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.drawn} }

func (r *themedTextRenderer) MinSize() fyne.Size {
	if !r.text.Truncate {
		return fyne.MeasureText(r.text.Text, r.drawn.TextSize, r.drawn.TextStyle)
	}

	return fyne.MeasureText(textEllipsis, r.drawn.TextSize, r.drawn.TextStyle)
}

func (r *themedTextRenderer) Layout(size fyne.Size) {
	shown := r.text.Text
	if r.text.Truncate {
		shown = truncateText(shown, size.Width, r.drawn.TextSize, r.drawn.TextStyle)
	}
	if r.drawn.Text != shown {
		r.drawn.Text = shown
		r.drawn.Refresh()
	}
	height := r.drawn.MinSize().Height
	r.drawn.Resize(fyne.NewSize(size.Width, height))
	r.drawn.Move(fyne.NewPos(0, (size.Height-height)/2))
}

func (r *themedTextRenderer) Refresh() {
	r.apply()
	r.Layout(r.text.Size())
	r.drawn.Refresh()
}

func (r *themedTextRenderer) apply() {
	look := r.text.look()
	r.text.drawn = look
	r.drawn.Color = look.first
	r.drawn.TextSize = look.textSize
	r.drawn.TextStyle = r.text.Style
	r.drawn.Alignment = r.text.Alignment
	if !r.text.Truncate {
		r.drawn.Text = r.text.Text
	}
}

// truncateText shortens text with an ellipsis until it fits the width. It cuts
// between characters as they are seen, so that no emoji falls apart. The cut is
// searched in halves, which needs few measurements.
func truncateText(text string, width, textSize float32, style fyne.TextStyle) string {
	fits := func(shown string) bool {
		return fyne.MeasureText(shown, textSize, style).Width <= width
	}
	if fits(text) {
		return text
	}
	ends := graphemeEnds(text)
	shortened := func(n int) string {
		return strings.TrimRight(text[:ends[n]], " ") + textEllipsis
	}
	// The whole text, the last of ends, is known not to fit.
	n := sort.Search(len(ends)-1, func(i int) bool { return !fits(shortened(i)) }) - 1
	// Shaping can make a longer beginning narrower, so the next few are tried
	// too.
	for next := min(n+4, len(ends)-2); next > n; next-- {
		if fits(shortened(next)) {
			n = next
		}
	}
	if n < 0 {
		return textEllipsis
	}

	return shortened(n)
}

func smallTextSize(textSize float32) float32 {
	return textSize - 1
}
