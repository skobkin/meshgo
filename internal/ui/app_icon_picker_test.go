package ui

import (
	"fmt"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

func mustFindObject[T fyne.CanvasObject](t *testing.T, root fyne.CanvasObject) T {
	t.Helper()
	var found T
	if !walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		match, ok := object.(T)
		if ok {
			found = match
		}

		return ok
	}) {
		t.Fatalf("no %T", found)
	}

	return found
}

func tileRenderer(tile *appIconTile) *appIconTileRenderer {
	return fynetest.WidgetRenderer(tile).(*appIconTileRenderer)
}

func tapTile(t *testing.T, picker *appIconPicker, icon config.ApplicationIcon) {
	t.Helper()
	for _, tile := range picker.tiles {
		if tile.info.ID == icon {
			fynetest.Tap(tile)

			return
		}
	}
	t.Fatalf("no tile of %q", icon)
}

func assertPickerShows(t *testing.T, picker *appIconPicker, selected config.ApplicationIcon) {
	t.Helper()
	if picker.Selected() != selected {
		t.Errorf("selected %q, want %q", picker.Selected(), selected)
	}
	for _, tile := range picker.tiles {
		on := tile.info.ID == selected
		r := tileRenderer(tile)
		if r.check.Visible() != on || r.circle.Visible() != on || r.name.TextStyle.Bold != on {
			t.Errorf("%q: check %t, bold %t, want %t", tile.info.ID, r.check.Visible(), r.name.TextStyle.Bold, on)
		}
		label := tile.info.Name
		if on {
			label += ", selected"
		}
		if tile.AccessibilityLabel() != label || tile.AccessibilityRole() != fyne.AccessibleRoleButton {
			t.Errorf("accessible %q %q, want %q", tile.AccessibilityLabel(), tile.AccessibilityRole(), label)
		}
	}
}

func TestAppIconPickerListsConfiguredIcons(t *testing.T) {
	for background, variant := range testThemeVariants {
		t.Run(background, func(t *testing.T) {
			fynetest.NewTempApp(t)
			picker := newAppIconPicker("", variant)

			icons := config.ApplicationIcons()
			if len(picker.tiles) != len(icons) {
				t.Fatalf("%d tiles for %d icons", len(picker.tiles), len(icons))
			}
			for i, info := range icons {
				tile := picker.tiles[i]
				r := tileRenderer(tile)
				if tile.info != info || r.name.Text != info.Name {
					t.Errorf("tile %d is %q, want %q", i, tile.info.ID, info.ID)
				}
				if r.preview.Resource != resources.AppIconResource(info.ID, variant) {
					t.Errorf("%q: preview %q", info.ID, r.preview.Resource.Name())
				}
			}
			assertPickerShows(t, picker, config.DefaultApplicationIcon)
		})
	}
}

// Selection and focus have to be seen, and to look different.
func TestAppIconTileLook(t *testing.T) {
	for background, variant := range testThemeVariants {
		t.Run(background, func(t *testing.T) {
			fynetest.NewTempApp(t).Settings().SetTheme(nodesAppearanceTestTheme(variant))
			picker := newAppIconPicker(config.DefaultApplicationIcon, variant)

			var selected, other *appIconTile
			for _, tile := range picker.tiles {
				if tile.info.ID == picker.Selected() {
					selected = tile
				} else {
					other = tile
				}
			}
			on, off := tileRenderer(selected), tileRenderer(other)
			if on.face.FillColor == off.face.FillColor {
				t.Error("the selected tile has the fill of the others")
			}
			if on.face.StrokeWidth <= 0 || on.face.StrokeColor == off.face.StrokeColor {
				t.Errorf("selected border %v %v, others %v", on.face.StrokeWidth, on.face.StrokeColor, off.face.StrokeColor)
			}
			for _, tile := range []*appIconTile{selected, other} {
				r := tileRenderer(tile)
				tile.FocusGained()
				if !r.focus.Visible() || r.focus.StrokeWidth <= 0 {
					t.Errorf("%q: no focus mark", tile.info.ID)
				}
				if toNRGBA(r.focus.StrokeColor) == toNRGBA(r.face.FillColor) ||
					toNRGBA(r.focus.StrokeColor) == toNRGBA(r.face.StrokeColor) {
					t.Errorf("%q: the focus mark has the color of the face or its border", tile.info.ID)
				}
				tile.FocusLost()
				if r.focus.Visible() {
					t.Errorf("%q: the focus mark stays", tile.info.ID)
				}
			}
		})
	}
}

func TestAppIconPickerTap(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	picker := newAppIconPicker(config.DefaultApplicationIcon, theme.VariantDark)
	_ = fynetest.NewTempWindow(t, picker)

	for _, info := range config.ApplicationIcons() {
		tapTile(t, picker, info.ID)
		assertPickerShows(t, picker, info.ID)
		tapTile(t, picker, info.ID)
		assertPickerShows(t, picker, info.ID)
	}
}

func TestAppIconPickerKeyboard(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	window := fynetest.NewTempWindow(t, tab)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	picker := mustFindObject[*appIconPicker](t, tab)

	for _, key := range []fyne.KeyName{fyne.KeySpace, fyne.KeyReturn, fyne.KeyEnter} {
		picker.SetSelected(config.DefaultApplicationIcon)
		window.Canvas().Unfocus()
		var reached []config.ApplicationIcon
		for range 100 {
			window.Canvas().FocusNext()
			tile, ok := window.Canvas().Focused().(*appIconTile)
			if !ok {
				if len(reached) > 0 {
					break
				}

				continue
			}
			reached = append(reached, tile.info.ID)
			before := picker.Selected()
			if before != tile.info.ID && tileRenderer(tile).check.Visible() {
				t.Errorf("%q: focus looks like selection", tile.info.ID)
			}
			if !tileRenderer(tile).focus.Visible() {
				t.Errorf("%q: focus is not visible", tile.info.ID)
			}
			tile.TypedKey(&fyne.KeyEvent{Name: fyne.KeyRight})
			if picker.Selected() != before {
				t.Errorf("%q: another key has selected it", tile.info.ID)
			}
			tile.TypedKey(&fyne.KeyEvent{Name: key})
			assertPickerShows(t, picker, tile.info.ID)
			if len(reached) == len(picker.tiles) {
				window.Canvas().FocusNext()
				if tileRenderer(tile).focus.Visible() {
					t.Errorf("%q keeps the focus mark", tile.info.ID)
				}

				break
			}
		}
		if len(reached) != len(picker.tiles) {
			t.Fatalf("%s: Tab reached %v", key, reached)
		}
		for i, info := range config.ApplicationIcons() {
			if reached[i] != info.ID {
				t.Fatalf("%s: Tab order %v", key, reached)
			}
		}
	}
}

func TestAppIconPickerColumns(t *testing.T) {
	// The widths are those of that many tiles.
	width := func(tiles int) float32 {
		return float32(tiles)*100 + float32(tiles-1)*appIconPickerGap
	}
	tests := []struct {
		tiles, fit, want int
	}{
		{tiles: 4, fit: 4, want: 4},
		{tiles: 4, fit: 3, want: 2},
		{tiles: 4, fit: 2, want: 2},
		{tiles: 4, fit: 1, want: 2},
		{tiles: 5, fit: 5, want: 5},
		{tiles: 5, fit: 4, want: 3},
		{tiles: 5, fit: 3, want: 3},
		{tiles: 5, fit: 2, want: 2},
		{tiles: 1, fit: 3, want: 1},
	}
	for _, tt := range tests {
		if got := appIconPickerColumns(tt.tiles, width(tt.fit), 100); got != tt.want {
			t.Errorf("%d tiles where %d fit: %d columns, want %d", tt.tiles, tt.fit, got, tt.want)
		}
	}
}

// setTileCount makes the picker show that many tiles, whatever the config has.
func setTileCount(picker *appIconPicker, count int) {
	for len(picker.tiles) < count {
		info := config.ApplicationIconInfo{ID: config.ApplicationIcon(fmt.Sprint("extra", len(picker.tiles))), Name: "Extra"}
		picker.tiles = append(picker.tiles, newAppIconTile(info, theme.VariantDark, func() {}))
	}
	picker.tiles = picker.tiles[:count]
	picker.columns = count
	picker.Refresh()
}

// assertGeneralPageFits checks the settings page as it is after one resize.
func assertGeneralPageFits(t *testing.T, picker *appIconPicker, scroll *container.Scroll, columns int) {
	t.Helper()
	rows := (len(picker.tiles) + columns - 1) / columns
	if picker.columns != columns {
		t.Fatalf("%d columns, want %d", picker.columns, columns)
	}
	tileHeight := picker.tiles[0].Size().Height
	if want := float32(rows)*tileHeight + float32(rows-1)*appIconPickerGap; picker.Size().Height != want {
		t.Errorf("picker height %v, want %v for %d rows", picker.Size().Height, want, rows)
	}
	for i, tile := range picker.tiles {
		if tile.Position().X+tile.Size().Width > picker.Size().Width+0.5 ||
			tile.Position().Y+tile.Size().Height > picker.Size().Height+0.5 {
			t.Errorf("tile %d is cut off: %v %v in %v", i, tile.Position(), tile.Size(), picker.Size())
		}
	}

	driver := fyne.CurrentApp().Driver()
	bottom := func(object fyne.CanvasObject) float32 {
		return driver.AbsolutePositionForObject(object).Y + object.Size().Height
	}
	page := scroll.Content.(*fyne.Container).Objects[0].(*fyne.Container)
	iconCard, startupCard := page.Objects[0].(*surfaceCard), page.Objects[1].(*surfaceCard)
	if iconCard.Title != "Application icon" || startupCard.Title != "Startup" {
		t.Fatalf("cards %q, %q", iconCard.Title, startupCard.Title)
	}
	help := iconCard.Content.(*fyne.Container).Objects[1].(*widget.Label)
	if bottom(picker) > driver.AbsolutePositionForObject(help).Y {
		t.Error("the picker overlaps the help line")
	}
	if help.Size().Height < help.MinSize().Height || bottom(help) > bottom(iconCard) {
		t.Error("the help line is cut off")
	}
	if iconCard.Size().Height != iconCard.MinSize().Height {
		t.Errorf("card height %v, needs %v", iconCard.Size().Height, iconCard.MinSize().Height)
	}
	if bottom(iconCard) > driver.AbsolutePositionForObject(startupCard).Y {
		t.Error("the card overlaps the next one")
	}
	if want := max(scroll.Content.MinSize().Height, scroll.Size().Height); scroll.Content.Size().Height != want {
		t.Errorf("scroll content height %v, want %v", scroll.Content.Size().Height, want)
	}
}

func TestSettingsTabAppIconPickerLayout(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	for _, count := range []int{4, 5} {
		t.Run(fmt.Sprint(count, " tiles"), func(t *testing.T) {
			tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
			window := fynetest.NewTempWindow(t, tab)
			picker := mustFindObject[*appIconPicker](t, tab)
			scroll := mustFindObject[*container.Scroll](t, tab)
			setTileCount(picker, count)
			window.Resize(fyne.NewSize(1000, 700))
			// The window is that much wider than the picker.
			chrome := 1000 - picker.Size().Width
			widthOf := func(columns int) float32 {
				return float32(columns)*picker.tiles[0].MinSize().Width + float32(columns-1)*appIconPickerGap + chrome
			}
			// Half of the tiles in a row, then two.
			half := (count + 1) / 2
			narrow := widthOf(2) + 40

			steps := []struct {
				width   float32
				columns int
			}{
				{1000, count},
				{widthOf(half), half},
				{narrow, 2},
				{widthOf(half), half},
				{1000, count},
				{narrow, 2},
				{widthOf(count), count},
				{widthOf(count) - 1, half},
			}
			// The short window makes the content scroll.
			for _, height := range []float32{700, 300} {
				for _, step := range steps {
					window.Resize(fyne.NewSize(step.width, height))
					if tab.Size().Width > step.width {
						t.Fatalf("the tab is %v wide in a window of %v", tab.Size().Width, step.width)
					}
					assertGeneralPageFits(t, picker, scroll, step.columns)
				}
			}
			// Resized while another sub-tab is shown.
			for _, step := range steps {
				mustSelectAppTabByText(t, tab, "Connection")
				window.Resize(fyne.NewSize(step.width, 300))
				mustSelectAppTabByText(t, tab, "General")
				assertGeneralPageFits(t, picker, scroll, step.columns)
			}
		})
	}
}

func TestSettingsTabAppIconPickerDoesNotWidenTheTab(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	tab := newSettingsTab(RuntimeDependencies{Data: DataDependencies{Config: config.Default()}}, widget.NewLabel(""))
	_ = fynetest.NewTempWindow(t, tab)
	picker := mustFindObject[*appIconPicker](t, tab)
	before := tab.MinSize().Width

	setTileCount(picker, 12)
	if after := tab.MinSize().Width; after != before {
		t.Errorf("tab min width %v with 12 tiles, %v with %d", after, before, len(config.ApplicationIcons()))
	}
	picker.Hide()
	if without := tab.MinSize().Width; without != before {
		t.Errorf("tab min width %v without the picker, %v with it", without, before)
	}
}
