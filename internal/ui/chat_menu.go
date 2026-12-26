//nolint:unused // The tab of the later stage uses it.
package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// chatMenuFor builds the menu of a chat, for the header's overflow button and
// the right click in the list. The events get the key and revision given here,
// whatever has happened to the list since. closable leaves Close chat out for a
// chat which is not open. An entry without an event is left out.
func chatMenuFor(
	state chatMenuState, chatKey string, revision uint64, closable bool, events chatMenuEvents,
) *fyne.Menu {
	var items []*fyne.MenuItem
	add := func(label string, shown, disabled bool, event func(string, uint64)) {
		if !shown || event == nil {
			return
		}
		item := fyne.NewMenuItem(label, func() { event(chatKey, revision) })
		item.Disabled = disabled
		items = append(items, item)
	}
	add("Share channel", state.Share, state.ShareDisabled, events.Share)
	add("Node info", state.NodeInfo, false, events.NodeInfo)
	add("Close chat", closable, false, events.Close)
	add("Delete history", state.Delete, false, events.Delete)

	return fyne.NewMenu("", items...)
}

// chatMenuShow opens the menu with its top left corner at the position, or with
// its top right one with alignRight. A menu without entries is not shown.
func chatMenuShow(fyneCanvas fyne.Canvas, position fyne.Position, alignRight bool, menu *fyne.Menu) {
	if fyneCanvas == nil || len(menu.Items) == 0 {
		return
	}
	popup := widget.NewPopUpMenu(menu, fyneCanvas)
	if alignRight {
		position.X -= popup.MinSize().Width
	}
	popup.ShowAtPosition(position)
}
