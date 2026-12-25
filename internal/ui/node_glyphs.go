package ui

import (
	"bytes"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
)

// nodeGlyphResource is a line icon in a theme color. Fyne's themed resources
// recolor fills only, so this one rewrites "currentColor" itself. It must not
// implement fyne.ThemedResource, or Fyne would recolor it again.
type nodeGlyphResource struct {
	glyph     resources.Glyph
	colorName fyne.ThemeColorName
	// contentColor is the color of the last Content call.
	contentColor string
}

// newNodeGlyph takes the color by name, Fyne's or a node color. Give every
// image its own resource.
func newNodeGlyph(glyph resources.Glyph, colorName fyne.ThemeColorName) *nodeGlyphResource {
	return &nodeGlyphResource{glyph: glyph, colorName: colorName}
}

// Name carries the color, because Fyne caches rendered SVGs by name. It is the
// color of the content last read: an image resized after a theme change, but
// not yet refreshed, still draws that content and must not cache it under the
// new color's name.
func (r *nodeGlyphResource) Name() string {
	if r.contentColor == "" {
		return r.nameFor(r.themeColor())
	}

	return r.nameFor(r.contentColor)
}

func (r *nodeGlyphResource) Content() []byte {
	r.contentColor = r.themeColor()

	return bytes.ReplaceAll(resources.GlyphSVG(r.glyph), []byte("currentColor"), []byte("#"+r.contentColor))
}

// stale reports that the theme's color changed since the content was read.
func (r *nodeGlyphResource) stale() bool {
	return r.contentColor != r.themeColor()
}

func (r *nodeGlyphResource) nameFor(hexColor string) string {
	return fmt.Sprintf("glyph_%s_%s.svg", r.glyph, hexColor)
}

func (r *nodeGlyphResource) themeColor() string {
	c := toNRGBA(nodeThemeColor(theme.Current(), r.colorName))

	return fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B)
}

// nodeGlyphIcon shows a glyph. Use it instead of widget.Icon, which doesn't
// redraw for the same resource.
type nodeGlyphIcon struct {
	widget.BaseWidget

	resource *nodeGlyphResource
}

func newNodeGlyphIcon(glyph resources.Glyph, colorName fyne.ThemeColorName) *nodeGlyphIcon {
	i := &nodeGlyphIcon{resource: newNodeGlyph(glyph, colorName)}
	i.ExtendBaseWidget(i)

	return i
}

// sync redraws if the theme changed while the widget was out of the tree.
func (i *nodeGlyphIcon) sync() {
	if i.resource.stale() {
		i.Refresh()
	}
}

func (i *nodeGlyphIcon) CreateRenderer() fyne.WidgetRenderer {
	image := canvas.NewImageFromResource(i.resource)
	image.FillMode = canvas.ImageFillContain
	image.Resize(i.Size())

	return &nodeGlyphIconRenderer{icon: i, image: image}
}

type nodeGlyphIconRenderer struct {
	icon  *nodeGlyphIcon
	image *canvas.Image
}

func (r *nodeGlyphIconRenderer) Destroy() {}

func (r *nodeGlyphIconRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.image} }

func (r *nodeGlyphIconRenderer) MinSize() fyne.Size {
	return fyne.NewSquareSize(r.icon.Theme().Size(theme.SizeNameInlineIcon))
}

func (r *nodeGlyphIconRenderer) Layout(size fyne.Size) { r.image.Resize(size) }

func (r *nodeGlyphIconRenderer) Refresh() {
	r.image.Resource = r.icon.resource
	r.image.Refresh()
}

// setNodeButtonGlyph gives the button a glyph in the color of its state. Call
// it again after enabling or disabling the button or changing its importance:
// Fyne recolors only the fills of a disabled button's icon.
func setNodeButtonGlyph(button *widget.Button, glyph resources.Glyph) {
	colorName := theme.ColorNameForeground
	switch {
	case button.Disabled():
		colorName = theme.ColorNameDisabled
	case button.Importance == widget.HighImportance:
		colorName = theme.ColorNameForegroundOnPrimary
	}
	button.SetIcon(newNodeGlyph(glyph, colorName))
}
