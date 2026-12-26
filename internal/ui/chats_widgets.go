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
