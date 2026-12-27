package ui

// The widest node counts to expect. Their room is reserved, so that the
// progress doesn't move while counting.
const (
	headerCountsTemplate      = "Loading nodes · 9999 / 9999"
	headerShortCountsTemplate = "Nodes · 9999 / 9999"
)

// Geometry of the header at the default text size.
const (
	progressBarWidth  float32 = 160
	progressBarHeight float32 = 6
	headerHeight      float32 = 32
	headerMinWidth    float32 = 360

	headerGlyphX        float32 = 21
	headerGlyphSize     float32 = 18
	headerStateX        float32 = 50
	headerSplitLead     float32 = 17 // state to divider
	headerSplitTail     float32 = 16 // divider to transport
	headerTargetGap     float32 = 10
	headerGap           float32 = 12 // between left, middle and right
	headerMiddleAt      float32 = 398.0 / 998
	headerColumn        float32 = 204 // progress text before the bar
	headerColumnGap     float32 = 12
	headerErrorMin      float32 = 60
	headerEndMargin     float32 = 14
	headerChevron       float32 = 16
	headerChevronGap    float32 = 14
	headerNameGap       float32 = 10
	headerTargetMin     float32 = 48
	headerNameMin       float32 = 40
	headerButtonEnd     float32 = 15
	headerButtonPadding float32 = 22
	headerBellSize      float32 = 16
	headerBellPadding   float32 = 4 // of the bell's area around it
	headerBellCountGap  float32 = 1
	headerBellGap       float32 = 6 // between the bell's area and what follows

	headerUnreadMax = 9
)

// headerWidths are the natural widths of the header's parts; 0 means absent.
type headerWidths struct {
	state     float32
	transport float32
	target    float32
	dot       float32 // of the "· " which separates the target from the transport

	stage      float32 // reserved for the progress or error text
	shortStage float32
	bar        bool

	word, name, id float32
	chevron        bool
	button         float32 // of the whole button
	bell           float32 // of the bell's whole area, which is never dropped
}

type headerSpan struct{ x, w float32 }

func (s headerSpan) end() float32 { return s.x + s.w }

// headerFit places the header's parts. A span without width is not shown.
type headerFit struct {
	state, divider, transport, target headerSpan
	stage, bar                        headerSpan
	shortStage                        bool
	word, name, id, chevron, button   headerSpan
	bell                              headerSpan
	// statusEnd is where the area of the status ends.
	statusEnd float32
}

// What a narrow header gives up, in this order, after the target and the node's
// name have been shortened as far as they go.
const (
	headerDropID = iota + 1
	headerDropWords
	headerShortStage
	headerDropBar
	headerDropTarget
	headerDropName
)

// fitWindowHeader lays out a header of the given width. s is the text scale.
func fitWindowHeader(width, s float32, w headerWidths) headerFit {
	var level int
	var p headerParts
	for level = 0; ; level++ {
		p = headerPartsAt(level, s, w)
		if level == headerDropName || p.required(s) <= width {
			break
		}
	}

	// Room beyond the minimum goes back to the target and the name.
	slack := max(width-p.required(s), 0)
	targetNeed := max(p.target-p.targetMin, 0)
	nameNeed := max(p.name-p.nameMin, 0)
	nameExtra := min(nameNeed, slack/2)
	targetExtra := min(targetNeed, slack-nameExtra)
	nameExtra = min(nameNeed, slack-targetExtra)
	target := min(p.target, p.targetMin+targetExtra)
	name := min(p.name, p.nameMin+nameExtra)

	fit := headerFit{shortStage: level >= headerShortStage}
	rightStart := p.placeRight(&fit, width, s, name)
	leftEnd := p.placeLeft(&fit, s, target)

	fit.statusEnd = width
	if rightStart < width {
		fit.statusEnd = rightStart - headerGap*s/2
	}
	p.placeMiddle(&fit, width, s, leftEnd, rightStart)

	return fit
}

// headerParts is what is left of the widths at a level.
type headerParts struct {
	headerWidths
	middle             float32 // reserved text width
	targetMin, nameMin float32
}

func headerPartsAt(level int, s float32, w headerWidths) headerParts {
	p := headerParts{headerWidths: w, middle: w.stage}
	if level >= headerDropID {
		p.id = 0
	}
	if level >= headerDropWords {
		p.word, p.transport = 0, 0
	}
	if level >= headerShortStage {
		p.middle = w.shortStage
	}
	if level >= headerDropBar {
		p.bar = false
	}
	if level >= headerDropTarget {
		p.target = 0
	}
	if level >= headerDropName {
		p.name = 0
	}
	p.targetMin = min(p.target, headerTargetMin*s)
	p.nameMin = min(p.name, headerNameMin*s)

	return p
}

// rightWidth is the bell and what follows it.
func (p headerParts) rightWidth(s, name float32) float32 {
	width := p.identityWidth(s, name)
	switch {
	case p.bell == 0:
		return width
	case width == 0:
		return p.bell + headerEndMargin*s
	default:
		return p.bell + headerBellGap*s + width
	}
}

// identityWidth is the room of the node or of the button, up to the end.
func (p headerParts) identityWidth(s, name float32) float32 {
	if p.button > 0 {
		return headerButtonEnd*s + p.button
	}
	var width float32
	gap := float32(0)
	if p.chevron {
		width, gap = headerChevron*s, headerChevronGap*s
	}
	for _, text := range []float32{p.id, name, p.word} {
		if text == 0 {
			continue
		}
		width += gap + text
		gap = headerNameGap * s
	}
	if width == 0 {
		return 0
	}

	return width + headerEndMargin*s
}

// middleMin is the least room which the progress needs.
func (p headerParts) middleMin(s float32) float32 {
	if !p.bar {
		return p.middle
	}
	if p.middle == 0 {
		return progressBarWidth * s
	}

	return p.middle + (headerColumnGap+progressBarWidth)*s
}

// required is the least width which shows these parts.
func (p headerParts) required(s float32) float32 {
	width := p.placeLeft(&headerFit{}, s, p.targetMin)
	if middle := p.middleMin(s); middle > 0 {
		width += headerGap*s + middle
	}
	right := p.rightWidth(s, p.nameMin)
	if right > 0 {
		return width + headerGap*s + right
	}

	return width + headerEndMargin*s
}

// placeLeft places the state, transport and target and returns where they end.
func (p headerParts) placeLeft(fit *headerFit, s, target float32) float32 {
	// An unknown state has no glyph, so what is known starts in its place.
	x := headerGlyphX * s
	if p.state > 0 {
		fit.state = headerSpan{headerStateX * s, p.state}
		x = fit.state.end()
		if p.transport > 0 || target > 0 {
			fit.divider = headerSpan{x + headerSplitLead*s, 1}
			x = fit.divider.end() + headerSplitTail*s
		}
	}
	if p.transport > 0 {
		fit.transport = headerSpan{x, p.transport}
		x = fit.transport.end()
		if target > 0 {
			x += headerTargetGap * s
			target += p.dot
		}
	}
	if target > 0 {
		fit.target = headerSpan{x, target}
		x = fit.target.end()
	}

	return x
}

// placeRight returns where the right part starts, or the width without one.
func (p headerParts) placeRight(fit *headerFit, width, s, name float32) float32 {
	right := p.rightWidth(s, name)
	if right == 0 {
		return width
	}
	if p.button > 0 {
		fit.button = headerSpan{width - headerButtonEnd*s - p.button, p.button}
		if p.bell > 0 {
			fit.bell = headerSpan{width - right, p.bell}
		}

		return width - right
	}
	x := width - headerEndMargin*s
	gap := float32(0)
	if p.chevron {
		x -= headerChevron * s
		fit.chevron = headerSpan{x, headerChevron * s}
		gap = headerChevronGap * s
	}
	place := func(span *headerSpan, w float32) {
		if w == 0 {
			return
		}
		x -= gap + w
		*span = headerSpan{x, w}
		gap = headerNameGap * s
	}
	place(&fit.id, p.id)
	place(&fit.name, name)
	place(&fit.word, p.word)
	if p.bell > 0 {
		if gap == 0 {
			x = width - headerEndMargin*s
		} else {
			x -= headerBellGap * s
		}
		fit.bell = headerSpan{x - p.bell, p.bell}
	}

	return width - right
}

func (p headerParts) placeMiddle(fit *headerFit, width, s, leftEnd, rightStart float32) {
	least := p.middleMin(s)
	if least == 0 {
		return
	}
	limit := rightStart - headerGap*s
	if rightStart == width {
		limit = width - headerEndMargin*s
	}
	preferred := least
	if p.bar {
		preferred = max(least, (headerColumn+progressBarWidth)*s)
	}
	// The place depends on reserved widths only, so it stays while counts change.
	x := max(leftEnd+headerGap*s, min(headerMiddleAt*width, limit-preferred))
	if !p.bar {
		fit.stage = headerSpan{x, max(limit-x, 0)}

		return
	}
	column := max(min(headerColumn*s, limit-progressBarWidth*s-x), least-progressBarWidth*s)
	fit.bar = headerSpan{x + column, progressBarWidth * s}
	if p.middle > 0 {
		fit.stage = headerSpan{x, column - headerColumnGap*s}
	}
}
