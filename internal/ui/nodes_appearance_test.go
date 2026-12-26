package ui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
)

// nodesAppearanceTestView is the main view at 1000x700 with the Nodes tab open.
func nodesAppearanceTestView(t *testing.T) (mainView, fyne.App, fyne.Window) {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	app.Settings().SetTheme(nodesAppearanceTestTheme(theme.VariantDark))
	refreshFyneCacheClock()
	localID := windowTestLocalID
	view, _, window := newLongChatView(t, withLocalNode(&localID), func(dep *RuntimeDependencies) {
		for _, id := range []string{"!00000001", "!00000002"} {
			dep.Data.NodeStore.Upsert(domain.Node{NodeID: id, ShortName: "N", LongName: "other " + id})
		}
		dep.Data.NodeStore.Upsert(domain.Node{NodeID: windowTestLocalID, ShortName: "OWN"})
	})
	view.sidebar.SwitchTab("Nodes")

	return view, app, window
}

func nodesAppearanceTestTheme(variant fyne.ThemeVariant) fyne.Theme {
	return tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1}
}

func nodesAppearanceTestFind[T fyne.CanvasObject](t *testing.T, root fyne.CanvasObject) T {
	t.Helper()
	var found T
	var ok bool
	walkRenderedObjects(root, func(object fyne.CanvasObject) {
		if match, is := object.(T); is && !ok {
			found, ok = match, true
		}
	})
	if !ok {
		t.Fatalf("no %T", found)
	}

	return found
}

func TestNodesTabGeometry(t *testing.T) {
	view, app, _ := nodesAppearanceTestView(t)
	driver := app.Driver()
	expect := func(what string, object fyne.CanvasObject, pos fyne.Position, size fyne.Size) {
		t.Helper()
		if got := driver.AbsolutePositionForObject(object); got != pos || object.Size() != size {
			t.Errorf("%s: expected %v at %v, got %v at %v", what, size, pos, object.Size(), got)
		}
	}
	tab := view.sidebar.tabs["Nodes"]
	toolbar := nodesAppearanceTestFind[*nodesToolbar](t, tab)
	header := nodesAppearanceTestFind[*nodesColumnHeader](t, tab)
	list := nodesAppearanceTestFind[*nodesList](t, tab)
	row := nodesAppearanceTestFind[*nodeRowItem](t, list)

	expect("tab", tab, fyne.NewPos(61, 32), fyne.NewSize(939, 668))
	expect("toolbar", toolbar, fyne.NewPos(61, 32), fyne.NewSize(939, 64))
	expect("column header", header, fyne.NewPos(61, 96), fyne.NewSize(939, 34))
	expect("list", list, fyne.NewPos(61, 130), fyne.NewSize(939, 570))
	expect("first row", row, fyne.NewPos(61, 130), fyne.NewSize(939, 60))
	if list.stride() != 60 {
		t.Errorf("row pitch %v", list.stride())
	}
	entry, favorites := toolbar.entry, toolbar.favorites
	expect("filter", entry, fyne.NewPos(61+939-20-113-9-317, 32+13), fyne.NewSize(317, 37))
	expect("favorites", favorites, fyne.NewPos(61+939-20-113, 32+13), fyne.NewSize(113, 37))
	// The local node has no short name, so the second row's badge is looked at.
	var badges []*nodeShortBadge
	walkRenderedObjects(list, func(object fyne.CanvasObject) {
		if badge, ok := object.(*nodeShortBadge); ok && badge.Visible() {
			badges = append(badges, badge)
		}
	})
	if x := driver.AbsolutePositionForObject(badges[0]).X; x != 61+21 {
		t.Errorf("badge starts at %v", x)
	}

	pad := theme.Padding()
	for _, name := range []string{"Chats", "Map", "Node", "App"} {
		view.sidebar.SwitchTab(name)
		inset := pad
		if name == "Chats" {
			inset = 0
		}
		expect(name, view.sidebar.tabs[name], fyne.NewPos(61+inset, 32+inset), fyne.NewSize(939-2*inset, 668-2*inset))
	}
}

func TestNodesTabColorsFollowTheTheme(t *testing.T) {
	view, app, window := nodesAppearanceTestView(t)
	tab := view.sidebar.tabs["Nodes"]
	list := nodesAppearanceTestFind[*nodesList](t, tab)
	toolbar := nodesAppearanceTestFind[*nodesToolbar](t, tab)
	driver := app.Driver()
	window.Canvas().Focus(list)
	list.highlight(2, false)

	rgb := func(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }
	type colors struct {
		content, header, divider, selected, accent, field, button, hover, chat color.NRGBA
	}
	dark := colors{
		content: rgb(0x19, 0x1f, 0x27), header: rgb(0x20, 0x2a, 0x35), divider: rgb(0x30, 0x3e, 0x4e),
		selected: rgb(0x1e, 0x30, 0x45), accent: rgb(0x79, 0xba, 0xff), field: rgb(0x14, 0x1a, 0x21),
		button: rgb(0x20, 0x2a, 0x35), hover: rgb(0x20, 0x2a, 0x35),
		chat: rgb(0x11, 0x17, 0x1f),
	}
	light := colors{
		content: rgb(0xfc, 0xfd, 0xff), header: rgb(0xef, 0xf4, 0xfa), divider: rgb(0xcb, 0xd6, 0xe2),
		selected: rgb(0xdc, 0xec, 0xff), accent: rgb(0x16, 0x5f, 0xa8), field: rgb(0xf3, 0xf6, 0xfb),
		button: rgb(0xef, 0xf4, 0xfa), hover: rgb(0xe9, 0xf0, 0xf7),
		chat: rgb(0xe8, 0xef, 0xf6),
	}
	steps := []struct {
		variant fyne.ThemeVariant
		want    colors
	}{{theme.VariantDark, dark}, {theme.VariantLight, light}, {theme.VariantDark, dark}}
	for i, step := range steps {
		app.Settings().SetTheme(nodesAppearanceTestTheme(step.variant))
		shot := window.Canvas().Capture()
		expect := func(what string, x, y float32, want color.NRGBA) {
			t.Helper()
			px, py := window.Canvas().PixelCoordinateForPosition(fyne.NewPos(x, y))
			got := toNRGBA(shot.At(px, py))
			near := func(a, b uint8) bool { return int(a)-int(b) <= 1 && int(b)-int(a) <= 1 }
			if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) {
				t.Errorf("step %d, %s at %v,%v: got %v, want %v", i, what, x, y, got, want)
			}
		}
		want := step.want
		expect("toolbar", 300, 40, want.content)
		expect("column header", 300, 100, want.header)
		expect("local row", 300, 133, want.selected)
		expect("local bar", 62, 160, want.accent)
		expect("row divider", 300, 189.5, want.divider)
		expect("row", 300, 193, want.content)
		expect("highlighted row", 300, 253, want.hover)
		expect("below the rows", 300, 600, want.content)
		expect("right edge", 998, 40, want.content)
		expect("local badge", 61+21+4, 160, want.selected)
		expect("badge", 61+21+4, 220, want.button)
		entry := driver.AbsolutePositionForObject(toolbar.entry)
		expect("field", entry.X+200, entry.Y+5, want.field)
		button := driver.AbsolutePositionForObject(toolbar.favorites)
		expect("button", button.X+50, button.Y+4, want.button)
		// The software renderer blurs thin borders, so their colors are read.
		var fieldBorder color.Color
		walkRenderedObjects(toolbar.entry, func(object fyne.CanvasObject) {
			if r, ok := object.(*canvas.Rectangle); ok && r.StrokeWidth > 0 && fieldBorder == nil {
				fieldBorder = r.StrokeColor
			}
		})
		if got := toNRGBA(fieldBorder); got != want.divider {
			t.Errorf("step %d, field border %v", i, got)
		}
		if got := toNRGBA(toolbar.border.StrokeColor); got != want.divider || !toolbar.border.Visible() {
			t.Errorf("step %d, button border %v", i, got)
		}

		expect("bottom edge", 300, 699, want.content)

		// The pointer and the keys still show on the local row.
		list.highlight(0, false)
		for what, move := range map[string]func(){
			"keys":  func() {},
			"mouse": func() { window.Canvas().Unfocus(); fynetest.MoveMouse(window.Canvas(), fyne.NewPos(300, 160)) },
		} {
			move()
			shot = window.Canvas().Capture()
			px, py := window.Canvas().PixelCoordinateForPosition(fyne.NewPos(300, 133))
			if toNRGBA(shot.At(px, py)) == want.selected {
				t.Errorf("step %d: the %s don't show on the local row", i, what)
			}
		}
		fynetest.MoveMouse(window.Canvas(), fyne.NewPos(300, 40))
		window.Canvas().Focus(list)
		list.highlight(2, false)

		for _, name := range []string{"Chats", "Map", "Node", "App"} {
			view.sidebar.SwitchTab(name)
			shot = window.Canvas().Capture()
			expect(name+" surface", 62, 33, want.content)
			corner := want.content
			if name == "Chats" {
				// The tab has its own surface up to the edges.
				corner = want.chat
			}
			expect(name+" surface corner", 998, 698, corner)
		}
		view.sidebar.SwitchTab("Nodes")
		window.Canvas().Focus(list)
	}
}

// A theme switch must leave what the user did alone.
func TestNodesTabThemeSwitchKeepsItsState(t *testing.T) {
	l := nodesListTestNewView(t, 40, nodesListTestSize)
	app := fyne.CurrentApp()
	l.view.entry.SetText("node")
	l.view.apply("node")
	l.window.Canvas().Focus(l.view.list)
	l.view.list.highlight(20, true)
	offset, id := l.view.list.GetScrollOffset(), l.view.list.highlightedID

	app.Settings().SetTheme(nodesAppearanceTestTheme(theme.VariantLight))

	if got := l.view.list.GetScrollOffset(); got != offset || offset == 0 {
		t.Errorf("scroll %v, was %v", got, offset)
	}
	if l.view.list.highlightedID != id || l.window.Canvas().Focused() != l.view.list || l.view.entry.Text != "node" {
		t.Errorf("highlight %v, focus %T, filter %q", l.view.list.highlightedID, l.window.Canvas().Focused(), l.view.entry.Text)
	}
}

// The entry keeps its text at the top of any extra height.
func TestNodesToolbarFieldIsNotStretchedWithLargeText(t *testing.T) {
	l := nodesListTestNewView(t, 1, nodesListTestSize)
	fyne.CurrentApp().Settings().SetTheme(
		tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: theme.VariantDark, textScale: 1.5})

	entry := l.view.entry
	if got, want := entry.Size().Height, entry.MinSize().Height; got != want || l.view.favorites.Size().Height != want {
		t.Errorf("field %v and button %v high, want %v", got, l.view.favorites.Size().Height, want)
	}
}
