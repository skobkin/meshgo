package ui

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type chatComposerFixture struct {
	composer *chatComposer
	window   fyne.Window
	root     *fyne.Container
	layer    *fyne.Container

	compact                                  bool
	sent, changed, cancelled, replies, escps int
	shift                                    fyne.KeyModifier
}

func newChatComposerFixture(t *testing.T, width float32) *chatComposerFixture {
	t.Helper()
	stopIdleTimersAtEnd(t)
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	nodesRowTestApp(t)
	refreshFyneCacheClock()

	f := &chatComposerFixture{}
	layer := container.NewWithoutLayout()
	f.layer = layer
	f.composer = newChatComposer(chatComposerEvents{
		Prepare:     func(text string) preparedOutgoingText { return prepareOutgoingText(text, f.compact) },
		Send:        func() { f.sent++ },
		Changed:     func() { f.changed++ },
		CancelReply: func() { f.cancelled++ },
		Reply:       func() { f.replies++ },
		Escape:      func() { f.escps++ },
	}, widgets.NewHoverTooltipManager(layer))
	f.composer.entry.modifiers = func() fyne.KeyModifier { return f.shift }
	f.root = container.NewBorder(nil, f.composer, nil, nil, canvas.NewRectangle(nil))
	f.window = fynetest.NewTempWindow(t, container.NewStack(f.root, layer))
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(width, 500))
	f.composer.SetState(chatComposerState{CanType: true, CanSend: true})
	f.composer.Focus()

	return f
}

// settle does what the driver does for a changed minimum size: it lays out the
// parent.
func (f *chatComposerFixture) settle() { f.root.Refresh() }

// press is a key as the driver sends it. A held key repeats TypedKey only.
func (f *chatComposerFixture) press(name fyne.KeyName) {
	event := &fyne.KeyEvent{Name: name}
	f.composer.entry.KeyDown(event)
	f.composer.entry.TypedKey(event)
	f.composer.entry.KeyUp(event)
}

// assertScroll checks that no empty space is below the text and that the cursor
// is in view.
func (f *chatComposerFixture) assertScroll(t *testing.T, step string) {
	t.Helper()
	th := theme.DefaultTheme()
	line := fyne.MeasureText("M", th.Size(theme.SizeNameText), fyne.TextStyle{}).Height
	offset := f.scrolled(t)
	view := f.composer.entryHeight - 2*th.Size(theme.SizeNameInputBorder)
	cursor := f.composer.entry.CursorPosition().Y - offset
	row := f.composer.entry.CursorRow
	lines := f.entryLines()
	// entryLines has moved the cursor; only its row is of no use afterwards.
	f.composer.entry.CursorRow = row
	content := float32(lines)*line + 2*th.Size(theme.SizeNameInnerPadding)
	if most := max(content-view, 0); offset > most+0.5 || offset < 0 {
		t.Fatalf("%s: scrolled by %v, at most %v with %d lines", step, offset, most, lines)
	}
	if cursor < 0 || cursor+line > view+1 {
		t.Fatalf("%s: cursor at %v of %v, offset %v", step, cursor, view, offset)
	}
}

func (f *chatComposerFixture) sendEnabled() bool { return !f.composer.send.Disabled() }

// scrolled is how far the entry's own scroll has moved the text up.
func (f *chatComposerFixture) scrolled(t *testing.T) float32 {
	t.Helper()
	for _, object := range fynetest.WidgetRenderer(f.composer.entry).Objects() {
		if _, ok := object.(fyne.Scrollable); !ok {
			continue
		}
		if scroll, ok := object.(fyne.Widget); ok {
			return -fynetest.WidgetRenderer(scroll).Objects()[0].Position().Y
		}
	}
	t.Fatalf("the entry has no scroll")

	return 0
}

// entryLines is how many lines the entry itself has, told by its own cursor.
func (f *chatComposerFixture) entryLines() int {
	f.composer.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyPageDown})

	return f.composer.entry.CursorRow + 1
}

// measuredLines is how many lines the composer gives the entry room for.
func (f *chatComposerFixture) measuredLines() int {
	th := theme.DefaultTheme()
	line := fyne.MeasureText("M", th.Size(theme.SizeNameText), fyne.TextStyle{}).Height
	height := f.composer.entryHeight - 2*th.Size(theme.SizeNameInnerPadding)

	return int(math.Round(float64(height / line)))
}

func TestChatComposerCountsAndLimitsTheBytes(t *testing.T) {
	tests := []struct {
		name    string
		text    string
		counter string // empty if hidden
		color   fyne.ThemeColorName
		over    string
		sends   bool
	}{
		{name: "empty", text: ""},
		{name: "blank", text: " \n\t "},
		{name: "trimmed", text: "  hi \n", counter: "2 / 200 B", color: widgets.WindowColorMuted, sends: true},
		{name: "below warning", text: strings.Repeat("a", 179), counter: "179 / 200 B", color: widgets.WindowColorMuted, sends: true},
		{name: "warning", text: strings.Repeat("a", 180), counter: "180 / 200 B", color: widgets.WindowColorWarn, sends: true},
		{name: "199", text: strings.Repeat("a", 199), counter: "199 / 200 B", color: widgets.WindowColorWarn, sends: true},
		{name: "200", text: strings.Repeat("я", 100), counter: "200 / 200 B", color: widgets.WindowColorWarn, sends: true},
		{name: "201", text: strings.Repeat("я", 100) + "a", counter: "201 / 200 B", color: widgets.WindowColorBad, over: "1 byte over the limit"},
		{name: "204", text: strings.Repeat("я", 102), counter: "204 / 200 B", color: widgets.WindowColorBad, over: "4 bytes over the limit"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newChatComposerFixture(t, 500)
			f.composer.SetText(test.text)
			f.settle()
			c := f.composer

			if c.counter.Visible() != (test.counter != "") {
				t.Fatalf("counter visible: %v", c.counter.Visible())
			}
			if test.counter != "" && (c.counter.Text != test.counter || c.counter.ColorName != test.color) {
				t.Errorf("counter %q in %s", c.counter.Text, c.counter.ColorName)
			}
			if c.over.Visible() != (test.over != "") || (test.over != "" && c.over.Text != test.over) {
				t.Errorf("over limit line %q, visible %v", c.over.Text, c.over.Visible())
			}
			if (test.over != "") != (c.border == widgets.WindowColorBad) {
				t.Errorf("frame border %s", c.border)
			}
			if f.sendEnabled() != test.sends {
				t.Errorf("send enabled: %v", f.sendEnabled())
			}
			f.press(fyne.KeyReturn)
			if (f.sent == 1) != test.sends || c.Text() != test.text {
				t.Errorf("Enter sent %d times, text now %q", f.sent, c.Text())
			}
		})
	}
}

func TestChatComposerCountsWhatPrepareGives(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	text := strings.Repeat("а", 101) // Cyrillic, with a Latin homoglyph
	f.composer.SetText(text)
	if f.composer.counter.Text != "202 / 200 B" || f.sendEnabled() {
		t.Fatalf("plain: %q", f.composer.counter.Text)
	}

	f.compact = true
	f.composer.Recount()
	if f.composer.counter.Text != "101 / 200 B" || !f.sendEnabled() || f.composer.over.Visible() {
		t.Fatalf("compact: %q", f.composer.counter.Text)
	}
	if f.composer.Text() != text {
		t.Fatalf("the text was rewritten")
	}

	f.compact = false
	f.composer.Recount()
	if f.composer.counter.Text != "202 / 200 B" || f.sendEnabled() || !f.composer.over.Visible() {
		t.Fatalf("plain again: %q", f.composer.counter.Text)
	}
}

func TestChatComposerEnterChecksTheSettingAgain(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.compact = true
	f.composer.SetText(strings.Repeat("а", 101))
	f.compact = false

	f.press(fyne.KeyEnter)

	if f.sent != 0 || f.sendEnabled() {
		t.Fatalf("sent %d, although the text got too long", f.sent)
	}
}

func TestChatComposerSendsByStateOnly(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("hello")
	f.composer.SetState(chatComposerState{CanType: true})

	f.press(fyne.KeyReturn)
	fynetest.Tap(f.composer.send)
	if f.sent != 0 || f.sendEnabled() {
		t.Fatalf("sent %d while sending is off", f.sent)
	}

	f.composer.SetState(chatComposerState{CanType: true, CanSend: true})
	fynetest.Tap(f.composer.send)
	if f.sent != 1 {
		t.Fatalf("sent %d by the button", f.sent)
	}
	if f.window.Canvas().Focused() != fyne.Focusable(f.composer.entry) {
		t.Fatalf("expected the focus back on the entry, got %T", f.window.Canvas().Focused())
	}
}

func TestChatComposerEnterSendsAndShiftEnterBreaksTheLine(t *testing.T) {
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter} {
		f := newChatComposerFixture(t, 500)
		fynetest.Type(f.composer.entry, "ab")

		f.press(key)
		if f.sent != 1 || f.composer.Text() != "ab" {
			t.Fatalf("%s: sent %d, text %q", key, f.sent, f.composer.Text())
		}

		// The real driver tells the entry about Shift too.
		f.shift = fyne.KeyModifierShift
		f.composer.entry.KeyDown(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
		f.press(key)
		f.composer.entry.KeyUp(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
		fynetest.Type(f.composer.entry, "c")
		if f.sent != 1 || f.composer.Text() != "ab\nc" {
			t.Fatalf("Shift+%s: sent %d, text %q", key, f.sent, f.composer.Text())
		}
	}
}

func TestChatComposerShiftEnterReplacesTheSelection(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("abc")
	f.composer.entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	f.shift = fyne.KeyModifierShift

	f.press(fyne.KeyReturn)

	if f.composer.Text() != "\n" {
		t.Fatalf("text %q", f.composer.Text())
	}
}

func TestChatComposerTabLeavesTheEntry(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	fynetest.Type(f.composer.entry, "a")
	if f.composer.entry.AcceptsTab() {
		t.Fatalf("the entry takes Tab")
	}
	f.press(fyne.KeyTab)
	if f.composer.Text() != "a" {
		t.Fatalf("Tab was typed: %q", f.composer.Text())
	}

	f.window.Canvas().FocusNext()
	if f.window.Canvas().Focused() != fyne.Focusable(f.composer.send) {
		t.Fatalf("expected the send button next, got %T", f.window.Canvas().Focused())
	}
}

func TestChatComposerShortcuts(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	clipboard := fyne.CurrentApp().Clipboard()
	focused := func() fyne.Shortcutable {
		s, ok := f.window.Canvas().Focused().(fyne.Shortcutable)
		if !ok {
			t.Fatalf("no shortcutable focus")
		}

		return s
	}
	fynetest.Type(f.composer.entry, "word")

	focused().TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})
	if f.replies != 1 {
		t.Fatalf("Ctrl+R gave %d replies", f.replies)
	}
	focused().TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierAlt})
	if f.replies != 1 {
		t.Fatalf("Alt+R is not a reply")
	}
	focused().TypedShortcut(&fyne.ShortcutSelectAll{})
	focused().TypedShortcut(&fyne.ShortcutCopy{Clipboard: clipboard})
	if clipboard.Content() != "word" {
		t.Fatalf("copied %q", clipboard.Content())
	}
	focused().TypedShortcut(&fyne.ShortcutCut{Clipboard: clipboard})
	if f.composer.Text() != "" {
		t.Fatalf("cut left %q", f.composer.Text())
	}
	focused().TypedShortcut(&fyne.ShortcutUndo{})
	if f.composer.Text() != "word" {
		t.Fatalf("undo gave %q", f.composer.Text())
	}
	focused().TypedShortcut(&fyne.ShortcutSelectAll{})
	clipboard.SetContent("other")
	focused().TypedShortcut(&fyne.ShortcutPaste{Clipboard: clipboard})
	if f.composer.Text() != "other" {
		t.Fatalf("paste gave %q", f.composer.Text())
	}
}

func TestChatComposerPastesCRLFAsLineBreaks(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	clipboard := fyne.CurrentApp().Clipboard()
	clipboard.SetContent("one\r\ntwo\rthree\nfour")

	f.composer.entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: clipboard})
	f.settle()

	if f.composer.Text() != "one\ntwo\nthree\nfour" {
		t.Fatalf("pasted %q", f.composer.Text())
	}
	if f.composer.counter.Text != "18 / 200 B" || f.measuredLines() != 4 || f.sent != 0 {
		t.Fatalf("counter %q, %d lines, %d sends", f.composer.counter.Text, f.measuredLines(), f.sent)
	}
}

func TestChatComposerEscape(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("x")
	f.composer.SetReply(&chatComposerReply{Sender: "A", Text: "b", Available: true})

	f.press(fyne.KeyEscape)
	for _, button := range []*chatButton{f.composer.send, f.composer.strip.cancel} {
		event := &fyne.KeyEvent{Name: fyne.KeyEscape}
		button.KeyDown(event)
		button.TypedKey(event)
	}

	if f.escps != 3 {
		t.Fatalf("escape %d times", f.escps)
	}
}

func TestChatComposerWithoutTyping(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	before := f.changed
	f.composer.SetText("draft")
	if f.changed != before+1 {
		t.Fatalf("SetText reported %d changes", f.changed-before)
	}

	f.composer.SetState(chatComposerState{CanSend: true})
	if f.window.Canvas().Focused() != nil {
		t.Fatalf("the disabled entry kept the focus")
	}
	f.composer.Focus()
	if f.window.Canvas().Focused() != nil || f.composer.Text() != "draft" || f.sendEnabled() {
		t.Fatalf("focus %v, text %q, send %v", f.window.Canvas().Focused(), f.composer.Text(), f.sendEnabled())
	}
	f.press(fyne.KeyReturn)
	if f.sent != 0 {
		t.Fatalf("sent from a disabled composer")
	}

	f.composer.SetState(chatComposerState{CanType: true, CanSend: true})
	f.composer.Focus()
	if f.window.Canvas().Focused() != fyne.Focusable(f.composer.entry) || !f.sendEnabled() {
		t.Fatalf("not enabled again")
	}
}

func TestChatComposerHiddenKeepsNoFocus(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.Hide()
	if f.window.Canvas().Focused() != nil {
		t.Fatalf("focus %T", f.window.Canvas().Focused())
	}
	f.composer.Focus()
	if f.window.Canvas().Focused() != nil {
		t.Fatalf("a hidden composer took the focus")
	}
}

func TestChatComposerFrameShowsFocus(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	if f.composer.border != widgets.WindowColorFocusBorder {
		t.Fatalf("focused: %s", f.composer.border)
	}
	f.window.Canvas().Unfocus()
	if f.composer.border != widgets.WindowColorDivider {
		t.Fatalf("unfocused: %s", f.composer.border)
	}
}

func TestChatComposerGrowsToFiveLines(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.settle()
	one := f.composer.MinSize().Height
	if f.composer.frame.Size().Height != chatComposerFrameHeight {
		t.Fatalf("one line frame %v", f.composer.frame.Size())
	}

	f.shift = fyne.KeyModifierShift
	heights := []float32{one}
	for range 7 {
		f.press(fyne.KeyReturn)
		f.settle()
		height := f.composer.MinSize().Height
		if f.composer.Size().Height != height {
			t.Fatalf("the parent did not lay out: %v, minimum %v", f.composer.Size(), height)
		}
		if f.composer.Position().Y+height != f.root.Size().Height {
			t.Fatalf("not at the bottom")
		}
		// The cursor stays in view.
		cursor := f.composer.entry.CursorPosition().Y - f.scrolled(t)
		if cursor < 0 || cursor > f.composer.entryHeight-20 {
			t.Fatalf("cursor at %v in an entry of %v", cursor, f.composer.entryHeight)
		}
		// Up to five lines, all of them are shown.
		if len(heights) < chatComposerMaxLines && f.scrolled(t) != 0 {
			t.Fatalf("scrolled by %v with %d lines", f.scrolled(t), len(heights)+1)
		}
		heights = append(heights, height)
	}
	for i := 1; i <= 4; i++ {
		if heights[i] <= heights[i-1] {
			t.Fatalf("no growth at line %d: %v", i+1, heights)
		}
	}
	if heights[5] != heights[4] || heights[7] != heights[4] {
		t.Fatalf("growth past five lines: %v", heights)
	}

	f.composer.SetText("")
	f.settle()
	if f.composer.MinSize().Height != one || f.composer.Size().Height != one {
		t.Fatalf("did not shrink: %v, was %v", f.composer.MinSize().Height, one)
	}
}

func TestChatComposerShowsTheFirstLineAfterGrowing(t *testing.T) {
	f := newChatComposerFixture(t, 300)
	for range 20 {
		fynetest.Type(f.composer.entry, "ab ")
		f.settle()
	}
	if offset := f.scrolled(t); offset != 0 {
		t.Fatalf("the first line is scrolled away by %v", offset)
	}
	if lines := f.entryLines(); lines < 2 || lines > chatComposerMaxLines || f.measuredLines() != lines {
		t.Fatalf("%d lines, %d measured", lines, f.measuredLines())
	}
}

func TestChatComposerLinesMatchTheEntry(t *testing.T) {
	texts := map[string]string{
		"words":      strings.Repeat("word and ", 12),
		"long token": strings.Repeat("a", 90),
		"url":        "see https://example.org/long-path-for-testing-without-spaces ok",
		"cyrillic":   strings.Repeat("связь в центре ", 6),
		"cjk":        strings.Repeat("こんにちは", 12),
		"emoji":      strings.Repeat("ok 👍", 20),
		"spaces":     "a" + strings.Repeat(" ", 80) + "b",
		"breaks":     "a\n\nb\n",
	}
	for name, text := range texts {
		t.Run(name, func(t *testing.T) {
			f := newChatComposerFixture(t, 280)
			runes := []rune(text)
			// Every length, so that each wrap boundary is crossed.
			for i := 1; i <= len(runes); i++ {
				f.composer.SetText(string(runes[:i]))
				got := f.entryLines()
				if want := min(got, chatComposerMaxLines); f.measuredLines() != want {
					t.Fatalf("%q: %d lines measured, the entry has %d", string(runes[:i]), f.measuredLines(), got)
				}
				f.assertScroll(t, string(runes[:i]))
			}
		})
	}
}

func TestChatComposerRewrapsWithTheWidth(t *testing.T) {
	f := newChatComposerFixture(t, 700)
	f.composer.SetText(strings.Repeat("some words here ", 6))
	f.settle()
	wide := f.composer.MinSize().Height

	f.window.Resize(fyne.NewSize(350, 500))
	f.settle()
	narrow := f.composer.MinSize().Height
	if narrow <= wide {
		t.Fatalf("narrow %v, wide %v", narrow, wide)
	}
	for range 3 {
		f.settle()
		if f.composer.MinSize().Height != narrow || f.composer.Size().Height != narrow {
			t.Fatalf("not stable: %v", f.composer.MinSize().Height)
		}
	}
	if lines := f.entryLines(); f.measuredLines() != min(lines, chatComposerMaxLines) {
		t.Fatalf("%d lines measured, the entry has %d", f.measuredLines(), lines)
	}

	f.window.Resize(fyne.NewSize(700, 500))
	f.settle()
	if f.composer.MinSize().Height != wide {
		t.Fatalf("wide again %v, was %v", f.composer.MinSize().Height, wide)
	}
}

func TestChatComposerCounterDoesNotRewrap(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	width := f.composer.override.Size().Width
	f.composer.SetText("x")
	f.settle()
	if f.composer.override.Size().Width != width {
		t.Fatalf("width %v, was %v", f.composer.override.Size().Width, width)
	}
}

func TestChatComposerReplyStrip(t *testing.T) {
	f := newChatComposerFixture(t, 420)
	f.settle()
	plain := f.composer.MinSize().Height

	f.composer.SetReply(&chatComposerReply{
		SenderID:  "!ec09129d",
		Sender:    strings.Repeat("Long Name ", 12),
		Text:      strings.Repeat("first line\nsecond ", 10),
		Available: true,
	})
	f.settle()
	strip := f.composer.strip
	if !strip.Visible() || f.composer.MinSize().Height <= plain {
		t.Fatalf("no strip")
	}
	if strip.sender.ColorName != widgets.ChatAuthorColor("!ec09129d") {
		t.Errorf("sender color %s", strip.sender.ColorName)
	}
	if strings.Contains(strip.text.Text, "\n") || !strings.Contains(strip.tip(), "second") {
		t.Errorf("shown %q", strip.text.Text)
	}
	if strip.sender.Size().Width > strip.Size().Width/2 || strip.text.Size().Width <= 0 {
		t.Errorf("sender %v, text %v of %v", strip.sender.Size(), strip.text.Size(), strip.Size())
	}

	strip.MouseIn(&desktop.MouseEvent{})
	if len(f.layer.Objects) != 1 {
		t.Fatalf("no tooltip on the strip")
	}
	strip.MouseOut()
	if len(f.layer.Objects) != 0 {
		t.Fatalf("the tooltip stayed")
	}

	f.window.Canvas().Focus(strip.cancel)
	fynetest.Tap(strip.cancel)
	if f.cancelled != 1 || f.window.Canvas().Focused() != fyne.Focusable(f.composer.entry) {
		t.Fatalf("cancelled %d, focus %T", f.cancelled, f.window.Canvas().Focused())
	}

	strip.MouseIn(&desktop.MouseEvent{})
	f.composer.Hide()
	if len(f.layer.Objects) != 0 {
		t.Fatalf("the tooltip outlived the composer")
	}
	f.composer.Show()

	f.window.Canvas().Focus(strip.cancel)
	strip.MouseIn(&desktop.MouseEvent{})
	f.composer.SetReply(nil)
	if len(f.layer.Objects) != 0 {
		t.Fatalf("the tooltip outlived the strip")
	}
	f.settle()
	if strip.Visible() || f.composer.MinSize().Height != plain || f.window.Canvas().Focused() != nil {
		t.Fatalf("strip left: height %v, focus %T", f.composer.MinSize().Height, f.window.Canvas().Focused())
	}

	f.composer.SetReply(&chatComposerReply{Text: "ignored"})
	if strip.text.Text != chatComposerUnavailable || strip.sender.ColorName != widgets.WindowColorMuted {
		t.Fatalf("unavailable original: %q", strip.text.Text)
	}
}

func chatComposerTestLines(count int) string {
	lines := make([]string, count)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i+1)
	}

	return strings.Join(lines, "\n")
}

func TestChatComposerShrinkingTextIsNotLeftScrolled(t *testing.T) {
	for _, focused := range []bool{true, false} {
		f := newChatComposerFixture(t, 500)
		if !focused {
			f.window.Canvas().Unfocus()
		}
		for from := 1; from <= 12; from++ {
			for to := 1; to <= from; to++ {
				step := fmt.Sprintf("SetText %d to %d, focused %v", from, to, focused)
				f.composer.SetText(chatComposerTestLines(from))
				f.settle()
				f.composer.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyPageDown})
				f.composer.SetText(chatComposerTestLines(to))
				f.settle()
				f.assertScroll(t, step)
			}
		}
	}
}

func TestChatComposerEditsAreNotLeftScrolled(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	clipboard := fyne.CurrentApp().Clipboard()
	entry := f.composer.entry
	shortcut := func(step string, s fyne.Shortcut) {
		t.Helper()
		entry.TypedShortcut(s)
		f.settle()
		f.assertScroll(t, step)
	}
	// Seven lines, of which the last two are cut.
	f.composer.SetText(chatComposerTestLines(7))
	f.settle()
	f.composer.entry.TypedKey(&fyne.KeyEvent{Name: fyne.KeyPageDown})
	f.shift = fyne.KeyModifierShift
	entry.KeyDown(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	for _, key := range []fyne.KeyName{fyne.KeyUp, fyne.KeyUp} {
		entry.TypedKey(&fyne.KeyEvent{Name: key})
	}
	entry.KeyUp(&fyne.KeyEvent{Name: desktop.KeyShiftLeft})
	f.shift = 0

	shortcut("cut", &fyne.ShortcutCut{Clipboard: clipboard})
	if lines := f.entryLines(); lines != 5 {
		t.Fatalf("cut left %d lines", lines)
	}
	shortcut("undo", &fyne.ShortcutUndo{})
	shortcut("redo", &fyne.ShortcutRedo{})
	shortcut("undo again", &fyne.ShortcutUndo{})
	for i := range 30 {
		f.press(fyne.KeyBackspace)
		f.settle()
		f.assertScroll(t, "backspace "+strconv.Itoa(i))
	}
}

func TestChatComposerHeldEnterSendsOnce(t *testing.T) {
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter} {
		f := newChatComposerFixture(t, 500)
		f.composer.SetText("hi")
		entry := f.composer.entry
		event := &fyne.KeyEvent{Name: key}

		entry.KeyDown(event)
		for range 4 {
			entry.TypedKey(event)
		}
		entry.KeyUp(event)
		if f.sent != 1 {
			t.Fatalf("%s held: sent %d", key, f.sent)
		}

		f.press(key)
		if f.sent != 2 {
			t.Fatalf("%s again: sent %d", key, f.sent)
		}
	}
}

func TestChatComposerEnterPressedElsewhereSendsNothing(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("draft")
	f.composer.SetReply(&chatComposerReply{Sender: "A", Text: "b", Available: true})
	entry := f.composer.entry
	cancel := f.composer.strip.cancel
	event := &fyne.KeyEvent{Name: fyne.KeyReturn}

	// Return on Cancel reply gives the focus to the entry; the key repeats.
	f.window.Canvas().Focus(cancel)
	cancel.KeyDown(event)
	cancel.TypedKey(event)
	if f.window.Canvas().Focused() != fyne.Focusable(entry) {
		t.Fatalf("focus %T", f.window.Canvas().Focused())
	}
	entry.TypedKey(event)
	entry.TypedKey(event)
	entry.KeyUp(event)
	if f.sent != 0 {
		t.Fatalf("sent %d for a press which began elsewhere", f.sent)
	}

	// Losing the focus disarms too.
	entry.KeyDown(event)
	f.window.Canvas().Unfocus()
	f.composer.Focus()
	entry.TypedKey(event)
	if f.sent != 0 || f.composer.Text() != "draft" {
		t.Fatalf("sent %d, text %q", f.sent, f.composer.Text())
	}
}

func TestChatComposerHiddenTakesNoKeys(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("draft")
	f.composer.SetReply(&chatComposerReply{Sender: "A", Text: "b", Available: true})
	// Under a dialog the composer can't take the focus back.
	over := widget.NewModalPopUp(widget.NewLabel("dialog"), f.window.Canvas())
	over.Show()
	f.composer.Hide()
	over.Hide()
	entry := f.composer.entry
	if f.window.Canvas().Focused() != fyne.Focusable(entry) {
		t.Fatalf("expected the focus left on the hidden entry, got %T", f.window.Canvas().Focused())
	}

	f.press(fyne.KeyReturn)
	f.press(fyne.KeyEscape)
	f.press(fyne.KeyBackspace)
	entry.TypedRune('x')
	entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyR, Modifier: fyne.KeyModifierControl})
	entry.TypedShortcut(&fyne.ShortcutSelectAll{})
	entry.TypedShortcut(&fyne.ShortcutPaste{Clipboard: fyne.CurrentApp().Clipboard()})
	for _, button := range []*chatButton{f.composer.send, f.composer.strip.cancel} {
		event := &fyne.KeyEvent{Name: fyne.KeyReturn}
		button.KeyDown(event)
		button.TypedKey(event)
	}

	if f.sent != 0 || f.escps != 0 || f.replies != 0 || f.cancelled != 0 || f.composer.Text() != "draft" {
		t.Fatalf("sent %d, escape %d, replies %d, cancelled %d, text %q",
			f.sent, f.escps, f.replies, f.cancelled, f.composer.Text())
	}
}

func TestChatComposerStateRedrawsTheFrame(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	over := widget.NewModalPopUp(widget.NewLabel("dialog"), f.window.Canvas())
	over.Show()
	f.composer.SetState(chatComposerState{})
	if f.composer.border != widgets.WindowColorDivider {
		t.Fatalf("disabled under a dialog: %s", f.composer.border)
	}
	f.composer.SetState(chatComposerState{CanType: true})
	over.Hide()
	if f.window.Canvas().Focused() != fyne.Focusable(f.composer.entry) {
		t.Fatalf("focus %T", f.window.Canvas().Focused())
	}
	if f.composer.border != widgets.WindowColorFocusBorder {
		t.Fatalf("enabled with the focus: %s", f.composer.border)
	}
}

func TestChatComposerGaps(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetReply(&chatComposerReply{Sender: "A", Text: "b", Available: true})
	f.settle()
	strip, frame := f.composer.strip, f.composer.frame
	if gap := frame.Position().Y - strip.Position().Y - strip.Size().Height; gap != 14 {
		t.Fatalf("strip to frame %v", gap)
	}
}

func TestChatComposerLongSenderGetsTheFreeRoom(t *testing.T) {
	f := newChatComposerFixture(t, 420)
	name := strings.Repeat("Long Name ", 3)
	f.composer.SetReply(&chatComposerReply{Sender: name, Text: "ok", Available: true})
	f.settle()
	strip := f.composer.strip
	natural := fyne.MeasureText(name, theme.DefaultTheme().Size(theme.SizeNameText)-1, strip.sender.Style).Width
	if natural <= strip.Size().Width/2 || natural >= strip.Size().Width-120 {
		t.Fatalf("the name of %v doesn't try this in %v", natural, strip.Size().Width)
	}
	if strip.sender.Size().Width < natural {
		t.Fatalf("name cut to %v of %v although the text is short", strip.sender.Size().Width, natural)
	}
}

// chatComposerTestSame reports whether two colors are drawn alike.
func chatComposerTestSame(a, b color.Color) bool {
	x, y := toNRGBA(a), toNRGBA(b)
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 2 }

	return near(x.R, y.R) && near(x.G, y.G) && near(x.B, y.B)
}

// The entry draws a border of its own, which must not show inside the frame.
// The painters place its stroke differently, so the whole edge is covered with
// plain filled rectangles, and the frame's border is drawn over those.
func TestChatComposerCoversTheEntryBorder(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("a\nb")
	f.settle()
	input := nodeThemeColor(theme.Current(), widgets.ChatColorInput)
	at, size := f.composer.override.Position(), f.composer.override.Size()
	covered := func(x, y float32) {
		t.Helper()
		point := at.AddXY(x, y)
		for _, strip := range f.composer.covers {
			end := strip.Position().Add(strip.Size())
			if strip.Visible() && strip.FillColor == input && strip.CornerRadius == 0 && strip.StrokeWidth == 0 &&
				point.X >= strip.Position().X && point.X < end.X && point.Y >= strip.Position().Y && point.Y < end.Y {
				return
			}
		}
		t.Fatalf("%v,%v of the entry of %v is bare", x, y, size)
	}
	// The border and its rounded corners reach this far in.
	for d := float32(0); d < 3.5; d += 0.5 {
		for x := float32(0); x < size.Width; x++ {
			covered(x, d)
			covered(x, size.Height-0.5-d)
		}
		for y := float32(0); y < size.Height; y++ {
			covered(d, y)
			covered(size.Width-0.5-d, y)
		}
	}
	// The text and the cursor, which begin half a unit before it, stay free.
	start := theme.Size(theme.SizeNameInnerPadding) - theme.Size(theme.SizeNameInputBorder)
	for _, free := range []fyne.Position{{X: start, Y: size.Height / 2}, {X: size.Width / 2, Y: start}} {
		point := at.Add(free)
		for _, strip := range f.composer.covers {
			from, end := strip.Position(), strip.Position().Add(strip.Size())
			if point.X >= from.X && point.X < end.X && point.Y >= from.Y && point.Y < end.Y {
				t.Errorf("the cover of %v at %v hides %v", strip.Size(), from, free)
			}
		}
	}
}

// The test painter draws the entry's border partly outside of the entry.
func TestChatComposerShowsNoEntryBorder(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("a\nb")
	f.settle()
	img := f.window.Canvas().Capture()
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(f.composer.frame)
	size := f.composer.frame.Size()
	input := nodeThemeColor(theme.Current(), widgets.ChatColorInput)
	// Down through the frame, inside its border and past the text and cursor.
	x := int(at.X + size.Width/2)
	for y := int(at.Y) + 2; y < int(at.Y+size.Height)-1; y++ {
		if !chatComposerTestSame(img.At(x, y), input) {
			t.Errorf("row %d of the frame at %v of %v is %v", y, at, size, img.At(x, y))
		}
	}
	objects := fynetest.WidgetRenderer(f.composer).Objects()
	if slices.Index(objects, fyne.CanvasObject(f.composer.outline)) < slices.Index(objects, fyne.CanvasObject(f.composer.covers[3])) {
		t.Errorf("the covers hide the frame's border")
	}
}

// chatComposerTestCursor finds the rectangle which the entry draws as cursor.
func chatComposerTestCursor(object fyne.CanvasObject, line float32) *canvas.Rectangle {
	switch o := object.(type) {
	case *canvas.Rectangle:
		if o.Visible() && o.Size().Height == line && o.Size().Width < 5 {
			return o
		}
	case *fyne.Container:
		for _, child := range o.Objects {
			if found := chatComposerTestCursor(child, line); found != nil {
				return found
			}
		}
	case fyne.Widget:
		for _, child := range fynetest.WidgetRenderer(o).Objects() {
			if found := chatComposerTestCursor(child, line); found != nil {
				return found
			}
		}
	}

	return nil
}

// Fyne takes the cursor's width from the input border and its color from the
// primary color, so neither may be given up to hide the border.
func TestChatComposerKeepsTheCursor(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	fynetest.Type(f.composer.entry, "a")
	th := theme.DefaultTheme()
	line := fyne.MeasureText("M", th.Size(theme.SizeNameText), fyne.TextStyle{}).Height
	cursor := chatComposerTestCursor(f.composer.entry, line)
	if cursor == nil {
		t.Fatalf("no cursor")
	}
	if cursor.Size().Width != th.Size(theme.SizeNameInputBorder) || cursor.Size().Width <= 0 {
		t.Errorf("cursor %v wide", cursor.Size().Width)
	}
	got := toNRGBA(cursor.FillColor)
	want := toNRGBA(theme.Color(theme.ColorNamePrimary))
	if got.A == 0 || got.R != want.R || got.G != want.G || got.B != want.B {
		t.Errorf("cursor %v, want %v", got, want)
	}
}

func TestChatComposerEnterPressedWhileHiddenSendsNothing(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("draft")
	entry := f.composer.entry
	event := &fyne.KeyEvent{Name: fyne.KeyReturn}
	over := widget.NewModalPopUp(widget.NewLabel("dialog"), f.window.Canvas())
	over.Show()
	f.composer.Hide()
	over.Hide()

	entry.KeyDown(event)
	entry.TypedKey(event)
	f.composer.Show()
	entry.TypedKey(event)
	if f.sent != 0 {
		t.Fatalf("sent %d", f.sent)
	}

	// Nor does a press from before it got hidden.
	entry.KeyUp(event)
	entry.KeyDown(event)
	over.Show()
	f.composer.Hide()
	over.Hide()
	f.composer.Show()
	entry.TypedKey(event)
	if f.sent != 0 {
		t.Fatalf("sent %d after hiding", f.sent)
	}
}

// The driver calls KeyDown for Return and then, with Ctrl held, gives the entry
// a shortcut. Releasing Ctrl first repeats the plain key.
func TestChatComposerCtrlEnterThenEnterSendsNothing(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("draft")
	event := &fyne.KeyEvent{Name: fyne.KeyReturn}

	f.composer.entry.KeyDown(event)
	f.composer.entry.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierControl})
	f.composer.entry.TypedKey(event)

	if f.sent != 0 || f.composer.Text() != "draft" {
		t.Fatalf("sent %d, text %q", f.sent, f.composer.Text())
	}
}

func TestChatComposerSpaceOnCancelReplyLeavesTheDraft(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText("draft")
	f.composer.SetReply(&chatComposerReply{Sender: "A", Text: "b", Available: true})
	f.window.Canvas().Focus(f.composer.strip.cancel)
	event := &fyne.KeyEvent{Name: fyne.KeySpace}

	// As the driver does: the character goes to what has the focus by then.
	focused := func() fyne.Focusable { return f.window.Canvas().Focused() }
	f.composer.strip.cancel.KeyDown(event)
	focused().TypedKey(event)
	focused().TypedRune(' ')

	if f.cancelled != 1 || f.composer.Text() != "draft" {
		t.Fatalf("cancelled %d, text %q", f.cancelled, f.composer.Text())
	}
	if focused() != fyne.Focusable(f.composer.entry) {
		t.Fatalf("focus %T", focused())
	}
}

func TestChatComposerThemeColors(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	base := theme.DefaultTheme()
	own := chatComposerTheme{}
	for name, want := range map[fyne.ThemeColorName]color.Color{
		theme.ColorNameInputBackground: color.Transparent,
		theme.ColorNameForeground:      nodeThemeColor(base, widgets.WindowColorText),
		theme.ColorNamePlaceHolder:     nodeThemeColor(base, widgets.WindowColorMuted),
		// The draft stays readable while it can't be typed.
		theme.ColorNameDisabled: nodeThemeColor(base, widgets.WindowColorMuted),
	} {
		if got := own.Color(name, theme.VariantDark); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	if f.composer.entry.Theme().Color(theme.ColorNameDisabled, theme.VariantDark) !=
		nodeThemeColor(base, widgets.WindowColorMuted) {
		t.Errorf("the entry doesn't use the composer's theme")
	}
}

type chatComposerTestVariant struct {
	fyne.Theme
	variant fyne.ThemeVariant
}

func (t chatComposerTestVariant) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	return t.Theme.Color(name, t.variant)
}

// A theme change while the composer is hidden shows when it comes back.
func TestChatComposerThemeChange(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	f.composer.SetText(strings.Repeat("a", 190))
	f.settle()
	f.composer.Hide()
	light := chatComposerTestVariant{theme.DefaultTheme(), theme.VariantLight}
	fynetest.ApplyTheme(t, light)
	f.composer.Show()
	f.settle()

	face := fynetest.WidgetRenderer(f.composer.frame).Objects()[0].(*canvas.Rectangle)
	if want := nodeThemeColor(light, widgets.ChatColorInput); face.FillColor != want {
		t.Errorf("frame %v, want %v", face.FillColor, want)
	}
	if cover := f.composer.covers[0]; cover.FillColor != nodeThemeColor(light, widgets.ChatColorInput) {
		t.Errorf("cover %v", cover.FillColor)
	}
	counter := fynetest.WidgetRenderer(f.composer.counter).Objects()[0].(*canvas.Text)
	if want := toNRGBA(nodeThemeColor(light, widgets.WindowColorWarn)); counter.Color != color.Color(want) {
		t.Errorf("counter %v, want %v", counter.Color, want)
	}
}

// A held Escape must not go on from a closed pop-up to the reply and the chat.
func TestChatComposerEscapeOncePerPress(t *testing.T) {
	f := newChatComposerFixture(t, 500)
	entry := f.composer.entry
	event := &fyne.KeyEvent{Name: fyne.KeyEscape}

	// Repeats of a key pressed elsewhere come without KeyDown.
	entry.TypedKey(event)
	if f.escps != 0 {
		t.Fatalf("escape without a press: %d", f.escps)
	}
	entry.KeyDown(event)
	entry.TypedKey(event)
	entry.TypedKey(event)
	if f.escps != 1 {
		t.Fatalf("held: %d", f.escps)
	}
	entry.KeyUp(event)

	// Losing the focus ends the press.
	entry.KeyDown(event)
	f.window.Canvas().Unfocus()
	f.window.Canvas().Focus(entry)
	entry.TypedKey(event)
	if f.escps != 1 {
		t.Fatalf("after losing the focus: %d", f.escps)
	}
}
