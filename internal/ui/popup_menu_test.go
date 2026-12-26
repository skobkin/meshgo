package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

func TestPopupMenu(t *testing.T) {
	f := newChatReactionPickerFixture(t, fyne.NewSize(500, 400))
	fyneCanvas := f.window.Canvas()
	var got []string
	record := func(what string) func() { return func() { got = append(got, what) } }
	open := func() *popupMenu {
		t.Helper()
		got = nil
		first, off, last := fyne.NewMenuItem("First", record("first")), fyne.NewMenuItem("Off", record("off")),
			fyne.NewMenuItem("Last", record("last"))
		off.Disabled = true
		showPopupMenu(fyneCanvas, fyne.NewMenu("", first, off, last), chatReactionPickerTestAnchor, record("closed"))
		menu, ok := fyneCanvas.Focused().(*popupMenu)
		if !ok {
			t.Fatalf("focus %T", fyneCanvas.Focused())
		}

		return menu
	}
	press := func(menu *popupMenu, names ...fyne.KeyName) {
		for _, name := range names {
			menu.TypedKey(&fyne.KeyEvent{Name: name})
		}
	}
	expect := func(overlays int, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) || len(fyneCanvas.Overlays().List()) != overlays {
			t.Fatalf("got %v with %d overlays, want %v", got, len(fyneCanvas.Overlays().List()), want)
		}
	}

	menu := open()
	fynetest.Tap(menu.rows[1])
	press(menu, fyne.KeyReturn)
	expect(1)
	fynetest.Tap(menu.rows[2])
	expect(0, "closed", "last")
	if fyneCanvas.Focused() != fyne.Focusable(f.entry) {
		t.Fatalf("focus %T after the menu", fyneCanvas.Focused())
	}

	// The keys pass over what can't be chosen, and stop at the ends.
	press(open(), fyne.KeyDown, fyne.KeyDown, fyne.KeyDown, fyne.KeyReturn)
	expect(0, "closed", "last")
	menu = open()
	press(menu, fyne.KeyUp, fyne.KeyUp, fyne.KeyUp, fyne.KeySpace)
	expect(1)
	menu.TypedRune(' ')
	expect(0, "closed", "first")
	press(open(), fyne.KeyEscape)
	expect(0, "closed")
	open()
	fynetest.TapCanvas(fyneCanvas, fyne.NewPos(490, 390))
	expect(0, "closed")
}
