package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// defaultReactionEmojis is the curated list of reactions available from
// the chat message context menu. The order is roughly positive → joy →
// sad → negative → love → agree → disagree → hype → acknowledge → unsure,
// then later additions.
//
// The list is hardcoded for v1; a user-configurable picker will be
// tracked in a separate issue. See https://github.com/skobkin/meshgo/issues/51
// for the original discussion.
var defaultReactionEmojis = []string{
	"😀",  // smile / acknowledge
	"😂",  // joy / funny
	"😢",  // sad / sympathy
	"😡",  // angry / disagree-strong
	"❤️", // love / strong agree
	"👍",  // agree
	"👎",  // disagree
	"🔥",  // hot / important
	"🫡",  // salute / formal acknowledge
	// Without a gender sign: the emoji font has no picture of 🤷‍♂️ or 🤷‍♀️.
	"🤷",  // shrug / idk
	"🖐️", // raised hand / hello
	"🤔",  // thinking / doubt
	"✅",  // done / confirmed
	"🎉",  // celebration
}

// reactionPickerPosition keeps the picker inside the canvas, because Fyne pop-ups
// no longer do that themselves. An edge margin is kept where the picker leaves
// room for it, which also avoids the zero position that Fyne treats as "centre
// the pop-up". A picker larger than the canvas starts at the canvas edge.
func reactionPickerPosition(anchor fyne.Position, pickerSize, canvasSize fyne.Size) fyne.Position {
	edge := theme.Padding()
	clamp := func(value, size, limit float32) float32 {
		low, high := edge, limit-size-edge
		if high < low {
			low, high = 0, max(limit-size, 0)
		}

		return min(max(value, low), high)
	}

	return fyne.NewPos(
		clamp(anchor.X, pickerSize.Width, canvasSize.Width),
		clamp(anchor.Y, pickerSize.Height, canvasSize.Height),
	)
}
