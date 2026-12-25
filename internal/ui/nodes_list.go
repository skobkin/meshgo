package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// nodesList is the nodes' list with keyboard activation. Fyne's highlight is
// private, mixed up with hovering, and moving it rebuilds the visible rows, so
// the list keeps its own and never gives Fyne's a say. The rows draw it.
type nodesList struct {
	widget.List

	// nodeIDs are the listed nodes, in order.
	nodeIDs []string
	index   int
	// highlightedID is empty until the user has gone to the list.
	highlightedID string
	focused       bool

	onOpen func(nodeID string)
	onMenu func(nodeID string, position fyne.Position)
	// modifiers reports the held keys, which key events don't carry.
	modifiers func() fyne.KeyModifier
}

func newNodesList(bind func(index int, row *nodeRowItem)) *nodesList {
	l := &nodesList{modifiers: nodesKeyModifiers}
	l.Length = func() int { return len(l.nodeIDs) }
	l.CreateItem = func() fyne.CanvasObject { return newNodeRowItem() }
	l.UpdateItem = func(id widget.ListItemID, object fyne.CanvasObject) {
		row, ok := object.(*nodeRowItem)
		if !ok || id < 0 || id >= len(l.nodeIDs) {
			return
		}
		row.onOpen, row.onMenu = l.pointerOpen, l.pointerMenu
		row.keyboard = l.focused && id == l.index
		bind(id, row)
	}
	l.ExtendBaseWidget(l)

	return l
}

func nodesKeyModifiers() fyne.KeyModifier {
	if drv, ok := fyne.CurrentApp().Driver().(desktop.Driver); ok {
		return drv.CurrentKeyModifiers()
	}

	return 0
}

// setNodes replaces the listed nodes. The highlight stays on its node, or at its
// place if the node is gone, and the list doesn't scroll to it.
func (l *nodesList) setNodes(nodeIDs []string) {
	l.nodeIDs = nodeIDs
	if len(nodeIDs) > 0 {
		index := l.index
		if found := l.indexOf(l.highlightedID); found >= 0 {
			index = found
		}
		l.place(index)
	}
	l.Refresh()
}

// resetHighlight puts the highlight back on the first node.
func (l *nodesList) resetHighlight() {
	l.highlightedID = ""
	l.index = 0
	if len(l.nodeIDs) > 0 {
		l.place(0)
	}
	l.Refresh()
}

// place moves the index. The highlight belongs to the node there only if it
// already had one or the list has the focus.
func (l *nodesList) place(index int) {
	l.index = max(0, min(index, len(l.nodeIDs)-1))
	if l.highlightedID != "" || l.focused {
		l.highlightedID = l.nodeIDs[l.index]
	}
}

func (l *nodesList) indexOf(nodeID string) int {
	for i, id := range l.nodeIDs {
		if id == nodeID {
			return i
		}
	}

	return -1
}

// highlight never calls Fyne's Highlight: it scrolls to the row, and scrolling
// back would replace the rows under the pointer, which loses a click.
func (l *nodesList) highlight(index int, scroll bool) {
	if len(l.nodeIDs) == 0 {
		return
	}
	l.index = max(0, min(index, len(l.nodeIDs)-1))
	l.highlightedID = l.nodeIDs[l.index]
	if scroll {
		l.ScrollTo(l.index)
	} else {
		l.Refresh()
	}
}

// pointerOpen and pointerMenu take the focus and the highlight to the row first.
func (l *nodesList) pointerOpen(nodeID string) {
	l.moveTo(nodeID)
	if l.onOpen != nil {
		l.onOpen(nodeID)
	}
}

func (l *nodesList) pointerMenu(nodeID string, position fyne.Position) {
	l.moveTo(nodeID)
	if l.onMenu != nil {
		l.onMenu(nodeID, position)
	}
}

func (l *nodesList) moveTo(nodeID string) {
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(l); canvas != nil {
		canvas.Focus(l)
	}
	if index := l.indexOf(nodeID); index >= 0 {
		l.highlight(index, false)
	}
}

func (l *nodesList) FocusGained() {
	l.focused = true
	if l.highlightedID == "" && l.index < len(l.nodeIDs) {
		l.highlightedID = l.nodeIDs[l.index]
	}
	l.Refresh()
}

func (l *nodesList) FocusLost() {
	l.focused = false
	l.Refresh()
}

// TypedKey never reaches Fyne's list: its Space would leave a selection behind.
func (l *nodesList) TypedKey(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyUp:
		l.highlight(l.index-1, true)
	case fyne.KeyDown:
		l.highlight(l.index+1, true)
	case fyne.KeyPageUp:
		l.highlight(l.index-l.pageSize(), true)
	case fyne.KeyPageDown:
		l.highlight(l.index+l.pageSize(), true)
	case fyne.KeyHome:
		l.highlight(0, true)
	case fyne.KeyEnd:
		l.highlight(len(l.nodeIDs)-1, true)
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace:
		if len(l.nodeIDs) > 0 && l.onOpen != nil {
			l.highlight(l.index, true)
			l.onOpen(l.highlightedID)
		}
	case desktop.KeyMenu:
		l.keyboardMenu()
	case fyne.KeyF10:
		if l.modifiers != nil && l.modifiers()&fyne.KeyModifierShift != 0 {
			l.keyboardMenu()
		}
	}
}

// stride is the distance between the tops of two rows.
func (l *nodesList) stride() float32 {
	th := l.Theme()

	return nodesRowHeight(th) + th.Size(theme.SizeNamePadding)
}

func (l *nodesList) pageSize() int {
	return max(int(l.Size().Height/l.stride()), 1)
}

// keyboardMenu opens the menu under the highlighted row.
func (l *nodesList) keyboardMenu() {
	if len(l.nodeIDs) == 0 || l.onMenu == nil {
		return
	}
	l.highlight(l.index, true)
	th := l.Theme()
	columns := nodeColumns(l.Size().Width, nodeTextScale(th), th.Size(theme.SizeNameScrollBar))
	bottom := float32(l.index)*l.stride() + nodesRowHeight(th) - l.GetScrollOffset()
	position := fyne.CurrentApp().Driver().AbsolutePositionForObject(l)
	l.onMenu(l.highlightedID, position.AddXY(columns.Identity.X, bottom))
}
