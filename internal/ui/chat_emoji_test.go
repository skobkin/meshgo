package ui

import (
	"bytes"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	fynetest "fyne.io/fyne/v2/test"
)

func TestChatEmojiResource(t *testing.T) {
	for _, emoji := range []string{"👍", "👎", "❤️", "❤", "😂", "🤔", "👍🏽", "👨‍👩‍👧‍👦", "🇦🇲"} {
		picture := chatEmojiResource(emoji)
		if picture == nil {
			t.Errorf("%s: no picture", emoji)

			continue
		}
		if !strings.HasSuffix(picture.Name(), ".svg") || !bytes.Contains(picture.Content(), []byte(`viewBox="0 0 64 64"`)) {
			t.Errorf("%s: %s is not the straightened picture", emoji, picture.Name())
		}
	}
	// Words, emoji which the font can't draw as one picture, and the ASCII
	// signs which it has pictures of as bases of other emoji.
	for _, text := range []string{"", " ", "a", "LOL", "+1", "1", "#", "👍👍", "👍 ok", "🫡", "🤷‍♂️", strings.Repeat("👍", 40)} {
		if picture := chatEmojiResource(text); picture != nil {
			t.Errorf("%q: expected text, got %s", text, picture.Name())
		}
	}
	// Other nodes choose the texts, so one picture serves all which give it.
	if chatEmojiResource("👍") != chatEmojiResource("👍\ufe0f\u200d\u200d") {
		t.Errorf("expected one resource for one picture")
	}
	if chatEmojiResource("👍").Name() == chatEmojiResource("👎").Name() {
		t.Errorf("names must differ: Fyne caches by name")
	}
}

// The text painter cuts these off at one side.
func TestChatEmojiResourceIsDrawnWhole(t *testing.T) {
	fynetest.NewTempApp(t)
	const side = 64
	for _, emoji := range []string{"👍", "👎", "❤️"} {
		image := canvas.NewImageFromResource(chatEmojiResource(emoji))
		window := fynetest.NewTempWindow(t, image)
		window.SetPadded(false)
		window.Resize(fyne.NewSquareSize(side))
		shot := window.Canvas().Capture()
		background := toNRGBA(shot.At(0, 0))

		left, top, right, bottom := side, side, 0, 0
		for y := range side {
			for x := range side {
				if toNRGBA(shot.At(x, y)) != background {
					left, top, right, bottom = min(left, x), min(top, y), max(right, x+1), max(bottom, y+1)
				}
			}
		}
		// A whole picture stands in the middle of its square and fills it.
		// How much the margins differ.
		offX, offY := left-(side-right), top-(side-bottom)
		offX, offY = max(offX, -offX), max(offY, -offY)
		if offX > 8 || offY > 8 || max(right-left, bottom-top) < side*3/4 {
			t.Errorf("%s: drawn from %d,%d to %d,%d", emoji, left, top, right, bottom)
		}
	}
}
