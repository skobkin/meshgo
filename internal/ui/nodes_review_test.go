package ui

import (
	"image/color"
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func nodesReviewWindowColor(variant fyne.ThemeVariant, name fyne.ThemeColorName) color.NRGBA {
	c, _ := widgets.WindowColor(nodesAppearanceTestTheme(variant), name)

	return toNRGBA(c)
}

func nodesReviewPixel(window fyne.Window, at fyne.Position) color.NRGBA {
	x, y := window.Canvas().PixelCoordinateForPosition(at)

	return toNRGBA(window.Canvas().Capture().At(x, y))
}

// nodesReviewRows are the rows which are wholly in view.
func nodesReviewRows(list *nodesList) []*nodeRowItem {
	driver := fyne.CurrentApp().Driver()
	top := driver.AbsolutePositionForObject(list).Y
	var rows []*nodeRowItem
	walkRenderedObjects(list, func(object fyne.CanvasObject) {
		if row, ok := object.(*nodeRowItem); ok {
			y := driver.AbsolutePositionForObject(row).Y
			if y >= top && y+row.Size().Height <= top+list.Size().Height {
				rows = append(rows, row)
			}
		}
	})

	return rows
}

func nodesReviewTheme(variant fyne.ThemeVariant) {
	fyne.CurrentApp().Settings().SetTheme(nodesAppearanceTestTheme(variant))
}

func TestNodesRowsCreatedLaterHaveTheWindowColors(t *testing.T) {
	for _, variant := range []fyne.ThemeVariant{theme.VariantLight, theme.VariantDark} {
		l := nodesListTestNewView(t, 40, fyne.NewSize(1000, 300))
		nodesReviewTheme(variant)
		// A taller window and scrolling make rows which didn't exist before.
		l.window.Resize(fyne.NewSize(1000, 700))
		l.view.list.ScrollToOffset(330)

		rows := nodesReviewRows(l.view.list)
		if len(rows) < 8 {
			t.Fatalf("%d rows", len(rows))
		}
		for _, row := range rows {
			at := fyne.CurrentApp().Driver().AbsolutePositionForObject(row).AddXY(330, 3)
			fynetest.MoveMouse(l.window.Canvas(), at)
			if got, want := nodesReviewPixel(l.window, at), nodesReviewWindowColor(variant, widgets.WindowColorHover); got != want {
				t.Errorf("variant %d, %s: hover %v, want %v", variant, row.nodeID, got, want)
			}
			if got, want := themedTextDrawn(t, row.name).Color, nodesReviewWindowColor(variant, widgets.WindowColorText); got != want {
				t.Errorf("variant %d, %s: name %v, want %v", variant, row.nodeID, got, want)
			}
		}
	}
}

// The row draws its hover itself, which must not outlive the pointer.
func TestNodesRowHoverIsNeverStale(t *testing.T) {
	l := nodesListTestNewView(t, 40, nodesListTestSize)
	canvas := l.window.Canvas()
	at := func(id string) fyne.Position {
		return fyne.CurrentApp().Driver().AbsolutePositionForObject(l.row(t, id)).AddXY(100, 10)
	}

	fynetest.MoveMouse(canvas, at("!02"))
	if got := l.marked(); len(got) != 1 || got[0] != "!02" {
		t.Fatalf("under the pointer: %v", got)
	}
	more := fyne.CurrentApp().Driver().AbsolutePositionForObject(l.row(t, "!02").more).AddXY(5, 5)
	fynetest.MoveMouse(canvas, more)
	if got := l.marked(); len(got) != 1 || got[0] != "!02" {
		t.Errorf("on the overflow button: %v", got)
	}
	fynetest.MoveMouse(canvas, at("!03"))
	if got := l.marked(); len(got) != 1 || got[0] != "!03" {
		t.Errorf("on the next row: %v", got)
	}
	fynetest.MoveMouse(canvas, fyne.NewPos(100, 5))
	if got := l.marked(); len(got) != 0 {
		t.Errorf("after the pointer left: %v", got)
	}

	// Scrolling under a resting pointer recycles rows for other nodes.
	rest := at("!02")
	fynetest.MoveMouse(canvas, rest)
	for _, offset := range []float32{600, 1200, 0, 300} {
		l.view.list.ScrollToOffset(offset)
		if got := l.marked(); len(got) > 1 || offset == 600 && len(got) != 0 {
			t.Errorf("scrolled to %v: %v", offset, got)
		}
	}
	// The next move shows the hover under the pointer again, and only there.
	fynetest.MoveMouse(canvas, rest.AddXY(1, 0))
	under := l.rowAt(t, rest).nodeID
	if got := l.marked(); len(got) != 1 || got[0] != under {
		t.Errorf("moved after scrolling: %v, want %s", got, under)
	}

	// A newly heard node moves another one under the resting pointer, into the
	// same row widget.
	l.hear(100, time.Minute)
	l.view.reload()
	if next := l.rowAt(t, rest).nodeID; next == under {
		t.Fatalf("still %s under the pointer", next)
	}
	if got := l.marked(); len(got) != 0 {
		t.Errorf("after the order changed: %v", got)
	}
	fynetest.MoveMouse(canvas, rest.AddXY(2, 0))
	under = l.rowAt(t, rest).nodeID
	if got := l.marked(); len(got) != 1 || got[0] != under {
		t.Errorf("moved after the order changed: %v, want %s", got, under)
	}

	// The same with the pointer on the overflow button, which has its own hover.
	row := l.rowAt(t, rest)
	button := fyne.CurrentApp().Driver().AbsolutePositionForObject(row.more).AddXY(5, 5)
	fynetest.MoveMouse(canvas, button)
	under = row.nodeID
	l.hear(101, 2*time.Minute)
	l.view.reload()
	if row.nodeID == under || row.more.hovered {
		t.Fatalf("the row shows %s, button hover %v", row.nodeID, row.more.hovered)
	}
	fynetest.MoveMouse(canvas, button.AddXY(1, 0))
	if got := l.marked(); !row.more.hovered || len(got) != 1 || got[0] != row.nodeID {
		t.Errorf("moved on the button: %v, button hover %v", got, row.more.hovered)
	}
}

// Fyne drops the renderer and the theme override of a widget which wasn't
// painted for a minute. TempWidgetRenderer does the same at the subtest's end.
// A ThemeOverride itself is kept, so that it doesn't restore the others just by
// being rendered again.
func nodesReviewExpire(t *testing.T, root fyne.CanvasObject) {
	t.Helper()
	t.Run("expire", func(t *testing.T) {
		var walk func(fyne.CanvasObject)
		walk = func(object fyne.CanvasObject) {
			switch o := object.(type) {
			case *fyne.Container:
				for _, child := range o.Objects {
					walk(child)
				}
			case *container.ThemeOverride:
				walk(o.Content)
			case fyne.Widget:
				for _, child := range fynetest.TempWidgetRenderer(t, o).Objects() {
					walk(child)
				}
			}
		}
		walk(root)
	})
}

func nodesReviewCheckLook(t *testing.T, when string, root fyne.CanvasObject) {
	t.Helper()
	entry := nodesAppearanceTestFind[*escEntry](t, root)
	favorites := nodesAppearanceTestFind[*nodesToolbar](t, root).favorites
	list := nodesAppearanceTestFind[*nodesList](t, root)
	entry.Refresh()
	favorites.Refresh()
	if got := entry.Theme().Color(theme.ColorNameInputBackground, 0); toNRGBA(got) != nodesReviewWindowColor(theme.VariantLight, widgets.WindowColorSidebar) {
		t.Errorf("%s: field %v", when, got)
	}
	if got := favorites.Theme().Color(theme.ColorNameButton, 0); toNRGBA(got) != nodesReviewWindowColor(theme.VariantLight, widgets.WindowColorHeader) {
		t.Errorf("%s: button %v", when, got)
	}
	list.Refresh()
	if got := list.stride(); got != 60 {
		t.Errorf("%s: row pitch %v", when, got)
	}
	var tops []float32
	for _, row := range nodesReviewRows(list) {
		tops = append(tops, fyne.CurrentApp().Driver().AbsolutePositionForObject(row).Y)
	}
	slices.Sort(tops)
	for i := 1; i < len(tops); i++ {
		if got := tops[i] - tops[i-1]; got != 60 {
			t.Errorf("%s: rows %v apart", when, got)
		}
	}
}

func TestNodesTabKeepsItsLookAfterBeingHidden(t *testing.T) {
	view, _, _ := nodesAppearanceTestView(t)
	nodesReviewTheme(theme.VariantLight)
	tab := view.sidebar.tabs["Nodes"]
	view.sidebar.SwitchTab("Chats")
	nodesReviewExpire(t, tab)
	view.sidebar.SwitchTab("Nodes")

	nodesReviewCheckLook(t, "shown again", tab)
}

func TestNodesListKeepsItsLookAfterBeingHidden(t *testing.T) {
	l := nodesListTestNewView(t, 20, nodesListTestSize)
	nodesReviewTheme(theme.VariantLight)
	v := l.view

	v.entry.SetText("nothing")
	v.apply("nothing")
	nodesReviewExpire(t, v.body)
	v.clearFilters()

	nodesReviewCheckLook(t, "filter cleared", v.content)
}

func TestNodesListGetsItsLookWithTheFirstNode(t *testing.T) {
	l := nodesListTestNewView(t, 0, nodesListTestSize)
	nodesReviewTheme(theme.VariantLight)
	nodesReviewExpire(t, l.view.body)
	for i := range 10 {
		l.hear(i, -time.Duration(i)*time.Minute)
	}
	l.view.reload()

	nodesReviewCheckLook(t, "first nodes", l.view.content)
}

// The clear button is hidden while the filter is empty.
func TestNodesClearButtonKeepsItsLookAfterBeingHidden(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	nodesReviewTheme(theme.VariantLight)
	v := l.view

	nodesReviewExpire(t, v.clear)
	v.entry.SetText("node")
	v.clear.Refresh()

	want := nodesReviewWindowColor(theme.VariantLight, widgets.WindowColorText)
	if got := toNRGBA(v.clear.Theme().Color(theme.ColorNameForeground, 0)); got != want {
		t.Errorf("clear button %v, want %v", got, want)
	}
}

// The entry hides its placeholder while it has text.
func TestNodesPlaceholderKeepsItsColorAfterAFilter(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	nodesReviewTheme(theme.VariantLight)
	v := l.view

	v.entry.SetText("node")
	nodesReviewExpireHidden(t, v.entry)
	v.entry.SetText("")

	var drawn color.Color
	walkRenderedObjects(v.entry, func(object fyne.CanvasObject) {
		if text, ok := object.(*canvas.Text); ok && text.Text == "Filter by name or ID" {
			drawn = text.Color
		}
	})
	if drawn == nil {
		t.Fatal("no placeholder")
	}
	if got, want := toNRGBA(drawn), nodesReviewWindowColor(theme.VariantLight, widgets.WindowColorMuted); got != want {
		t.Errorf("placeholder %v, want %v", got, want)
	}
}

// nodesReviewExpireHidden expires only the hidden widgets under root.
func nodesReviewExpireHidden(t *testing.T, root fyne.CanvasObject) {
	t.Helper()
	expired := 0
	var walk func(fyne.CanvasObject)
	walk = func(object fyne.CanvasObject) {
		if widget, ok := object.(fyne.Widget); ok && !object.Visible() {
			expired++
			nodesReviewExpire(t, widget)

			return
		}
		switch o := object.(type) {
		case *fyne.Container:
			for _, child := range o.Objects {
				walk(child)
			}
		case fyne.Widget:
			for _, child := range fynetest.WidgetRenderer(o).Objects() {
				walk(child)
			}
		}
	}
	walk(root)
	if expired == 0 {
		t.Fatal("nothing is hidden")
	}
}

// The toolbar's minimum is what its layout needs, and it fits the narrowest
// window.
func TestNodesToolbarFitsTheMinimumWindow(t *testing.T) {
	l := nodesListTestNewView(t, 58, nodesListTestSize)
	nodesReviewTheme(theme.VariantDark)
	toolbar := l.view.toolbar
	const tabAtMinimumWindow = 360 - 61

	for _, filter := range []string{"", "node 1"} {
		l.view.apply(filter)
		width := toolbar.MinSize().Width
		if width > tabAtMinimumWindow {
			t.Errorf("filter %q: minimum %v, at most %v", filter, width, tabAtMinimumWindow)
		}
		toolbar.Resize(fyne.NewSize(width, toolbar.MinSize().Height))
		if got := toolbar.entry.Size().Width; got < nodesToolbarEntryMin {
			t.Errorf("filter %q: field %v wide at the minimum %v", filter, got, width)
		}
		if end := toolbar.favorites.Position().X + toolbar.favorites.Size().Width; end > width {
			t.Errorf("filter %q: button ends at %v of %v", filter, end, width)
		}
	}
}

func TestNodesFavoritesButtonWhileOn(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	v := l.view
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		nodesReviewTheme(variant)
		face := func() color.NRGBA {
			at := fyne.CurrentApp().Driver().AbsolutePositionForObject(v.favorites)
			l.window.Canvas().Unfocus()
			fynetest.MoveMouse(l.window.Canvas(), fyne.NewPos(1, 1))

			return nodesReviewPixel(l.window, at.AddXY(v.favorites.Size().Width/2, 4))
		}

		// The count stays the same, so nothing else lays the toolbar out again.
		v.entry.SetText("nothing")
		v.apply("nothing")
		fynetest.Tap(v.favorites)
		if got, want := face(), nodesReviewWindowColor(variant, widgets.WindowColorAccent); got != want {
			t.Errorf("variant %d, on: fill %v, want %v", variant, got, want)
		}
		if v.toolbar.border.Visible() {
			t.Errorf("variant %d, on: a border", variant)
		}
		fynetest.Tap(v.favorites)
		if got, want := face(), nodesReviewWindowColor(variant, widgets.WindowColorHeader); got != want {
			t.Errorf("variant %d, off: fill %v, want %v", variant, got, want)
		}
		if !v.toolbar.border.Visible() {
			t.Errorf("variant %d, off: no border", variant)
		}
	}
}

func TestNodesTabColorsOfFynesWidgets(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	l.localID = "!00"
	l.view.reload()
	v := l.view
	if !v.list.HideSeparators {
		t.Error("the list draws its own separators between the rows' dividers")
	}
	for _, variant := range []fyne.ThemeVariant{theme.VariantDark, theme.VariantLight} {
		nodesReviewTheme(variant)
		for what, c := range map[string]struct {
			got  color.Color
			want fyne.ThemeColorName
		}{
			"placeholder": {v.entry.Theme().Color(theme.ColorNamePlaceHolder, 0), widgets.WindowColorMuted},
			"focus":       {v.entry.Theme().Color(theme.ColorNamePrimary, 0), widgets.WindowColorAccent},
			"on primary":  {v.favorites.Theme().Color(theme.ColorNameForegroundOnPrimary, 0), widgets.WindowColorContent},
		} {
			if got, want := toNRGBA(c.got), nodesReviewWindowColor(variant, c.want); got != want {
				t.Errorf("variant %d, %s: %v, want %v", variant, what, got, want)
			}
		}
		th := v.favorites.Theme()
		if th.Size(theme.SizeNameButtonRadius) != 6 || v.entry.Theme().Size(theme.SizeNameInputRadius) != 6 || th.Size(theme.SizeNameSubHeadingText) != 20 {
			t.Errorf("variant %d: radius or title size", variant)
		}
		if _, _, _, alpha := v.list.Theme().Color(theme.ColorNameShadow, 0).RGBA(); alpha != 0 {
			t.Errorf("variant %d: the list has a shadow", variant)
		}
		tag := nodeWidgetTestRenderer[*nodeTagRenderer](t, l.row(t, "!00").localTag)
		if got, want := toNRGBA(tag.background.FillColor), nodesReviewWindowColor(variant, widgets.WindowColorSelected); got != want {
			t.Errorf("variant %d, Local tag: fill %v, want %v", variant, got, want)
		}
		var drawn color.Color
		walkRenderedObjects(v.entry, func(object fyne.CanvasObject) {
			if text, ok := object.(*canvas.Text); ok && text.Text == "Filter by name or ID" {
				drawn = text.Color
			}
		})
		if drawn != nil && toNRGBA(drawn) != nodesReviewWindowColor(variant, widgets.WindowColorMuted) {
			t.Errorf("variant %d: placeholder drawn %v", variant, drawn)
		}
	}
}
