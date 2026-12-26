package ui

import (
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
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

func timelineOf(tab fyne.CanvasObject) *chatTimeline { return chatsTabParts(tab).timeline }

// hasMessage tells whether the timeline has a message with this in its body,
// which may be out of view.
func hasMessage(tab fyne.CanvasObject, body string) bool {
	return slices.ContainsFunc(timelineOf(tab).messages, func(m chatMessageData) bool {
		return strings.Contains(m.Message.Body, body)
	})
}

// shownMessage is the row on screen of the message with this in its body.
func shownMessage(t *testing.T, tab fyne.CanvasObject, body string) *chatShownRow {
	t.Helper()
	for _, row := range timelineOf(tab).shown {
		if strings.Contains(row.data.Message.Body, body) {
			return row
		}
	}
	t.Fatalf("message %q not found", body)

	return nil
}

// messagePoint is the middle of an area of a message, in the timeline.
func messagePoint(t *testing.T, tab fyne.CanvasObject, body string, area chatRowArea) fyne.Position {
	t.Helper()
	row := shownMessage(t, tab, body)
	hit, ok := row.view.AreaBounds(area)
	if !ok {
		t.Fatalf("message %q has no area %v", body, area)
	}

	return row.view.Position().SubtractXY(0, timelineOf(tab).scroll.Offset.Y).
		Add(hit.Position).AddXY(hit.Size.Width/2, hit.Size.Height/2)
}

// rightClickMessage opens the menu of a message with the pointer, which then
// leaves.
func rightClickMessage(t *testing.T, tab fyne.CanvasObject, body string) {
	t.Helper()
	timeline := timelineOf(tab)
	position := messagePoint(t, tab, body, chatRowBubble)
	timeline.TappedSecondary(&fyne.PointEvent{
		Position:         position,
		AbsolutePosition: fyne.CurrentApp().Driver().AbsolutePositionForObject(timeline).Add(position),
	})
	timeline.MouseOut()
}

// keyboardMenu opens the menu of a message from the keyboard.
func keyboardMenu(t *testing.T, tab fyne.CanvasObject, body string) {
	t.Helper()
	timeline := timelineOf(tab)
	canvasForObject(tab).Focus(timeline)
	timeline.active = shownMessage(t, tab, body).data.Key
	event := &fyne.KeyEvent{Name: desktop.KeyMenu}
	timeline.KeyDown(event)
	timeline.TypedKey(event)
	timeline.KeyUp(event)
}

// scrollToTop turns the wheel up to the oldest message.
func scrollToTop(tab fyne.CanvasObject) {
	timelineOf(tab).wheel.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, 1e6)})
}
