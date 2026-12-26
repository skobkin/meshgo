package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestChatHeaderStateFor(t *testing.T) {
	names := func(string) string { return "omavel" }
	for _, c := range []struct {
		name            string
		facts           chatListFacts
		title, subtitle string
		paused          bool
	}{
		{"channel", chatListFacts{Chat: domain.Chat{Key: "channel:2", Title: "Mesh"}, PausedReason: "why"}, "Mesh", "Channel 2", true},
		{"unknown slot", chatListFacts{Chat: domain.Chat{Key: "channel:x", Title: "Mesh"}}, "Mesh", "", false},
		{"named peer", chatListFacts{Chat: domain.Chat{Key: "dm:!0000000a"}, NodeName: names, PausedReason: "why"}, "omavel", "!0000000a", false},
		{"ID only", chatListFacts{Chat: domain.Chat{Key: "dm:!0000000a", Title: "dm:!0000000a"}}, "!0000000a", "", false},
		{"removed", chatListFacts{Chat: domain.Chat{Key: domain.ChatKeyForRetired("x"), Title: "LongFast"}, PausedReason: "why"}, "LongFast", "Removed channel", false},
	} {
		c.facts.Revision = 3
		got := chatHeaderStateFor(c.facts)
		if got.Title != c.title || got.Subtitle != c.subtitle || (got.PausedReason != "") != c.paused ||
			got.Revision != 3 || got.ChatKey != c.facts.Chat.Key {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if got := chatHeaderStateFor(chatListFacts{}); got != (chatHeaderState{}) {
		t.Errorf("no chat: %+v", got)
	}
}

func TestChatHeaderFitOrder(t *testing.T) {
	w := chatHeaderWidths{Title: 200, Subtitle: 60, Paused: 90, Button: 32, HasAction: true}
	var seen []string
	for width := float32(800); width >= 100; width-- {
		fit := w.fit(width)
		got := fmt.Sprintf("%v %v %v %v", fit.Search, fit.Action, fit.Subtitle, fit.TitleWidth < w.Title)
		if len(seen) == 0 || seen[len(seen)-1] != got {
			seen = append(seen, got)
		}
	}
	want := []string{
		"true true true false", "false true true false", "false false true false",
		"false false false false", "false false false true",
	}
	if !slices.Equal(seen, want) {
		t.Errorf("order %v", seen)
	}
}

type chatHeaderFixture struct {
	header *chatHeaderBar
	window fyne.Window
	entry  *widget.Entry
	layer  *fyne.Container
	events []string
	escape int
}

func newChatHeaderFixture(t *testing.T) *chatHeaderFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	refreshFyneCacheClock()
	f := &chatHeaderFixture{entry: widget.NewEntry(), layer: container.NewWithoutLayout()}
	record := func(what string) func(string, uint64) {
		return func(key string, revision uint64) {
			f.events = append(f.events, fmt.Sprintf("%s %s %d", what, key, revision))
		}
	}
	f.header = newChatHeaderBar(chatHeaderEvents{
		Menu: chatMenuEvents{
			Share: record("share"), NodeInfo: record("info"), Close: record("close"), Delete: record("delete"),
		},
		Escape: func() { f.escape++ },
	}, widgets.NewHoverTooltipManager(f.layer))
	f.window = fynetest.NewTempWindow(t, container.NewStack(container.NewBorder(f.header, f.entry, nil, nil), f.layer))
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(700, 200))

	return f
}

func chatHeaderTestStates() map[string]chatHeaderState {
	long := strings.Repeat("Очень длинное имя 🌲 ", 6)
	channel := chatHeaderStateFor(chatListFacts{Chat: domain.Chat{Key: "channel:0", Title: long}, Revision: 4})
	paused := channel
	paused.PausedReason = "Waiting for the channel list"
	dm := chatHeaderStateFor(chatListFacts{
		Chat: domain.Chat{Key: "dm:!0000000a"}, Revision: 5, NodeName: func(string) string { return long },
	})
	short := chatHeaderStateFor(chatListFacts{Chat: domain.Chat{Key: "dm:!0000000a"}, Revision: 5})
	removed := chatHeaderStateFor(chatListFacts{
		Chat: domain.Chat{Key: domain.ChatKeyForRetired("x"), Title: long},
	})

	return map[string]chatHeaderState{
		"channel": channel, "paused": paused, "dm": dm, "short dm": short, "removed": removed, "none": {},
	}
}

func TestChatHeaderWidths(t *testing.T) {
	f := newChatHeaderFixture(t)
	h := f.header
	renderer := fynetest.WidgetRenderer(h)
	least := h.MinSize()
	if least.Height != 44 || least.Width > 320 {
		t.Fatalf("minimum size %v", least)
	}
	for name, state := range chatHeaderTestStates() {
		h.SetState(state)
		if h.MinSize() != least {
			t.Errorf("%s: minimum size %v", name, h.MinSize())
		}
		for width := least.Width; width <= 900; width += 3 {
			h.Resize(fyne.NewSize(width, 44))
			renderer.Layout(h.Size())
			type span struct{ from, to float32 }
			var spans []span
			// The blank buttons lie over their texts.
			for _, object := range []fyne.CanvasObject{
				h.icon, h.title, h.subtitle, h.pausedButton, h.searchButton, h.shareButton, h.infoButton, h.moreButton,
			} {
				if object.Visible() {
					spans = append(spans, span{object.Position().X, object.Position().X + object.Size().Width})
				}
			}
			slices.SortFunc(spans, func(a, b span) int { return int(a.from - b.from) })
			for i, s := range spans {
				if s.from < 0 || s.to > width || (i > 0 && s.from < spans[i-1].to) {
					t.Fatalf("%s at %v: %v", name, width, spans)
				}
			}
			open := state.ChatKey != ""
			if h.moreButton.Visible() != open || h.pausedButton.Visible() != (state.PausedReason != "") {
				t.Fatalf("%s at %v: overflow or pause", name, width)
			}
			if !open && len(spans) != 0 {
				t.Fatalf("no chat shows %v", spans)
			}
		}
	}
	h.SetState(chatHeaderStateFor(chatListFacts{Chat: domain.Chat{Key: domain.ChatKeyForRetired("x"), Title: "LongFast"}}))
	h.Resize(fyne.NewSize(900, 44))
	if h.shareButton.Visible() || h.infoButton.Visible() || !h.searchButton.Visible() || !h.searchButton.Disabled() {
		t.Error("removed channel: wrong actions")
	}
}

func TestChatHeaderPressRestoresFocus(t *testing.T) {
	f := newChatHeaderFixture(t)
	c := f.window.Canvas()
	state := chatHeaderTestStates()["short dm"]
	f.header.SetState(state)
	for _, button := range []*chatButton{f.header.infoButton, f.header.titleButton} {
		f.events = nil
		c.Focus(f.entry)
		button.MouseDown(chatHeaderTestPress())
		c.Unfocus() // as the driver does
		fynetest.Tap(button)
		if !slices.Equal(f.events, []string{"info dm:!0000000a 5"}) || c.Focused() != fyne.Focusable(f.entry) {
			t.Errorf("%s: %v, focus %v", button.label, f.events, c.Focused())
		}
	}
	// The overflow menu closes back to the entry too.
	c.Focus(f.entry)
	f.header.moreButton.MouseDown(chatHeaderTestPress())
	c.Unfocus()
	fynetest.Tap(f.header.moreButton)
	if got := chatListTestOverlayTexts(c); !slices.Equal(got, []string{"Node info", "Close chat", "Delete history"}) {
		t.Errorf("menu %v", got)
	}
	right := func(object fyne.CanvasObject) float32 {
		return fyne.CurrentApp().Driver().AbsolutePositionForObject(object).X + object.Size().Width
	}
	var menu fyne.CanvasObject
	for _, object := range fynetest.LaidOutObjects(c.Overlays().Top()) {
		if popup, ok := object.(*widget.PopUpMenu); ok {
			menu = popup
		}
	}
	if menu == nil {
		t.Fatal("no menu")
	}
	if got, want := menu.Position().X+menu.Size().Width, right(f.header.moreButton); got != want {
		t.Errorf("the menu ends at %v, its button at %v", got, want)
	}
	f.events = nil
	f.header.SetState(chatHeaderTestStates()["channel"])
	c.Focused().TypedKey(&fyne.KeyEvent{Name: fyne.KeyDown})
	c.Focused().TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if !slices.Equal(f.events, []string{"info dm:!0000000a 5"}) || c.Focused() != fyne.Focusable(f.entry) {
		t.Errorf("menu event %v, focus %v", f.events, c.Focused())
	}
}

func TestChatHeaderKeys(t *testing.T) {
	f := newChatHeaderFixture(t)
	c := f.window.Canvas()
	state := chatHeaderStateFor(chatListFacts{
		Chat: domain.Chat{Key: "channel:0", Title: "Mesh"}, PausedReason: "Waiting for the channel list",
	})
	f.header.SetState(state)
	c.Focus(f.header.pausedButton)
	texts := func() []string {
		var texts []string
		for _, object := range fynetest.LaidOutObjects(f.layer) {
			if label, ok := object.(*widget.Label); ok {
				texts = append(texts, label.Text)
			}
		}

		return texts
	}
	if got := texts(); !slices.Equal(got, []string{state.PausedReason}) {
		t.Errorf("tooltip on focus %v", got)
	}
	state.PausedReason = "Not connected to the node"
	f.header.SetState(state)
	if got := texts(); !slices.Equal(got, []string{state.PausedReason}) {
		t.Errorf("tooltip after a change %v", got)
	}
	if got := f.header.pausedButton.AccessibilityLabel(); !strings.Contains(got, state.PausedReason) {
		t.Errorf("accessible name %q", got)
	}
	// Pressing the control keeps its reason, and so does a new one under a
	// resting pointer.
	chatListTestPress(c, fyne.KeyReturn)
	if got := texts(); !slices.Equal(got, []string{state.PausedReason}) {
		t.Errorf("tooltip after Enter %v", got)
	}
	c.Focus(f.entry)
	f.header.pausedButton.MouseIn(&desktop.MouseEvent{})
	f.header.pausedButton.MouseDown(chatHeaderTestPress())
	fynetest.Tap(f.header.pausedButton)
	f.header.pausedButton.MouseUp(chatHeaderTestPress())
	if got := texts(); !slices.Equal(got, []string{state.PausedReason}) || c.Focused() != fyne.Focusable(f.entry) {
		t.Errorf("tooltip after a click %v, focus %v", got, c.Focused())
	}
	state.PausedReason = "Waiting for the channel list"
	f.header.SetState(state)
	if got := texts(); !slices.Equal(got, []string{state.PausedReason}) {
		t.Errorf("tooltip under the pointer %v", got)
	}
	f.header.pausedButton.MouseOut()
	for _, button := range []*chatButton{f.header.pausedButton, f.header.shareButton, f.header.moreButton} {
		c.Focus(button)
		chatListTestPress(c, fyne.KeyEscape)
	}
	if f.escape != 3 {
		t.Errorf("escape %d times", f.escape)
	}
	state.Menu.ShareDisabled = true
	f.header.SetState(state)
	if !f.header.shareButton.Disabled() {
		t.Error("Share stays enabled while channels load")
	}
	// Without a chat nothing keeps the focus.
	c.Focus(f.header.moreButton)
	f.header.SetState(chatHeaderState{})
	if c.Focused() != nil {
		t.Errorf("focus on %v", c.Focused())
	}
}

func TestChatHeaderThemeWhileHidden(t *testing.T) {
	f := newChatHeaderFixture(t)
	f.header.SetState(chatHeaderTestStates()["paused"])
	f.header.Hide()
	nodesReviewTheme(theme.VariantLight)
	f.header.Show()
	want, _ := widgets.WindowColor(f.header.Theme(), widgets.WindowColorContent)
	text, _ := widgets.WindowColor(f.header.Theme(), widgets.WindowColorText)
	if widgets.IsDarkTheme(f.header.Theme()) || toNRGBA(f.header.background.FillColor) != toNRGBA(want) ||
		f.header.title.drawn.first != toNRGBA(text) {
		t.Error("the header kept the old colors")
	}
}

func chatHeaderTestPress() *desktop.MouseEvent {
	return &desktop.MouseEvent{Button: desktop.MouseButtonPrimary}
}

func TestChatHeaderCutTitle(t *testing.T) {
	f := newChatHeaderFixture(t)
	h := f.header
	texts := func() []string {
		var texts []string
		for _, object := range fynetest.LaidOutObjects(f.layer) {
			if label, ok := object.(*widget.Label); ok {
				texts = append(texts, label.Text)
			}
		}

		return texts
	}
	states := chatHeaderTestStates()
	h.SetState(states["channel"])
	if !h.titleHover.Visible() || h.titleHover.Size().Width != h.title.Size().Width {
		t.Fatalf("no hover over the cut title: %v", h.titleHover.Size())
	}
	h.titleHover.MouseIn(&desktop.MouseEvent{})
	if got := texts(); !slices.Equal(got, []string{states["channel"].Title}) {
		t.Errorf("tooltip %v", got)
	}
	h.titleHover.MouseOut()
	h.SetState(states["dm"])
	h.titleButton.MouseIn(&desktop.MouseEvent{})
	if got := texts(); !slices.Equal(got, []string{states["dm"].Title + "\nNode info"}) {
		t.Errorf("tooltip of the peer %v", got)
	}
	h.titleButton.MouseOut()
	// The narrowest paused header still shows the start of a title.
	h.SetState(states["paused"])
	f.window.Resize(fyne.NewSize(h.MinSize().Width, 200))
	if got := h.title.Size().Width; got < 50 {
		t.Errorf("title width %v", got)
	}
}

func TestChatHeaderLeave(t *testing.T) {
	for name, leave := range map[string]func(*chatHeaderBar){
		"Hide":  func(h *chatHeaderBar) { h.Hide() },
		"Leave": func(h *chatHeaderBar) { h.Leave() },
	} {
		f := newChatHeaderFixture(t)
		c := f.window.Canvas()
		f.header.SetState(chatHeaderStateFor(chatListFacts{Chat: domain.Chat{Key: "channel:0", Title: "Mesh"}}))
		c.Focus(f.header.shareButton)
		f.header.moreButton.MouseIn(&desktop.MouseEvent{})
		leave(f.header)
		if c.Focused() != nil || len(f.layer.Objects) != 0 {
			t.Errorf("%s: focus %v, tooltips %d", name, c.Focused(), len(f.layer.Objects))
		}
	}
}

// A theme change doesn't reach a widget outside the tree.
func TestChatHeaderShowOutsideTheTree(t *testing.T) {
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	h := newChatHeaderBar(chatHeaderEvents{}, nil)
	fynetest.WidgetRenderer(h)
	h.Hide()
	nodesReviewTheme(theme.VariantLight)
	h.Show()
	want, _ := widgets.WindowColor(h.Theme(), widgets.WindowColorContent)
	if toNRGBA(h.background.FillColor) != toNRGBA(want) {
		t.Errorf("fill %v", h.background.FillColor)
	}
}
