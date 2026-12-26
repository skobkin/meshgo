package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestChatListTime(t *testing.T) {
	zone := time.FixedZone("test", 4*60*60)
	day := func(year int, month time.Month, d, hour, minute int) time.Time {
		return time.Date(year, month, d, hour, minute, 0, 0, zone)
	}
	for _, c := range []struct {
		name    string
		at, now time.Time
		want    string
	}{
		{"none", time.Time{}, day(2026, 12, 25, 12, 0), ""},
		{"today", day(2026, 12, 25, 0, 0), day(2026, 12, 25, 23, 59), "00:00"},
		{"before midnight", day(2026, 12, 24, 23, 59), day(2026, 12, 25, 0, 0), "24 Dec"},
		{"last year", day(2026, 12, 31, 23, 59), day(2027, 1, 1, 0, 1), "31 Dec 2026"},
		{"same day of another year", day(2025, 12, 25, 12, 0), day(2026, 12, 25, 12, 0), "25 Dec 2025"},
		{"in the zone of now", time.Date(2026, 12, 24, 21, 30, 0, 0, time.UTC), day(2026, 12, 25, 12, 0), "01:30"},
	} {
		if got := chatListTime(c.at, c.now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func chatListTestPtr(msg domain.ChatMessage) *domain.ChatMessage { return &msg }

func TestChatListItemFor(t *testing.T) {
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	names := func(id string) string {
		if id == "!0000000a" {
			return "omavel 🌲"
		}

		return ""
	}
	channel := domain.Chat{Key: "channel:0", Title: "MediumFast", Type: domain.ChatTypeChannel}
	message := func(direction domain.MessageDirection, body, from string) domain.ChatMessage {
		return chatTestMessage("1", direction, body, messageMeta{From: from})
	}
	for _, c := range []struct {
		name    string
		latest  *domain.ChatMessage
		preview string
	}{
		{"none", nil, "No messages yet"},
		{"own", chatListTestPtr(message(domain.MessageDirectionOut, "hi\n  there", "!0000000a")), "You · hi there"},
		{"named", chatListTestPtr(message(domain.MessageDirectionIn, "👨‍👩‍👧 ok", "!0000000a")), "omavel 🌲 · 👨‍👩‍👧 ok"},
		{"by ID", chatListTestPtr(message(domain.MessageDirectionIn, "ok", "!0000000b")), "!0000000b · ok"},
		{"unknown sender", chatListTestPtr(message(domain.MessageDirectionIn, "ok", "")), "ok"},
		{"blank body", chatListTestPtr(message(domain.MessageDirectionOut, " \n", "")), "You · (empty)"},
	} {
		facts := chatListFacts{Chat: channel, Revision: 7, NodeName: names, Unread: true}
		if c.latest != nil {
			facts.Latest, facts.HasLatest = *c.latest, true
			facts.Latest.At = at
		}
		item := chatListItemFor(facts)
		if got := chatListPreview(item); got != c.preview {
			t.Errorf("%s: preview %q, want %q", c.name, got, c.preview)
		}
		if item.Title != "MediumFast" || item.Revision != 7 || !item.Unread || item.At.IsZero() != (c.latest == nil) {
			t.Errorf("%s: %+v", c.name, item)
		}
	}
}

func TestChatListMenuState(t *testing.T) {
	channel := domain.Chat{Key: "channel:1", Type: domain.ChatTypeChannel}
	dm := domain.Chat{Key: "dm:!0000000a", Type: domain.ChatTypeDM}
	removed := domain.Chat{Key: domain.ChatKeyForRetired("x"), Type: domain.ChatTypeChannel}
	for _, c := range []struct {
		name  string
		facts chatListFacts
		want  chatMenuState
	}{
		{"channel", chatListFacts{Chat: channel}, chatMenuState{Share: true}},
		{"loading", chatListFacts{Chat: channel, ShareDisabled: true}, chatMenuState{Share: true, ShareDisabled: true}},
		{"dm", chatListFacts{Chat: dm}, chatMenuState{NodeInfo: true, Delete: true}},
		{"unknown node", chatListFacts{Chat: dm, NodeKnown: func(string) bool { return false }}, chatMenuState{Delete: true}},
		{"removed", chatListFacts{Chat: removed, ShareDisabled: true}, chatMenuState{Delete: true}},
	} {
		if got := chatListMenuState(c.facts); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

type chatListFixture struct {
	panel  *chatListPanel
	rows   *chatListRows
	window fyne.Window
	layer  *fyne.Container
	opened []string
	menus  []string
	escape int
}

var chatListTestNow = time.Date(2026, 12, 25, 20, 0, 0, 0, time.Local)

func chatListTestItems(count int) []chatListItem {
	items := make([]chatListItem, count)
	for i := range items {
		items[i] = chatListItemFor(chatListFacts{
			Chat:     domain.Chat{Key: fmt.Sprintf("channel:%d", i), Title: fmt.Sprintf("Chat %d", i)},
			Revision: 1,
		})
	}

	return items
}

func newChatListFixture(t *testing.T, items []chatListItem, openKey string) *chatListFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	refreshFyneCacheClock()
	f := &chatListFixture{layer: container.NewWithoutLayout()}
	record := func(what string) func(string, uint64) {
		return func(key string, revision uint64) {
			f.menus = append(f.menus, fmt.Sprintf("%s %s %d", what, key, revision))
		}
	}
	f.panel = newChatListPanel(chatListEvents{
		Open: func(key string) { f.opened = append(f.opened, key) },
		Menu: chatMenuEvents{
			Share: record("share"), NodeInfo: record("info"), Close: record("close"), Delete: record("delete"),
		},
		Escape: func() { f.escape++ },
	}, widgets.NewHoverTooltipManager(f.layer))
	f.rows = f.panel.rows
	f.rows.now = func() time.Time { return chatListTestNow }
	f.window = fynetest.NewTempWindow(t, container.NewStack(f.panel, f.layer))
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(250, 44+4*70))
	f.panel.SetItems(items, openKey, nil)

	return f
}

// press is one press of a key, as the desktop driver sends it.
func (f *chatListFixture) press(name fyne.KeyName) {
	chatListTestPress(f.window.Canvas(), name)
}

func chatListTestPress(c fyne.Canvas, name fyne.KeyName) {
	event := &fyne.KeyEvent{Name: name}
	if keyable, ok := c.Focused().(desktop.Keyable); ok {
		keyable.KeyDown(event)
		defer keyable.KeyUp(event)
	}
	c.Focused().TypedKey(event)
	if name == fyne.KeySpace && c.Focused() != nil {
		c.Focused().TypedRune(' ')
	}
}

// row is the visible row of a chat, of the live renderers.
func (f *chatListFixture) row(t *testing.T, key string) *chatListRow {
	t.Helper()
	var find func(fyne.CanvasObject) *chatListRow
	find = func(object fyne.CanvasObject) *chatListRow {
		var children []fyne.CanvasObject
		switch o := object.(type) {
		case *chatListRow:
			if o.Visible() && o.item.Chat.Key == key {
				return o
			}

			return nil
		case *fyne.Container:
			children = o.Objects
		case fyne.Widget:
			children = fynetest.WidgetRenderer(o).Objects()
		}
		for _, child := range children {
			if row := find(child); row != nil {
				return row
			}
		}

		return nil
	}
	row := find(f.window.Content())
	if row == nil {
		t.Fatalf("no row of %s", key)
	}

	return row
}

// chatListTestOverlayTexts are the texts of the open menu.
func chatListTestOverlayTexts(c fyne.Canvas) []string {
	top := c.Overlays().Top()
	if top == nil {
		return nil
	}
	var texts []string
	for _, object := range fynetest.LaidOutObjects(top) {
		if text, ok := object.(*canvas.Text); ok && text.Text != "" && text.Visible() {
			texts = append(texts, text.Text)
		}
	}

	return texts
}

func chatListTestCloseOverlay(c fyne.Canvas) {
	c.Overlays().Remove(c.Overlays().Top())
}

func TestChatListActivation(t *testing.T) {
	f := newChatListFixture(t, chatListTestItems(10), "channel:2")
	if len(f.opened) != 0 {
		t.Fatalf("SetItems opened %v", f.opened)
	}
	f.window.Canvas().Focus(f.rows)
	if f.rows.highlightedKey != "channel:2" {
		t.Fatalf("keys start at the open chat, not %q", f.rows.highlightedKey)
	}
	for _, c := range []struct {
		key  fyne.KeyName
		want int
	}{
		{fyne.KeyDown, 3}, {fyne.KeyUp, 2}, {fyne.KeyEnd, 9}, {fyne.KeyHome, 0},
		{fyne.KeyPageDown, 4}, {fyne.KeyPageUp, 0},
	} {
		f.press(c.key)
		if f.rows.index != c.want {
			t.Errorf("%s: at %d, want %d", c.key, f.rows.index, c.want)
		}
	}
	if len(f.opened) != 0 {
		t.Fatalf("moving the highlight opened %v", f.opened)
	}
	f.press(fyne.KeyDown)
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter, fyne.KeySpace} {
		f.opened = nil
		f.press(key)
		if !slices.Equal(f.opened, []string{"channel:1"}) {
			t.Errorf("%s: opened %v", key, f.opened)
		}
	}
	f.window.Canvas().Unfocus()
	f.opened = nil
	// The open chat reports too.
	fynetest.Tap(f.row(t, "channel:2"))
	if !slices.Equal(f.opened, []string{"channel:2"}) || f.window.Canvas().Focused() != fyne.Focusable(f.rows) {
		t.Errorf("click: opened %v, focus %v", f.opened, f.window.Canvas().Focused())
	}
	if f.rows.highlightedKey != "channel:2" {
		t.Errorf("click left the highlight on %q", f.rows.highlightedKey)
	}
	f.press(fyne.KeyEscape)
	if f.escape != 1 {
		t.Errorf("escape %d times", f.escape)
	}
}

func TestChatListOrderChange(t *testing.T) {
	items := chatListTestItems(20)
	f := newChatListFixture(t, items, "channel:0")
	f.window.Canvas().Focus(f.rows)
	for range 6 {
		f.press(fyne.KeyDown)
	}
	offset := f.rows.GetScrollOffset()
	if offset == 0 {
		t.Fatal("expected the list scrolled")
	}
	reordered := slices.Clone(items)
	slices.Reverse(reordered)
	f.panel.SetItems(reordered, "channel:0", nil)
	if f.rows.highlightedKey != "channel:6" || f.rows.index != 13 {
		t.Errorf("highlight %q at %d", f.rows.highlightedKey, f.rows.index)
	}
	if got := f.rows.GetScrollOffset(); got != offset {
		t.Errorf("scrolled from %v to %v", offset, got)
	}
	// Without its chat the highlight stays at its place.
	reordered = slices.Delete(reordered, 13, 14)
	f.panel.SetItems(reordered, "channel:0", nil)
	if f.rows.index != 13 || f.rows.highlightedKey != reordered[13].Chat.Key {
		t.Errorf("after removal: %q at %d", f.rows.highlightedKey, f.rows.index)
	}
	f.panel.SetItems(nil, "", nil)
	f.press(fyne.KeyReturn)
	f.press(desktop.KeyMenu)
	if len(f.opened) != 0 || f.window.Canvas().Overlays().Top() != nil {
		t.Error("an empty list acted")
	}
}

func TestChatListMenu(t *testing.T) {
	items := chatListTestItems(3)
	f := newChatListFixture(t, items, "channel:1")
	c := f.window.Canvas()
	shift := false
	f.rows.modifiers = func() fyne.KeyModifier {
		if shift {
			return fyne.KeyModifierShift
		}

		return 0
	}
	c.Focus(f.rows)
	f.press(fyne.KeyF10)
	if c.Overlays().Top() != nil {
		t.Fatal("F10 alone opened a menu")
	}

	shift = true
	for name, open := range map[string]func(){
		"Menu":      func() { f.press(desktop.KeyMenu) },
		"Shift+F10": func() { f.press(fyne.KeyF10) },
		"right click": func() {
			fynetest.TapSecondary(f.row(t, "channel:1"))
		},
	} {
		c.Focus(f.rows)
		open()
		if got := chatListTestOverlayTexts(c); !slices.Equal(got, []string{"Share channel", "Close chat"}) {
			t.Errorf("%s: %v", name, got)
		}
		chatListTestCloseOverlay(c)
	}

	// Only the open chat can be closed.
	fynetest.TapSecondary(f.row(t, "channel:0"))
	if got := chatListTestOverlayTexts(c); !slices.Equal(got, []string{"Share channel"}) {
		t.Errorf("another chat: %v", got)
	}
	chatListTestCloseOverlay(c)

	// The menu keeps the chat and revision it was opened for.
	fynetest.TapSecondary(f.row(t, "channel:0"))
	moved := chatListTestItems(3)
	slices.Reverse(moved)
	for i := range moved {
		moved[i].Revision = 2
	}
	f.panel.SetItems(moved, "channel:1", nil)
	f.press(fyne.KeyDown)
	f.press(fyne.KeyReturn)
	if !slices.Equal(f.menus, []string{"share channel:0 1"}) {
		t.Errorf("menu events %v", f.menus)
	}
}

func TestChatListRowContent(t *testing.T) {
	items := chatListTestItems(2)
	items[0].Unread = true
	items[0].At = chatListTestNow.Add(-time.Hour)
	items[0].PreviewSender, items[0].PreviewText = "You", strings.Repeat("long 🌲 text ", 40)
	items[0].Title = strings.Repeat("A very long title ", 10)
	f := newChatListFixture(t, items, "channel:1")

	row := f.row(t, "channel:0")
	if row.Size().Height != 70 || row.at.Text != "19:00" || row.dot.Hidden || row.marker.Visible() {
		t.Errorf("row %v, time %q, dot %v, marker %v", row.Size(), row.at.Text, !row.dot.Hidden, row.marker.Visible())
	}
	if end := row.title.Position().X + row.title.Size().Width; end > row.dot.Position().X {
		t.Errorf("title ends at %v, past the dot at %v", end, row.dot.Position().X)
	}
	if end := row.dot.Position().X + row.dot.Size().Width; end > row.at.Position().X ||
		row.at.Position().X+row.at.Size().Width > row.Size().Width || row.at.Size().Width < 20 {
		t.Errorf("dot ends at %v, time at %v of %v", end, row.at.Position(), row.at.Size())
	}
	if end := row.preview.Position().X + row.preview.Size().Width; end > row.Size().Width {
		t.Errorf("preview ends at %v", end)
	}
	label := row.AccessibilityLabel()
	if !strings.HasPrefix(label, "Channel, A very long") || !strings.Contains(label, "unread") {
		t.Errorf("accessible name %q", label)
	}
	next := f.row(t, "channel:1")
	absolute := fyne.CurrentApp().Driver().AbsolutePositionForObject
	if got := absolute(next).Y - absolute(row).Y; got != 70 {
		t.Errorf("rows %v apart", got)
	}
	if got := next.AccessibilityLabel(); !strings.HasPrefix(got, "Channel, Chat 1, open, ") {
		t.Errorf("accessible name of the open chat %q", got)
	}
	if strings.Contains(label, "open,") {
		t.Errorf("accessible name %q", label)
	}
	if !next.marker.Visible() || next.preview.ColorName != widgets.ChatColorMetaOut ||
		next.icon.resource.colorName != widgets.WindowColorAccent {
		t.Error("the open chat is not marked")
	}
}

func TestChatListTooltip(t *testing.T) {
	items := chatListTestItems(30)
	f := newChatListFixture(t, items, "")
	row := f.row(t, "channel:0")
	row.MouseIn(&desktop.MouseEvent{})
	if len(f.layer.Objects) != 1 {
		t.Fatal("no tooltip")
	}
	var texts []string
	for _, object := range fynetest.LaidOutObjects(f.layer) {
		if label, ok := object.(*widget.Label); ok {
			texts = append(texts, label.Text)
		}
	}
	if !slices.Equal(texts, []string{"Chat 0", "Channel", "No messages yet"}) {
		t.Errorf("tooltip %v", texts)
	}
	// The wheel scrolls the list from a row, and takes the tooltip away.
	fynetest.Scroll(f.window.Canvas(), fyne.NewPos(100, 80), 0, -100)
	if len(f.layer.Objects) != 0 || f.rows.GetScrollOffset() != 100 {
		t.Errorf("tooltip %d, offset %v", len(f.layer.Objects), f.rows.GetScrollOffset())
	}
	// So do the keys, and a shorter list.
	f.window.Canvas().Focus(f.rows)
	f.row(t, "channel:2").MouseIn(&desktop.MouseEvent{})
	f.press(fyne.KeyEnd)
	if len(f.layer.Objects) != 0 {
		t.Error("keys: the tooltip stayed behind")
	}
	f.row(t, "channel:29").MouseIn(&desktop.MouseEvent{})
	f.panel.SetItems(items[:1], "", nil)
	if len(f.layer.Objects) != 0 {
		t.Error("removal: the tooltip stayed behind")
	}
}

func TestChatListThemeWhileHidden(t *testing.T) {
	f := newChatListFixture(t, chatListTestItems(3), "channel:1")
	f.panel.Hide()
	nodesReviewTheme(theme.VariantLight)
	f.panel.Show()
	f.panel.SetItems(chatListTestItems(3), "channel:1", nil)

	row := f.row(t, "channel:1")
	want, _ := widgets.WindowColor(row.Theme(), widgets.WindowColorSelected)
	if toNRGBA(row.fill.FillColor) != toNRGBA(want) || widgets.IsDarkTheme(row.Theme()) {
		t.Errorf("row fill %v, want %v", row.fill.FillColor, want)
	}
	text, _ := widgets.WindowColor(row.Theme(), widgets.WindowColorText)
	if row.title.drawn.first != toNRGBA(text) || f.panel.heading.drawn.first != toNRGBA(text) {
		t.Error("texts kept the old color")
	}
}

func TestChatListOneOpenPerPress(t *testing.T) {
	f := newChatListFixture(t, chatListTestItems(3), "")
	f.window.Canvas().Focus(f.rows)
	for _, name := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter} {
		f.opened = nil
		event := &fyne.KeyEvent{Name: name}
		f.rows.KeyDown(event)
		for range 3 { // a held key repeats without KeyDown
			f.rows.TypedKey(event)
		}
		f.rows.KeyUp(event)
		if len(f.opened) != 1 {
			t.Errorf("%s held: opened %v", name, f.opened)
		}
	}
	// Space opens with its rune, so that none is left for the composer.
	f.opened = nil
	space := &fyne.KeyEvent{Name: fyne.KeySpace}
	f.rows.KeyDown(space)
	f.rows.TypedKey(space)
	if len(f.opened) != 0 {
		t.Fatalf("Space opened before its rune: %v", f.opened)
	}
	f.rows.TypedRune(' ')
	f.rows.TypedKey(space)
	f.rows.TypedRune(' ')
	f.rows.KeyUp(space)
	if len(f.opened) != 1 {
		t.Errorf("Space held: opened %v", f.opened)
	}
	// A held Escape, pressed elsewhere, does not go on to the chat.
	f.rows.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	if f.escape != 0 {
		t.Errorf("escape without a press: %d", f.escape)
	}
	// Neither a rune nor a key pressed elsewhere opens.
	f.opened = nil
	f.rows.TypedRune(' ')
	f.rows.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	f.rows.KeyDown(space)
	f.window.Canvas().Unfocus()
	f.window.Canvas().Focus(f.rows)
	f.rows.TypedKey(space)
	f.rows.TypedRune(' ')
	if len(f.opened) != 0 {
		t.Errorf("opened %v", f.opened)
	}
}

func TestChatListHighlightFollowsMoves(t *testing.T) {
	f := newChatListFixture(t, chatListTestItems(3), "channel:0")
	f.window.Canvas().Focus(f.rows)
	f.press(fyne.KeyDown)
	swap := map[string]string{"channel:1": "channel:2", "channel:2": "channel:1"}
	moved := chatListTestItems(3)
	for i := range moved {
		moved[i].Revision = 2
	}
	f.panel.SetItems(moved, "channel:0", swap)
	// The same snapshot drawn again must not move it back.
	f.panel.SetItems(moved, "channel:0", swap)
	f.press(fyne.KeyReturn)
	if !slices.Equal(f.opened, []string{"channel:2"}) {
		t.Errorf("opened %v", f.opened)
	}
}

func TestChatListRevealsTheOpenChat(t *testing.T) {
	items := chatListTestItems(30)
	f := newChatListFixture(t, items, "channel:20")
	visible := func(index int) bool {
		top := float32(index)*70 - f.rows.GetScrollOffset()

		return top >= -0.5 && top+70 <= f.rows.Size().Height+0.5
	}
	if !visible(20) {
		t.Fatalf("the saved chat is at offset %v", f.rows.GetScrollOffset())
	}
	f.panel.SetItems(items, "channel:2", nil)
	if !visible(2) {
		t.Errorf("a chat opened from elsewhere: offset %v", f.rows.GetScrollOffset())
	}
	// A redraw and a move of the open chat scroll nothing.
	f.rows.ScrollToOffset(1000)
	f.panel.SetItems(items, "channel:2", nil)
	moved := chatListTestItems(30)
	for i := range moved {
		moved[i].Revision = 2
	}
	f.panel.SetItems(moved, "channel:3", map[string]string{"channel:2": "channel:3"})
	if got := f.rows.GetScrollOffset(); got != 1000 {
		t.Errorf("scrolled to %v", got)
	}
	// A chat which is not listed yet is shown when it comes.
	f.panel.SetItems(moved[:25], "channel:29", nil)
	f.panel.SetItems(moved, "channel:29", nil)
	if !visible(29) {
		t.Errorf("late chat: offset %v", f.rows.GetScrollOffset())
	}
	// The keys bring the focus back to the highlight.
	f.window.Canvas().Focus(f.rows)
	f.press(fyne.KeyHome)
	f.window.Canvas().Unfocus()
	f.rows.ScrollToOffset(1000)
	f.window.Canvas().Focus(f.rows)
	if !visible(0) {
		t.Errorf("focus: offset %v", f.rows.GetScrollOffset())
	}
	// A click does not scroll to where the highlight was.
	f.window.Canvas().Unfocus()
	f.rows.ScrollToOffset(1000)
	fynetest.Tap(f.row(t, "channel:16"))
	if got := f.rows.GetScrollOffset(); got != 1000 {
		t.Errorf("click: scrolled to %v", got)
	}
}

func TestChatListRowUnderTheResting(t *testing.T) {
	items := chatListTestItems(3)
	f := newChatListFixture(t, items, "")
	row := f.row(t, "channel:0")
	texts := func() []string {
		var texts []string
		for _, object := range fynetest.LaidOutObjects(f.layer) {
			if label, ok := object.(*widget.Label); ok {
				texts = append(texts, label.Text)
			}
		}

		return texts
	}
	fill := func() any { return toNRGBA(row.fill.FillColor) }
	plain := fill()
	row.MouseIn(&desktop.MouseEvent{})
	// New content of the same chat shows in the open tooltip.
	items[0].PreviewText = "news"
	f.panel.SetItems(items, "", nil)
	if got := texts(); !slices.Contains(got, "news") {
		t.Errorf("tooltip %v", got)
	}
	// Another chat in the row ends the hover.
	slices.Reverse(items)
	f.panel.SetItems(items, "", nil)
	if len(texts()) != 0 || row.hovered || fill() != plain {
		t.Errorf("after rebind: tooltip %v, hovered %v", texts(), row.hovered)
	}
	row.MouseMoved(&desktop.MouseEvent{})
	if got := texts(); !row.hovered || fill() == plain || !slices.Contains(got, "Chat 2") {
		t.Errorf("moved: hovered %v, tooltip %v", row.hovered, got)
	}
}

func TestChatListLeave(t *testing.T) {
	for name, leave := range map[string]func(*chatListPanel){
		"Hide":  func(p *chatListPanel) { p.Hide() },
		"Leave": func(p *chatListPanel) { p.Leave() },
	} {
		f := newChatListFixture(t, chatListTestItems(3), "")
		f.window.Canvas().Focus(f.rows)
		row := f.row(t, "channel:1")
		row.MouseIn(&desktop.MouseEvent{})
		leave(f.panel)
		if f.window.Canvas().Focused() != nil || len(f.layer.Objects) != 0 || row.hovered {
			t.Errorf("%s: focus %v, tooltips %d, hovered %v",
				name, f.window.Canvas().Focused(), len(f.layer.Objects), row.hovered)
		}
	}
}

func TestChatListFocusMarks(t *testing.T) {
	f := newChatListFixture(t, chatListTestItems(3), "")
	f.window.Canvas().Focus(f.rows)
	row := f.row(t, "channel:0")
	if !row.outline.Visible() {
		t.Fatal("no highlight with the focus")
	}
	size := row.outline.Size()
	if row.outline.Position().Y < 4 || row.outline.Position().Y+size.Height > row.Size().Height-4 {
		t.Errorf("outline %v %v reaches the row's edge", row.outline.Position(), size)
	}
	f.window.Canvas().Unfocus()
	if row.outline.Visible() {
		t.Error("the highlight stays without the focus")
	}
}

func TestChatListShowAfterAbsence(t *testing.T) {
	items := chatListTestItems(1)
	items[0].At = chatListTestNow
	f := newChatListFixture(t, items, "")
	f.panel.Hide()
	f.rows.now = func() time.Time { return chatListTestNow.AddDate(0, 0, 1) }
	f.panel.Show()
	if got := f.row(t, "channel:0").at.Text; got != "25 Dec" {
		t.Errorf("time after a day %q", got)
	}
}

// A theme change doesn't reach a widget outside the tree.
func TestChatListShowOutsideTheTree(t *testing.T) {
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	p := newChatListPanel(chatListEvents{}, nil)
	fynetest.WidgetRenderer(p)
	p.Hide()
	nodesReviewTheme(theme.VariantLight)
	p.Show()
	want, _ := widgets.WindowColor(p.Theme(), widgets.WindowColorText)
	if p.heading.drawn.first != toNRGBA(want) {
		t.Error("the heading kept the old color")
	}
}

// A click which brings the focus back, to the window or from a header button,
// must land on the row which was under the pointer.
func TestChatListKeepsItsPlaceOnReturn(t *testing.T) {
	f := newChatListFixture(t, chatListTestItems(30), "channel:1")
	c := f.window.Canvas()
	c.Focus(f.rows)
	for _, offset := range []float32{1050, 80} { // gone, and cut by the edge
		f.rows.ScrollToOffset(offset)
		c.Unfocus()
		c.Focus(f.rows)
		if got := f.rows.GetScrollOffset(); got != offset {
			t.Errorf("scrolled from %v to %v", offset, got)
		}
	}
}

func TestChatListRevealFollowsMoves(t *testing.T) {
	items := chatListTestItems(30)
	f := newChatListFixture(t, items[:25], "channel:0")
	f.panel.SetItems(items[:25], "channel:29", nil)
	f.rows.ScrollToOffset(1000)
	moved := chatListTestItems(30)
	for i := range moved {
		moved[i].Revision = 2
	}
	f.panel.SetItems(moved, "channel:3", map[string]string{"channel:29": "channel:3"})
	if got := f.rows.GetScrollOffset(); got != 3*70 {
		t.Errorf("offset %v", got)
	}
}
