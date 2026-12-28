package ui

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type nodesListTest struct {
	view    *nodesView
	store   *domain.NodeStore
	window  fyne.Window
	localID string
	opened  []string
	menus   []string
	menuAt  fyne.Position
}

// refreshFyneCacheClock must run before a test which captures builds its
// widgets. Fyne dates what is created by a clock which only its cache cleanup
// moves, and a capture starts with one. After a minute without a capture
// anywhere in the package, as in a slow run, the first capture would drop every
// renderer and theme override just built.
func refreshFyneCacheClock() {
	fynetest.NewCanvas().Capture()
}

// nodesListTestNewView shows count nodes, !00 heard last and so listed first.
func nodesListTestNewView(t *testing.T, count int, size fyne.Size) *nodesListTest {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	refreshFyneCacheClock()
	test := &nodesListTest{store: domain.NewNodeStore()}
	for i := range count {
		test.hear(i, -time.Duration(i)*time.Minute)
	}
	test.view = newNodesView(test.store, nil, func() string { return test.localID }, NodesTabActions{
		OnOpen: func(id string) { test.opened = append(test.opened, id) },
		OnMenu: func(id string, at fyne.Position) {
			test.menus = append(test.menus, id)
			test.menuAt = at
		},
	})
	test.window = fynetest.NewTempWindow(t, test.view.content)
	test.window.Resize(size)

	return test
}

func (l *nodesListTest) hear(i int, ago time.Duration) {
	l.store.Upsert(domain.Node{
		NodeID:      nodesListTestID(i),
		LongName:    fmt.Sprintf("node %02d", i),
		LastHeardAt: time.Now().Add(ago),
	})
}

func nodesListTestID(i int) string { return fmt.Sprintf("!%02d", i) }

// nodesTestCount is the count the Nodes tab shows.
func nodesTestCount(tab fyne.CanvasObject) string {
	count := ""
	walkRenderedObjects(tab, func(o fyne.CanvasObject) {
		if toolbar, ok := o.(*nodesToolbar); ok {
			count = toolbar.count.Text
		}
	})

	return count
}

// row is the visible row of a node.
func (l *nodesListTest) row(t *testing.T, id string) *nodeRowItem {
	t.Helper()
	var found *nodeRowItem
	walkRenderedObjects(l.view.content, func(o fyne.CanvasObject) {
		if row, ok := o.(*nodeRowItem); ok && row.nodeID == id {
			found = row
		}
	})
	if found == nil {
		t.Fatalf("no row of %s", id)
	}

	return found
}

func (l *nodesListTest) key(name fyne.KeyName) {
	l.view.list.TypedKey(&fyne.KeyEvent{Name: name})
}

func (l *nodesListTest) last(values []string) string {
	if len(values) == 0 {
		return ""
	}

	return values[len(values)-1]
}

var nodesListTestSize = fyne.NewSize(944, 726)

func TestNodesListPointer(t *testing.T) {
	l := nodesListTestNewView(t, 5, nodesListTestSize)

	fynetest.Tap(l.row(t, "!02"))
	if len(l.opened) != 1 || l.opened[0] != "!02" || len(l.menus) != 0 {
		t.Fatalf("tap: opened %v, menus %v", l.opened, l.menus)
	}
	if l.window.Canvas().Focused() != l.view.list || l.view.list.index != 2 {
		t.Errorf("tap: focused %T, highlight %d", l.window.Canvas().Focused(), l.view.list.index)
	}

	more := l.row(t, "!03").more
	fynetest.Tap(more)
	if len(l.opened) != 1 || len(l.menus) != 1 || l.menus[0] != "!03" || l.view.list.index != 3 {
		t.Fatalf("overflow: opened %v, menus %v, highlight %d", l.opened, l.menus, l.view.list.index)
	}
	buttonAt := fyne.CurrentApp().Driver().AbsolutePositionForObject(l.row(t, "!03").more)
	if want := buttonAt.AddXY(0, more.Size().Height); l.menuAt != want {
		t.Errorf("overflow: menu at %v, want %v", l.menuAt, want)
	}

	l.row(t, "!04").more.TappedSecondary(&fyne.PointEvent{})
	if len(l.opened) != 1 || len(l.menus) != 2 || l.menus[1] != "!04" {
		t.Errorf("right click on the button: opened %v, menus %v", l.opened, l.menus)
	}

	l.row(t, "!01").TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(12, 34)})
	if len(l.opened) != 1 || l.last(l.menus) != "!01" || l.menuAt != fyne.NewPos(12, 34) || l.view.list.index != 1 {
		t.Errorf("right click: opened %v, menus %v at %v", l.opened, l.menus, l.menuAt)
	}
}

func TestNodesListHoverShowsOnTheWholeRow(t *testing.T) {
	l := nodesListTestNewView(t, 5, nodesListTestSize)
	row := l.row(t, "!02")
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(row.more)

	fynetest.MoveMouse(l.window.Canvas(), at.AddXY(5, 5))
	if !row.more.hovered || !row.hover.Visible() {
		t.Error("the overflow button took the row's hover away")
	}
	button := nodeWidgetTestRenderer[*nodesMoreRenderer](t, row.more).background
	if toNRGBA(button.FillColor) == toNRGBA(row.hover.FillColor) {
		t.Error("the overflow button doesn't show on the highlighted row")
	}
	fynetest.MoveMouse(l.window.Canvas(), at.AddXY(-200, 5))
	if row.more.hovered || !row.hovered || !row.hover.Visible() {
		t.Error("the row lost its hover, or the button kept one")
	}
	fynetest.MoveMouse(l.window.Canvas(), fyne.NewPos(1, 1))
	if row.hovered || row.hover.Visible() {
		t.Error("the row keeps the hover")
	}

	// Hovering doesn't change what Enter opens.
	l.window.Canvas().Focus(l.view.list)
	fynetest.MoveMouse(l.window.Canvas(), at.AddXY(-200, 5))
	l.key(fyne.KeyReturn)
	if l.last(l.opened) != "!00" {
		t.Errorf("Enter opened %v after hovering", l.opened)
	}
}

func TestNodesListKeyboard(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	l.window.Canvas().Focus(l.view.list)

	steps := []struct {
		key  fyne.KeyName
		want int
	}{
		{fyne.KeyUp, 0},
		{fyne.KeyDown, 1},
		{fyne.KeyEnd, 29},
		{fyne.KeyDown, 29},
		{fyne.KeyHome, 0},
		{fyne.KeyPageDown, l.view.list.pageSize()},
		{fyne.KeyPageUp, 0},
	}
	for _, step := range steps {
		l.key(step.key)
		if l.view.list.index != step.want {
			t.Fatalf("after %s: highlight %d, want %d", step.key, l.view.list.index, step.want)
		}
	}
	l.key(fyne.KeyDown)
	// Fyne's Space would select the row, which leaves a background behind.
	selected := 0
	l.view.list.OnSelected = func(widget.ListItemID) { selected++ }
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace} {
		l.key(key)
		if l.last(l.opened) != "!01" {
			t.Errorf("%s opened %v", key, l.opened)
		}
	}
	// Fyne's own tap on a row is what would call OnSelected.
	l.key(fyne.KeySpace)
	if selected != 0 || len(l.opened) != 4 {
		t.Errorf("Space selected %d rows, opened %v", selected, l.opened)
	}

	var shift fyne.KeyModifier
	l.view.list.modifiers = func() fyne.KeyModifier { return shift }
	l.key(fyne.KeyF10)
	if len(l.menus) != 0 {
		t.Fatalf("F10 without Shift opened a menu")
	}
	shift = fyne.KeyModifierShift
	l.key(fyne.KeyF10)
	l.key(desktop.KeyMenu)
	if len(l.menus) != 2 || l.menus[0] != "!01" || l.menus[1] != "!01" {
		t.Fatalf("menu keys: %v", l.menus)
	}
	row := l.row(t, "!01")
	rowAt := fyne.CurrentApp().Driver().AbsolutePositionForObject(row)
	if got, want := l.menuAt.Y, rowAt.Y+row.Size().Height; got != want {
		t.Errorf("menu at height %v, the row ends at %v", got, want)
	}
}

func TestNodesListHighlightFollowsTheNode(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	l.window.Canvas().Focus(l.view.list)
	l.key(fyne.KeyDown)
	l.key(fyne.KeyDown)

	// Every other node is heard again, so the highlighted one moves out of view.
	for i := range 30 {
		if i != 2 {
			l.hear(i, time.Minute-time.Duration(i)*time.Second)
		}
	}
	l.view.reload()
	if l.view.list.index != 29 || l.view.list.GetScrollOffset() != 0 {
		t.Fatalf("highlight %d at offset %v", l.view.list.index, l.view.list.GetScrollOffset())
	}
	l.key(fyne.KeyReturn)
	if l.last(l.opened) != "!02" {
		t.Fatalf("Enter opened %v", l.opened)
	}
	if l.view.list.GetScrollOffset() == 0 {
		t.Error("activation didn't scroll to the row")
	}
	// Fyne's highlight moved along, so the next step starts from there.
	l.key(fyne.KeyUp)
	if l.view.list.index != 28 {
		t.Errorf("highlight %d after Up", l.view.list.index)
	}

	// The node vanishes: the highlight keeps its place.
	l.view.list.highlightedID = "!gone"
	offset := l.view.list.GetScrollOffset()
	l.view.reload()
	if l.view.list.index != 28 || l.view.list.GetScrollOffset() != offset {
		t.Errorf("highlight %d, offset %v, was %v", l.view.list.index, l.view.list.GetScrollOffset(), offset)
	}
}

func TestNodesListReorderKeepsRowCallbacks(t *testing.T) {
	l := nodesListTestNewView(t, 5, nodesListTestSize)
	row := l.row(t, "!01")
	open := row.onMenu
	id := row.nodeID

	l.hear(4, time.Minute)
	l.view.reload()
	open(id, fyne.Position{})

	if l.last(l.menus) != "!01" || l.view.list.highlightedID != "!01" || l.view.list.index != 2 {
		t.Errorf("menus %v, highlight %q at %d", l.menus, l.view.list.highlightedID, l.view.list.index)
	}
}

func TestNodesViewFilter(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	v := l.view
	v.debounce = time.Hour
	v.list.ScrollToBottom()
	offset := v.list.GetScrollOffset()

	v.entry.SetText("node 0")
	if !v.clear.Visible() {
		t.Error("no clear button with text")
	}
	l.hear(40, 0)
	v.reload()
	if len(v.nodes) != 31 || v.count.Text != "31" {
		t.Fatalf("pending text applied by a store change: %d nodes, %q", len(v.nodes), v.count.Text)
	}
	if v.list.GetScrollOffset() != offset {
		t.Errorf("a store change scrolled from %v to %v", offset, v.list.GetScrollOffset())
	}

	v.entry.OnSubmitted(v.entry.Text)
	if len(v.nodes) != 10 || v.count.Text != "10 / 31" || v.list.GetScrollOffset() != 0 {
		t.Fatalf("Enter: %d nodes, %q, offset %v", len(v.nodes), v.count.Text, v.list.GetScrollOffset())
	}

	for name, clearText := range map[string]func(){
		"button": func() { fynetest.Tap(v.clear) },
		"Esc":    func() { v.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) },
	} {
		v.entry.SetText("node 1")
		v.entry.OnSubmitted(v.entry.Text)
		v.entry.SetText("node 2")
		pending := v.debounceSeq.Load()
		clearText()
		if v.entry.Text != "" || v.appliedFilter != "" || len(v.nodes) != 31 || v.clear.Visible() {
			t.Errorf("%s: text %q, filter %q, %d nodes", name, v.entry.Text, v.appliedFilter, len(v.nodes))
		}
		if v.debounceSeq.Load() == pending {
			t.Errorf("%s left the debounce pending", name)
		}
	}
}

func TestNodesViewFilterMovesTheHighlight(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	v := l.view
	l.window.Canvas().Focus(v.list)
	l.key(fyne.KeyEnd)

	// The node stays listed, so the highlight stays on it.
	v.apply("node 2")
	l.key(fyne.KeyReturn)
	if l.last(l.opened) != "!29" {
		t.Fatalf("Enter opened %v", l.opened)
	}
	// It is filtered out, so the highlight goes to the top.
	v.apply("node 1")
	if v.list.GetScrollOffset() != 0 {
		t.Errorf("scrolled to %v", v.list.GetScrollOffset())
	}
	l.key(fyne.KeyDown)
	l.key(fyne.KeyReturn)
	if l.last(l.opened) != "!11" {
		t.Errorf("Down and Enter opened %v", l.opened)
	}
}

func TestNodesViewDebounce(t *testing.T) {
	l := nodesListTestNewView(t, 12, nodesListTestSize)
	ui := useQueuedUI(t)
	l.view.debounce = time.Millisecond

	l.view.entry.SetText("node 1")
	ui.waitFor(t, func() bool { return l.view.count.Text == "2 / 12" })
}

func TestNodesViewFavorites(t *testing.T) {
	l := nodesListTestNewView(t, 5, nodesListTestSize)
	v := l.view
	yes := true
	for _, i := range []int{1, 3} {
		l.store.Upsert(domain.Node{NodeID: nodesListTestID(i), IsFavorite: &yes, LastHeardAt: time.Now()})
	}
	l.localID = "!01"
	v.reload()

	fynetest.Tap(v.favorites)
	if v.favorites.Importance != widget.HighImportance || v.count.Text != "1 / 5" || v.nodes[0].NodeID != "!03" {
		t.Fatalf("favorites: importance %v, count %q", v.favorites.Importance, v.count.Text)
	}
	v.entry.SetText("node 01")
	v.entry.OnSubmitted(v.entry.Text)
	if !v.noMatches.Visible() || v.body.Visible() || v.noNodes.Visible() || v.count.Text != "0 / 5" {
		t.Fatalf("no matches isn't shown, count %q", v.count.Text)
	}

	button := mustFindButtonByText(t, v.noMatches, "Clear filters")
	fynetest.Tap(button)
	if v.favoritesOnly || v.entry.Text != "" || v.count.Text != "5" || !v.body.Visible() || v.noMatches.Visible() {
		t.Errorf("Clear filters: favorites %t, text %q, count %q", v.favoritesOnly, v.entry.Text, v.count.Text)
	}
	if v.favorites.Importance != widget.MediumImportance {
		t.Error("the toggle stays pressed")
	}
}

func TestNodesViewNoNodes(t *testing.T) {
	l := nodesListTestNewView(t, 0, nodesListTestSize)
	v := l.view
	if !v.noNodes.Visible() || v.body.Visible() || v.noMatches.Visible() || v.count.Text != "0" {
		t.Fatalf("empty store: count %q", v.count.Text)
	}
	v.apply("x")
	if !v.noNodes.Visible() || v.noMatches.Visible() {
		t.Error("an empty store with a filter isn't shown as empty")
	}
	v.apply("")
	// Keys do nothing without nodes.
	l.key(fyne.KeyDown)
	l.key(fyne.KeyReturn)
	l.key(desktop.KeyMenu)

	l.hear(1, 0)
	v.reload()
	if v.noNodes.Visible() || !v.body.Visible() {
		t.Error("the list isn't shown for the first node")
	}
	if len(l.opened)+len(l.menus) != 0 {
		t.Errorf("opened %v, menus %v", l.opened, l.menus)
	}
}

func TestNodesViewColumnsAlign(t *testing.T) {
	l := nodesListTestNewView(t, 20, nodesListTestSize)
	l.store.Upsert(nodesRowTestFullNode("!00"))
	l.view.reload()
	var header *nodesColumnHeader
	walkRenderedObjects(l.view.content, func(o fyne.CanvasObject) {
		if h, ok := o.(*nodesColumnHeader); ok {
			header = h
		}
	})
	driver := fyne.CurrentApp().Driver()
	x := func(o fyne.CanvasObject) float32 { return driver.AbsolutePositionForObject(o).X }

	for _, width := range []float32{1400, 944, 828, 827, 748, 640, 560} {
		l.window.Resize(fyne.NewSize(width, 600))
		row := l.row(t, "!00")
		h := fynetest.WidgetRenderer(header).(*nodesColumnHeaderRenderer)
		if header.Size().Width != row.Size().Width {
			t.Fatalf("width %v: header %v, row %v", width, header.Size().Width, row.Size().Width)
		}
		columns := map[string][2]fyne.CanvasObject{"signal": {h.signal, row.bars}}
		if h.board.Visible() {
			columns["board"] = [2]fyne.CanvasObject{h.board, row.board}
			columns["power"] = [2]fyne.CanvasObject{h.power, row.battery}
		}
		for name, pair := range columns {
			if x(pair[0]) != x(pair[1]) {
				t.Errorf("width %v: %s header at %v, row at %v", width, name, x(pair[0]), x(pair[1]))
			}
		}
		if got, want := x(h.age)+h.age.Size().Width, x(row.age)+row.age.Size().Width; got != want {
			t.Errorf("width %v: age header ends at %v, row at %v", width, got, want)
		}
		if h.board.Visible() != row.board.Visible() {
			t.Errorf("width %v: board header %t, row %t", width, h.board.Visible(), row.board.Visible())
		}
		wide := row.Size().Width >= nodesWideFrom
		if (l.view.favorites.Text != "") != wide {
			t.Errorf("width %v: Favorites button text %q", width, l.view.favorites.Text)
		}
	}
}

func TestNodesViewRowsInTheDefaultWindow(t *testing.T) {
	l := nodesListTestNewView(t, 14, fyne.NewSize(944, 726))
	list := l.view.list
	if list.stride() != 60 {
		t.Errorf("row pitch %v", list.stride())
	}
	if rows := list.Size().Height / list.stride(); rows < 9 || rows >= 11 {
		t.Errorf("%v rows fit into %v", rows, list.Size().Height)
	}
}

// marked lists the nodes whose rows draw the keyboard highlight.
func (l *nodesListTest) marked() []string {
	var ids []string
	walkRenderedObjects(l.view.content, func(o fyne.CanvasObject) {
		if row, ok := o.(*nodeRowItem); ok && row.hover.Visible() {
			ids = append(ids, row.nodeID)
		}
	})

	return ids
}

func TestNodesListHighlightAfterAnEmptyFilter(t *testing.T) {
	l := nodesListTestNewView(t, 5, nodesListTestSize)
	fynetest.Tap(l.row(t, "!02"))
	l.window.Canvas().Unfocus()
	l.view.apply("zzz")
	l.view.clearFilters()
	l.window.Canvas().Focus(l.view.list)

	// The node was filtered out, so the highlight is back at the top.
	l.key(fyne.KeyReturn)
	if got := l.last(l.opened); got != "!00" || !slices.Equal(l.marked(), []string{"!00"}) {
		t.Errorf("Enter opened %q, the row of %v is marked", got, l.marked())
	}
}

func TestNodesViewFilterKeepsTheFocusedHighlightOnItsNode(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	l.window.Canvas().Focus(l.view.list)
	l.key(fyne.KeyEnd)

	l.view.apply("node 1")
	if l.view.list.highlightedID != "!10" {
		t.Fatalf("highlight on %q", l.view.list.highlightedID)
	}
	l.hear(19, time.Minute)
	l.view.reload()
	l.key(fyne.KeyReturn)
	if l.last(l.opened) != "!10" || l.view.list.index != 1 {
		t.Errorf("Enter opened %v at %d", l.opened, l.view.list.index)
	}
}

func TestNodesListKeyboardHighlight(t *testing.T) {
	l := nodesListTestNewView(t, 5, nodesListTestSize)
	canvas := l.window.Canvas()
	if got := l.marked(); len(got) != 0 {
		t.Fatalf("marked without focus: %v", got)
	}
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(l.row(t, "!00")).AddXY(100, 10)
	stride := l.view.list.stride()

	canvas.Focus(l.view.list)
	fynetest.MoveMouse(canvas, at)
	fynetest.MoveMouse(canvas, at.AddXY(0, -80))
	if got := l.marked(); !slices.Equal(got, []string{"!00"}) {
		t.Fatalf("after the mouse left: %v", got)
	}
	fill := toNRGBA(l.row(t, "!00").hover.FillColor)
	if fill.A != 0xff || fill == toNRGBA(theme.Color(theme.ColorNameBackground)) {
		t.Errorf("the highlight must differ from the background: %v", fill)
	}
	l.key(fyne.KeyDown)
	if got := l.marked(); !slices.Equal(got, []string{"!01"}) {
		t.Errorf("after Down: %v", got)
	}
	// Another row shows the pointer next to the keys' row.
	fynetest.MoveMouse(canvas, at.AddXY(0, 3*stride))
	if got := l.marked(); !slices.Equal(got, []string{"!01", "!03"}) {
		t.Errorf("with the pointer on another row: %v", got)
	}
	fynetest.MoveMouse(canvas, at.AddXY(0, -80))
	canvas.Unfocus()
	if got := l.marked(); len(got) != 0 {
		t.Errorf("marked after losing focus: %v", got)
	}
}

func TestNodesViewClearButtonReturnsFocus(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	v := l.view
	canvas := l.window.Canvas()
	canvas.Focus(v.entry)
	v.entry.SetText("node")
	fynetest.Tap(v.clear)
	if canvas.Focused() != v.entry {
		t.Errorf("the focus is on %T", canvas.Focused())
	}
	// Esc and Clear filters don't move the focus.
	canvas.Focus(v.list)
	v.clearFilters()
	if canvas.Focused() != v.list {
		t.Errorf("Clear filters moved the focus to %T", canvas.Focused())
	}
}

func TestNodesViewLocalRow(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	l.localID = "!02"
	l.view.reload()

	row := l.row(t, "!02")
	if !row.localTag.Visible() || !row.tint.Visible() || !row.accent.Visible() || l.view.nodes[0].NodeID != "!02" {
		t.Error("the local node isn't first and marked")
	}
	if other := l.row(t, "!00"); other.localTag.Visible() || other.tint.Visible() {
		t.Error("a remote node is marked as local")
	}
}

// A debounce which fires after the text was applied or cleared changes nothing.
func TestNodesViewStaleDebounce(t *testing.T) {
	cancels := map[string]struct {
		cancel func(v *nodesView)
		want   string
	}{
		"Enter": {cancel: func(v *nodesView) { v.entry.OnSubmitted("node 2") }, want: "node 2"},
		"clear": {cancel: func(v *nodesView) { fynetest.Tap(v.clear) }},
		"Esc":   {cancel: func(v *nodesView) { v.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape}) }},
	}
	for name, tt := range cancels {
		t.Run(name, func(t *testing.T) {
			l := nodesListTestNewView(t, 12, nodesListTestSize)
			v := l.view
			ui := useQueuedUI(t)
			queued := func() int {
				ui.mu.Lock()
				defer ui.mu.Unlock()

				return len(ui.pending)
			}

			// With the fake clock, the timer can't fire before the cancel, however
			// slow the machine is.
			synctest.Test(t, func(t *testing.T) {
				// The callback is queued already.
				v.entry.SetText("node 1")
				time.Sleep(v.debounce)
				synctest.Wait()
				if got := queued(); got != 1 {
					t.Fatalf("%d callbacks queued after the debounce, want 1", got)
				}
				tt.cancel(v)
				time.Sleep(v.debounce)
				synctest.Wait()
				ui.run()
				if v.appliedFilter != tt.want {
					t.Errorf("queued callback: filter %q, want %q", v.appliedFilter, tt.want)
				}

				// The timer is still running, so nothing gets queued at all.
				// Enter left the old text, and only another one starts a debounce.
				v.entry.SetText("node 3")
				tt.cancel(v)
				time.Sleep(v.debounce)
				synctest.Wait()
				if got := queued(); got != 0 {
					t.Errorf("%d callbacks queued after the cancel", got)
				}
			})
		})
	}
}

func TestNodesListMenuKeyWhenScrolled(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	l.window.Canvas().Focus(l.view.list)
	l.key(fyne.KeyEnd)
	l.key(fyne.KeyUp)
	l.key(fyne.KeyUp)
	if l.view.list.GetScrollOffset() == 0 {
		t.Fatal("the list isn't scrolled")
	}
	l.key(desktop.KeyMenu)
	row := l.row(t, "!27")
	rowAt := fyne.CurrentApp().Driver().AbsolutePositionForObject(row)
	if got, want := l.menuAt.Y, rowAt.Y+row.Size().Height; got != want {
		t.Errorf("menu at height %v, the row ends at %v", got, want)
	}
}

type nodesTestDesktopDriver struct {
	fyne.Driver
}

// Only CurrentKeyModifiers is called; the others complete desktop.Driver.
func (nodesTestDesktopDriver) CreateSplashWindow() fyne.Window { return nil }

func (nodesTestDesktopDriver) HasSecondaryDisplay() bool { return false }

var _ desktop.Driver = nodesTestDesktopDriver{}

func (nodesTestDesktopDriver) CurrentKeyModifiers() fyne.KeyModifier { return fyne.KeyModifierShift }

type nodesTestDesktopApp struct {
	fyne.App
}

func (a nodesTestDesktopApp) Driver() fyne.Driver {
	return nodesTestDesktopDriver{Driver: a.App.Driver()}
}

func TestNodesListShiftF10ReadsTheDriver(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	previous := fyne.CurrentApp()
	fyne.SetCurrentApp(nodesTestDesktopApp{App: previous})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })

	l.key(fyne.KeyF10)
	if len(l.menus) != 1 {
		t.Errorf("menus %v", l.menus)
	}
}

func TestNodesListTabFocusTakesTheNode(t *testing.T) {
	l := nodesListTestNewView(t, 3, nodesListTestSize)
	canvas := l.window.Canvas()
	for range 5 {
		canvas.FocusNext()
		if canvas.Focused() == l.view.list {
			break
		}
	}
	if canvas.Focused() != l.view.list || l.view.list.highlightedID != "!00" {
		t.Fatalf("focused %T, highlight on %q", canvas.Focused(), l.view.list.highlightedID)
	}
}

func TestNodesViewFavoritesToggle(t *testing.T) {
	l := nodesListTestNewView(t, 30, nodesListTestSize)
	v := l.view
	yes := true
	for i := range 30 {
		l.store.Upsert(domain.Node{NodeID: nodesListTestID(i), IsFavorite: &yes, LastHeardAt: time.Now()})
	}
	v.reload()

	check := func(when string, glyph resources.Glyph, color fyne.ThemeColorName) {
		t.Helper()
		icon, ok := v.favorites.Icon.(*nodeGlyphResource)
		if !ok || icon.glyph != glyph || icon.colorName != color {
			t.Fatalf("%s: icon %+v", when, v.favorites.Icon)
		}
		drawn := false
		for _, object := range fynetest.WidgetRenderer(v.favorites).Objects() {
			if image, ok := object.(*canvas.Image); ok && image.Resource != nil {
				drawn = image.Resource.Name() == icon.nameFor(icon.themeColor())
			}
		}
		if !drawn {
			t.Errorf("%s: the icon isn't drawn in the theme's color", when)
		}
	}
	setVariant := func(variant fyne.ThemeVariant) {
		fyne.CurrentApp().Settings().SetTheme(
			tracerouteTestTheme{Theme: theme.DefaultTheme(), variant: variant, textScale: 1})
	}

	setVariant(theme.VariantDark)
	check("off", resources.GlyphStarOutline, widgets.WindowColorText)
	for _, when := range []string{"on", "off again"} {
		v.list.ScrollToBottom()
		fynetest.Tap(v.favorites)
		if got := v.list.GetScrollOffset(); got != 0 {
			t.Errorf("%s: scrolled to %v", when, got)
		}
		if v.favoritesOnly {
			check(when, resources.GlyphStar, widgets.WindowColorContent)
		} else {
			check(when, resources.GlyphStarOutline, widgets.WindowColorText)
		}
	}
	setVariant(theme.VariantLight)
	check("light", resources.GlyphStarOutline, widgets.WindowColorText)
}

func TestNodesViewToolbarFollowsTheCount(t *testing.T) {
	l := nodesListTestNewView(t, 30, fyne.NewSize(480, 600))
	v := l.view
	before := v.entry.Position().X

	v.apply("node 1")
	if v.count.Text != "10 / 30" {
		t.Fatalf("count %q", v.count.Text)
	}
	if got, want := v.count.Size().Width, v.count.MinSize().Width; got != want {
		t.Errorf("the count is %v wide, needs %v", got, want)
	}
	if end := v.count.Position().X + v.count.Size().Width; v.entry.Position().X < end || v.entry.Position().X <= before {
		t.Errorf("the entry at %v didn't make room for the count ending at %v", v.entry.Position().X, end)
	}
}

// rows are the visible row widgets, from the top.
func (l *nodesListTest) rows() []*nodeRowItem {
	var rows []*nodeRowItem
	walkRenderedObjects(l.view.list, func(o fyne.CanvasObject) {
		if row, ok := o.(*nodeRowItem); ok {
			rows = append(rows, row)
		}
	})

	return rows
}

// rowAt is the row under a point of the canvas, which a tap there would reach.
func (l *nodesListTest) rowAt(t *testing.T, at fyne.Position) *nodeRowItem {
	t.Helper()
	for _, row := range l.rows() {
		top := fyne.CurrentApp().Driver().AbsolutePositionForObject(row)
		if at.Y >= top.Y && at.Y < top.Y+row.Size().Height {
			return row
		}
	}
	t.Fatalf("no row at %v", at)

	return nil
}

// Fyne delivers a click only if the press and the release hit the same widget,
// so an update must not replace the rows.
func TestNodesListReloadKeepsTheRows(t *testing.T) {
	states := map[string]func(l *nodesListTest){
		"never focused": func(l *nodesListTest) { l.view.list.ScrollToBottom() },
		"focused, highlight out of view": func(l *nodesListTest) {
			l.window.Canvas().Focus(l.view.list)
			l.view.list.ScrollToBottom()
		},
		"after a click": func(l *nodesListTest) {
			fynetest.Tap(l.row(t, "!01"))
			l.view.list.ScrollToBottom()
		},
	}
	for name, prepare := range states {
		t.Run(name, func(t *testing.T) {
			l := nodesListTestNewView(t, 40, nodesListTestSize)
			prepare(l)
			before := l.rows()
			offset := l.view.list.GetScrollOffset()
			at := fyne.CurrentApp().Driver().AbsolutePositionForObject(before[3]).AddXY(100, 10)

			// The press is on a row, then an update arrives, then the release.
			pressed := l.rowAt(t, at)
			l.hear(0, time.Minute)
			l.view.reload()

			if !slices.Equal(l.rows(), before) || l.view.list.GetScrollOffset() != offset {
				t.Fatalf("the reload replaced the rows or scrolled from %v to %v",
					offset, l.view.list.GetScrollOffset())
			}
			released := l.rowAt(t, at)
			if released != pressed {
				t.Fatal("the release hits another widget")
			}
			opened := len(l.opened)
			fynetest.Tap(released)
			if len(l.opened) != opened+1 || l.last(l.opened) != released.nodeID {
				t.Errorf("opened %v, want %s", l.opened, released.nodeID)
			}
		})
	}
}

// Keys, pointer, filters and updates in any order keep the list's index, the
// marked row and what Enter opens together.
func TestNodesListRandomRun(t *testing.T) {
	l := nodesListTestNewView(t, 8, fyne.NewSize(700, 300))
	v := l.view
	cv := l.window.Canvas()
	yes, no := true, false
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Seeded, so that a failure repeats.
	keys := []fyne.KeyName{
		fyne.KeyUp, fyne.KeyDown, fyne.KeyPageUp, fyne.KeyPageDown, fyne.KeyHome, fyne.KeyEnd, fyne.KeyReturn,
	}
	filters := []string{"", "node 0", "node 05", "zzz"}
	for step := range 4000 {
		var action string
		switch random.IntN(8) {
		case 0, 1, 2:
			key := keys[random.IntN(len(keys))]
			action = string(key)
			l.key(key)
		case 3:
			text := filters[random.IntN(len(filters))]
			action = "filter " + text
			v.apply(text)
		case 4:
			action = "favorites"
			v.toggleFavorites()
		case 5:
			i := random.IntN(12)
			action = "heard " + nodesListTestID(i)
			favorite := &no
			if random.IntN(2) == 0 {
				favorite = &yes
			}
			l.store.Upsert(domain.Node{
				NodeID: nodesListTestID(i), LongName: fmt.Sprintf("node %02d", i),
				IsFavorite: favorite, LastHeardAt: time.Now(),
			})
			v.reload()
		case 6:
			l.localID = nodesListTestID(random.IntN(12))
			action = "local " + l.localID
			v.reload()
		case 7:
			if cv.Focused() == v.list {
				action = "unfocus"
				cv.Unfocus()
			} else {
				action = "focus"
				cv.Focus(v.list)
			}
		}

		list := v.list
		if len(list.nodeIDs) == 0 {
			continue
		}
		focused := cv.Focused() == list
		if list.index < 0 || list.index >= len(list.nodeIDs) {
			t.Fatalf("step %d, %s: index %d of %d rows", step, action, list.index, len(list.nodeIDs))
		}
		id := list.nodeIDs[list.index]
		if (list.highlightedID != "" || focused) && list.highlightedID != id {
			t.Fatalf("step %d, %s: highlight on %q, row %q", step, action, list.highlightedID, id)
		}
		// The list may have been scrolled away from the highlight.
		if marked := l.marked(); len(marked) > 1 || (len(marked) == 1 && (!focused || marked[0] != id)) {
			t.Fatalf("step %d, %s: marked %v, highlight on %q, focused %t", step, action, marked, id, focused)
		}
		// Enter brings the row into view, so it has to be the marked one.
		if focused && random.IntN(4) == 0 {
			l.key(fyne.KeyReturn)
			if marked := l.marked(); !slices.Equal(marked, []string{id}) || l.last(l.opened) != id {
				t.Fatalf("step %d, %s: Enter opened %q, marked %v, want %q",
					step, action, l.last(l.opened), marked, id)
			}
		}
	}
}
