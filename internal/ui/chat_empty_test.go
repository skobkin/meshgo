package ui

import (
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func chatEmptyTestLines(t *testing.T, object fyne.Widget) []*canvas.Text {
	t.Helper()
	var lines []*canvas.Text
	for _, o := range fynetest.WidgetRenderer(object).Objects() {
		if text, ok := o.(*canvas.Text); ok {
			lines = append(lines, text)
		}
	}

	return lines
}

func chatEmptyTestText(lines []*canvas.Text) string {
	var texts []string
	for _, line := range lines {
		texts = append(texts, line.Text)
	}

	return strings.Join(texts, " ")
}

func TestChatEmptyHint(t *testing.T) {
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	hint := newChatEmptyHint()
	for _, kind := range []chatEmptyKind{chatEmptyNoSelection, chatEmptyNoChats, chatEmptyNoMessages} {
		hint.SetKind(kind)
		hint.Resize(fyne.NewSize(160, 300))
		fynetest.WidgetRenderer(hint).Layout(hint.Size())
		lines := chatEmptyTestLines(t, hint)
		if got := chatEmptyTestText(lines); got != kind.text() {
			t.Errorf("%d: %q", kind, got)
		}
		middle := (lines[0].Position().Y + lines[len(lines)-1].Position().Y + lines[0].Size().Height) / 2
		if middle < 149 || middle > 151 {
			t.Errorf("%d: centred at %v", kind, middle)
		}
	}
	kinds := []string{chatEmptyNoSelection.text(), chatEmptyNoChats.text()}
	if !slices.Contains(kinds, "Select a chat") {
		t.Errorf("hints %v", kinds)
	}
}

func TestChatEmptyReadOnly(t *testing.T) {
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	notice := newChatEmptyReadOnly()
	renderer := fynetest.WidgetRenderer(notice)
	notice.Resize(fyne.NewSize(600, 54))
	if got := notice.MinSize(); got.Height != 54 || len(chatEmptyTestLines(t, notice)) != 1 {
		t.Errorf("wide: %v", got)
	}
	notice.Resize(fyne.NewSize(220, 54))
	renderer.Layout(notice.Size())
	lines := chatEmptyTestLines(t, notice)
	if len(lines) < 3 || notice.MinSize().Height <= 54 || chatEmptyTestText(lines) != removedChannelNotice {
		t.Errorf("narrow: %d lines, %v", len(lines), notice.MinSize())
	}
	nodesReviewTheme(theme.VariantLight)
	notice.Hide()
	notice.Show()
	want, _ := widgets.WindowColor(notice.Theme(), widgets.WindowColorMuted)
	if toNRGBA(chatEmptyTestLines(t, notice)[0].Color) != toNRGBA(want) {
		t.Error("kept the old color")
	}
}

// A theme change doesn't reach a widget outside the tree.
func TestChatEmptyShowOutsideTheTree(t *testing.T) {
	fynetest.NewTempApp(t).Settings().SetTheme(theme.DefaultTheme())
	hint, notice := newChatEmptyHint(), newChatEmptyReadOnly()
	for _, object := range []fyne.Widget{hint, notice} {
		fynetest.WidgetRenderer(object)
		object.Resize(fyne.NewSize(400, 100))
		object.Hide()
	}
	nodesReviewTheme(theme.VariantLight)
	want, _ := widgets.WindowColor(theme.Current(), widgets.WindowColorMuted)
	for _, object := range []fyne.Widget{hint, notice} {
		object.Show()
		if toNRGBA(chatEmptyTestLines(t, object)[0].Color) != toNRGBA(want) {
			t.Errorf("%T kept the old color", object)
		}
	}
	for _, object := range fynetest.WidgetRenderer(notice).Objects() {
		if icon, ok := object.(*nodeGlyphIcon); ok && icon.Size() != fyne.NewSquareSize(19) {
			t.Errorf("icon %v", icon.Size())
		}
	}
}
