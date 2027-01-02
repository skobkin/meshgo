package resources

import (
	"bytes"
	"regexp"
	"testing"
)

func TestGlyphSVGEveryGlyphCanBeTinted(t *testing.T) {
	glyphs := []Glyph{
		GlyphPlug, GlyphBoard, GlyphPower, GlyphAir, GlyphPin, GlyphThermometer, GlyphWind,
		GlyphSend, GlyphLogs, GlyphTrace, GlyphExternalLink, GlyphStar, GlyphStarOutline, GlyphChats, GlyphNodeSettings,
		GlyphChannel, GlyphPerson, GlyphArchive, GlyphSearch, GlyphShare, GlyphInfo, GlyphMore,
		GlyphReact, GlyphReply, GlyphRadio, GlyphCloud, GlyphCheck, GlyphDoubleCheck, GlyphClock,
		GlyphWarning, GlyphCopy, GlyphClose, GlyphDown, GlyphBack,
		GlyphShield, GlyphBell, GlyphPlus, GlyphMinus, GlyphLocate,
		GlyphLayers, GlyphBoxEmpty, GlyphBoxChecked,
	}
	elements := regexp.MustCompile(`<(path|rect|circle) [^>]*>`)
	files, err := glyphFiles.ReadDir("ui/glyphs")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(glyphs) {
		t.Errorf("%d glyph files for %d glyphs", len(files), len(glyphs))
	}
	for _, glyph := range glyphs {
		if !bytes.Contains(GlyphSVG(glyph), []byte(`stroke="currentColor"`)) {
			t.Errorf("%s has no current color stroke", glyph)
		}
		// A disabled button fills every element that doesn't say otherwise.
		for _, element := range elements.FindAll(GlyphSVG(glyph), -1) {
			if !bytes.Contains(element, []byte(` fill="`)) {
				t.Errorf("%s: element without fill: %s", glyph, element)
			}
		}
	}
}
