package ui

import (
	"image/color"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatListMinWidth            = 180
	chatListHeadingSize float32 = 5 // added to the text size
	chatListHeadingX    float32 = 17
)

// chatListPanel is the list of chats under its heading.
type chatListPanel struct {
	widget.BaseWidget

	heading *themedText
	rows    *chatListRows
	// surface gives the rows a theme without padding, so that they touch.
	surface *container.ThemeOverride
}

var (
	_ desktop.Keyable = (*chatListRows)(nil)
)

// newChatListPanel makes the list. tooltips may be nil.
func newChatListPanel(events chatListEvents, tooltips *widgets.HoverTooltipManager) *chatListPanel {
	p := &chatListPanel{
		heading: newThemedText("Chats", widgets.WindowColorText),
		rows:    newChatListRows(events, tooltips),
	}
	p.heading.SizeOffset, p.heading.Style = chatListHeadingSize, fyne.TextStyle{Bold: true}
	p.surface = container.NewThemeOverride(p.rows, nodesTheme{list: true})
	p.ExtendBaseWidget(p)

	return p
}

// SetItems replaces the rows and marks the open chat; an empty key marks none.
// moves are the key moves since the revision of the items shown before, as
// shownChats has them, and may be nil. They must be complete: a channel without
// messages which was removed and came back in another slot is not in
// shownChats.Moves, so the tab adds it as followOpenChat finds it. A newly
// opened chat is scrolled into view. It calls no event.
func (p *chatListPanel) SetItems(items []chatListItem, openKey string, moves map[string]string) {
	// Fyne drops the theme override of what was not painted for a minute.
	p.surface.Refresh()
	p.rows.setItems(items, openKey, moves)
}

// Leave drops what a hidden list must not keep: the focus, the pointer's mark
// and the tooltip. Hide does it; call it when only a parent gets hidden.
func (p *chatListPanel) Leave() {
	if c := fyne.CurrentApp().Driver().CanvasForObject(p.rows); c != nil && c.Focused() == fyne.Focusable(p.rows) {
		c.Unfocus()
	}
	if row := p.rows.pointed; row != nil {
		row.MouseOut()
	}
}

func (p *chatListPanel) Hide() {
	p.Leave()
	p.BaseWidget.Hide()
}

func (p *chatListPanel) CreateRenderer() fyne.WidgetRenderer {
	r := &chatListPanelRenderer{
		panel:      p,
		background: canvas.NewRectangle(color.Transparent),
		divider:    canvas.NewRectangle(color.Transparent),
	}
	r.paint()

	return r
}

type chatListPanelRenderer struct {
	panel               *chatListPanel
	background, divider *canvas.Rectangle
}

func (r *chatListPanelRenderer) Destroy() {}

func (r *chatListPanelRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.background, r.panel.heading, r.divider, r.panel.surface}
}

func (r *chatListPanelRenderer) MinSize() fyne.Size {
	th := r.panel.Theme()

	return fyne.NewSize(chatListMinWidth, chatHeaderHeight(th)+chatListRowHeight(th))
}

func (r *chatListPanelRenderer) Layout(size fyne.Size) {
	height := chatHeaderHeight(r.panel.Theme())
	r.background.Resize(size)
	r.panel.heading.Resize(fyne.NewSize(max(size.Width-chatListHeadingX, 0), height-1))
	r.panel.heading.Move(fyne.NewPos(chatListHeadingX, 0))
	r.divider.Resize(fyne.NewSize(size.Width, 1))
	r.divider.Move(fyne.NewPos(0, height-1))
	r.panel.surface.Resize(fyne.NewSize(size.Width, max(size.Height-height, 0)))
	r.panel.surface.Move(fyne.NewPos(0, height))
}

func (r *chatListPanelRenderer) paint() {
	th := r.panel.Theme()
	r.background.FillColor = nodeThemeColor(th, widgets.WindowColorContent)
	r.divider.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
}

func (r *chatListPanelRenderer) Refresh() {
	r.paint()
	r.Layout(r.panel.Size())
	r.background.Refresh()
	r.divider.Refresh()
	r.panel.heading.Refresh()
	r.panel.surface.Refresh()
}

// chatListRows is the list itself. Like the nodes list it keeps its own
// keyboard highlight, apart from the open chat, and never gives Fyne's a say.
type chatListRows struct {
	widget.List

	events   chatListEvents
	tooltips *widgets.HoverTooltipManager

	items   []chatListItem
	openKey string
	index   int
	// highlightedKey is empty until the user has gone to the list.
	highlightedKey string
	focused        bool
	// leftOutOfView is whether the highlight was not to be seen when the focus
	// went away.
	leftOutOfView bool
	// revealKey is a newly opened chat which is still to be scrolled into view.
	revealKey string
	// armed is the key pressed on the list and not yet acted on. Repeats of a
	// held key come without a KeyDown, so they don't open or escape.
	armed fyne.KeyName
	// clicking is set while a click brings the focus.
	clicking bool
	// pointed is the row under the pointer.
	pointed *chatListRow

	// modifiers reports the held keys, which key events don't carry.
	modifiers func() fyne.KeyModifier
	now       func() time.Time
}

func newChatListRows(events chatListEvents, tooltips *widgets.HoverTooltipManager) *chatListRows {
	l := &chatListRows{events: events, tooltips: tooltips, modifiers: nodesKeyModifiers, now: time.Now}
	l.Length = func() int { return len(l.items) }
	l.CreateItem = func() fyne.CanvasObject { return newChatListRowWidget(l) }
	l.UpdateItem = func(id widget.ListItemID, object fyne.CanvasObject) {
		row, ok := object.(*chatListRow)
		if !ok || id < 0 || id >= len(l.items) {
			return
		}
		item := l.items[id]
		row.bind(item, chatListRowState{
			Open:        item.Chat.Key == l.openKey,
			Highlighted: l.focused && id == l.index,
		}, l.now())
	}
	// The rows draw their own divider.
	l.HideSeparators = true
	l.ExtendBaseWidget(l)

	return l
}

// setItems keeps the highlight on its chat, or at its place if the chat is gone.
func (l *chatListRows) setItems(items []chatListItem, openKey string, moves map[string]string) {
	// A row which goes away takes no leave of its tooltip.
	if len(items) < len(l.items) {
		l.tooltips.Hide(nil)
	}
	// The same snapshot may be drawn again, and its moves are applied by then.
	if len(items) > 0 && len(l.items) > 0 && items[0].Revision != l.items[0].Revision {
		l.highlightedKey = followKey(moves, l.highlightedKey)
		l.openKey = followKey(moves, l.openKey)
		l.revealKey = followKey(moves, l.revealKey)
	}
	if openKey != l.openKey {
		l.revealKey = openKey
	}
	l.items, l.openKey = slices.Clone(items), openKey
	if len(items) == 0 {
		l.index, l.highlightedKey = 0, ""
	} else {
		index := l.index
		if found := l.indexOf(l.highlightedKey); found >= 0 {
			index = found
		}
		l.place(index)
	}
	l.Refresh()
	l.reveal()
}

// reveal scrolls to the newly opened chat once it is listed and the list has a
// size.
func (l *chatListRows) reveal() {
	index := l.indexOf(l.revealKey)
	if index < 0 || l.Size().Height <= 0 {
		return
	}
	l.revealKey = ""
	l.scrollToRow(index)
}

// scrollToRow scrolls no further than it takes to see the row.
func (l *chatListRows) scrollToRow(index int) {
	offset := l.GetScrollOffset()
	l.ScrollTo(index)
	// The row under the pointer may have scrolled away.
	if l.GetScrollOffset() != offset {
		l.tooltips.Hide(nil)
	}
}

func (l *chatListRows) Resize(size fyne.Size) {
	// The list needs its renderer to scroll.
	l.MinSize()
	l.List.Resize(size)
	l.reveal()
}

// place moves the index. The highlight belongs to the chat there only if it
// already had one or the list has the focus.
func (l *chatListRows) place(index int) {
	l.index = max(0, min(index, len(l.items)-1))
	if l.highlightedKey != "" || l.focused {
		l.highlightedKey = l.items[l.index].Chat.Key
	}
}

func (l *chatListRows) indexOf(chatKey string) int {
	return slices.IndexFunc(l.items, func(item chatListItem) bool { return item.Chat.Key == chatKey })
}

// highlight never calls Fyne's Highlight, which scrolls on every call.
func (l *chatListRows) highlight(index int, scroll bool) {
	if len(l.items) == 0 {
		return
	}
	l.index = max(0, min(index, len(l.items)-1))
	l.highlightedKey = l.items[l.index].Chat.Key
	if scroll {
		l.scrollToRow(l.index)
	} else {
		l.Refresh()
	}
}

// moveTo takes the focus and the highlight to a row which was clicked.
func (l *chatListRows) moveTo(chatKey string) {
	if c := fyne.CurrentApp().Driver().CanvasForObject(l); c != nil {
		l.clicking = true
		c.Focus(l)
		l.clicking = false
	}
	if index := l.indexOf(chatKey); index >= 0 {
		l.highlight(index, false)
	}
}

func (l *chatListRows) open(chatKey string) {
	l.tooltips.Hide(nil)
	if l.events.Open != nil {
		l.events.Open(chatKey)
	}
}

// menu opens the menu of an item as it is now.
func (l *chatListRows) menu(item chatListItem, position fyne.Position) {
	l.tooltips.Hide(nil)
	showPopupMenu(
		fyne.CurrentApp().Driver().CanvasForObject(l),
		chatMenuFor(item.Menu, item.Chat.Key, item.Revision, item.Chat.Key == l.openKey, l.events.Menu),
		chatAnchor{Position: position},
		nil,
	)
}

func (l *chatListRows) FocusGained() {
	l.focused = true
	if len(l.items) > 0 {
		if l.highlightedKey == "" {
			// Keys start from the open chat.
			if open := l.indexOf(l.openKey); open >= 0 {
				l.index = open
			}
			l.place(l.index)
		}
		// The keys can't see a highlight which is out of view. A click must not
		// move what is under the pointer: neither one on a row, nor one which
		// gives the focus back, to the window or from a header button, after
		// the user had scrolled away.
		if !l.clicking && !l.leftOutOfView {
			l.scrollToRow(l.index)
		}
	}
	l.Refresh()
}

func (l *chatListRows) FocusLost() {
	l.focused = false
	l.leftOutOfView = len(l.items) > 0 && !l.inView(l.index)
	l.armed = ""
	l.Refresh()
}

// inView reports whether the whole row can be seen.
func (l *chatListRows) inView(index int) bool {
	top := float32(index)*l.stride() - l.GetScrollOffset()

	return top >= 0 && top+chatListRowHeight(l.Theme()) <= l.Size().Height
}

func (l *chatListRows) KeyDown(event *fyne.KeyEvent) {
	l.armed = event.Name
}

func (l *chatListRows) KeyUp(*fyne.KeyEvent) { l.armed = "" }

// TypedRune opens for Space: the driver sends its character after the key, to
// what has the focus then, which would be what the chat has opened.
func (l *chatListRows) TypedRune(char rune) {
	if char == ' ' && l.armed == fyne.KeySpace {
		l.openHighlighted()
	}
}

func (l *chatListRows) openHighlighted() {
	l.armed = ""
	if len(l.items) > 0 {
		l.highlight(l.index, true)
		l.open(l.highlightedKey)
	}
}

// TypedKey never reaches Fyne's list: its Space would leave a selection behind.
func (l *chatListRows) TypedKey(event *fyne.KeyEvent) {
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
		l.highlight(len(l.items)-1, true)
	case fyne.KeyReturn, fyne.KeyEnter:
		if l.armed == event.Name {
			l.openHighlighted()
		}
	case fyne.KeyEscape:
		if l.armed == event.Name && l.events.Escape != nil {
			l.armed = ""
			l.events.Escape()
		}
	case desktop.KeyMenu:
		l.keyboardMenu()
	case fyne.KeyF10:
		if l.modifiers()&fyne.KeyModifierShift != 0 {
			l.keyboardMenu()
		}
	}
}

// stride is the distance between the tops of two rows.
func (l *chatListRows) stride() float32 {
	th := l.Theme()

	return chatListRowHeight(th) + th.Size(theme.SizeNamePadding)
}

func (l *chatListRows) pageSize() int {
	return max(int(l.Size().Height/l.stride()), 1)
}

// keyboardMenu opens the menu under the highlighted row.
func (l *chatListRows) keyboardMenu() {
	if len(l.items) == 0 {
		return
	}
	l.highlight(l.index, true)
	bottom := float32(l.index)*l.stride() + chatListRowHeight(l.Theme()) - l.GetScrollOffset()
	position := fyne.CurrentApp().Driver().AbsolutePositionForObject(l)
	l.menu(l.items[l.index], position.AddXY(chatListTitleX, bottom))
}
