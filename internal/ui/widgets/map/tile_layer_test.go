package mapwidgets

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/software"
	fynetest "fyne.io/fyne/v2/test"
)

var testScales = []float32{1, 1.25, 1.3, 1.5, 1.75, 1.8, 2}

var tileRed = color.RGBA{R: 255, A: 255}

type fakeTiles struct {
	images map[TileKey]*image.RGBA
	// all makes every tile loaded.
	all bool
	// gradient makes the red and green of a pixel tell where in its tile it is.
	gradient bool
	wanted   [][]TileKey
}

func (f *fakeTiles) SetWanted(keys []TileKey) { f.wanted = append(f.wanted, slices.Clone(keys)) }

func (f *fakeTiles) Image(key TileKey) *image.RGBA {
	if f.images[key] == nil && f.all {
		f.load(key)
	}

	return f.images[key]
}

func (f *fakeTiles) load(keys ...TileKey) {
	if f.images == nil {
		f.images = make(map[TileKey]*image.RGBA)
	}
	for _, key := range keys {
		img := image.NewRGBA(image.Rect(0, 0, baseTileSize, baseTileSize))
		draw.Draw(img, img.Bounds(), image.NewUniform(tileRed), image.Point{}, draw.Src)
		if f.gradient {
			for y := range baseTileSize {
				for x := range baseTileSize {
					img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), A: 255})
				}
			}
		}
		f.images[key] = img
	}
}

// recordingCanvas notes what gets refreshed, which is what uploads textures
// and makes the real canvas draw again. The test canvas ignores it.
type recordingCanvas struct {
	software.WindowlessCanvas
	refreshed []fyne.CanvasObject
}

func (c *recordingCanvas) Refresh(obj fyne.CanvasObject) { c.refreshed = append(c.refreshed, obj) }

type recordingDriver struct {
	fyne.Driver
	canvas *recordingCanvas
	layer  *TileLayer
	// parent is where the holder of the layer is.
	parent fyne.Position
}

func (d *recordingDriver) CanvasForObject(fyne.CanvasObject) fyne.Canvas {
	if d.canvas == nil {
		return nil
	}

	return d.canvas
}

// AbsolutePositionForObject knows only the layer.
func (d *recordingDriver) AbsolutePositionForObject(fyne.CanvasObject) fyne.Position {
	return d.parent.Add(d.layer.Position())
}

type recordingApp struct {
	fyne.App
	driver *recordingDriver
}

func (a *recordingApp) Driver() fyne.Driver { return a.driver }

type layerHarness struct {
	layer  *TileLayer
	source *fakeTiles
	canvas *recordingCanvas
	driver *recordingDriver
}

func newLayerHarness(t *testing.T, scale float32, pos fyne.Position, size fyne.Size) *layerHarness {
	t.Helper()
	app := fynetest.NewApp()
	source := &fakeTiles{}
	layer := NewTileLayer(source)
	rc := &recordingCanvas{WindowlessCanvas: software.NewCanvas()}
	driver := &recordingDriver{Driver: app.Driver(), canvas: rc, layer: layer}
	fyne.SetCurrentApp(&recordingApp{App: app, driver: driver})
	t.Cleanup(func() { fynetest.NewApp() })

	rc.SetPadded(false)
	rc.SetScale(scale)
	rc.SetContent(container.NewWithoutLayout(layer))
	rc.Resize(fyne.NewSize(900, 700))
	layer.Move(pos)
	layer.Resize(size)

	return &layerHarness{layer: layer, source: source, canvas: rc, driver: driver}
}

// images are the drawn ones by the tile whose place they take.
func (h *layerHarness) images() map[TileKey]*canvas.Image {
	images := make(map[TileKey]*canvas.Image, len(h.layer.drawn))
	for p, img := range h.layer.drawn {
		images[p.at] = img
	}

	return images
}

func testView(zoom float64) Viewport {
	return NewViewport(Coordinate{52.520008, 13.404954}, zoom)
}

// physical is where the GL painter and the software painter put the edges of an
// image, in pixels of the canvas.
func physical(t *testing.T, h *layerHarness, img *canvas.Image) image.Rectangle {
	t.Helper()
	scale := h.canvas.Scale()
	pos := h.driver.AbsolutePositionForObject(h.layer).Add(img.Position())
	size := img.Size()
	round := func(v float32) int { return int(math.Round(float64(v * scale))) }
	ceil := func(v float32) int { return int(math.Ceil(float64(v * scale))) }

	gl := image.Rect(round(pos.X), round(pos.Y), round(pos.X+size.Width), round(pos.Y+size.Height))
	soft := image.Rect(ceil(pos.X), ceil(pos.Y), ceil(pos.X)+ceil(size.Width), ceil(pos.Y)+ceil(size.Height))
	if gl != soft {
		t.Fatalf("painters disagree: GL %v, software %v (pos %v, size %v)", gl, soft, pos, size)
	}

	return gl
}

func TestTileLayerMatchesProjectAndHasNoSeams(t *testing.T) {
	for _, scale := range testScales {
		for _, zoom := range []float64{3, 12, 12.37, 19} {
			t.Run(fmt.Sprintf("scale %v zoom %v", scale, zoom), func(t *testing.T) {
				h := newLayerHarness(t, scale, fyne.NewPos(13.3, 7.7), fyne.NewSize(641.5, 479.25))
				h.source.all = true
				view := testView(zoom)
				tileSize := h.layer.TileSize()
				var first image.Point

				for step := range 40 {
					h.layer.SetView(view, view)
					rects := make(map[TileKey]image.Rectangle)
					for key, img := range h.images() {
						rects[key] = physical(t, h, img)
						count := float64(int(1) << key.Z)
						x, y := view.ProjectWorld(float64(key.X)/count, float64(key.Y)/count, h.layer.Size(), tileSize)
						near(t, "x", float64(rects[key].Min.X), (x+float64(h.layer.Position().X))*float64(scale), 1.01)
						near(t, "y", float64(rects[key].Min.Y), (y+float64(h.layer.Position().Y))*float64(scale), 1.01)
						if zoom == math.Trunc(zoom) {
							if step == 0 && first == (image.Point{}) {
								first = rects[key].Size()
							}
							if rects[key].Size() != first {
								t.Fatalf("step %d: tile size %v, was %v", step, rects[key].Size(), first)
							}
						}
					}
					if len(rects) == 0 {
						t.Fatal("nothing drawn")
					}
					for key, r := range rects {
						if next, ok := rects[TileKey{key.Z, key.X + 1, key.Y}]; ok && next.Min.X != r.Max.X {
							t.Fatalf("step %d: seam after %v: %v then %v", step, key, r, next)
						}
						if next, ok := rects[TileKey{key.Z, key.X, key.Y + 1}]; ok && next.Min.Y != r.Max.Y {
							t.Fatalf("step %d: seam below %v: %v then %v", step, key, r, next)
						}
					}
					view = view.PanBy(0.31, 0.17, tileSize)
				}
			})
		}
	}
}

func TestTileLayerDragOnlyMoves(t *testing.T) {
	for _, scale := range testScales {
		h := newLayerHarness(t, scale, fyne.NewPos(3.3, 5.1), fyne.NewSize(600, 400))
		h.source.all = true
		view := testView(10)
		h.layer.SetView(view, view)

		for range 200 {
			before := make(map[TileKey]*canvas.Image, len(h.images()))
			sizes := make(map[TileKey]fyne.Size, len(h.images()))
			for key, img := range h.images() {
				before[key], sizes[key] = img, img.Size()
			}
			h.canvas.refreshed = nil

			view = view.PanBy(2.3, 1.7, h.layer.TileSize())
			h.layer.SetView(view, view)

			changed := len(h.images()) != len(before)
			for key, img := range h.images() {
				old, stayed := before[key]
				if !stayed {
					changed = true

					continue
				}
				if old != img || sizes[key] != img.Size() {
					t.Fatalf("scale %v: tile %v was replaced or resized", scale, key)
				}
				if slices.Contains(h.canvas.refreshed, fyne.CanvasObject(img)) {
					t.Fatalf("scale %v: tile %v was refreshed", scale, key)
				}
			}
			if !changed && len(h.canvas.refreshed) != 0 {
				t.Fatalf("scale %v: refreshed %v with the same tiles", scale, h.canvas.refreshed)
			}
		}
	}
}

func TestTileLayerRepaintsWhenTheListChanges(t *testing.T) {
	h := newLayerHarness(t, 1, fyne.Position{}, fyne.NewSize(300, 200))
	view := testView(10)
	h.layer.SetView(view, view)
	if len(h.images()) != 0 {
		t.Fatalf("drew %d tiles without images", len(h.images()))
	}

	h.canvas.refreshed = nil
	h.source.load(view.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 10)...)
	h.layer.TilesChanged()

	if !slices.Contains(h.canvas.refreshed, fyne.CanvasObject(h.layer.repaint)) {
		t.Error("new tiles didn't ask for a repaint")
	}
	if got := len(h.layer.tiles.Objects); got != len(h.images())+1 || got == 1 {
		t.Errorf("%d objects for %d tiles", got, len(h.images()))
	}

	// Changed pixels of a shown tile are uploaded again, once.
	key := view.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 10)[0]
	h.source.load(key)
	h.canvas.refreshed = nil
	h.layer.TilesChanged()
	img := h.images()[key]
	if img.Image != h.source.images[key] {
		t.Error("new pixels aren't shown")
	}
	uploads := 0
	for _, obj := range h.canvas.refreshed {
		if obj == fyne.CanvasObject(img) {
			uploads++
		}
	}
	if uploads != 1 || len(h.canvas.refreshed) != 2 {
		t.Errorf("refreshed %v, want the tile and the repaint marker", h.canvas.refreshed)
	}
}

func TestTileLayerRendersWithoutLines(t *testing.T) {
	for _, scale := range []float32{1.25, 1.3, 1.5, 1.8} {
		for _, zoom := range []float64{4, 11, 11.4} {
			t.Run(fmt.Sprintf("scale %v zoom %v", scale, zoom), func(t *testing.T) {
				pos, size := fyne.NewPos(51.3, 33.7), fyne.NewSize(611.7, 433.3)
				h := newLayerHarness(t, scale, pos, size)
				h.source.all = true
				view := testView(zoom).PanBy(0.4, 0.7, h.layer.TileSize())
				h.layer.SetView(view, view)

				shot := h.canvas.Capture()
				ceil := func(v float32) int { return int(math.Ceil(float64(v * scale))) }
				inside := image.Rect(ceil(pos.X), ceil(pos.Y), ceil(pos.X)+int(size.Width*scale), ceil(pos.Y)+int(size.Height*scale))
				// The painters round the clip differently at its very edge.
				outside := inside.Inset(-2)
				for y := range shot.Bounds().Dy() {
					for x := range shot.Bounds().Dx() {
						r, g, b, _ := shot.At(x, y).RGBA()
						red := r>>8 > 250 && g>>8 < 5 && b>>8 < 5
						p := image.Pt(x, y)
						if p.In(inside.Inset(1)) && !red {
							t.Fatalf("gap at %v", p)
						}
						if !p.In(outside) && red {
							t.Fatalf("drawn outside the layer at %v", p)
						}
					}
				}
			})
		}
	}
}

func TestTileLayerRendersPartsWithoutLines(t *testing.T) {
	for _, scale := range []float32{1, 1.3, 1.8} {
		pos, size := fyne.NewPos(21.3, 13.7), fyne.NewSize(400.7, 300.3)
		h := newLayerHarness(t, scale, pos, size)
		start := testView(10)
		h.source.load(start.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 10)...)
		for _, zoom := range []float64{15.4, 18} {
			view := testView(zoom)
			h.layer.SetView(view, view)
			if len(h.layer.parts) == 0 {
				t.Fatal("no parts drawn")
			}

			shot := h.canvas.Capture()
			ceil := func(v float32) int { return int(math.Ceil(float64(v * scale))) }
			inside := image.Rect(ceil(pos.X), ceil(pos.Y), ceil(pos.X)+int(size.Width*scale), ceil(pos.Y)+int(size.Height*scale)).Inset(1)
			for y := inside.Min.Y; y < inside.Max.Y; y++ {
				for x := inside.Min.X; x < inside.Max.X; x++ {
					if r, g, b, _ := shot.At(x, y).RGBA(); r>>8 < 250 || g>>8 > 5 || b>>8 > 5 {
						t.Fatalf("scale %v zoom %v: gap at %d,%d", scale, zoom, x, y)
					}
				}
			}
		}
	}
}

func TestTileLayerCoversItsSides(t *testing.T) {
	for _, scale := range testScales {
		// The GL clip starts at the whole pixel before the layer's side, so
		// these sides are most of a pixel past one.
		clip := image.Rect(13, 27, 576, 430)
		pos := fyne.NewPos(13.7/scale, 27.7/scale)
		size := fyne.NewSize(float32(clip.Dx())/scale, float32(clip.Dy())/scale)
		h := newLayerHarness(t, scale, pos, size)
		h.source.all = true
		tileSize := h.layer.TileSize()

		// Move a tile's edge across the top left corner in small steps, where
		// rounding can take it inwards past the corner.
		for _, zoom := range []float64{12, 12.1, 12.37, 12.6, 12.83} {
			view := testView(zoom)
			count := float64(int(1) << view.TileLevel())
			world := view.worldPixels(tileSize) * float64(scale)
			// center puts the north or west side of a tile at this pixel.
			center := func(current, side float64, length, pixel float32) float64 {
				middle := (float64(side) + float64(length)/2) * float64(scale)

				return math.Floor(current*count)/count + (middle-float64(pixel))/world
			}

			for pixel := float32(11); pixel < 16; pixel += 0.05 {
				moved := view
				moved.CenterX = center(view.CenterX, float64(pos.X), size.Width, pixel)
				moved.CenterY = center(view.CenterY, float64(pos.Y), size.Height, pixel+14)
				h.layer.SetView(moved, moved)

				var drawn image.Rectangle
				for _, img := range h.images() {
					drawn = drawn.Union(physical(t, h, img))
				}
				if !clip.In(drawn) {
					t.Fatalf("scale %v zoom %v edge at %v: tiles %v don't cover %v", scale, zoom, pixel, drawn, clip)
				}
			}
		}
	}
}

func TestTileLayerFollowsItsParent(t *testing.T) {
	for _, scale := range testScales {
		h := newLayerHarness(t, scale, fyne.NewPos(3, 5), fyne.NewSize(600, 400))
		h.source.all = true
		view := testView(11)
		h.layer.SetView(view, view)

		for _, parent := range []fyne.Position{{X: 0.4, Y: 0.3}, {X: 101.7, Y: 57.2}} {
			h.driver.parent = parent
			// Fyne asks for it before painting.
			h.layer.MinSize()

			rects := make(map[TileKey]image.Rectangle)
			for key, img := range h.images() {
				rects[key] = physical(t, h, img)
			}
			fresh := newTileGrid(view, scale, parent.Add(h.layer.Position()), h.layer.Size())
			for key, r := range rects {
				left, top, right, bottom := fresh.edges(key)
				if r != image.Rect(int(left), int(top), int(right), int(bottom)) {
					t.Fatalf("scale %v: tile %v is at %v after the parent moved to %v", scale, key, r, parent)
				}
			}
		}
	}
}

func TestTileLayerPlaceholders(t *testing.T) {
	h := newLayerHarness(t, 1, fyne.Position{}, fyne.NewSize(512, 512))
	view := NewViewport(Coordinate{}, 4)
	h.source.load(view.VisibleTiles(h.layer.Size(), 256, 4)...)
	h.layer.SetView(view, view)
	shown := len(h.images())

	// The next level isn't loaded at all, so level 4 stays under it.
	view.Zoom = 4.6
	h.layer.SetView(view, NewViewport(Coordinate{}, 6))
	if len(h.images()) == 0 {
		t.Fatal("empty while zooming in")
	}
	for key := range h.images() {
		if key.Z != 4 {
			t.Errorf("zooming in shows %v", key)
		}
	}

	// One loaded tile of the new level goes above the old ones.
	view.Zoom = 5
	h.source.load(TileKey{5, 15, 15})
	h.layer.SetView(view, view)
	objects := h.layer.tiles.Objects
	if objects[len(objects)-1] != fyne.CanvasObject(h.images()[TileKey{5, 15, 15}]) {
		t.Error("the finer tile isn't on top")
	}

	// Zooming out past everything loaded shows the children.
	h.source.images = nil
	h.source.load(view.VisibleTiles(h.layer.Size(), 256, 6)...)
	view.Zoom = 4
	h.layer.SetView(view, view)
	if len(h.images()) < shown {
		t.Fatalf("%d tiles while zooming out", len(h.images()))
	}
	for key := range h.images() {
		if key.Z != 6 {
			t.Errorf("zooming out shows %v", key)
		}
	}
}

func TestTileLayerPrefersDistantChildrenToAnAncestor(t *testing.T) {
	h := newLayerHarness(t, 1, fyne.Position{}, fyne.NewSize(512, 512))
	view := NewViewport(Coordinate{}, 4)
	keys := view.VisibleTiles(h.layer.Size(), 256, 4)
	for range 3 {
		var children []TileKey
		for _, key := range keys {
			c := key.Children()
			children = append(children, c[:]...)
		}
		keys = children
	}
	h.source.load(keys...)
	h.source.load(TileKey{2, 1, 1}, TileKey{2, 2, 1}, TileKey{2, 1, 2}, TileKey{2, 2, 2})
	h.layer.SetView(view, view)

	if len(h.images()) == 0 {
		t.Fatal("nothing drawn")
	}
	for key := range h.images() {
		if key.Z != 7 {
			t.Errorf("drawn %v over sharp tiles", key)
		}
	}
}

func TestTileLayerCopiesPartsOfDistantAncestors(t *testing.T) {
	for _, levels := range []int{5, 8} {
		for _, scale := range []float32{1, 1.3, 2} {
			h := newLayerHarness(t, scale, fyne.NewPos(3.3, 5.1), fyne.NewSize(600, 400))
			h.source.gradient = true
			start := testView(10)
			h.source.load(start.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 10)...)
			end := testView(float64(10 + levels))

			for step := 0; step <= levels*10; step++ {
				view := testView(10 + float64(step)/10)
				h.layer.SetView(view, end)

				var rects []image.Rectangle
				for _, img := range h.images() {
					rects = append(rects, physical(t, h, img))
				}
				edge := func(v float32) int { return int(v * scale) }
				for y := edge(5.1); y < edge(405); y += 7 {
					for x := edge(3.3); x < edge(603); x += 7 {
						if !slices.ContainsFunc(rects, image.Pt(x, y).In) {
							t.Fatalf("%d levels, scale %v, zoom %v: nothing at %d,%d", levels, scale, view.Zoom, x, y)
						}
					}
				}
			}

			copies := 0
			for p, img := range h.layer.drawn {
				pixels := img.Image.(*image.RGBA)
				if p.from == p.at {
					t.Fatalf("%v is drawn in full from %d levels up", p.from, int(end.Zoom)-p.from.Z)
				}
				copies++
				shift := p.at.Z - p.from.Z
				want := color.RGBA{
					R: uint8(((p.at.X - p.from.X<<shift) * baseTileSize >> shift) & 0xff), //nolint:gosec // masked to a byte
					G: uint8(((p.at.Y - p.from.Y<<shift) * baseTileSize >> shift) & 0xff), //nolint:gosec // masked to a byte
					A: 255,
				}
				side := max(1, baseTileSize>>shift)
				if pixels.Rect != image.Rect(0, 0, side, side) || pixels.Stride != 4*side || pixels.RGBAAt(0, 0) != want {
					t.Errorf("part %v: %v, stride %d, starts with %v, want %v", p, pixels.Rect, pixels.Stride, pixels.RGBAAt(0, 0), want)
				}
			}
			if copies == 0 || copies != len(h.layer.parts) {
				t.Fatalf("%d copies drawn, %d kept", copies, len(h.layer.parts))
			}

			// The next frame draws the same copies, without uploading them again.
			before := make(map[piece]image.Image, copies)
			for p, img := range h.layer.drawn {
				before[p] = img.Image
			}
			h.canvas.refreshed = nil
			h.layer.SetView(end.PanBy(1, 1, h.layer.TileSize()), end)
			for p, img := range h.layer.drawn {
				if old, ok := before[p]; ok && (old != img.Image || slices.Contains(h.canvas.refreshed, fyne.CanvasObject(img))) {
					t.Errorf("part %v was copied or uploaded again", p)
				}
			}

			h.source.all, h.source.gradient = true, false
			h.layer.TilesChanged()
			if len(h.layer.parts) != 0 {
				t.Errorf("%d copies kept under loaded tiles", len(h.layer.parts))
			}
		}
	}
}

func TestTileLayerShowsTheNearestAncestorOnce(t *testing.T) {
	h := newLayerHarness(t, 1, fyne.Position{}, fyne.NewSize(600, 400))
	view := testView(10)
	x, y := int(view.CenterX*128), int(view.CenterY*128)
	h.source.load(TileKey{7, x, y}, TileKey{6, x / 2, y / 2})
	h.layer.SetView(view, view)

	if h.images()[TileKey{7, x, y}] == nil {
		t.Errorf("drawn %v, want the nearest ancestor", h.layer.drawn)
	}
	// What it doesn't cover shows the one above, and the coarser one is lower.
	levels := make([]int, 0, len(h.layer.drawn))
	for _, obj := range h.layer.tiles.Objects[1:] {
		for p, img := range h.layer.drawn {
			if obj == fyne.CanvasObject(img) {
				levels = append(levels, p.from.Z)
			}
		}
	}
	if !slices.IsSorted(levels) || len(levels) != len(h.layer.drawn) {
		t.Errorf("levels from the bottom up: %v", levels)
	}
}

func TestTileLayerWanted(t *testing.T) {
	h := newLayerHarness(t, 1, fyne.Position{}, fyne.NewSize(600, 400))
	view := testView(10)
	h.layer.SetView(view, view)
	h.layer.SetView(view, view)
	h.layer.TilesChanged()
	if len(h.source.wanted) != 1 {
		t.Fatalf("SetWanted called %d times for one list", len(h.source.wanted))
	}

	// During a zoom only what the last view shows is asked for.
	target := testView(14)
	h.layer.SetView(view, target)
	got := h.source.wanted[len(h.source.wanted)-1]
	if !slices.Equal(got, target.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 14)) || len(got) == 0 {
		t.Errorf("wanted %v", got)
	}

	// A loaded tile of the target shows above the present ones at once.
	view = testView(12)
	h.source.load(view.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 12)...)
	h.source.load(got[0])
	h.layer.SetView(view, target)
	objects := h.layer.tiles.Objects
	if img := h.images()[got[0]]; img == nil || objects[len(objects)-1] != fyne.CanvasObject(img) {
		t.Errorf("the loaded target tile %v isn't on top", got[0])
	}

	// One far below the view would be stretched too much.
	far := testView(3)
	h.source.load(far.VisibleTiles(h.layer.Size(), h.layer.TileSize(), 3)...)
	h.layer.SetView(view, far)
	for key := range h.images() {
		if key.Z != 12 {
			t.Errorf("drawn %v", key)
		}
	}

	h.layer.Resize(fyne.Size{})
	if len(h.images()) != 0 || len(h.layer.tiles.Objects) != 1 {
		t.Errorf("%d tiles in a layer without size", len(h.images()))
	}
}

func TestTileLayerWithoutCanvasScaleAndLayout(t *testing.T) {
	h := newLayerHarness(t, 1, fyne.Position{}, fyne.NewSize(600, 400))
	h.source.all = true

	// Before the first layout there is nothing to draw on.
	early := NewTileLayer(h.source)
	early.SetView(testView(8), testView(8))
	early.TilesChanged()
	if len(early.drawn) != 0 {
		t.Errorf("drew %d tiles without a size", len(early.drawn))
	}

	h.driver.canvas = nil
	h.layer.SetView(testView(8), testView(8))
	if len(h.images()) == 0 || h.layer.TileSize() != 256 {
		t.Errorf("no canvas: %d tiles of size %v", len(h.images()), h.layer.TileSize())
	}

	h.driver.canvas = h.canvas
	h.canvas.SetScale(1.25)
	h.layer.SetView(testView(8), testView(8))
	for _, img := range h.images() {
		if got := physical(t, h, img).Size(); got != image.Pt(256, 256) {
			t.Fatalf("after a scale change the tile is %v pixels", got)
		}
	}

	if min := h.layer.MinSize(); min.Width > 1 || min.Height > 1 {
		t.Errorf("MinSize = %v", min)
	}
}
