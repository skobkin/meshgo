package mapwidgets

import "testing"

func TestTileKey(t *testing.T) {
	tests := []struct {
		name      string
		key       TileKey
		valid     bool
		parent    TileKey
		hasParent bool
	}{
		{"world", TileKey{0, 0, 0}, true, TileKey{}, false},
		{"ordinary", TileKey{4, 5, 11}, true, TileKey{3, 2, 5}, true},
		{"last one", TileKey{MaxZoom, 1<<MaxZoom - 1, 1<<MaxZoom - 1}, true, TileKey{18, 1<<18 - 1, 1<<18 - 1}, true},
		{"level too low", TileKey{-1, 0, 0}, false, TileKey{}, false},
		{"level too high", TileKey{MaxZoom + 1, 0, 0}, false, TileKey{MaxZoom, 0, 0}, true},
		{"west of the world", TileKey{2, -1, 0}, false, TileKey{1, -1, 0}, true},
		{"north of the world", TileKey{2, 0, -1}, false, TileKey{1, 0, -1}, true},
		{"east of the world", TileKey{2, 4, 0}, false, TileKey{1, 2, 0}, true},
		{"south of the world", TileKey{2, 0, 4}, false, TileKey{1, 0, 2}, true},
	}
	for _, tt := range tests {
		if got := tt.key.Valid(); got != tt.valid {
			t.Errorf("%s: Valid() = %v, want %v", tt.name, got, tt.valid)
		}
		if parent, ok := tt.key.Parent(); parent != tt.parent || ok != tt.hasParent {
			t.Errorf("%s: Parent() = %+v, %v, want %+v, %v", tt.name, parent, ok, tt.parent, tt.hasParent)
		}
	}
}

func TestTileKeyChildren(t *testing.T) {
	tests := []struct {
		key   TileKey
		want  [4]TileKey
		valid bool
	}{
		{TileKey{0, 0, 0}, [4]TileKey{{1, 0, 0}, {1, 1, 0}, {1, 0, 1}, {1, 1, 1}}, true},
		{TileKey{3, 2, 5}, [4]TileKey{{4, 4, 10}, {4, 5, 10}, {4, 4, 11}, {4, 5, 11}}, true},
		{TileKey{MaxZoom, 1, 1}, [4]TileKey{{20, 2, 2}, {20, 3, 2}, {20, 2, 3}, {20, 3, 3}}, false},
	}
	for _, tt := range tests {
		got := tt.key.Children()
		if got != tt.want {
			t.Errorf("%+v.Children() = %v, want %v", tt.key, got, tt.want)
		}
		for _, child := range got {
			if child.Valid() != tt.valid {
				t.Errorf("%+v.Valid() = %v, want %v", child, child.Valid(), tt.valid)
			}
		}
	}
}
