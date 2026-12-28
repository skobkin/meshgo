package mapwidgets

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
)

var testPlaces = []struct {
	name  string
	coord Coordinate
}{
	{"null island", Coordinate{0, 0}},
	{"berlin", Coordinate{52.520008, 13.404954}},
	{"sydney", Coordinate{-33.8688, 151.2093}},
	{"far north west", Coordinate{84.9, -179.9}},
	{"far south east", Coordinate{-84.9, 179.9}},
}

func near(t *testing.T, name string, got, want, tolerance float64) {
	t.Helper()
	// Written this way so that NaN fails too.
	if !(math.Abs(got-want) <= tolerance) {
		t.Errorf("%s = %v, want %v within %v", name, got, want, tolerance)
	}
}

func finiteViewport(t *testing.T, v Viewport) {
	t.Helper()
	if !(v.CenterX >= 0 && v.CenterX <= 1 && v.CenterY >= 0 && v.CenterY <= 1 && v.Zoom >= 0 && v.Zoom <= MaxZoom) {
		t.Errorf("viewport out of bounds: %+v", v)
	}
}

func TestCoordinateValid(t *testing.T) {
	tests := []struct {
		coord Coordinate
		want  bool
	}{
		{Coordinate{0, 0}, true},
		{Coordinate{90, 180}, true},
		{Coordinate{-90, -180}, true},
		{Coordinate{90.1, 0}, false},
		{Coordinate{0, -180.1}, false},
		{Coordinate{math.NaN(), 0}, false},
		{Coordinate{0, math.NaN()}, false},
		{Coordinate{math.Inf(1), 0}, false},
		{Coordinate{0, math.Inf(-1)}, false},
	}
	for _, tt := range tests {
		if got := tt.coord.Valid(); got != tt.want {
			t.Errorf("%+v.Valid() = %v, want %v", tt.coord, got, tt.want)
		}
	}
}

func TestDistanceMeters(t *testing.T) {
	degree := meanEarthRadiusMeters * math.Pi / 180
	tests := []struct {
		name string
		a, b Coordinate
		want float64
	}{
		{"same", Coordinate{52, 13}, Coordinate{52, 13}, 0},
		{"one degree north", Coordinate{0, 0}, Coordinate{1, 0}, degree},
		{"across the antimeridian", Coordinate{0, 179.5}, Coordinate{0, -179.5}, degree},
		{"opposite", Coordinate{0, 0}, Coordinate{0, 180}, 180 * degree},
		{"invalid", Coordinate{math.NaN(), 0}, Coordinate{1, 0}, 0},
	}
	for _, tt := range tests {
		near(t, tt.name, DistanceMeters(tt.a, tt.b), tt.want, 1e-3)
	}
}

func TestTileSizeForScale(t *testing.T) {
	tests := []struct {
		scale float32
		want  float64
	}{
		{0, 256}, {-1, 256}, {float32(math.NaN()), 256}, {float32(math.Inf(1)), 256},
		{0.5, 512}, {1, 256}, {1.25, 204.8}, {1.5, 512.0 / 1.5}, {2, 256},
	}
	for _, tt := range tests {
		near(t, fmt.Sprintf("TileSizeForScale(%v)", tt.scale), TileSizeForScale(tt.scale), tt.want, 1e-9)
	}
}

func TestViewportRoundTrip(t *testing.T) {
	size := fyne.NewSize(800, 600)
	for _, place := range testPlaces {
		for _, zoom := range []float64{0, 3.5, 12, 19} {
			t.Run(fmt.Sprintf("%s z%v", place.name, zoom), func(t *testing.T) {
				view := NewViewport(place.coord, zoom)
				center := view.Center()
				near(t, "centre latitude", center.Latitude, place.coord.Latitude, 1e-9)
				near(t, "centre longitude", center.Longitude, place.coord.Longitude, 1e-9)

				x, y := view.Project(place.coord, size, 256)
				near(t, "x", x, 400, 1e-6)
				near(t, "y", y, 300, 1e-6)

				// A point away from the centre, towards the middle of the world so
				// that it stays inside it.
				px := 400 + math.Copysign(1.5, 0.5-view.CenterX)
				py := 300 + math.Copysign(1.75, 0.5-view.CenterY)
				gotX, gotY := view.Project(view.Unproject(px, py, size, 256), size, 256)
				near(t, "round trip x", gotX, px, 0.01)
				near(t, "round trip y", gotY, py, 0.01)

				wx, wy := view.UnprojectWorld(px, py, size, 256)
				gotX, gotY = view.ProjectWorld(wx, wy, size, 256)
				near(t, "world round trip x", gotX, px, 0.01)
				near(t, "world round trip y", gotY, py, 0.01)
			})
		}
	}
}

func TestViewportZoomAroundKeepsAnchor(t *testing.T) {
	sizes := []fyne.Size{{Width: 320, Height: 240}, {Width: 1037, Height: 691}, {Width: 1920, Height: 1080}}
	// Anchors as fractions of the size.
	anchors := [][2]float64{{0.5, 0.5}, {0, 0}, {1, 1}, {0.13, 0.87}, {0.9, 0.2}}
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		tileSize := TileSizeForScale(scale)
		for _, size := range sizes {
			for _, anchor := range anchors {
				for _, start := range []float64{8, 12.4, 18} {
					view := NewViewport(Coordinate{52.52, 13.405}, start)
					x, y := anchor[0]*float64(size.Width), anchor[1]*float64(size.Height)
					wx, wy := view.UnprojectWorld(x, y, size, tileSize)
					for _, zoom := range []float64{start + 0.3, start + 1, start - 0.7, start - 2} {
						got := view.ZoomAround(x, y, size, tileSize, zoom)
						near(t, "zoom", got.Zoom, min(zoom, MaxZoom), 0)
						gx, gy := got.ProjectWorld(wx, wy, size, tileSize)
						name := fmt.Sprintf("scale %v size %v anchor %v zoom %v->%v", scale, size, anchor, start, zoom)
						near(t, name+" x", gx, x, 0.01)
						near(t, name+" y", gy, y, 0.01)
					}
				}
			}
		}
	}
}

func TestViewportPanBy(t *testing.T) {
	size := fyne.NewSize(800, 600)
	place := Coordinate{52.52, 13.405}
	for _, zoom := range []float64{4, 11.7, 19} {
		view := NewViewport(place, zoom)
		moved := view.PanBy(37.25, -12.5, 204.8)
		x, y := moved.Project(place, size, 204.8)
		near(t, "x", x, 437.25, 0.01)
		near(t, "y", y, 287.5, 0.01)
		if moved.Center().Longitude >= place.Longitude {
			t.Errorf("zoom %v: dragging right must move the centre west", zoom)
		}
	}
}

func TestViewportClamping(t *testing.T) {
	tests := []struct {
		name string
		got  Viewport
		want Viewport
	}{
		{"zoom too far", Viewport{0.5, 0.5, -3}.Clamped(), Viewport{0.5, 0.5, 0}},
		{"zoom too close", Viewport{0.5, 0.5, 25}.Clamped(), Viewport{0.5, 0.5, MaxZoom}},
		{"centre outside", Viewport{-0.2, 1.7, 3}.Clamped(), Viewport{0, 1, 3}},
		{"pan past west and north", Viewport{0.5, 0.5, 2}.PanBy(1e6, 1e6, 256), Viewport{0, 0, 2}},
		{"pan past east and south", Viewport{0.5, 0.5, 2}.PanBy(-1e6, -1e6, 256), Viewport{1, 1, 2}},
		{"zoom out at a corner", Viewport{0, 0, 3}.ZoomAround(400, 400, fyne.NewSize(400, 400), 256, 1), Viewport{0, 0, 1}},
		{"zoom past the limit", Viewport{0.5, 0.5, 18}.ZoomAround(200, 200, fyne.NewSize(400, 400), 256, 30), Viewport{0.5, 0.5, MaxZoom}},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, tt.got, tt.want)
		}
	}

	for _, lat := range []float64{90, -90} {
		view := NewViewport(Coordinate{lat, 0}, 5)
		finiteViewport(t, view)
		near(t, "latitude", view.Center().Latitude, math.Copysign(maxMercatorLatitude, lat), 1e-9)
	}
}

func TestViewportTileLevel(t *testing.T) {
	for zoom, want := range map[float64]int{-1: 0, 0: 0, 4.49: 4, 4.5: 5, 18.9: 19, 40: 19, math.Inf(1): 0} {
		if got := (Viewport{0.5, 0.5, zoom}).TileLevel(); got != want {
			t.Errorf("TileLevel(%v) = %d, want %d", zoom, got, want)
		}
	}
}

func TestViewportVisibleTiles(t *testing.T) {
	grid := func(z, left, right, top, bottom int) []TileKey {
		var keys []TileKey
		for y := top; y <= bottom; y++ {
			for x := left; x <= right; x++ {
				keys = append(keys, TileKey{z, x, y})
			}
		}

		return keys
	}
	tests := []struct {
		name  string
		view  Viewport
		size  fyne.Size
		tile  float64
		level int
		want  []TileKey
	}{
		{"whole world", Viewport{0.5, 0.5, 0}, fyne.NewSize(800, 600), 256, 0, grid(0, 0, 0, 0, 0)},
		{"ordinary", Viewport{0.5, 0.5, 4}, fyne.NewSize(600, 400), 256, 4, grid(4, 6, 9, 7, 8)},
		{"tiles only touching the view", Viewport{0.5, 0.5, 4}, fyne.NewSize(512, 512), 256, 4, grid(4, 7, 8, 7, 8)},
		{"north west corner", Viewport{0, 0, 4}, fyne.NewSize(600, 600), 256, 4, grid(4, 0, 1, 0, 1)},
		{"south east corner", Viewport{1, 1, 4}, fyne.NewSize(600, 600), 256, 4, grid(4, 14, 15, 14, 15)},
		{"coarser level", Viewport{0.5, 0.5, 4}, fyne.NewSize(600, 400), 256, 3, grid(3, 3, 4, 3, 4)},
		{"between levels", Viewport{0.5, 0.5, 3.5}, fyne.NewSize(600, 400), 256, 4, grid(4, 6, 9, 6, 9)},
		{"scaled tiles", Viewport{0.3, 0.6, 5}, fyne.NewSize(600, 400), 204.8, 5, grid(5, 8, 11, 18, 20)},
		{
			"off the grid at the closest zoom",
			Viewport{100000.3 / (1 << 19), 200000.7 / (1 << 19), 19}, fyne.NewSize(600, 400), 204.8, 19,
			grid(19, 99998, 100001, 199999, 200001),
		},
		{
			// The left edge is 0.4 px before a tile edge.
			"thin column at the closest zoom",
			Viewport{(100001 + 300.0/204.8 - 0.002) / (1 << 19), 200000.5 / (1 << 19), 19},
			fyne.NewSize(600, 100), 204.8, 19, grid(19, 100000, 100003, 200000, 200000),
		},
		{"float32 noise in the size", Viewport{0.25, 0.5, 3}, fyne.NewSize(409.6, 100), 204.8, 3, grid(3, 1, 2, 3, 4)},
		{"no size", Viewport{0.5, 0.5, 4}, fyne.NewSize(0, 400), 256, 4, nil},
		{"negative size", Viewport{0.5, 0.5, 4}, fyne.NewSize(-10, -10), 256, 4, nil},
		{"level too low", Viewport{0.5, 0.5, 4}, fyne.NewSize(600, 400), 256, -1, nil},
		{"level too high", Viewport{0.5, 0.5, 19}, fyne.NewSize(600, 400), 256, MaxZoom + 1, nil},
		{"level far from zoom", Viewport{0.5, 0.5, 0}, fyne.NewSize(600, 400), 256, MaxZoom, nil},
	}
	less := func(a, b TileKey) int { return (a.Y-b.Y)*(1<<20) + a.X - b.X }
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.view.VisibleTiles(tt.size, tt.tile, tt.level)
			last := 0.0
			for _, key := range got {
				if !key.Valid() {
					t.Errorf("invalid tile %+v", key)
				}
				count := float64(int(1) << tt.level)
				distance := math.Hypot(float64(key.X)+0.5-tt.view.CenterX*count, float64(key.Y)+0.5-tt.view.CenterY*count)
				if distance < last {
					t.Errorf("tile %+v is out of order", key)
				}
				last = distance
			}
			slices.SortFunc(got, less)
			if !slices.Equal(got, tt.want) {
				t.Errorf("tiles = %v, want %v", got, tt.want)
			}
		})
	}
}

// Whatever the view, the tile under each of its pixels must be listed, and no
// listed tile may be outside it.
func TestViewportVisibleTilesCoverTheView(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // The same views on every run.
	for i := range 3000 {
		zoom := random.Float64() * MaxZoom
		if i%3 == 0 {
			zoom = MaxZoom
		}
		view := Viewport{random.Float64(), random.Float64(), zoom}
		size := fyne.NewSize(1+1500*random.Float32(), 1+1000*random.Float32())
		tileSize := TileSizeForScale([]float32{1, 1.25, 1.5, 2}[random.IntN(4)])
		level := view.TileLevel()
		count := float64(int(1) << level)
		keys := view.VisibleTiles(size, tileSize, level)
		width, height := float64(size.Width), float64(size.Height)

		listed := make(map[TileKey]bool, len(keys))
		for _, key := range keys {
			listed[key] = true
			left, top := view.ProjectWorld(float64(key.X)/count, float64(key.Y)/count, size, tileSize)
			right, bottom := view.ProjectWorld(float64(key.X+1)/count, float64(key.Y+1)/count, size, tileSize)
			if !(min(right, width)-max(left, 0) > 0.009 && min(bottom, height)-max(top, 0) > 0.009) {
				t.Fatalf("view %+v size %v tile %v: %+v is outside", view, size, tileSize, key)
			}
		}

		// Just inside the corners, then anywhere.
		points := [][2]float64{{0.02, 0.02}, {width - 0.02, 0.02}, {0.02, height - 0.02}, {width - 0.02, height - 0.02}}
		for range 20 {
			points = append(points, [2]float64{random.Float64() * width, random.Float64() * height})
		}
		for _, p := range points {
			x, y := view.UnprojectWorld(p[0], p[1], size, tileSize)
			if x < 0 || x >= 1 || y < 0 || y >= 1 {
				continue
			}
			// A point this close to a tile edge may belong to a strip which is left out.
			edge := 0.01 * count / (tileSize * math.Exp2(view.Zoom))
			tx, ty := x*count, y*count
			if math.Abs(tx-math.Round(tx)) < edge || math.Abs(ty-math.Round(ty)) < edge {
				continue
			}
			if key := (TileKey{level, int(tx), int(ty)}); !listed[key] {
				t.Fatalf("view %+v size %v tile %v: %+v at %v is missing", view, size, tileSize, key, p)
			}
		}
	}
}

func TestViewportFromLegacy(t *testing.T) {
	tests := []struct{ zoom, x, y int }{
		{0, 0, 0}, {1, 0, 0}, {1, -1, 1}, {5, 3, -7}, {12, 152, -705}, {19, 40000, -90000},
	}
	for _, tt := range tests {
		// The formula of viewportCenterCoordinate, without its step back from the corner.
		n := math.Pow(2, float64(tt.zoom))
		offset := int(float32(int(1)<<tt.zoom)/2 - 0.5)
		bias := 1.0
		if tt.zoom == 0 {
			bias = 0.5
		}
		tileX := float64(tt.x) + float64(offset) + bias
		tileY := float64(tt.y) + float64(offset) + bias

		view := ViewportFromLegacy(tt.zoom, tt.x, tt.y)
		center := view.Center()
		name := fmt.Sprintf("%+v", tt)
		near(t, name+" zoom", view.Zoom, float64(tt.zoom), 0)
		near(t, name+" latitude", center.Latitude, math.Atan(math.Sinh(math.Pi*(1-2*tileY/n)))*180/math.Pi, 1e-9)
		near(t, name+" longitude", center.Longitude, tileX/n*360-180, 1e-9)
	}

	for _, v := range []Viewport{ViewportFromLegacy(-4, 9, -9), ViewportFromLegacy(99, math.MaxInt, math.MinInt)} {
		finiteViewport(t, v)
	}
}

func TestViewportMetersPerPixel(t *testing.T) {
	tests := []struct {
		zoom, latitude, tileSize, want float64
	}{
		{0, 0, 256, 156543.03392804097},
		{10, 0, 256, 152.8740565703525},
		{10, 60, 256, 76.43702828517625},
		{10, 0, 204.8, 191.0925707129406},
		{10, math.NaN(), math.NaN(), 152.8740565703525},
	}
	for _, tt := range tests {
		got := Viewport{0.5, 0.5, tt.zoom}.MetersPerPixel(tt.latitude, tt.tileSize)
		near(t, fmt.Sprintf("%+v", tt), got, tt.want, 1e-6)
	}
}

func TestViewportBadInput(t *testing.T) {
	bad := []float64{math.NaN(), math.Inf(1), math.Inf(-1)}
	size := fyne.NewSize(800, 600)
	good := NewViewport(Coordinate{10, 20}, 8)
	for _, value := range bad {
		broken := Viewport{value, value, value}
		views := []Viewport{
			broken.Clamped(),
			broken.PanBy(1, 1, 256),
			broken.ZoomAround(1, 1, size, 256, 3),
			good.PanBy(value, value, value),
			good.ZoomAround(value, value, size, value, value),
			good.ZoomAround(1, 1, fyne.NewSize(float32(value), float32(value)), 256, value),
			good.WithCenter(Coordinate{value, value}),
			NewViewport(Coordinate{value, value}, value),
		}
		for _, v := range views {
			finiteViewport(t, v)
		}

		numbers := []float64{broken.MetersPerPixel(value, value)}
		x, y := broken.Project(Coordinate{value, value}, fyne.NewSize(float32(value), 100), value)
		numbers = append(numbers, x, y)
		x, y = good.ProjectWorld(value, value, size, value)
		numbers = append(numbers, x, y)
		x, y = WorldPoint(Coordinate{value, value})
		numbers = append(numbers, x, y)
		coord := good.Unproject(value, value, size, value)
		numbers = append(numbers, coord.Latitude, coord.Longitude)
		for i, n := range numbers {
			if math.IsNaN(n) || math.IsInf(n, 0) {
				t.Errorf("input %v: number %d is %v", value, i, n)
			}
		}
		broken.VisibleTiles(size, value, 0)
	}

	if got := good.WithCenter(Coordinate{91, 0}); got != good {
		t.Errorf("invalid centre changed the view: %+v", got)
	}
}
