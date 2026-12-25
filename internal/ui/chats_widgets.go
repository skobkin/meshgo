package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// Fyne delivers a key without modifiers only to the focused widget, so every
// focusable widget of the Chats tab has to pass Esc on itself.

type escEntry struct {
	widget.Entry

	onEscape func()
}

func newEscEntry() *escEntry {
	entry := &escEntry{}
	entry.Wrapping = fyne.TextWrap(fyne.TextTruncateClip)
	entry.ExtendBaseWidget(entry)

	return entry
}

func (e *escEntry) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape && e.onEscape != nil {
		e.onEscape()

		return
	}
	e.Entry.TypedKey(event)
}

type escList struct {
	widget.List

	onEscape func()
	// keepEnd keeps a list which shows its last item showing it when it gets
	// lower. widget.List keeps the offset, which would hide the end.
	keepEnd bool
	// rowHeights has the heights set with SetItemHeight, only for keepEnd.
	rowHeights map[widget.ListItemID]float32
}

func newEscList(
	length func() int,
	createItem func() fyne.CanvasObject,
	updateItem func(widget.ListItemID, fyne.CanvasObject),
) *escList {
	list := &escList{List: widget.List{Length: length, CreateItem: createItem, UpdateItem: updateItem}}
	list.ExtendBaseWidget(list)

	return list
}

func (l *escList) Resize(size fyne.Size) {
	atEnd := l.keepEnd && size.Height < l.Size().Height && l.atEnd()
	l.List.Resize(size)
	if atEnd {
		// Rows which wrap anew after the width has changed are only measured by
		// a refresh. Later measuring would move the end out of view again.
		l.Refresh()
		l.ScrollToBottom()
	}
}

// SetItemHeight also remembers the height for atEnd.
func (l *escList) SetItemHeight(id widget.ListItemID, height float32) {
	if l.keepEnd {
		if l.rowHeights == nil {
			l.rowHeights = make(map[widget.ListItemID]float32)
		}
		l.rowHeights[id] = height
	}
	l.List.SetItemHeight(id, height)
}

// atEnd tells whether the list is scrolled to its end. It does not scroll to
// find out: that would hand the row widgets to other items.
func (l *escList) atEnd() bool {
	// Less than a pixel is a rounding difference.
	return l.GetScrollOffset()+l.Size().Height >= l.contentHeight()-1
}

// contentHeight mirrors how widget.List computes the height of its content,
// which it keeps private: rows without a set height are as high as a new one,
// padding separates the rows, and heights of rows which are gone are kept.
func (l *escList) contentHeight() float32 {
	rows := l.Length()
	if rows == 0 {
		return 0
	}
	padding := l.Theme().Size(theme.SizeNamePadding)
	rowHeight := l.CreateItem().MinSize().Height
	height := float32(rows)*(rowHeight+padding) - padding
	for id, set := range l.rowHeights {
		if id < rows {
			height += set - rowHeight
		}
	}

	return height
}

func (l *escList) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape && l.onEscape != nil {
		l.onEscape()

		return
	}
	l.List.TypedKey(event)
}

// addCanvasEscapeHandler covers the case when nothing is focused. A canvas has a
// single key handler, so the previous one stays in the chain.
func addCanvasEscapeHandler(fyneCanvas fyne.Canvas, onEscape func()) {
	previous := fyneCanvas.OnTypedKey()
	fyneCanvas.SetOnTypedKey(func(event *fyne.KeyEvent) {
		if previous != nil {
			previous(event)
		}
		if event.Name == fyne.KeyEscape {
			onEscape()
		}
	})
}
