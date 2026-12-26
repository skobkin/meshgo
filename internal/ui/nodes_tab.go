package ui

import (
	"fmt"
	"image/color"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

// NodesTabActions contains optional callbacks for node row interactions.
type NodesTabActions struct {
	OnOpen func(nodeID string)
	OnMenu func(nodeID string, position fyne.Position)
}

const nodeFilterDebounce = 500 * time.Millisecond

const (
	nodesToolbarHeight      = 64
	nodesToolbarControl     = 37
	nodesToolbarEntryWidth  = 317
	nodesToolbarEntryMin    = 120
	nodesToolbarButtonWidth = 113
	nodesToolbarEnd         = 20
	nodesToolbarGap         = 9
	// Between the title and the count, past the title label's own padding.
	nodesToolbarCountGap = 4
	// The end and the gap while the button has its icon only.
	nodesToolbarCompactEnd  = 12
	nodesToolbarCompactGap  = 6
	nodesColumnHeaderHeight = 34
)

// nodesView is the Nodes tab. All of it runs on the UI thread.
type nodesView struct {
	store       *domain.NodeStore
	localNodeID func() string

	content fyne.CanvasObject
	surface *container.ThemeOverride

	toolbar   *nodesToolbar
	count     *themedText
	entry     *escEntry
	clear     *widget.Button
	favorites *widget.Button
	list      *nodesList

	body, noNodes, noMatches fyne.CanvasObject

	allNodes, nodes []domain.Node
	// appliedFilter is the text the list is filtered by, which lags behind the
	// entry while the debounce is pending.
	appliedFilter string
	favoritesOnly bool
	debounce      time.Duration
	debounceSeq   atomic.Uint64
}

func newNodesTab(store *domain.NodeStore, messageBus bus.MessageBus) fyne.CanvasObject {
	return newNodesTabWithActions(store, messageBus, nil, NodesTabActions{})
}

func newNodesTabWithActions(
	store *domain.NodeStore,
	messageBus bus.MessageBus,
	localNodeID func() string,
	actions NodesTabActions,
) fyne.CanvasObject {
	return newNodesView(store, messageBus, localNodeID, actions).content
}

func newNodesView(
	store *domain.NodeStore,
	messageBus bus.MessageBus,
	localNodeID func() string,
	actions NodesTabActions,
) *nodesView {
	v := &nodesView{store: store, localNodeID: localNodeID, debounce: nodeFilterDebounce}

	title := widget.NewLabel("Nodes")
	title.SizeName = theme.SizeNameSubHeadingText
	title.TextStyle = fyne.TextStyle{Bold: true}
	v.count = newThemedText("", nodeColorMuted)

	v.entry = newEscEntry()
	v.entry.SetPlaceHolder("Filter by name or ID")
	v.entry.Icon = theme.SearchIcon()
	v.clear = widget.NewButtonWithIcon("", theme.ContentClearIcon(), v.tapClear)
	v.clear.Importance = widget.LowImportance
	v.clear.Hide()
	v.entry.ActionItem = v.clear
	v.entry.onEscape = v.clearText
	v.entry.OnChanged = v.textChanged
	v.entry.OnSubmitted = v.apply

	v.favorites = widget.NewButton("", v.toggleFavorites)
	v.paintFavorites()
	v.toolbar = newNodesToolbar(title, v.count, v.entry, v.favorites)
	toolbar := v.toolbar

	if store == nil {
		v.entry.Disable()
		v.favorites.Disable()
		v.paintFavorites()
		v.surface = newNodesSurface(toolbar, nodesStateMessage("Nodes are unavailable"))
		v.content = v.surface

		return v
	}

	v.list = newNodesList(func(index int, row *nodeRowItem) {
		row.bind(nodesRowModelFor(v.nodes[index], localNodeIDValue(v.localNodeID), time.Now()))
	})
	v.list.onOpen, v.list.onMenu = actions.OnOpen, actions.OnMenu

	// The rows draw their own divider and touch each other.
	v.list.HideSeparators = true
	v.body = container.New(nodesStackLayout{}, newNodesColumnHeader(),
		container.NewThemeOverride(v.list, nodesTheme{list: true}))
	v.noNodes = nodesStateMessage("No nodes yet")
	v.noMatches = nodesStateMessage("No matching nodes", widget.NewButton("Clear filters", v.clearFilters))
	v.surface = newNodesSurface(toolbar, container.NewStack(v.body, v.noNodes, v.noMatches))
	v.content = v.surface

	// The tab lives as long as the app, so the listener is never stopped.
	listenNodeStoreChanges(messageBus, v.reload)
	v.reload()

	return v
}

func nodesStateMessage(text string, extra ...fyne.CanvasObject) fyne.CanvasObject {
	label := widget.NewLabel(text)
	label.Alignment = fyne.TextAlignCenter
	objects := []fyne.CanvasObject{label}
	for _, object := range extra {
		objects = append(objects, container.NewCenter(object))
	}

	return container.NewCenter(container.NewVBox(objects...))
}

func (v *nodesView) reload() {
	v.allNodes = v.store.SnapshotSorted()
	v.show()
}

// apply filters by the text now and drops a pending debounce.
func (v *nodesView) apply(text string) {
	v.debounceSeq.Add(1)
	changed := !strings.EqualFold(strings.TrimSpace(text), strings.TrimSpace(v.appliedFilter))
	v.appliedFilter = text
	if v.list == nil {
		return
	}
	highlighted := v.list.highlightedID
	v.show()
	if changed {
		v.scrollToTop(highlighted)
	}
}

func (v *nodesView) textChanged(text string) {
	// The clear button comes with the text, and the placeholder comes back
	// without it.
	if shown := text != ""; shown != v.clear.Visible() {
		setObjectShown(v.clear, shown)
		v.surface.Refresh()
	}
	seq := v.debounceSeq.Add(1)
	delay := v.debounce
	go func() {
		time.Sleep(delay)
		if v.debounceSeq.Load() != seq {
			return
		}
		fyne.Do(func() {
			// Enter or clear may have come in while this was queued.
			if v.debounceSeq.Load() == seq {
				v.apply(text)
			}
		})
	}()
}

// tapClear also gives the focus, which the tap took, back to the entry.
func (v *nodesView) tapClear() {
	v.clearText()
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(v.entry); canvas != nil {
		canvas.Focus(v.entry)
	}
}

func (v *nodesView) clearText() {
	v.entry.SetText("")
	v.apply("")
}

func (v *nodesView) toggleFavorites() {
	highlighted := v.list.highlightedID
	v.setFavoritesOnly(!v.favoritesOnly)
	v.show()
	v.scrollToTop(highlighted)
}

func (v *nodesView) setFavoritesOnly(on bool) {
	v.favoritesOnly = on
	v.favorites.Importance = widget.MediumImportance
	if on {
		v.favorites.Importance = widget.HighImportance
	}
	v.paintFavorites()
	v.favorites.Refresh()
	v.toolbar.Refresh()
}

// paintFavorites draws the star filled while the filter is on. Its color names
// are the window's, as a glyph doesn't see the tab's theme.
func (v *nodesView) paintFavorites() {
	glyph := resources.GlyphStarOutline
	if v.favoritesOnly {
		glyph = resources.GlyphStar
	}
	colorName := widgets.WindowColorText
	switch {
	case v.favorites.Disabled():
		colorName = widgets.WindowColorDisabled
	case v.favoritesOnly:
		colorName = widgets.WindowColorContent
	}
	v.favorites.SetIcon(newNodeGlyph(glyph, colorName))
}

func (v *nodesView) clearFilters() {
	highlighted := v.list.highlightedID
	v.setFavoritesOnly(false)
	v.entry.SetText("")
	v.apply("")
	// The text may have been empty already, which apply takes as no change.
	v.scrollToTop(highlighted)
}

// scrollToTop follows a filter change. The highlight stays on the node it was
// on, or goes to the first one if that node is filtered out.
func (v *nodesView) scrollToTop(highlighted string) {
	if highlighted != "" && v.list.indexOf(highlighted) < 0 {
		v.list.resetHighlight()
	}
	v.list.ScrollToTop()
}

// show puts the current nodes and filters on screen.
func (v *nodesView) show() {
	if v.list == nil {
		return
	}
	v.nodes = displayNodes(v.allNodes, v.appliedFilter, v.favoritesOnly, localNodeIDValue(v.localNodeID))
	filtering := v.favoritesOnly || strings.TrimSpace(v.appliedFilter) != ""
	if text := nodeCountText(len(v.allNodes), len(v.nodes), filtering); text != v.count.Text {
		v.count.SetText(text)
		// The filter entry gives way to a longer count.
		v.toolbar.Refresh()
	}

	shown := v.body
	switch {
	case len(v.allNodes) == 0:
		shown = v.noNodes
	case len(v.nodes) == 0:
		shown = v.noMatches
	}
	cameBack := !shown.Visible()
	for _, part := range []fyne.CanvasObject{v.body, v.noNodes, v.noMatches} {
		setObjectShown(part, part == shown)
	}

	ids := make([]string, len(v.nodes))
	for i, node := range v.nodes {
		ids[i] = strings.TrimSpace(node.NodeID)
	}
	v.list.setNodes(ids)
	// After the nodes are set, which the list is laid out anew with.
	if cameBack {
		v.surface.Refresh()
	}
}

// nodesToolbar holds the title, the count and the filters.
type nodesToolbar struct {
	widget.BaseWidget

	title     *widget.Label
	count     *themedText
	entry     fyne.CanvasObject
	favorites *widget.Button
	// border is drawn over the button, which can't draw one itself.
	border *canvas.Rectangle
}

func newNodesToolbar(title *widget.Label, count *themedText, entry fyne.CanvasObject, favorites *widget.Button) *nodesToolbar {
	t := &nodesToolbar{title: title, count: count, entry: entry, favorites: favorites}
	t.border = canvas.NewRectangle(color.Transparent)
	t.ExtendBaseWidget(t)

	return t
}

// Resize picks the button's form here, because a layout must not change it.
func (t *nodesToolbar) Resize(size fyne.Size) {
	t.fitFavorites(size.Width)
	t.BaseWidget.Resize(size)
}

// fitFavorites leaves the button with its icon only when the list is narrow.
func (t *nodesToolbar) fitFavorites(width float32) {
	text := "Favorites"
	if width < nodesWideFrom*nodeTextScale(t.Theme()) {
		text = ""
	}
	if t.favorites.Text != text {
		t.favorites.SetText(text)
	}
}

func (t *nodesToolbar) CreateRenderer() fyne.WidgetRenderer {
	r := &nodesToolbarRenderer{
		toolbar: t,
		objects: []fyne.CanvasObject{t.title, t.count, t.entry, t.favorites, t.border},
	}
	r.paintBorder()

	return r
}

type nodesToolbarRenderer struct {
	toolbar *nodesToolbar
	objects []fyne.CanvasObject
}

func (r *nodesToolbarRenderer) Destroy() {}

func (r *nodesToolbarRenderer) Objects() []fyne.CanvasObject { return r.objects }

// controlHeight is the height of the filter and the button. It isn't scaled:
// with larger text the entry is taller anyway, and it keeps its text at the top
// of any extra height.
func (r *nodesToolbarRenderer) controlHeight() float32 {
	return max(r.toolbar.entry.MinSize().Height, nodesToolbarControl)
}

// titleStart is where the title label goes for its text to be above the columns.
func (r *nodesToolbarRenderer) titleStart(width float32) float32 {
	th := r.toolbar.Theme()

	return nodeColumns(width, nodeTextScale(th), 0).Identity.X - th.Size(theme.SizeNameInnerPadding)
}

// MinSize is of the narrowest layout, which leaves out the count if it has to.
func (r *nodesToolbarRenderer) MinSize() fyne.Size {
	t := r.toolbar
	s := nodeTextScale(t.Theme())
	gap := nodesToolbarCompactGap * s

	return fyne.NewSize(
		r.titleStart(0)+t.title.MinSize().Width+gap+nodesToolbarEntryMin+gap+
			r.controlHeight()+nodesToolbarCompactEnd*s,
		max(nodesToolbarHeight*s, t.entry.MinSize().Height+16),
	)
}

func (r *nodesToolbarRenderer) Layout(size fyne.Size) {
	t := r.toolbar
	s := nodeTextScale(t.Theme())
	// Whole units keep the 1-unit borders sharp.
	center := func(o fyne.CanvasObject, x, width, height float32) {
		o.Move(fyne.NewPos(x, float32(int((size.Height-height)/2))))
		o.Resize(fyne.NewSize(width, height))
	}

	title := t.title.MinSize()
	titleX := r.titleStart(size.Width)
	center(t.title, titleX, title.Width, title.Height)

	height := r.controlHeight()
	gap, end := nodesToolbarGap*s, nodesToolbarEnd*s
	buttonWidth := max(t.favorites.MinSize().Width, nodesToolbarButtonWidth*s)
	if t.favorites.Text == "" {
		gap, end = nodesToolbarCompactGap*s, nodesToolbarCompactEnd*s
		buttonWidth = height
	}
	buttonX := size.Width - end - buttonWidth
	center(t.favorites, buttonX, buttonWidth, height)
	center(t.border, buttonX, buttonWidth, height)

	count := t.count.MinSize()
	countX := titleX + title.Width + nodesToolbarCountGap*s
	center(t.count, countX, count.Width, count.Height)
	room := buttonX - gap - (countX + count.Width + gap)
	// The filter's width comes before the count.
	fits := room >= nodesToolbarEntryMin
	setObjectShown(t.count, fits)
	if !fits {
		room = buttonX - gap - (titleX + title.Width + gap)
	}
	width := max(min(room, nodesToolbarEntryWidth*s), 0)
	center(t.entry, buttonX-gap-width, width, height)
}

func (r *nodesToolbarRenderer) Refresh() {
	r.toolbar.fitFavorites(r.toolbar.Size().Width)
	r.Layout(r.toolbar.Size())
	r.paintBorder()
	for _, object := range r.objects {
		object.Refresh()
	}
}

// paintBorder leaves the button without one while it is filled with the accent.
func (r *nodesToolbarRenderer) paintBorder() {
	t := r.toolbar
	th := t.Theme()
	t.border.StrokeColor = nodeThemeColor(th, widgets.WindowColorDivider)
	t.border.StrokeWidth = 1
	t.border.CornerRadius = th.Size(theme.SizeNameButtonRadius)
	t.border.Hidden = t.favorites.Importance == widget.HighImportance
}

// nodesColumnHeader names the columns, laid out as the rows below it.
type nodesColumnHeader struct {
	widget.BaseWidget
}

func newNodesColumnHeader() *nodesColumnHeader {
	h := &nodesColumnHeader{}
	h.ExtendBaseWidget(h)

	return h
}

func (h *nodesColumnHeader) CreateRenderer() fyne.WidgetRenderer {
	label := func(text string) *themedText {
		t := newThemedText(text, nodeColorMuted)
		t.SizeOffset, t.Style, t.Truncate = -2, fyne.TextStyle{Bold: true}, true

		return t
	}
	r := &nodesColumnHeaderRenderer{
		header:     h,
		background: canvas.NewRectangle(nil),
		node:       label("Node"),
		board:      label("Hardware / Role"),
		signal:     label("Signal"),
		power:      label("Power"),
		age:        label("Last heard"),
	}
	r.age.Alignment = fyne.TextAlignTrailing
	r.objects = []fyne.CanvasObject{r.background, r.node, r.board, r.signal, r.power, r.age}
	r.Refresh()

	return r
}

type nodesColumnHeaderRenderer struct {
	header     *nodesColumnHeader
	background *canvas.Rectangle

	node, board, signal, power, age *themedText

	objects []fyne.CanvasObject
}

func (r *nodesColumnHeaderRenderer) Destroy() {}

func (r *nodesColumnHeaderRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *nodesColumnHeaderRenderer) MinSize() fyne.Size {
	s := nodeTextScale(r.header.Theme())

	return fyne.NewSize(nodesRowMinWidth, max(nodesColumnHeaderHeight*s, r.node.MinSize().Height+14*s))
}

func (r *nodesColumnHeaderRenderer) Layout(size fyne.Size) {
	th := r.header.Theme()
	columns := nodeColumns(size.Width, nodeTextScale(th), th.Size(theme.SizeNameScrollBar))
	r.background.Resize(size)

	place := func(t *themedText, span nodesColumnSpan) {
		height := t.MinSize().Height
		t.Move(fyne.NewPos(span.X, (size.Height-height)/2))
		t.Resize(fyne.NewSize(span.Width, height))
		t.Show()
	}
	place(r.node, columns.Identity)
	place(r.signal, columns.Signal)
	place(r.age, columns.Age)
	if columns.Mode == nodesColumnsNarrow {
		r.board.Hide()
		r.power.Hide()

		return
	}
	place(r.board, columns.Board)
	place(r.power, columns.Power)
}

func (r *nodesColumnHeaderRenderer) Refresh() {
	r.background.FillColor = nodeThemeColor(r.header.Theme(), widgets.WindowColorHeader)
	r.background.Refresh()
	for _, t := range []*themedText{r.node, r.board, r.signal, r.power, r.age} {
		t.Refresh()
	}
	r.Layout(r.header.Size())
}

// displayNodes is what the list shows, in order. Our own node goes first only
// without a filter, and is never a favorite.
func displayNodes(nodes []domain.Node, rawFilter string, favoritesOnly bool, localNodeID string) []domain.Node {
	filtered := filterNodes(nodes, rawFilter)
	if favoritesOnly {
		favorites := filtered[:0]
		for _, node := range filtered {
			if nodeIdentity(node, localNodeID).Favorite {
				favorites = append(favorites, node)
			}
		}

		return favorites
	}
	if strings.TrimSpace(rawFilter) != "" {
		return filtered
	}

	return localNodeFirst(filtered, localNodeID)
}

func localNodeFirst(nodes []domain.Node, localNodeID string) []domain.Node {
	localNodeID = strings.TrimSpace(localNodeID)
	if localNodeID == "" || len(nodes) < 2 {
		return nodes
	}

	localIndex := -1
	for i, node := range nodes {
		if strings.TrimSpace(node.NodeID) == localNodeID {
			localIndex = i

			break
		}
	}
	if localIndex <= 0 {
		return nodes
	}

	out := make([]domain.Node, 0, len(nodes))
	out = append(out, nodes[localIndex])
	out = append(out, nodes[:localIndex]...)
	out = append(out, nodes[localIndex+1:]...)

	return out
}

func nodeCountText(total, visible int, filtering bool) string {
	if !filtering {
		return fmt.Sprintf("%d", total)
	}

	return fmt.Sprintf("%d / %d", visible, total)
}

func filterNodes(nodes []domain.Node, rawFilter string) []domain.Node {
	needle := strings.ToLower(strings.TrimSpace(rawFilter))
	if needle == "" {
		out := make([]domain.Node, len(nodes))
		copy(out, nodes)

		return out
	}

	out := make([]domain.Node, 0, len(nodes))
	for _, node := range nodes {
		nodeID := strings.ToLower(strings.TrimSpace(node.NodeID))
		shortName := strings.ToLower(strings.TrimSpace(node.ShortName))
		longName := strings.ToLower(strings.TrimSpace(node.LongName))
		if strings.Contains(nodeID, needle) || strings.Contains(shortName, needle) || strings.Contains(longName, needle) {
			out = append(out, node)
		}
	}

	return out
}
