package mapwidgets

import (
	"cmp"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

const (
	// fullLevels is how far up a tile is drawn in full as a placeholder. Further
	// up only the needed part of it is copied, as the software painter allocates
	// a stretched image in full. At 3 levels that is 16 MiB for a tile of 256
	// physical pixels, four times that at scales from 1.5 to 2 where it has 512,
	// and up to double between whole levels.
	fullLevels = 3
	// childLevels is how far down loaded tiles can stand in while zooming out.
	childLevels = 3
	// maxPooledImages limits the unused image objects which are kept for later.
	maxPooledImages = 128
	// edgeBias keeps float32 errors from moving an edge by a pixel, in physical
	// pixels. The software painter rounds up, and the GL painter to the nearest.
	edgeBias = 1.0 / 64
)

// TileSource gives the images of the tiles. TileStore is one.
type TileSource interface {
	// SetWanted lists the tiles to load, the most important first.
	SetWanted(keys []TileKey)
	// Image returns a loaded tile, or nil. Its pixels must not change afterwards.
	Image(key TileKey) *image.RGBA
}

// piece is what one image shows: the tile from, or its part under the tile at.
// Both are the same when the tile is drawn in full.
type piece struct {
	from, at TileKey
}

func whole(key TileKey) piece { return piece{from: key, at: key} }

// partCopy is the copy of a piece, and the image it was made from.
type partCopy struct {
	source, pixels *image.RGBA
}

// TileLayer draws the map tiles of a Viewport. It takes no input.
//
// Per frame it only moves and resizes its images and edits the object list
// itself, as a Refresh of a parent would upload every texture again.
type TileLayer struct {
	widget.BaseWidget

	source TileSource
	view   Viewport
	target Viewport
	hasSet bool
	// scale and offset are what the images were placed for.
	scale  float32
	offset fyne.Position

	tiles *fyne.Container
	// repaint is refreshed to make the canvas draw after the object list changed.
	repaint *canvas.Rectangle
	drawn   map[piece]*canvas.Image
	want    map[piece]*image.RGBA
	parts   map[piece]partCopy
	pool    []*canvas.Image
	wanted  []TileKey
}

var _ fyne.Widget = (*TileLayer)(nil)

// NewTileLayer draws nothing until SetView is called.
func NewTileLayer(source TileSource) *TileLayer {
	l := &TileLayer{
		source:  source,
		repaint: canvas.NewRectangle(color.Transparent),
		drawn:   make(map[piece]*canvas.Image),
		want:    make(map[piece]*image.RGBA),
		parts:   make(map[piece]partCopy),
	}
	l.tiles = &fyne.Container{Objects: []fyne.CanvasObject{l.repaint}}
	l.ExtendBaseWidget(l)

	return l
}

// SetView shows the view and loads the tiles of target, which is the view where
// the movement ends. It equals view when nothing moves.
func (l *TileLayer) SetView(view, target Viewport) {
	l.view = view.Clamped()
	l.target = target.Clamped()
	l.hasSet = true
	l.update()
}

// TilesChanged shows new images of the source. Call it on the UI thread.
func (l *TileLayer) TilesChanged() {
	l.update()
}

// TileSize is the logical size of a tile at a whole zoom level. Whatever is drawn
// over the map must use it too.
func (l *TileLayer) TileSize() float64 {
	scale, _ := l.screen()

	return TileSizeForScale(scale)
}

// CreateRenderer is for Fyne.
func (l *TileLayer) CreateRenderer() fyne.WidgetRenderer {
	clip := container.NewClip(l.tiles)

	return &tileLayerRenderer{layer: l, clip: clip, objects: []fyne.CanvasObject{clip}}
}

// screen is the scale of the canvas and the place of the layer on it.
func (l *TileLayer) screen() (float32, fyne.Position) {
	app := fyne.CurrentApp()
	if app == nil || app.Driver() == nil {
		return 1, fyne.Position{}
	}
	c := app.Driver().CanvasForObject(l)
	if c == nil || !(c.Scale() > 0) {
		return 1, fyne.Position{}
	}

	return c.Scale(), app.Driver().AbsolutePositionForObject(l)
}

// tileGrid places the tiles of one view on the physical pixels of the canvas.
type tileGrid struct {
	view Viewport
	// originX and originY are the whole pixel of the north-west corner of the world.
	originX, originY, world float64
	tileSize, scale         float64
	offset                  fyne.Position
	size                    fyne.Size
}

func newTileGrid(view Viewport, scale float32, offset fyne.Position, size fyne.Size) tileGrid {
	g := tileGrid{view: view, tileSize: TileSizeForScale(scale), scale: float64(scale), offset: offset, size: size}
	g.world = view.worldPixels(g.tileSize) * g.scale
	width, height := viewSize(size)
	g.originX = math.Round((float64(offset.X)+width/2)*g.scale - view.CenterX*g.world)
	g.originY = math.Round((float64(offset.Y)+height/2)*g.scale - view.CenterY*g.world)

	return g
}

// edges are the tile's sides in physical pixels of the canvas. Neighbours and
// ancestors compute a shared side from the same number, so there are no seams.
func (g tileGrid) edges(key TileKey) (left, top, right, bottom float64) {
	span := g.world / float64(int(1)<<key.Z)

	return g.originX + math.Round(float64(key.X)*span), g.originY + math.Round(float64(key.Y)*span),
		g.originX + math.Round(float64(key.X+1)*span), g.originY + math.Round(float64(key.Y+1)*span)
}

// place gives the tile's position and size in the layer.
func (g tileGrid) place(key TileKey) (fyne.Position, fyne.Size) {
	left, top, right, bottom := g.edges(key)
	logical := func(pixels float64) float32 { return float32((pixels - edgeBias) / g.scale) }
	pos := fyne.NewPos(
		float32((left-edgeBias)/g.scale-float64(g.offset.X)),
		float32((top-edgeBias)/g.scale-float64(g.offset.Y)),
	)

	return pos, fyne.NewSize(logical(right-left), logical(bottom-top))
}

// visible tells whether the tile has a pixel inside the layer.
func (g tileGrid) visible(key TileKey) bool {
	width, height := viewSize(g.size)
	if width == 0 || height == 0 {
		return false
	}
	left, top, right, bottom := g.edges(key)
	// The layer's sides are rarely whole pixels, so count a partly covered one.
	first := func(start float32) float64 { return math.Floor(float64(start)*g.scale + edgeBias) }
	end := func(start float32, length float64) float64 {
		return math.Ceil((float64(start)+length)*g.scale - edgeBias)
	}

	return left < end(g.offset.X, width) && right > first(g.offset.X) &&
		top < end(g.offset.Y, height) && bottom > first(g.offset.Y)
}

// visibleTiles is VisibleTiles by the rounded edges. Rounding can move a tile
// away from a side of the layer, and then its neighbour shows there.
func (g tileGrid) visibleTiles(level int) []TileKey {
	if g.size.Width <= 0 || g.size.Height <= 0 {
		return nil
	}
	margin := float32(4 / g.scale)
	keys := g.view.VisibleTiles(g.size.Add(fyne.NewSize(margin, margin)), g.tileSize, level)

	return slices.DeleteFunc(keys, func(key TileKey) bool { return !g.visible(key) })
}

func (l *TileLayer) update() {
	scale, offset := l.screen()
	l.scale, l.offset = scale, offset
	size := l.Size()
	clear(l.want)

	var (
		grid tileGrid
		keys []TileKey
	)
	if l.hasSet {
		grid = newTileGrid(l.view, scale, offset, size)
		keys = newTileGrid(l.target, scale, offset, size).visibleTiles(l.target.TileLevel())

		level := l.view.TileLevel()
		for _, key := range grid.visibleTiles(level) {
			l.collect(key)
		}
		// Loaded tiles of the target are shown before the view reaches them.
		for _, key := range keys {
			if key.Z < level-fullLevels {
				continue
			}
			if img := l.source.Image(key); img != nil {
				l.want[whole(key)] = img
			}
		}
	}

	if !slices.Equal(l.wanted, keys) {
		l.wanted = keys
		l.source.SetWanted(keys)
	}
	l.apply(grid)
}

// collect picks what to draw where the tile belongs.
func (l *TileLayer) collect(key TileKey) {
	if img := l.source.Image(key); img != nil {
		l.want[whole(key)] = img

		return
	}

	// However far up it is, a loaded ancestor is better than nothing.
	var (
		above    TileKey
		aboveImg *image.RGBA
	)
	for parent := key; aboveImg == nil; {
		var ok bool
		if parent, ok = parent.Parent(); !ok {
			break
		}
		above, aboveImg = parent, l.source.Image(parent)
	}

	if l.collectChildren(key, childLevels) || aboveImg == nil {
		return
	}
	placeholder := whole(above)
	if key.Z-above.Z > fullLevels {
		placeholder.at = TileKey{Z: key.Z - fullLevels, X: key.X >> fullLevels, Y: key.Y >> fullLevels}
	}
	l.want[placeholder] = aboveImg
}

// collectChildren adds the loaded tiles below this one, and tells whether they
// cover all of it.
func (l *TileLayer) collectChildren(key TileKey, depth int) bool {
	if depth == 0 || key.Z >= MaxZoom {
		return false
	}

	covered := true
	for _, child := range key.Children() {
		if img := l.source.Image(child); img != nil {
			l.want[whole(child)] = img
		} else if !l.collectChildren(child, depth-1) {
			covered = false
		}
	}

	return covered
}

// apply brings the image objects in line with l.want.
func (l *TileLayer) apply(grid tileGrid) {
	listChanged, pixelsChanged := false, false

	for p := range l.want {
		if !grid.visible(p.at) {
			delete(l.want, p)
		}
	}
	l.copyParts()
	for p, img := range l.drawn {
		if _, ok := l.want[p]; ok {
			continue
		}
		delete(l.drawn, p)
		listChanged = true
		if len(l.pool) < maxPooledImages {
			img.Image = nil // don't keep the pixels in memory
			l.pool = append(l.pool, img)
		}
	}

	for p, pixels := range l.want {
		img := l.drawn[p]
		if img == nil {
			img = l.takeImage()
			l.drawn[p] = img
			listChanged = true
		}
		pos, size := grid.place(p.at)
		img.Move(pos)
		changed := img.Image != image.Image(pixels)
		if changed {
			img.Image = pixels
		}
		// Resize and Refresh both upload the texture, so do it once.
		if img.Size() != size {
			img.Resize(size)
		} else if changed {
			img.Refresh()
			pixelsChanged = true
		}
	}

	if listChanged {
		l.tiles.Objects = l.objects()
	}
	if listChanged || pixelsChanged {
		canvas.Refresh(l.repaint)
	}
}

// copyParts replaces the images of partly drawn tiles with copies of the parts.
// A copy is kept for as long as it is drawn.
func (l *TileLayer) copyParts() {
	for p, source := range l.want {
		if p.from == p.at {
			continue
		}
		part := l.parts[p]
		if part.source != source {
			part = partCopy{source: source, pixels: copyPart(source, p)}
			l.parts[p] = part
		}
		l.want[p] = part.pixels
	}
	for p := range l.parts {
		if _, ok := l.want[p]; !ok {
			delete(l.parts, p)
		}
	}
}

// copyPart copies what the tile p.at covers of the image of p.from. It copies
// rather than using SubImage, as Fyne ignores the stride when it uploads.
func copyPart(source *image.RGBA, p piece) *image.RGBA {
	shift := p.at.Z - p.from.Z
	// span returns the first pixel of the part and the number of them.
	span := func(index, pixels int) (int, int) {
		first := index * pixels >> shift

		// Very far up, the part is smaller than a pixel.
		return first, max(1, (index+1)*pixels>>shift-first)
	}
	x, width := span(p.at.X-p.from.X<<shift, source.Rect.Dx())
	y, height := span(p.at.Y-p.from.Y<<shift, source.Rect.Dy())
	part := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(part, part.Rect, source, source.Rect.Min.Add(image.Pt(x, y)), draw.Src)

	return part
}

func (l *TileLayer) takeImage() *canvas.Image {
	if n := len(l.pool); n > 0 {
		img := l.pool[n-1]
		l.pool = l.pool[:n-1]

		return img
	}

	return &canvas.Image{FillMode: canvas.ImageFillStretch, ScaleMode: canvas.ImageScaleFastest}
}

// objects lists the images with the coarser levels below the finer ones. It is a
// new slice, as Fyne may be walking the old one.
func (l *TileLayer) objects() []fyne.CanvasObject {
	pieces := make([]piece, 0, len(l.drawn))
	for p := range l.drawn {
		pieces = append(pieces, p)
	}
	// How coarse a piece is depends on where its pixels come from.
	slices.SortFunc(pieces, func(a, b piece) int {
		return cmp.Or(cmp.Compare(a.from.Z, b.from.Z), cmp.Compare(a.at.Z, b.at.Z),
			cmp.Compare(a.at.Y, b.at.Y), cmp.Compare(a.at.X, b.at.X))
	})

	objects := make([]fyne.CanvasObject, 0, len(pieces)+1)
	objects = append(objects, l.repaint)
	for _, p := range pieces {
		objects = append(objects, l.drawn[p])
	}

	return objects
}

type tileLayerRenderer struct {
	layer   *TileLayer
	clip    *container.Clip
	objects []fyne.CanvasObject
}

func (r *tileLayerRenderer) Layout(size fyne.Size) {
	r.clip.Resize(size)
	r.layer.update()
}

// MinSize is small, so that the layer never makes the window grow.
//
// Fyne calls it before every repaint, which is the only notice the layer gets
// when a parent moves it or the scale changes. Edges rounded for the old place
// would leave lines between the tiles.
func (r *tileLayerRenderer) MinSize() fyne.Size {
	if scale, offset := r.layer.screen(); scale != r.layer.scale || offset != r.layer.offset {
		r.layer.update()
	}

	return fyne.NewSize(1, 1)
}

func (r *tileLayerRenderer) Refresh() { r.layer.update() }

func (r *tileLayerRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *tileLayerRenderer) Destroy() {}
