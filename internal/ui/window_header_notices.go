package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	headerNoticesTitle = "Node notices"

	headerNoticesWidth  float32 = 420
	headerNoticesHeight float32 = 260
)

// showNotices opens the node's notices in a dialog, as they are now, and marks
// them as read.
func (h *windowHeader) showNotices(restore fyne.Focusable) {
	if h.window == nil || h.actions.Notices == nil {
		return
	}
	notices := h.actions.Notices.Notices()
	if len(notices) == 0 {
		return
	}
	h.tooltips.Hide(h.bellArea)
	// The newest is the first. Entries which are new from now on stay unread and
	// aren't cleared, as the user hasn't seen them. Clear also takes the shown
	// ones which repeat meanwhile.
	seen := notices[0].Seq

	// The times line up with the texts of the labels below them.
	inset := h.Theme().Size(theme.SizeNameInnerPadding)
	headLayout := layout.NewCustomPaddedLayout(inset, 0, inset, inset)
	list := container.NewVBox()
	for i, notice := range notices {
		if i > 0 {
			list.Add(widget.NewSeparator())
		}
		when := notice.Time.Local().Format("2 Jan 2006 · 15:04")
		if notice.Count > 1 {
			when += fmt.Sprintf(" · ×%d", notice.Count)
		}
		head := newThemedText(when, widgets.WindowColorMuted)
		head.Style.Bold = notice.Unread
		// The text comes from the node: a label shows it as it is.
		text := widget.NewLabel(notice.Text)
		text.Wrapping = fyne.TextWrapWord
		list.Add(container.New(layout.NewCustomPaddedVBoxLayout(0), container.New(headLayout, head), text))
	}
	scroll := container.NewVScroll(list)
	// The wrapped texts have no width of their own, so this sizes the dialog.
	scroll.SetMinSize(fyne.NewSize(headerNoticesWidth, headerNoticesHeight))
	details := dialog.NewCustomWithoutButtons(headerNoticesTitle, scroll, h.window)
	details.SetButtons([]fyne.CanvasObject{
		newHeaderDialogButton("Clear", nil, func() {
			h.actions.Notices.Clear(seen)
			details.Hide()
		}, details.Hide),
		newHeaderDialogButton("Close", nil, details.Hide, details.Hide),
	})
	details.Show()
	remove := addOverviewEscape(h.window.Canvas(), h.window.Canvas().Overlays().Top(), details.Hide)
	details.SetOnClosed(func() {
		remove()
		h.restoreFocus(restore)
	})
	h.actions.Notices.MarkRead(seen)
}
