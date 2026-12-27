package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	appIconTileWidth     float32 = 128
	appIconTilePadding   float32 = 12
	appIconPreviewSize   float32 = 48
	appIconTileGap       float32 = 8 // between the preview and the name
	appIconTileRadius    float32 = 6
	appIconPickerGap     float32 = 10
	appIconCheckSize     float32 = 20
	appIconCheckInset    float32 = 8
	appIconCheckMarkSize float32 = 14
	appIconFocusInset    float32 = 3
)

// appIconPicker is a row of tiles to choose the application icon from. Where
// they don't fit, it takes more rows, and its height follows its width.
type appIconPicker struct {
	widget.BaseWidget

	tiles    []*appIconTile
	selected config.ApplicationIcon
	// columns is that of the last layout.
	columns int
}

func newAppIconPicker(selected config.ApplicationIcon, variant fyne.ThemeVariant) *appIconPicker {
	p := &appIconPicker{}
	for _, info := range config.ApplicationIcons() {
		p.tiles = append(p.tiles, newAppIconTile(info, variant, func() { p.SetSelected(info.ID) }))
	}
	p.columns = len(p.tiles)
	p.ExtendBaseWidget(p)
	p.SetSelected(selected)

	return p
}

func (p *appIconPicker) Selected() config.ApplicationIcon { return p.selected }

func (p *appIconPicker) SetSelected(icon config.ApplicationIcon) {
	p.selected = config.NormalizeApplicationIcon(icon)
	for _, tile := range p.tiles {
		tile.setSelected(tile.info.ID == p.selected)
	}
}

// ApplyTheme redraws the previews, also while the picker is not shown.
func (p *appIconPicker) ApplyTheme(variant fyne.ThemeVariant) {
	for _, tile := range p.tiles {
		tile.variant = variant
		tile.Refresh()
	}
}

func (p *appIconPicker) CreateRenderer() fyne.WidgetRenderer {
	return &appIconPickerRenderer{picker: p}
}

// appIconPickerColumns is all tiles in one row if they fit, else half of them,
// else two.
func appIconPickerColumns(tiles int, width, tileWidth float32) int {
	for _, columns := range []int{tiles, (tiles + 1) / 2} {
		if float32(columns)*tileWidth+float32(columns-1)*appIconPickerGap <= width {
			return columns
		}
	}

	return min(tiles, 2)
}

type appIconPickerRenderer struct {
	picker *appIconPicker
}

func (r *appIconPickerRenderer) Destroy() {}

func (r *appIconPickerRenderer) Objects() []fyne.CanvasObject {
	objects := make([]fyne.CanvasObject, len(r.picker.tiles))
	for i, tile := range r.picker.tiles {
		objects[i] = tile
	}

	return objects
}

func (r *appIconPickerRenderer) tileMinSize() fyne.Size {
	var size fyne.Size
	for _, tile := range r.picker.tiles {
		size = size.Max(tile.MinSize())
	}

	return size
}

// MinSize is two tiles wide, so that the picker doesn't widen the window, and as
// high as the rows of the last layout.
func (r *appIconPickerRenderer) MinSize() fyne.Size {
	tile := r.tileMinSize()
	narrowest := min(len(r.picker.tiles), 2)
	rows := (len(r.picker.tiles) + r.picker.columns - 1) / r.picker.columns

	return fyne.NewSize(
		float32(narrowest)*tile.Width+float32(narrowest-1)*appIconPickerGap,
		float32(rows)*tile.Height+float32(rows-1)*appIconPickerGap,
	)
}

func (r *appIconPickerRenderer) Layout(size fyne.Size) {
	if size.Width <= 0 {
		return
	}
	tile := r.tileMinSize()
	columns := appIconPickerColumns(len(r.picker.tiles), size.Width, tile.Width)
	r.picker.columns = columns
	width := (size.Width - float32(columns-1)*appIconPickerGap) / float32(columns)
	for i, object := range r.picker.tiles {
		object.Resize(fyne.NewSize(width, tile.Height))
		object.Move(fyne.NewPos(
			float32(i%columns)*(width+appIconPickerGap),
			float32(i/columns)*(tile.Height+appIconPickerGap),
		))
	}
}

func (r *appIconPickerRenderer) Refresh() {
	r.Layout(r.picker.Size())
	for _, tile := range r.picker.tiles {
		tile.Refresh()
	}
}

// appIconTile shows one icon. Its whole face selects it.
type appIconTile struct {
	widget.BaseWidget

	info     config.ApplicationIconInfo
	variant  fyne.ThemeVariant
	onSelect func()

	selected, hovered, focused bool
}

var (
	_ fyne.Tappable     = (*appIconTile)(nil)
	_ fyne.Focusable    = (*appIconTile)(nil)
	_ fyne.Accessible   = (*appIconTile)(nil)
	_ desktop.Hoverable = (*appIconTile)(nil)
)

func newAppIconTile(info config.ApplicationIconInfo, variant fyne.ThemeVariant, onSelect func()) *appIconTile {
	t := &appIconTile{info: info, variant: variant, onSelect: onSelect}
	t.ExtendBaseWidget(t)

	return t
}

func (t *appIconTile) setSelected(selected bool) {
	if t.selected == selected {
		return
	}
	t.selected = selected
	t.Refresh()
}

// AccessibilityLabel names the selection, for which Fyne has no role.
func (t *appIconTile) AccessibilityLabel() string {
	if t.selected {
		return t.info.Name + ", selected"
	}

	return t.info.Name
}

func (t *appIconTile) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleButton }

func (t *appIconTile) Tapped(*fyne.PointEvent) { t.onSelect() }

func (t *appIconTile) FocusGained() {
	t.focused = true
	t.Refresh()
}

func (t *appIconTile) FocusLost() {
	t.focused = false
	t.Refresh()
}

func (t *appIconTile) TypedRune(rune) {}

func (t *appIconTile) TypedKey(event *fyne.KeyEvent) {
	if isChatActivationKey(event.Name) {
		t.onSelect()
	}
}

func (t *appIconTile) MouseIn(*desktop.MouseEvent) {
	t.hovered = true
	t.Refresh()
}

func (t *appIconTile) MouseMoved(*desktop.MouseEvent) {}

func (t *appIconTile) MouseOut() {
	t.hovered = false
	t.Refresh()
}

func (t *appIconTile) CreateRenderer() fyne.WidgetRenderer {
	name := canvas.NewText(t.info.Name, color.Transparent)
	name.Alignment = fyne.TextAlignCenter
	r := &appIconTileRenderer{
		tile:    t,
		face:    canvas.NewRectangle(color.Transparent),
		focus:   canvas.NewRectangle(color.Transparent),
		preview: &canvas.Image{FillMode: canvas.ImageFillContain},
		name:    name,
		circle:  canvas.NewCircle(color.Transparent),
		check:   canvas.NewImageFromResource(theme.NewColoredResource(theme.ConfirmIcon(), theme.ColorNameForegroundOnPrimary)),
	}
	r.Refresh()

	return r
}

type appIconTileRenderer struct {
	tile        *appIconTile
	face, focus *canvas.Rectangle
	preview     *canvas.Image
	name        *canvas.Text
	circle      *canvas.Circle
	check       *canvas.Image
}

func (r *appIconTileRenderer) Destroy() {}

func (r *appIconTileRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face, r.focus, r.preview, r.name, r.circle, r.check}
}

// nameSize is that of the bold name, so that selecting doesn't change sizes.
func (r *appIconTileRenderer) nameSize() fyne.Size {
	return fyne.MeasureText(r.name.Text, r.name.TextSize, fyne.TextStyle{Bold: true})
}

func (r *appIconTileRenderer) MinSize() fyne.Size {
	name := r.nameSize()

	return fyne.NewSize(
		max(appIconTileWidth, name.Width+2*appIconTilePadding),
		appIconPreviewSize+appIconTileGap+name.Height+2*appIconTilePadding,
	)
}

func (r *appIconTileRenderer) Layout(size fyne.Size) {
	r.face.Resize(size)
	r.focus.Resize(size.SubtractWidthHeight(2*appIconFocusInset, 2*appIconFocusInset))
	r.focus.Move(fyne.NewSquareOffsetPos(appIconFocusInset))
	r.preview.Resize(fyne.NewSquareSize(appIconPreviewSize))
	r.preview.Move(fyne.NewPos((size.Width-appIconPreviewSize)/2, appIconTilePadding))
	r.name.Resize(fyne.NewSize(size.Width, r.nameSize().Height))
	r.name.Move(fyne.NewPos(0, appIconTilePadding+appIconPreviewSize+appIconTileGap))
	corner := fyne.NewPos(size.Width-appIconCheckInset-appIconCheckSize, appIconCheckInset)
	r.circle.Resize(fyne.NewSquareSize(appIconCheckSize))
	r.circle.Move(corner)
	r.check.Resize(fyne.NewSquareSize(appIconCheckMarkSize))
	r.check.Move(corner.Add(fyne.NewSquareOffsetPos((appIconCheckSize - appIconCheckMarkSize) / 2)))
}

func (r *appIconTileRenderer) Refresh() {
	t := r.tile
	th := t.Theme()

	fill, border := widgets.WindowColorSidebar, widgets.WindowColorDivider
	if t.hovered {
		fill = widgets.WindowColorHover
	}
	if t.selected {
		fill, border = widgets.WindowColorSelected, theme.ColorNamePrimary
	}
	primary := nodeThemeColor(th, theme.ColorNamePrimary)
	r.face.FillColor = nodeThemeColor(th, fill)
	r.face.StrokeColor = nodeThemeColor(th, border)
	r.face.StrokeWidth = 1
	r.face.CornerRadius = appIconTileRadius

	// Inside the border, so that it differs from the selection.
	r.focus.FillColor = color.Transparent
	r.focus.StrokeColor = nodeThemeColor(th, widgets.WindowColorText)
	r.focus.StrokeWidth = 2
	r.focus.CornerRadius = appIconTileRadius - appIconFocusInset
	r.focus.Hidden = !t.focused

	r.preview.Resource = resources.AppIconResource(t.info.ID, t.variant)
	r.name.Color = nodeThemeColor(th, widgets.WindowColorText)
	r.name.TextSize = th.Size(theme.SizeNameText)
	r.name.TextStyle = fyne.TextStyle{Bold: t.selected}
	r.circle.FillColor = primary
	r.circle.Hidden = !t.selected
	r.check.Hidden = !t.selected

	r.Layout(t.Size())
	r.face.Refresh()
	r.focus.Refresh()
	r.preview.Refresh()
	r.name.Refresh()
	r.circle.Refresh()
	r.check.Refresh()
}
