package ui

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"github.com/go-text/typesetting/segmenter"
)

// chatMentionPattern is a node mentioned in a message.
var chatMentionPattern = regexp.MustCompile(`@![0-9a-fA-F]{8}`)

// chatLine is one drawn line and its width.
type chatLine struct {
	Text  string
	Width float32
	// Start and End are the bytes of the wrapped text which the line shows, so
	// that a part of it, such as a mention, can be found in the lines.
	Start, End int
}

// wrapChatText breaks text into lines which fit the width. Line breaks of the
// text are kept, with CR LF counting as one. Lines break where Unicode allows
// it, and a word which is wider than a line is split between grapheme clusters.
// A mention stays whole if it fits a line, and so does a cluster which is wider
// than the width. Without a width only the line breaks of the text apply.
//
// Whole lines are measured, because the widths of their parts don't add up.
func wrapChatText(text string, width, textSize float32, style fyne.TextStyle) []chatLine { //nolint:unparam // The rows will use more sizes.
	w := chatWrapper{text: text, width: width, textSize: textSize, style: style}
	from := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !strings.ContainsRune("\n\r\v\f\u0085\u2028\u2029", r) {
			i += size

			continue
		}
		w.paragraph(from, i)
		i += size
		if r == '\r' && i < len(text) && text[i] == '\n' {
			i++
		}
		from = i
	}
	w.paragraph(from, len(text))

	return w.lines
}

type chatWrapper struct {
	text            string
	width, textSize float32
	style           fyne.TextStyle

	lines []chatLine
	// start and end bound the line being filled, with its trailing spaces.
	start, end int
	seg        segmenter.Segmenter
}

func (w *chatWrapper) measure(line string) float32 {
	return fyne.MeasureText(line, w.textSize, w.style).Width
}

// fits reports whether a line up to end would fit.
func (w *chatWrapper) fits(start, end int) bool {
	return w.measure(strings.TrimRight(w.text[start:end], " \t")) <= w.width
}

func (w *chatWrapper) flush() {
	line := strings.TrimRight(w.text[w.start:w.end], " \t")
	w.lines = append(w.lines, chatLine{Text: line, Width: w.measure(line), Start: w.start, End: w.start + len(line)})
	w.start = w.end
}

// paragraph wraps the bytes from to to, which have no line break.
func (w *chatWrapper) paragraph(from, to int) {
	w.start, w.end = from, from
	if w.width <= 0 || w.fits(from, to) {
		w.end = to
		w.flush()

		return
	}
	for _, end := range w.words(from, to) {
		w.add(end)
	}
	w.flush()
}

// words returns where the words of a paragraph end, each with the spaces after
// it. A mention is not broken.
func (w *chatWrapper) words(from, to int) []int {
	w.seg.Init([]rune(w.text[from:to]))
	var ends []int
	end := from
	for it := w.seg.LineIterator(); it.Next(); {
		end = skipRunes(w.text, end, len(it.Line().Text))
		ends = append(ends, end)
	}
	mentions := chatMentionPattern.FindAllStringIndex(w.text[from:to], -1)

	return slices.DeleteFunc(ends, func(end int) bool {
		return slices.ContainsFunc(mentions, func(m []int) bool { return from+m[0] < end && end < from+m[1] })
	})
}

// add puts the word which ends at end on the lines.
func (w *chatWrapper) add(end int) {
	if w.fits(w.start, end) {
		w.end = end

		return
	}
	if strings.TrimRight(w.text[w.start:w.end], " \t") != "" {
		w.flush()
	}
	// Spaces alone before a word which goes on would make an empty line.
	w.start = w.end
	if w.fits(w.start, end) {
		w.end = end

		return
	}
	word := w.text[w.start:end]
	mentions := chatMentionPattern.FindAllStringIndex(word, -1)
	offset := w.start
	for _, part := range graphemeEnds(word) {
		inMention := slices.ContainsFunc(mentions, func(m []int) bool {
			return m[0] < part && part < m[1] && w.fits(offset+m[0], offset+m[1])
		})
		if inMention {
			continue
		}
		if w.end > w.start && !w.fits(w.start, offset+part) {
			w.flush()
		}
		w.end = offset + part
	}
}

// skipRunes returns the byte offset which is count runes after from.
func skipRunes(text string, from, count int) int {
	for range count {
		_, size := utf8.DecodeRuneInString(text[from:])
		from += size
	}

	return from
}

// graphemeEnds returns the byte offsets at which the characters of text end, as
// they are seen: an emoji of several runes is one.
func graphemeEnds(text string) []int {
	var seg segmenter.Segmenter
	seg.Init([]rune(text))
	var ends []int
	end := 0
	for it := seg.GraphemeIterator(); it.Next(); {
		end = skipRunes(text, end, len(it.Grapheme().Text))
		ends = append(ends, end)
	}

	return ends
}

// shortenChatLine puts text on one line and cuts it with an ellipsis to fit.
func shortenChatLine(text string, width, textSize float32, style fyne.TextStyle) string {
	return truncateText(compactWhitespace(text), width, textSize, style)
}
