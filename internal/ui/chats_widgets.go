package ui

import (
	"fyne.io/fyne/v2"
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
