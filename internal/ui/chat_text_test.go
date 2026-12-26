package ui

import (
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
)

func TestWrapChatText(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	const size = float32(14)
	var style fyne.TextStyle
	width := func(text string) float32 { return fyne.MeasureText(text, size, style).Width }
	family := "👨‍👩‍👧"

	tests := []struct {
		name  string
		text  string
		width float32
		want  []string
	}{
		{name: "fits", text: "short text", width: 500, want: []string{"short text"}},
		{name: "empty", text: "", width: 100, want: []string{""}},
		{name: "line breaks are kept", text: "a\r\nb\n\nc\rd", width: 500, want: []string{"a", "b", "", "c", "d"}},
		{name: "line separator", text: "one\u2028two", width: width("one\u2028tw"), want: []string{"one", "two"}},
		{name: "other line breaks in a wide line", text: "a\u2028b\u0085c\vd\fe\u2029f", width: 500, want: []string{"a", "b", "c", "d", "e", "f"}},
		{name: "spaces before a word which doesn't fit", text: "    wwwwwwww", width: width("wwwwwwww"), want: []string{"wwwwwwww"}},
		{name: "spaces before a split word", text: "  wwww", width: width("www"), want: []string{"www", "w"}},
		{name: "mention stays whole", text: "hello @!ec09129d", width: width("@!ec09129d") + 0.5, want: []string{"hello", "@!ec09129d"}},
		{name: "mention in a long token", text: "(@!ec09129d)", width: width("@!ec09129d") + 0.5, want: []string{"(", "@!ec09129d", ")"}},
		{name: "between words", text: "one two three", width: width("one two"), want: []string{"one two", "three"}},
		{name: "without a width", text: "one two\nthree", width: 0, want: []string{"one two", "three"}},
		{name: "cluster wider than the line", text: family, width: 1, want: []string{family}},
		{name: "clusters stay whole", text: family + family, width: width(family) * 1.5, want: []string{family, family}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, line := range wrapChatText(tc.text, tc.width, size, style) {
				got = append(got, line.Text)
				if tc.text[line.Start:line.End] != line.Text {
					t.Errorf("the offsets of %q give %q", line.Text, tc.text[line.Start:line.End])
				}
				if line.Width != width(line.Text) {
					t.Errorf("expected the width of %q to be measured, got %v", line.Text, line.Width)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}

	// A mention wider than the line is split, and its offsets still find it.
	mention := "see @!ec09129d"
	var found strings.Builder
	for _, line := range wrapChatText(mention, width("@!ec0"), size, style) {
		if from, to := max(line.Start, 4), line.End; from < to {
			found.WriteString(mention[from:to])
		}
	}
	if found.String() != "@!ec09129d" {
		t.Errorf("expected the parts of the mention, got %q", found.String())
	}

	// Long tokens and text without spaces fill the lines and lose nothing.
	for _, text := range []string{
		"see https://example.org/long-path-for-testing-without-spaces-at-all now",
		strings.Repeat("こんにちは世界", 6),
		strings.Repeat("e\u0301", 80),
	} {
		lines := wrapChatText(text, 120, size, style)
		for _, line := range lines {
			if text[line.Start:line.End] != line.Text {
				t.Errorf("the offsets of %q give %q", line.Text, text[line.Start:line.End])
			}
		}
		var joined strings.Builder
		for _, line := range lines {
			joined.WriteString(line.Text)
			if line.Width > 120 {
				t.Errorf("%q is wider than the width", line.Text)
			}
			if strings.HasPrefix(line.Text, "\u0301") {
				t.Errorf("a cluster was split before %q", line.Text)
			}
		}
		if len(lines) < 2 || strings.ReplaceAll(joined.String(), " ", "") != strings.ReplaceAll(text, " ", "") {
			t.Errorf("unexpected lines of %q: %v", text, lines)
		}
	}
}

func TestShortenChatLine(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	if got := shortenChatLine("two\n lines", 500, 14, fyne.TextStyle{}); got != "two lines" {
		t.Fatalf("expected one line, got %q", got)
	}
	got := shortenChatLine(strings.Repeat("word ", 40), 100, 14, fyne.TextStyle{})
	if !strings.HasSuffix(got, textEllipsis) || fyne.MeasureText(got, 14, fyne.TextStyle{}).Width > 100 {
		t.Fatalf("expected a shortened line, got %q", got)
	}
}
