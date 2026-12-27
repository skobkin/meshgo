package ui

// The widest node counts to expect. Their room is reserved, so that the
// progress doesn't move while counting.
const (
	headerCountsTemplate         = "Syncing · 9999 / 9999 nodes"
	headerShortCountsTemplate    = "Syncing · 9999 / 9999"
	headerShortestCountsTemplate = "9999 / 9999"
)

// Geometry of the header at the default text size.
const (
	progressBarWidth  float32 = 110
	progressBarHeight float32 = 6
	headerHeight      float32 = 32
	headerMinWidth    float32 = 360

	headerGlyphX    float32 = 19
	headerIconSize  float32 = 18 // of the node and the cloud
	headerTextX     float32 = 46 // of the transport
	headerDotLead   float32 = 10 // transport to the dot
	headerDotTail   float32 = 8  // dot to the target
	headerSplitLead float32 = 14 // target to the divider before the cloud
	headerCloudGap  float32 = 10 // divider to the cloud
	headerCloudArea float32 = 30 // the cloud's click area, centered on it
	// The click area of the node group ends this far after its last part.
	headerGroupPad float32 = 6

	headerGap          float32 = 12 // between left, middle and right
	headerMiddleAt     float32 = 330.0 / 916
	headerColumn       float32 = 178 // progress text before the bar
	headerColumnGap    float32 = 12
	headerDetailGap    float32 = 8
	headerDetailMin    float32 = 60
	headerDetailWanted float32 = 190 // detail which pulls the stage to the left
	headerEndMargin    float32 = 14
	headerChevron      float32 = 16
	headerChevronGap   float32 = 14
	headerNameGap      float32 = 10
	headerTargetMin    float32 = 48
	headerNameMin      float32 = 40
	// The target and the name keep this much before the node's ID and "Local"
	// give way. A longer one is shortened even so.
	headerComfort float32 = 120
	// A transport name which isn't known is cut here.
	headerTransportMax  float32 = 58
	headerButtonEnd     float32 = 14
	headerButtonPadding float32 = 22
	headerBellSize      float32 = 16
	headerBellPadding   float32 = 4 // of the bell's area around it
	headerBellCountGap  float32 = 1
	headerBellGap       float32 = 6 // between the bell's area and what follows

	headerUnreadMax = 9
)

// The forms of the center text, from the longest.
const (
	headerStageFull = iota
	headerStageShort
	headerStageShortest
	headerStageForms
)

// headerWidths are the natural widths of the header's parts; 0 means absent.
type headerWidths struct {
	glyph     bool // an unknown state has none
	transport float32
	dot       float32
	target    float32
	cloud     bool

	stage  [headerStageForms]float32 // reserved for the center text
	detail float32                   // the error after it
	bar    bool

	word, name, id float32
	chevron        bool
	button         float32 // of the whole button
	bell           float32 // of the bell's whole area, which is never dropped
}

type headerSpan struct{ x, w float32 }

func (s headerSpan) end() float32 { return s.x + s.w }

// headerFit places the header's parts. A span without width is not shown.
type headerFit struct {
	glyph, transport, dot, target   headerSpan
	divider, cloud                  headerSpan
	stage, detail, bar              headerSpan
	stageForm                       int
	word, name, id, chevron, button headerSpan
	bell                            headerSpan

	// The click areas besides the bell and the button.
	groupArea, cloudArea, localArea headerSpan
}

// What a narrow header gives up, in this order. The node's ID and "Local" go
// first, so that the target and the name stay readable. These two are shortened
// next, as far as they go, and then the rest goes. The transport, the status
// icons, the button and the bell always stay.
const (
	headerDropID = iota + 1
	headerDropWords
	headerDropDetail
	headerShortStage
	headerDropBar
	headerDropTarget
	headerDropName
	headerShortestStage
)

// fitWindowHeader lays out a header of the given width. s is the text scale. It
// is the only place which decides where a part goes and how much room it needs.
func fitWindowHeader(width, s float32, w headerWidths) headerFit {
	var level int
	var p headerParts
	for level = 0; ; level++ {
		p = headerPartsAt(level, s, w)
		target, name := p.targetMin, p.nameMin
		if level < headerDropWords {
			target, name = min(p.target, headerComfort*s), min(p.name, headerComfort*s)
		}
		if level == headerShortestStage || p.required(s, target, name) <= width {
			break
		}
	}

	// Room beyond the minimum goes back to the target and the name, first up to
	// a comfortable width.
	slack := max(width-p.required(s, p.targetMin, p.nameMin), 0)
	target, name := p.targetMin, p.nameMin
	for _, limit := range []float32{headerComfort * s, max(p.target, p.name)} {
		targetNeed := max(min(p.target, limit)-target, 0)
		nameNeed := max(min(p.name, limit)-name, 0)
		nameExtra := min(nameNeed, slack/2)
		targetExtra := min(targetNeed, slack-nameExtra)
		nameExtra = min(nameNeed, slack-targetExtra)
		target, name = target+targetExtra, name+nameExtra
		slack = max(slack-targetExtra-nameExtra, 0)
	}

	fit := headerFit{stageForm: p.form}
	rightStart := p.placeRight(&fit, width, s, name)
	leftEnd := p.placeLeft(&fit, s, target)
	p.placeMiddle(&fit, width, s, leftEnd, rightStart)

	return fit
}

// headerParts is what is left of the widths at a level.
type headerParts struct {
	headerWidths
	form               int
	middle             float32 // reserved text width
	targetMin, nameMin float32
}

func headerPartsAt(level int, s float32, w headerWidths) headerParts {
	p := headerParts{headerWidths: w}
	if level >= headerDropID {
		p.id = 0
	}
	if level >= headerDropWords {
		p.word = 0
	}
	if level >= headerDropDetail {
		p.detail = 0
	}
	if level >= headerShortStage {
		p.form = headerStageShort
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
	if level >= headerShortestStage {
		p.form = headerStageShortest
	}
	p.middle = w.stage[p.form]
	p.targetMin = min(p.target, headerTargetMin*s)
	p.nameMin = min(p.name, headerNameMin*s)

	return p
}

// middleMin is the least room which the center needs.
func (p headerParts) middleMin(s float32) float32 {
	switch {
	case p.bar:
		return p.middle + (headerColumnGap+progressBarWidth)*s
	case p.detail > 0:
		return p.middle + headerDetailGap*s + min(p.detail, headerDetailMin*s)
	default:
		return p.middle
	}
}

// required is the least width which shows these parts, with the target and the
// node's name cut to the given widths.
func (p headerParts) required(s, target, name float32) float32 {
	width := p.placeLeft(&headerFit{}, s, target)
	if middle := p.middleMin(s); middle > 0 {
		width += headerGap*s + middle
	}
	// Placed in a header of no width, the right part starts at minus its width.
	right := -p.placeRight(&headerFit{}, 0, s, name)
	if right > 0 {
		return width + headerGap*s + right
	}

	return width + headerEndMargin*s
}

// placeLeft places the node group and the cloud and returns where they end.
func (p headerParts) placeLeft(fit *headerFit, s, target float32) float32 {
	// Without a glyph what is known starts in its place.
	x, end := headerGlyphX*s, float32(0)
	if p.glyph {
		fit.glyph = headerSpan{x, headerIconSize * s}
		end, x = fit.glyph.end(), headerTextX*s
	}
	if p.transport > 0 {
		fit.transport = headerSpan{x, p.transport}
		end, x = fit.transport.end(), fit.transport.end()
	}
	if target > 0 {
		if p.transport > 0 {
			fit.dot = headerSpan{x + headerDotLead*s, p.dot}
			x = fit.dot.end() + headerDotTail*s
		}
		fit.target = headerSpan{x, target}
		end = fit.target.end()
	}
	if end == 0 {
		return x
	}
	inset := headerAreaInset * s
	fit.groupArea = headerSpan{inset, end + headerGroupPad*s - inset}
	if !p.cloud {
		return end
	}
	fit.divider = headerSpan{end + headerSplitLead*s, 1}
	fit.cloud = headerSpan{fit.divider.end() + headerCloudGap*s, headerIconSize * s}
	fit.cloudArea = headerSpan{fit.cloud.x - (headerCloudArea-headerIconSize)/2*s, headerCloudArea * s}

	return fit.cloudArea.end()
}

// placeRight places the bell with the button or the local node and returns where
// they start, or the width without them.
func (p headerParts) placeRight(fit *headerFit, width, s, name float32) float32 {
	start := width
	x := width - headerEndMargin*s
	gap := float32(0)
	place := func(span *headerSpan, w, next float32) {
		if w == 0 {
			return
		}
		x -= gap + w
		*span = headerSpan{x, w}
		start, gap = x, next
	}
	if p.button > 0 {
		x = width - headerButtonEnd*s
		place(&fit.button, p.button, headerBellGap*s)
	} else {
		if p.chevron {
			place(&fit.chevron, headerChevron*s, headerChevronGap*s)
		}
		place(&fit.id, p.id, headerNameGap*s)
		place(&fit.name, name, headerNameGap*s)
		place(&fit.word, p.word, headerNameGap*s)
		if start < width {
			if p.chevron {
				from := start - headerGap*s/2
				fit.localArea = headerSpan{from, width - headerAreaInset*s - from}
			}
			gap = headerBellGap * s
		}
	}
	place(&fit.bell, p.bell, 0)

	return start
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
	column := max(headerColumn*s, p.middle+headerColumnGap*s)
	preferred := least
	switch {
	case p.bar:
		preferred = column + progressBarWidth*s
	case p.detail > 0:
		preferred = p.middle + headerDetailGap*s + min(p.detail, headerDetailWanted*s)
	}
	// The place depends on reserved widths only, so it stays while counts change.
	x := max(leftEnd+headerGap*s, min(headerMiddleAt*width, limit-preferred))
	switch {
	case p.bar:
		column = max(min(column, limit-progressBarWidth*s-x), p.middle+headerColumnGap*s)
		fit.stage = headerSpan{x, column - headerColumnGap*s}
		fit.bar = headerSpan{x + column, progressBarWidth * s}
	case p.detail > 0:
		fit.stage = headerSpan{x, p.middle}
		from := fit.stage.end() + headerDetailGap*s
		fit.detail = headerSpan{from, max(limit-from, 0)}
	default:
		fit.stage = headerSpan{x, max(limit-x, 0)}
	}
}
