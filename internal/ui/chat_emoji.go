//nolint:unused // The reactions of the later stages use this.
package ui

import (
	"bytes"
	"fmt"
	"sync"
	"unicode"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
)

// chatEmojiMaxRunes is more than the longest emoji has, so that longer texts
// are not shaped at all.
const chatEmojiMaxRunes = 16

var chatEmoji struct {
	sync.Mutex
	once   sync.Once
	face   *font.Face
	shaper shaping.HarfbuzzShaper
	// pictures is bounded by the font: only what it has a picture of is kept.
	pictures map[font.GID]fyne.Resource
}

// chatEmojiResource gives the picture of a text which is one emoji of the emoji
// font, and nil for any other text. Draw it in a square.
//
// Fyne can't be left to draw such a text: drawSVG in github.com/go-text/render
// v0.2.1 (svg.go) squeezes the picture into the width of the glyph's outline
// and ignores its left bearing, which cuts off a side of 👍, 👎, ❤️ and others.
func chatEmojiResource(emoji string) fyne.Resource {
	runes := []rune(emoji)
	// The font also has the digits and # for use in other emoji; alone they
	// are text.
	if len(runes) == 0 || len(runes) > chatEmojiMaxRunes || utf8.RuneCountInString(emoji) == len(emoji) {
		return nil
	}
	chatEmoji.Lock()
	defer chatEmoji.Unlock()
	chatEmoji.once.Do(chatEmojiLoad)
	if chatEmoji.face == nil {
		return nil
	}

	script := language.Common
	for _, r := range runes {
		if !unicode.Is(unicode.Common, r) {
			script = language.LookupScript(r)

			break
		}
	}
	output := chatEmoji.shaper.Shape(shaping.Input{
		Text:      runes,
		RunEnd:    len(runes),
		Face:      chatEmoji.face,
		Size:      16 << 6,
		Direction: di.DirectionLTR,
		Script:    script,
		Language:  language.NewLanguage("en"),
	})
	var glyphs []font.GID
	for _, glyph := range output.Glyphs {
		// Joiners and selectors leave glyphs of no width.
		if glyph.Width != 0 || glyph.Advance != 0 {
			glyphs = append(glyphs, glyph.GlyphID)
		}
	}
	if len(glyphs) != 1 || glyphs[0] == 0 {
		return nil
	}

	gid := glyphs[0]
	if picture, ok := chatEmoji.pictures[gid]; ok {
		return picture
	}
	svg, ok := chatEmoji.face.GlyphData(gid).(font.GlyphSVG)
	if !ok {
		return nil
	}
	source, ok := chatEmojiSource(svg.Source, gid)
	if !ok {
		return nil
	}
	picture := fyne.NewStaticResource(fmt.Sprintf("chat_emoji_%d.svg", gid), source)
	chatEmoji.pictures[gid] = picture

	return picture
}

func chatEmojiLoad() {
	resource := theme.DefaultEmojiFont()
	// An application can be packaged without the font.
	if resource == nil {
		return
	}
	face, err := font.ParseTTF(bytes.NewReader(resource.Content()))
	if err != nil {
		return
	}
	chatEmoji.face = face
	chatEmoji.pictures = make(map[font.GID]fyne.Resource)
}

// chatEmojiSource moves the view of a glyph's document to its picture, as
// Fyne's SVG loader would draw it shifted. A document which doesn't look as
// expected, or holds other glyphs too, is not used.
func chatEmojiSource(source []byte, gid font.GID) ([]byte, bool) {
	shifted := []byte(`viewBox="0 54.4 64 64"`)
	if bytes.Count(source, shifted) != 1 ||
		bytes.Count(source, []byte(`id="glyph`)) != 1 ||
		!bytes.Contains(source, fmt.Appendf(nil, `id="glyph%d"`, gid)) {
		return nil, false
	}

	return bytes.Replace(source, shifted, []byte(`viewBox="0 0 64 64"`), 1), true
}
