package mapwidgets

// TileKey is a map tile: X and Y count from the north-west corner of the world,
// which has 2^Z tiles on each side.
type TileKey struct {
	Z, X, Y int
}

// Valid tells whether the world has such a tile.
func (k TileKey) Valid() bool {
	if k.Z < 0 || k.Z > MaxZoom {
		return false
	}
	count := 1 << k.Z

	return k.X >= 0 && k.Y >= 0 && k.X < count && k.Y < count
}

// Parent is the tile one level up which covers this one.
func (k TileKey) Parent() (TileKey, bool) {
	if k.Z <= 0 {
		return TileKey{}, false
	}

	return TileKey{Z: k.Z - 1, X: k.X >> 1, Y: k.Y >> 1}, true
}

// Children are the four tiles one level down which this one covers. At MaxZoom
// there is no such level, and they aren't valid.
func (k TileKey) Children() [4]TileKey {
	z, x, y := k.Z+1, k.X*2, k.Y*2

	return [4]TileKey{{z, x, y}, {z, x + 1, y}, {z, x, y + 1}, {z, x + 1, y + 1}}
}

// MaxZoom is the closest zoom level which OpenStreetMap has tiles for.
const MaxZoom = 19
