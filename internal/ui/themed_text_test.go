package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestTruncateText(t *testing.T) {
	fynetest.NewTempApp(t)
	style := fyne.TextStyle{Bold: true}
	for _, text := range []string{"", "a", "Alik's Meshpocket V2", "  spaced   out   name  ", "Ереван Ω μ 📡📡 node", "👨‍👩‍👧‍👦 family node"} {
		full := fyne.MeasureText(text, 14, style).Width
		ends := graphemeEnds(text)
		for width := float32(0); width <= full+2; width++ {
			got := truncateText(text, width, 14, style)
			want := text
			if full > width {
				// The longest beginning of whole characters that fits.
				want = "…"
				for _, end := range ends[:len(ends)-1] {
					short := strings.TrimRight(text[:end], " ") + "…"
					if fyne.MeasureText(short, 14, style).Width <= width {
						want = short
					}
				}
			}
			if got != want {
				t.Fatalf("%q at %v: got %q, want %q", text, width, got, want)
			}
		}
	}
}

func TestThemedTextResolvesWindowColorNames(t *testing.T) {
	fynetest.NewTempApp(t)
	want, ok := widgets.WindowColor(theme.Current(), widgets.WindowColorWarn)
	if !ok {
		t.Fatalf("expected a window color")
	}
	text := newThemedText("loading", widgets.WindowColorWarn)
	drawn, ok := fynetest.TempWidgetRenderer(t, text).Objects()[0].(*canvas.Text)
	if !ok || drawn.Color != toNRGBA(want) {
		t.Fatalf("expected the window color %v, got %+v", want, drawn)
	}
}

// A joined emoji is narrower than its parts, so a longer text can fit where a
// shorter one doesn't.
func TestTruncateTextKeepsJoinedEmoji(t *testing.T) {
	fynetest.NewTempApp(t)
	const family = "👨‍👩‍👧‍👦"
	if got := truncateText(family+" family node", 26, 14, fyne.TextStyle{}); got != family+"…" {
		t.Errorf("got %q", got)
	}
}

func TestTruncateTextDoesNotCutACharacterApart(t *testing.T) {
	fynetest.NewTempApp(t)
	const flag = "🇷🇸"
	text := strings.Repeat(flag, 6)
	for width := float32(0); width < fyne.MeasureText(text, 14, fyne.TextStyle{}).Width; width++ {
		got := strings.TrimSuffix(truncateText(text, width, 14, fyne.TextStyle{}), textEllipsis)
		if strings.Count(got, flag)*len(flag) != len(got) {
			t.Fatalf("half a flag at %v: %q", width, got)
		}
	}
}

func themedTextDrawn(t *testing.T, text *themedText) *canvas.Text {
	t.Helper()
	drawn, ok := fynetest.TempWidgetRenderer(t, text).Objects()[0].(*canvas.Text)
	if !ok {
		t.Fatal("unexpected themed text object")
	}

	return drawn
}

func TestThemedTextTruncatesToItsWidth(t *testing.T) {
	fynetest.NewTempApp(t)
	text := newThemedText("A rather long node name", "")
	text.Truncate = true
	drawn := themedTextDrawn(t, text)
	min := text.MinSize()
	text.Resize(fyne.NewSize(60, min.Height))

	if !strings.HasSuffix(drawn.Text, "…") || drawn.MinSize().Width > 60 {
		t.Fatalf("not cut to the width: %q", drawn.Text)
	}
	text.SetText("Another, even longer name of a node")
	if text.MinSize() != min {
		t.Errorf("min size follows the text: %v, was %v", text.MinSize(), min)
	}
	text.Resize(fyne.NewSize(500, min.Height))
	if drawn.Text != text.Text {
		t.Errorf("not restored when wide: %q", drawn.Text)
	}
}

func TestThemedTextWithoutTruncationSizesToText(t *testing.T) {
	fynetest.NewTempApp(t)
	text := newThemedText("ab", theme.ColorNameError)
	drawn := themedTextDrawn(t, text)
	narrow := text.MinSize().Width
	text.SetText("abcdefgh")

	if drawn.Text != "abcdefgh" || text.MinSize().Width <= narrow {
		t.Errorf("text %q, width %v after %v", drawn.Text, text.MinSize().Width, narrow)
	}
}
