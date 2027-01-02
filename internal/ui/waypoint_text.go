package ui

import (
	"strings"
	"time"
	"unicode"

	"github.com/skobkin/meshgo/internal/domain"
)

// waypointUnnamed stands for a waypoint without a name.
const waypointUnnamed = "Waypoint"

// Names and descriptions come from strangers. Control characters would break
// lines apart, and those which turn the writing direction would disguise them.
func waypointCleanRune(r rune) rune {
	if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
		return ' '
	}

	return r
}

// waypointName is the name on one line.
func waypointName(w domain.Waypoint) string {
	if name := compactWhitespace(strings.Map(waypointCleanRune, w.Name)); domain.HasVisibleText(name) {
		return name
	}

	return waypointUnnamed
}

// waypointDescription keeps the line breaks of the text.
func waypointDescription(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(strings.Map(waypointCleanRune, line))
	}

	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// waypointTime is written as the times of the packet details.
func waypointTime(at time.Time) string { return at.Local().Format("2 Jan 2006 · 15:04") }
