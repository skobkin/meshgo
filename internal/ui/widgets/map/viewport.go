package mapwidgets

import (
	"cmp"
	"math"
	"slices"

	"fyne.io/fyne/v2"
)

const (
	baseTileSize = 256
	// maxMercatorLatitude is where the Web Mercator world ends, which makes it square.
	maxMercatorLatitude = 85.05112878
	// equatorMeters is the length of the equator of the sphere which Web Mercator uses.
	equatorMeters = 2 * math.Pi * 6378137
	// meanEarthRadiusMeters suits distances better than the equator's radius.
	meanEarthRadiusMeters = 6371000
	// maxLogicalTileSize keeps the world's size in pixels finite.
	maxLogicalTileSize = 1 << 20
	// maxVisibleTiles is far more than a screen holds. A level much closer than
	// the zoom would otherwise list billions of tiles.
	maxVisibleTiles = 4096
	// minTileOverlap is in pixels. Sizes come as float32, so an edge which should
	// meet a tile edge can pass it by a hair. A strip this thin is far below half
	// a physical pixel, so leaving its tile out can't show a gap.
	minTileOverlap = 0.01
)

// Coordinate is a place on Earth, in degrees.
type Coordinate struct {
	Latitude, Longitude float64
}

// Valid tells whether the coordinate is a real place.
func (c Coordinate) Valid() bool {
	// NaN fails every comparison, and Inf is out of range.
	return c.Latitude >= -90 && c.Latitude <= 90 && c.Longitude >= -180 && c.Longitude <= 180
}

// DistanceMeters is the great-circle distance. It is 0 if either place isn't valid.
func DistanceMeters(a, b Coordinate) float64 {
	if !a.Valid() || !b.Valid() {
		return 0
	}

	lat1 := a.Latitude * math.Pi / 180
	lat2 := b.Latitude * math.Pi / 180
	sinLat := math.Sin((lat2 - lat1) / 2)
	sinLon := math.Sin((b.Longitude - a.Longitude) * math.Pi / 180 / 2)
	h := sinLat*sinLat + math.Cos(lat1)*math.Cos(lat2)*sinLon*sinLon

	// Rounding can push h just past 1 for opposite places.
	return 2 * meanEarthRadiusMeters * math.Asin(math.Sqrt(min(1, h)))
}

// WorldPoint is the place in Web Mercator world units: 0..1 from west to east and
// from north to south. It doesn't depend on the view, so callers can keep it.
// Places beyond the edge of the world are moved onto it.
func WorldPoint(coord Coordinate) (x, y float64) {
	lon := clamp(finiteOr(coord.Longitude, 0), -180, 180)
	lat := clamp(finiteOr(coord.Latitude, 0), -maxMercatorLatitude, maxMercatorLatitude)
	sin := math.Sin(lat * math.Pi / 180)

	x = (lon + 180) / 360
	y = 0.5 - math.Atanh(sin)/(2*math.Pi)

	return x, clamp(y, 0, 1)
}

func worldCoordinate(x, y float64) Coordinate {
	x = clamp(finiteOr(x, 0.5), 0, 1)
	y = clamp(finiteOr(y, 0.5), 0, 1)

	return Coordinate{
		Latitude:  math.Atan(math.Sinh(math.Pi*(1-2*y))) * 180 / math.Pi,
		Longitude: x*360 - 180,
	}
}

// TileSizeForScale is the logical size of a tile which covers a whole number of
// physical tile sizes, so that tiles stay sharp at whole zoom levels.
func TileSizeForScale(scale float32) float64 {
	s := float64(scale)
	if !(s > 0) || math.IsInf(s, 0) {
		s = 1
	}

	return baseTileSize * max(1, math.Round(s)) / s
}

// Viewport is what the map shows: the centre in world units (see WorldPoint) and
// the zoom level, which may be fractional.
type Viewport struct {
	CenterX, CenterY, Zoom float64
}

// NewViewport is a view of the place. An invalid place gives the middle of the world.
func NewViewport(center Coordinate, zoom float64) Viewport {
	return Viewport{CenterX: 0.5, CenterY: 0.5, Zoom: zoom}.WithCenter(center)
}

// ViewportFromLegacy converts a position saved as a whole zoom level and tile
// offsets from the middle of the world.
func ViewportFromLegacy(zoom, x, y int) Viewport {
	zoom = max(0, min(MaxZoom, zoom))
	count := float64(int(1) << zoom)

	return Viewport{
		CenterX: 0.5 + float64(x)/count,
		CenterY: 0.5 + float64(y)/count,
		Zoom:    float64(zoom),
	}.Clamped()
}

// Clamped keeps the zoom level and the centre inside what the world has.
func (v Viewport) Clamped() Viewport {
	return Viewport{
		CenterX: clamp(finiteOr(v.CenterX, 0.5), 0, 1),
		CenterY: clamp(finiteOr(v.CenterY, 0.5), 0, 1),
		Zoom:    clamp(finiteOr(v.Zoom, 0), 0, MaxZoom),
	}
}

// Center is the place in the middle of the view.
func (v Viewport) Center() Coordinate {
	return worldCoordinate(v.CenterX, v.CenterY)
}

// WithCenter moves the view to the place. An invalid place changes nothing.
func (v Viewport) WithCenter(center Coordinate) Viewport {
	if center.Valid() {
		v.CenterX, v.CenterY = WorldPoint(center)
	}

	return v.Clamped()
}

// Project tells where in a view of this size the place is, in pixels.
func (v Viewport) Project(coord Coordinate, size fyne.Size, tileSize float64) (x, y float64) {
	worldX, worldY := WorldPoint(coord)

	return v.ProjectWorld(worldX, worldY, size, tileSize)
}

// ProjectWorld is Project for a point in world units.
func (v Viewport) ProjectWorld(worldX, worldY float64, size fyne.Size, tileSize float64) (x, y float64) {
	v = v.Clamped()
	world := v.worldPixels(tileSize)
	width, height := viewSize(size)

	x = width/2 + (finiteOr(worldX, v.CenterX)-v.CenterX)*world
	y = height/2 + (finiteOr(worldY, v.CenterY)-v.CenterY)*world

	return x, y
}

// Unproject tells which place is at the pixel.
func (v Viewport) Unproject(x, y float64, size fyne.Size, tileSize float64) Coordinate {
	return worldCoordinate(v.UnprojectWorld(x, y, size, tileSize))
}

// UnprojectWorld is Unproject in world units. It doesn't clamp, so pixels beyond
// the edge of the world give values outside 0..1.
func (v Viewport) UnprojectWorld(x, y float64, size fyne.Size, tileSize float64) (worldX, worldY float64) {
	v = v.Clamped()
	world := v.worldPixels(tileSize)
	width, height := viewSize(size)

	worldX = v.CenterX + (finiteOr(x, width/2)-width/2)/world
	worldY = v.CenterY + (finiteOr(y, height/2)-height/2)/world

	return worldX, worldY
}

// PanBy moves the map under the view by so many pixels, as dragging does.
func (v Viewport) PanBy(dx, dy, tileSize float64) Viewport {
	v = v.Clamped()
	world := v.worldPixels(tileSize)
	v.CenterX -= finiteOr(dx, 0) / world
	v.CenterY -= finiteOr(dy, 0) / world

	return v.Clamped()
}

// ZoomAround changes the zoom level while the point under x, y stays there, unless
// the edge of the world prevents it.
func (v Viewport) ZoomAround(x, y float64, size fyne.Size, tileSize, zoom float64) Viewport {
	v = v.Clamped()
	next := v
	next.Zoom = clamp(finiteOr(zoom, v.Zoom), 0, MaxZoom)

	// A view without a size has no pixels to hold still.
	width, height := viewSize(size)
	if width == 0 || height == 0 {
		return next
	}

	anchorX, anchorY := v.UnprojectWorld(x, y, size, tileSize)
	world := next.worldPixels(tileSize)
	next.CenterX = anchorX - (finiteOr(x, width/2)-width/2)/world
	next.CenterY = anchorY - (finiteOr(y, height/2)-height/2)/world

	return next.Clamped()
}

// TileLevel is the tile zoom level which fits the view best.
func (v Viewport) TileLevel() int {
	return int(math.Round(v.Clamped().Zoom))
}

// VisibleTiles lists the tiles of the level which the view shows a part of, nearest
// to the centre first. There is no border around them, as the tile provider
// forbids prefetching.
func (v Viewport) VisibleTiles(size fyne.Size, tileSize float64, level int) []TileKey {
	v = v.Clamped()
	width, height := viewSize(size)
	if width == 0 || height == 0 || level < 0 || level > MaxZoom {
		return nil
	}

	world := v.worldPixels(tileSize)
	count := float64(int(1) << level)
	ignored := minTileOverlap * count / world // in tiles
	// span returns the first tile and the one after the last.
	span := func(center, pixels float64) (int, int) {
		half := pixels / 2 / world
		first := math.Floor((center-half)*count + ignored)
		end := math.Ceil((center+half)*count - ignored)

		return int(clamp(first, 0, count)), int(clamp(end, 0, count))
	}
	left, right := span(v.CenterX, width)
	top, bottom := span(v.CenterY, height)
	total := (right - left) * (bottom - top)
	if total <= 0 || total > maxVisibleTiles {
		return nil
	}

	keys := make([]TileKey, 0, total)
	for y := top; y < bottom; y++ {
		for x := left; x < right; x++ {
			keys = append(keys, TileKey{Z: level, X: x, Y: y})
		}
	}

	centerX, centerY := v.CenterX*count, v.CenterY*count
	distance := func(k TileKey) float64 {
		return math.Hypot(float64(k.X)+0.5-centerX, float64(k.Y)+0.5-centerY)
	}
	slices.SortStableFunc(keys, func(a, b TileKey) int {
		return cmp.Compare(distance(a), distance(b))
	})

	return keys
}

// MetersPerPixel is the ground distance which one pixel covers at the latitude.
func (v Viewport) MetersPerPixel(latitude, tileSize float64) float64 {
	latitude = clamp(finiteOr(latitude, 0), -maxMercatorLatitude, maxMercatorLatitude)

	return equatorMeters * math.Cos(latitude*math.Pi/180) / v.Clamped().worldPixels(tileSize)
}

// worldPixels is the width of the whole world. v must be clamped.
func (v Viewport) worldPixels(tileSize float64) float64 {
	if !(tileSize > 0 && tileSize <= maxLogicalTileSize) {
		tileSize = baseTileSize
	}

	return tileSize * math.Exp2(v.Zoom)
}

func viewSize(size fyne.Size) (width, height float64) {
	return max(0, finiteOr(float64(size.Width), 0)), max(0, finiteOr(float64(size.Height), 0))
}

func finiteOr(value, fallback float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fallback
	}

	return value
}

func clamp(value, low, high float64) float64 {
	return max(low, min(high, value))
}
