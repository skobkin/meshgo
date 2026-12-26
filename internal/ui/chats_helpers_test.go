package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

// chatsTabParts gives the tests the parts of a built tab.
func chatsTabParts(tab fyne.CanvasObject) *chatsTab { return tab.(*chatsTabWidget).tab }

// shownChatRows are the rows of the chat list which are on screen.
func shownChatRows(tab fyne.CanvasObject) []*chatListRow {
	var rows []*chatListRow
	walkRenderedObjects(tab, func(object fyne.CanvasObject) {
		if row, ok := object.(*chatListRow); ok && row.Visible() {
			rows = append(rows, row)
		}
	})

	return rows
}

// shownChatRow is the row of the chat of this title, or nil.
func shownChatRow(tab fyne.CanvasObject, title string) *chatListRow {
	for _, row := range shownChatRows(tab) {
		if row.item.Title == title {
			return row
		}
	}

	return nil
}

func (h *closeTestTab) chatRow(t *testing.T, title string) *chatListRow {
	t.Helper()
	row := shownChatRow(h.tab, title)
	if row == nil {
		t.Fatalf("chat row %q not found", title)
	}

	return row
}

func (h *closeTestTab) listed(title string) bool { return shownChatRow(h.tab, title) != nil }

func (h *closeTestTab) unread(t *testing.T, title string) bool {
	t.Helper()

	return !h.chatRow(t, title).dot.Hidden
}

// previewShown tells whether a row of the chat list has this preview.
func (h *closeTestTab) previewShown(preview string) bool {
	return slices.ContainsFunc(shownChatRows(h.tab), func(row *chatListRow) bool {
		return drawnThemedText(row.preview) == preview
	})
}

// noChatShown tells whether the hint of a tab without an open chat is there.
func (h *closeTestTab) noChatShown() bool {
	hint := chatsTabParts(h.tab).hint

	return hint.Visible() && hint.kind != chatEmptyNoMessages
}

func (h *closeTestTab) composerShown() bool { return chatsTabParts(h.tab).composerBox.Visible() }

// noticeShown is the notice in the place of the composer of a removed channel.
func (h *closeTestTab) noticeShown() bool {
	return h.composerShown() && chatsTabParts(h.tab).readOnly.Visible()
}

// tapMenuItem chooses an entry of the open menu by its label.
func (h *closeTestTab) tapMenuItem(t *testing.T, label string) {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(h.window.Canvas().Overlays().Top()) {
		if item := menuItemOf(object); item != nil && item.Label == label {
			fynetest.Tap(object.(fyne.Tappable))

			return
		}
	}
	t.Fatalf("menu entry %q not found", label)
}

func composerOf(tab fyne.CanvasObject) *chatComposer { return chatsTabParts(tab).composer }

func (h *closeTestTab) sendButton() *chatButton { return composerOf(h.tab).send }

// noticeTexts are the notices shown above the composer.
func noticeTexts(tab fyne.CanvasObject) []string {
	parts := chatsTabParts(tab)
	// A notice inside a hidden area is not shown.
	if !parts.composerBox.Visible() || !parts.composerArea.Visible() {
		return nil
	}
	var texts []string
	for _, row := range parts.notices.shown {
		texts = append(texts, row.text.text)
	}

	return texts
}

func (h *closeTestTab) replyShown() bool {
	return h.composerShown() && composerOf(h.tab).Visible() && composerOf(h.tab).strip.Visible()
}

// pickerButton is the cell of an emoji in the open reaction picker.
func pickerButton(t *testing.T, window fyne.Window, emoji string) *chatButton {
	t.Helper()
	for _, object := range fynetest.LaidOutObjects(window.Canvas().Overlays().Top()) {
		if button, ok := object.(*chatButton); ok && button.label == "React with "+emoji {
			return button
		}
	}
	t.Fatalf("reaction %q not found", emoji)

	return nil
}
