package ui

import (
	"math"
	"sort"
	"strings"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
)

const (
	mapTileSize         = 256
	mapMaxLatitudeMerc  = 85.05112878
	mapOutlierThreshold = 3.5
	mapMaxZoom          = 19
)

type mapCoordinate struct {
	Latitude  float64
	Longitude float64
}

type mapViewportState struct {
	Zoom int
	X    int
	Y    int
}

func (s *mapViewportState) PanEast() {
	s.X++
}

func (s *mapViewportState) PanWest() {
	s.X--
}

func (s *mapViewportState) PanNorth() {
	s.Y--
}

func (s *mapViewportState) PanSouth() {
	s.Y++
}

func (s *mapViewportState) ZoomIn() {
	if s.Zoom >= 19 {
		return
	}
	s.Zoom++
	s.X *= 2
	s.Y *= 2
}

func (s *mapViewportState) ZoomOut() {
	if s.Zoom <= 0 {
		return
	}
	s.X /= 2
	s.Y /= 2
	s.Zoom--
}

func (s *mapViewportState) SetZoom(target int) {
	if target < 0 {
		target = 0
	}
	if target > 19 {
		target = 19
	}

	for s.Zoom < target {
		s.ZoomIn()
	}
	for s.Zoom > target {
		s.ZoomOut()
	}
}

func nodeCoordinate(node domain.Node) (mapCoordinate, bool) {
	if node.Latitude == nil || node.Longitude == nil {
		return mapCoordinate{}, false
	}
	if !isValidCoordinate(*node.Latitude, *node.Longitude) {
		return mapCoordinate{}, false
	}

	return mapCoordinate{Latitude: *node.Latitude, Longitude: *node.Longitude}, true
}

func isValidCoordinate(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.IsInf(lat, 0) || math.IsInf(lon, 0) {
		return false
	}

	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func chooseMapCenter(nodes []domain.Node, localNodeID string) (mapCoordinate, bool) {
	localNodeID = strings.TrimSpace(localNodeID)
	var all []mapCoordinate
	for _, node := range nodes {
		coord, ok := nodeCoordinate(node)
		if !ok {
			continue
		}
		all = append(all, coord)
		if localNodeID != "" && node.NodeID == localNodeID {
			return coord, true
		}
	}

	return robustClusterCenter(all)
}

func robustClusterCenter(points []mapCoordinate) (mapCoordinate, bool) {
	if len(points) == 0 {
		return mapCoordinate{}, false
	}

	center := mapCoordinate{
		Latitude:  medianFloat64(project(points, func(p mapCoordinate) float64 { return p.Latitude })),
		Longitude: medianFloat64(project(points, func(p mapCoordinate) float64 { return p.Longitude })),
	}
	if len(points) < 4 {
		return center, true
	}

	distances := make([]float64, 0, len(points))
	for _, point := range points {
		distances = append(distances, haversineKilometers(center, point))
	}
	distMedian := medianFloat64(distances)
	absDev := make([]float64, 0, len(points))
	for _, distance := range distances {
		absDev = append(absDev, math.Abs(distance-distMedian))
	}
	mad := medianFloat64(absDev)
	if mad <= 0 {
		return center, true
	}

	maxDistance := distMedian + mapOutlierThreshold*mad
	filtered := make([]mapCoordinate, 0, len(points))
	for _, point := range points {
		if haversineKilometers(center, point) <= maxDistance {
			filtered = append(filtered, point)
		}
	}
	if len(filtered) == 0 {
		return center, true
	}

	return mapCoordinate{
		Latitude:  medianFloat64(project(filtered, func(p mapCoordinate) float64 { return p.Latitude })),
		Longitude: medianFloat64(project(filtered, func(p mapCoordinate) float64 { return p.Longitude })),
	}, true
}

func centerCoordinateToViewport(center mapCoordinate, zoom int) mapViewportState {
	zoom = max(0, min(19, zoom))
	tileX, tileY := latLonToTile(center, zoom)
	offset := mapTileOffset(zoom)
	centerBias := mapCenterTileBias(zoom)
	mx := int(math.Round(tileX - centerBias))
	my := int(math.Round(tileY - centerBias))

	return mapViewportState{
		Zoom: zoom,
		X:    mx - offset,
		Y:    my - offset,
	}
}

// viewportCenterCoordinate returns the coordinate that makes Map.PanToLatLon select
// the tiles of the view without an additional offset. The center of a view is a tile
// corner, and the widget rounds down, so stay slightly before the corner.
func viewportCenterCoordinate(view mapViewportState) mapCoordinate {
	const beforeCorner = 1e-4 // in tiles, far less than a pixel

	n := math.Pow(2, float64(view.Zoom))
	center := float64(mapTileOffset(view.Zoom)) + mapCenterTileBias(view.Zoom) - beforeCorner
	tileX := float64(view.X) + center
	tileY := float64(view.Y) + center

	return mapCoordinate{
		Latitude:  math.Atan(math.Sinh(math.Pi*(1-2*tileY/n))) * 180 / math.Pi,
		Longitude: tileX/n*360 - 180,
	}
}

func projectCoordinateToScreen(coord mapCoordinate, view mapViewportState, canvasSize fyne.Size) (fyne.Position, bool) {
	return projectCoordinateToScreenWithTileSize(coord, view, canvasSize, float64(mapTileSize))
}

func projectCoordinateToScreenWithTileSize(
	coord mapCoordinate,
	view mapViewportState,
	canvasSize fyne.Size,
	tileSize float64,
) (fyne.Position, bool) {
	if canvasSize.Width <= 0 || canvasSize.Height <= 0 {
		return fyne.Position{}, false
	}
	if tileSize <= 0 {
		tileSize = float64(mapTileSize)
	}

	w := float64(canvasSize.Width)
	h := float64(canvasSize.Height)
	midTileX := (w - tileSize*2) / 2
	midTileY := (h - tileSize*2) / 2
	if view.Zoom == 0 {
		midTileX += tileSize / 2
		midTileY += tileSize / 2
	}
	offset := mapTileOffset(view.Zoom)
	mx := float64(view.X + offset)
	my := float64(view.Y + offset)
	tileX, tileY := latLonToTile(coord, view.Zoom)

	screenX := midTileX + (tileX-mx)*tileSize
	screenY := midTileY + (tileY-my)*tileSize

	return fyne.NewPos(float32(screenX), float32(screenY)), true
}

func mapTileLogicalSizeForScale(scale float32) float64 {
	if scale <= 0 {
		scale = 1
	}

	// The map widget draws tiles only at whole multiples of their size.
	scaledTileFactor := max(1, math.Round(float64(scale)))

	return mapTileSize * scaledTileFactor / float64(scale)
}

func mapTileLogicalSizeForObject(obj fyne.CanvasObject) float64 {
	scale := float32(1)
	if obj != nil {
		if app := fyne.CurrentApp(); app != nil {
			if driver := app.Driver(); driver != nil {
				if c := driver.CanvasForObject(obj); c != nil {
					scale = c.Scale()
				}
			}
		}
	}

	return mapTileLogicalSizeForScale(scale)
}

func mapTileOffset(zoom int) int {
	if zoom < 0 {
		zoom = 0
	}

	count := 1 << zoom

	return int(float32(count)/2 - 0.5)
}

func mapCenterTileBias(zoom int) float64 {
	if zoom == 0 {
		return 0.5
	}

	return 1.0
}

func latLonToTile(coord mapCoordinate, zoom int) (float64, float64) {
	n := math.Pow(2, float64(zoom))
	lon := coord.Longitude
	lat := max(-mapMaxLatitudeMerc, min(mapMaxLatitudeMerc, coord.Latitude))
	latRad := lat * math.Pi / 180

	x := (lon + 180.0) / 360.0 * n
	y := (1 - math.Log(math.Tan(latRad)+1/math.Cos(latRad))/math.Pi) / 2 * n

	return x, y
}

func haversineKilometers(a, b mapCoordinate) float64 {
	const earthRadiusKm = 6371.0

	lat1 := a.Latitude * math.Pi / 180
	lat2 := b.Latitude * math.Pi / 180
	dLat := lat2 - lat1
	dLon := (b.Longitude - a.Longitude) * math.Pi / 180

	sinLat := math.Sin(dLat / 2)
	sinLon := math.Sin(dLon / 2)
	h := sinLat*sinLat + math.Cos(lat1)*math.Cos(lat2)*sinLon*sinLon

	return 2 * earthRadiusKm * math.Asin(math.Sqrt(h))
}

func medianFloat64(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}

	return (sorted[mid-1] + sorted[mid]) / 2
}

func project[T any](values []T, fn func(T) float64) []float64 {
	out := make([]float64, 0, len(values))
	for _, value := range values {
		out = append(out, fn(value))
	}

	return out
}
