package resources

import (
	"embed"
	"fmt"
)

// Glyph identifies a line icon drawn in "currentColor", for the UI to tint.
type Glyph string

const (
	GlyphPlug         Glyph = "plug"
	GlyphBoard        Glyph = "board"
	GlyphPower        Glyph = "power"
	GlyphAir          Glyph = "air"
	GlyphPin          Glyph = "pin"
	GlyphThermometer  Glyph = "thermometer"
	GlyphWind         Glyph = "wind"
	GlyphSend         Glyph = "send"
	GlyphLogs         Glyph = "logs"
	GlyphTrace        Glyph = "trace"
	GlyphExternalLink Glyph = "external_link"
	GlyphStar         Glyph = "star"
	GlyphStarOutline  Glyph = "star_outline"
	GlyphChats        Glyph = "chats"
	GlyphNodeSettings Glyph = "node_settings"
	GlyphChannel      Glyph = "channel"
	GlyphPerson       Glyph = "person"
	GlyphArchive      Glyph = "archive"
	GlyphSearch       Glyph = "search"
	GlyphShare        Glyph = "share"
	GlyphInfo         Glyph = "info"
	GlyphMore         Glyph = "more"
	GlyphReact        Glyph = "react"
	GlyphReply        Glyph = "reply"
	GlyphRadio        Glyph = "radio"
	GlyphCloud        Glyph = "cloud"
	GlyphCheck        Glyph = "check"
	GlyphDoubleCheck  Glyph = "double_check"
	GlyphClock        Glyph = "clock"
	GlyphWarning      Glyph = "warning"
	GlyphCopy         Glyph = "copy"
	GlyphClose        Glyph = "close"
	GlyphDown         Glyph = "down"
	GlyphBack         Glyph = "back"
	GlyphShield       Glyph = "shield"
	GlyphPlus         Glyph = "plus"
	GlyphMinus        Glyph = "minus"
	GlyphLocate       Glyph = "locate"
	GlyphBell         Glyph = "bell"
	GlyphLayers       Glyph = "layers"
	GlyphBoxEmpty     Glyph = "box_empty"
	GlyphBoxChecked   Glyph = "box_checked"
)

//go:embed ui/glyphs/*.svg
var glyphFiles embed.FS

// GlyphSVG returns the source of a glyph.
func GlyphSVG(glyph Glyph) []byte {
	content, err := glyphFiles.ReadFile("ui/glyphs/" + string(glyph) + ".svg")
	if err != nil {
		// The files are embedded, so only an unknown glyph gets here.
		panic(fmt.Sprintf("unknown glyph %q: %v", glyph, err))
	}

	return content
}
