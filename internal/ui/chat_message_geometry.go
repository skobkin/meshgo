package ui

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
)

// The sizes are for the text size 14 and grow with it, but for the gutters.
const (
	chatMessageGeometryBaseText float32 = 14
	// The timeline has the gap between rows, so a row is as high as its bubble.
	chatMessageGeometryGutter     float32 = 16
	chatMessageGeometryInsetX     float32 = 12
	chatMessageGeometryInsetTop   float32 = 6 // above a header or a quote
	chatMessageGeometryInsetPlain float32 = 8 // above a body alone
	chatMessageGeometryInsetEnd   float32 = 8
	chatMessageGeometryMaxBubble  float32 = 640
	chatMessageGeometryMaxQuote   float32 = 390
	// A reaction can be any text which another node sends.
	chatMessageGeometryMaxReaction float32 = 96
	// Narrow panes give the bubble all but the room of React and More.
	chatMessageGeometryActionRoom float32 = 64
	chatMessageGeometryMinBubble  float32 = 200
	chatMessageGeometryButton     float32 = 28
	chatMessageGeometryButtonPad  float32 = 2
	chatMessageGeometryButtonGap  float32 = 4
)

type chatMessageGeometryBox struct {
	X, Y, W, H float32
}

func (b chatMessageGeometryBox) position() fyne.Position { return fyne.NewPos(b.X, b.Y) }

func (b chatMessageGeometryBox) size() fyne.Size { return fyne.NewSize(b.W, b.H) }

func (b chatMessageGeometryBox) contains(p fyne.Position) bool {
	return p.X >= b.X && p.X < b.X+b.W && p.Y >= b.Y && p.Y < b.Y+b.H
}

// union is the box around both; an empty one does not count.
func (b chatMessageGeometryBox) union(other chatMessageGeometryBox) chatMessageGeometryBox {
	switch {
	case b.W == 0:
		return other
	case other.W == 0:
		return b
	}
	x, y := min(b.X, other.X), min(b.Y, other.Y)

	return chatMessageGeometryBox{x, y, max(b.X+b.W, other.X+other.W) - x, max(b.Y+b.H, other.Y+other.H) - y}
}

type chatMessageGeometryText struct {
	Box  chatMessageGeometryBox
	Text string
}

type chatMessageGeometryLine struct {
	chatMessageGeometryText
	// Parts divide the line where mentions begin and end.
	Parts []chatMessageGeometryPart
}

type chatMessageGeometryPart struct {
	X       float32
	Text    string
	Mention bool
}

type chatMessageGeometryChip struct {
	Box chatMessageGeometryBox
	// Raw is the reaction as sent; Emoji shows it, shortened if need be.
	Raw string
	// Picture is that of an emoji; Emoji then has its square and no text.
	Picture fyne.Resource
	Emoji   chatMessageGeometryText
	// Size is the text size of Emoji: that of an emoji or of the metadata.
	Size float32
	// Count is set from two voters.
	Count string
	Own   bool
	// Attempt is the chip of our pending or failed reaction. Label names which.
	Attempt bool
	Status  domain.MessageStatus
	Label   string
	// Icon is that of an attempt. Tail is the count or the label.
	Icon chatMessageGeometryBox
	Tail chatMessageGeometryText
}

// moveTo moves the chip and what is in it.
func (c *chatMessageGeometryChip) moveTo(x, y float32) {
	for _, box := range []*chatMessageGeometryBox{&c.Emoji.Box, &c.Icon, &c.Tail.Box} {
		if box.W > 0 {
			box.X += x - c.Box.X
			box.Y += y - c.Box.Y
		}
	}
	c.Box.X, c.Box.Y = x, y
}

// chatMessageGeometry has the places of all parts of a row, relative to it. A
// part which is not there has an empty box.
type chatMessageGeometry struct {
	Height float32
	Bubble chatMessageGeometryBox

	Name      chatMessageGeometryText
	Shield    chatMessageGeometryBox
	Transport chatMessageGeometryBox
	Bars      chatMessageGeometryBox
	Label     chatMessageGeometryText
	Time      chatMessageGeometryText

	Quote       chatMessageGeometryBox
	QuoteSender chatMessageGeometryText
	QuoteText   chatMessageGeometryText

	Body   []chatMessageGeometryLine
	Chips  []chatMessageGeometryChip
	Status chatMessageGeometryBox
	// Waypoint is the button of a waypoint's line.
	Waypoint chatWaypointButton

	// Actions is the face behind React, Reply and More. An action which has no
	// room or does not apply has an empty box.
	Actions, React, Reply, More chatMessageGeometryBox
}

// chatMessageGeometrySizes are the text sizes of a row and what follows from
// them.
type chatMessageGeometrySizes struct {
	scale                float32
	body, name, meta     float32
	bodyLine, metaLine   float32
	nameLine             float32
	chip, quote, barsW   float32
	icon, status, glyphW float32
	emoji, emojiLine     float32
}

func chatMessageGeometrySizesFor(textSize float32) chatMessageGeometrySizes {
	s := chatMessageGeometrySizes{scale: textSize / chatMessageGeometryBaseText, body: textSize, name: textSize - 1, meta: textSize - 2}
	line := func(size float32, style fyne.TextStyle) float32 {
		return fyne.MeasureText("M", size, style).Height
	}
	s.bodyLine = line(s.body, fyne.TextStyle{})
	s.nameLine = line(s.name, fyne.TextStyle{Bold: true})
	s.metaLine = line(s.meta, fyne.TextStyle{})
	// A chip on a line of text must not reach the line above.
	s.chip = min(s.metaLine+4*s.scale, s.bodyLine)
	s.quote = s.metaLine + 7*s.scale
	s.icon, s.barsW, s.status, s.glyphW = 15*s.scale, 13*s.scale, 16*s.scale, 13*s.scale

	s.emoji = chatMessageRowEmojiSize * s.scale
	s.emojiLine = line(s.emoji, fyne.TextStyle{})

	return s
}

func chatMessageGeometryWidth(text string, size float32, style fyne.TextStyle) float32 {
	if text == "" {
		return 0
	}

	return fyne.MeasureText(text, size, style).Width
}

// chatMessageGeometryFit shortens text to the room and tells its width. Where
// not even an ellipsis fits, nothing is shown.
func chatMessageGeometryFit(text string, room, size float32, style fyne.TextStyle) (string, float32) {
	shown := shortenChatLine(text, room, size, style)
	if width := chatMessageGeometryWidth(shown, size, style); width <= room+0.01 {
		return shown, width
	}

	return "", 0
}

// chatMessageGeometryMax is the widest bubble in a row of the width: 80% of
// what is between the gutters, more on narrow panes.
func chatMessageGeometryMax(width float32, scale float32) float32 {
	room := width - 2*chatMessageGeometryGutter
	widest := max(0.8*room, min(room-chatMessageGeometryActionRoom*scale, 384*scale))
	// More keeps its place beside the bubble.
	beside := room - (chatMessageGeometryButton+2*chatMessageGeometryButtonPad+chatMessageGeometryButtonGap)*scale
	smallest := min(chatMessageGeometryMinBubble*scale, beside)

	return min(max(widest, smallest), beside, chatMessageGeometryMaxBubble*scale)
}

// chatMessageGeometryHop is the text of the indicator, empty if nothing is known
// about the way.
func chatMessageGeometryHop(data chatMessageData) string {
	hops := ""
	if data.HopsKnown {
		hops = strconv.Itoa(data.Hops) + " hops"
		if data.Hops == 1 {
			hops = "1 hop"
		}
	}
	switch {
	case data.Transport == chatTransportMQTT && hops != "":
		return "MQTT · " + hops
	case data.Transport == chatTransportMQTT:
		return "MQTT"
	case data.Direct:
		return "Direct"
	}

	return hops
}

// chatMessageGeometryStatusGlyph is empty for an unknown status, which stays
// neutral.
func chatMessageGeometryStatusGlyph(status domain.MessageStatus) resources.Glyph {
	switch status {
	case domain.MessageStatusPending:
		return resources.GlyphClock
	case domain.MessageStatusSent:
		return resources.GlyphCheck
	case domain.MessageStatusAcked:
		return resources.GlyphDoubleCheck
	case domain.MessageStatusFailed:
		return resources.GlyphWarning
	default:
		return ""
	}
}

// chatMessageGeometryHasIcon reports whether the transport has an icon.
func chatMessageGeometryHasIcon(data chatMessageData) bool {
	return !data.outgoing() && data.Transport != chatTransportOther
}

// chatMessageGeometryHeader is the sender, the indicator and the time of an
// incoming message.
type chatMessageGeometryHeader struct {
	name, label, time   string
	nameW, labelW       float32
	indicatorW, timeW   float32
	metaW               float32
	icon, bars, shield  bool
	nameRows, metaRows  int // metaRows counts the rows below the name's
	rowH, width, height float32
}

func chatMessageGeometryMeasureHeader(data chatMessageData, s chatMessageGeometrySizes, maxInner float32) chatMessageGeometryHeader {
	var h chatMessageGeometryHeader
	if data.outgoing() {
		return h
	}
	bold := fyne.TextStyle{Bold: true}
	h.name = compactWhitespace(data.SenderName)
	h.nameW = chatMessageGeometryWidth(h.name, s.name, bold)
	h.time, h.timeW = chatMessageGeometryFit(messageTimeLabel(data.Message.At), maxInner, s.meta, fyne.TextStyle{})
	h.label = chatMessageGeometryHop(data)
	h.labelW = chatMessageGeometryWidth(h.label, s.meta, fyne.TextStyle{})
	// Without anything known about the way there is no indicator, not even the
	// radio icon.
	h.icon = chatMessageGeometryHasIcon(data) && (h.label != "" || data.Transport != chatTransportNotRecorded)
	if data.Direct {
		_, h.bars = signalQualityFromMetrics(data.RSSI, data.SNR)
	}
	h.shield = data.Signed
	gap := 5 * s.scale
	sum := func() float32 {
		total := float32(0)
		for _, part := range []struct {
			shown bool
			width float32
		}{{h.shield, s.icon}, {h.icon, s.icon}, {h.bars, s.barsW}, {h.labelW > 0, h.labelW}} {
			if !part.shown {
				continue
			}
			if total > 0 {
				total += gap
			}
			total += part.width
		}

		return total
	}
	// In a very narrow bubble the label is shortened, then the icon goes. The
	// shield, which tells more, stays longest.
	if over := sum() - maxInner; over > 0 && h.labelW > 0 {
		h.label, h.labelW = chatMessageGeometryFit(h.label, h.labelW-over, s.meta, fyne.TextStyle{})
	}
	h.icon = h.icon && sum() <= maxInner
	h.bars = h.bars && sum() <= maxInner
	h.shield = h.shield && sum() <= maxInner
	h.indicatorW = sum()

	metaW := h.indicatorW + h.timeW
	if h.indicatorW > 0 && h.timeW > 0 {
		metaW += 10 * s.scale
	}
	h.metaW = metaW
	h.rowH = max(s.nameLine, s.metaLine)
	nameGap := 12 * s.scale
	switch {
	case h.name == "" && metaW == 0:
		return h
	case h.name == "":
		h.width = metaW
		if metaW > maxInner {
			h.metaRows, h.width = 2, max(h.indicatorW, h.timeW)
		} else {
			h.metaRows = 1
		}
	case metaW == 0:
		h.nameRows, h.width = 1, min(h.nameW, maxInner)
	case h.nameW+nameGap+metaW <= maxInner:
		h.nameRows, h.width = 1, h.nameW+nameGap+metaW
	// The name gives way while enough of it stays.
	case maxInner-nameGap-metaW >= min(h.nameW, 64*s.scale):
		h.nameRows, h.width = 1, maxInner
	default:
		h.nameRows, h.metaRows = 1, 1
		h.width = max(min(h.nameW, maxInner), metaW)
		if metaW > maxInner {
			h.metaRows, h.width = 2, max(min(h.nameW, maxInner), h.indicatorW, h.timeW)
		}
	}
	h.height = float32(max(h.nameRows+h.metaRows, 1)) * h.rowH

	return h
}

// place puts the header into the inner width of the bubble.
func (h chatMessageGeometryHeader) place(g *chatMessageGeometry, s chatMessageGeometrySizes, x, y, inner float32) {
	if h.height == 0 {
		return
	}
	text := func(left, width, height float32, row int, content string) chatMessageGeometryText {
		return chatMessageGeometryText{Text: content, Box: chatMessageGeometryBox{left, y + float32(row)*h.rowH + (h.rowH-height)/2, width, height}}
	}
	gap, between := 5*s.scale, 10*s.scale
	metaRow := h.nameRows + h.metaRows - 1 // the last row
	timeRow, indicatorRow := metaRow, metaRow
	if h.metaRows == 2 {
		indicatorRow--
	}
	right := x + inner
	if h.time != "" {
		g.Time = text(right-h.timeW, h.timeW, s.metaLine, timeRow, h.time)
		if h.metaRows != 2 {
			right -= h.timeW + between
		}
	}
	left := right - h.indicatorW
	if h.nameRows == 1 && h.name != "" {
		room := inner
		if h.metaRows == 0 && h.metaW > 0 {
			room = inner - h.metaW - 12*s.scale
		}
		shown, width := chatMessageGeometryFit(h.name, room, s.name, fyne.TextStyle{Bold: true})
		g.Name = text(x, width, s.nameLine, 0, shown)
	}
	if h.shield {
		g.Shield = chatMessageGeometryBox{left, y + float32(indicatorRow)*h.rowH + (h.rowH-s.icon)/2, s.icon, s.icon}
		left += s.icon + gap
	}
	if h.icon {
		g.Transport = chatMessageGeometryBox{left, y + float32(indicatorRow)*h.rowH + (h.rowH-s.icon)/2, s.icon, s.icon}
		left += s.icon + gap
	}
	if h.bars {
		g.Bars = chatMessageGeometryBox{left, y + float32(indicatorRow)*h.rowH + (h.rowH-s.barsW)/2, s.barsW, s.barsW}
		left += s.barsW + gap
	}
	if h.label != "" {
		g.Label = text(left, h.labelW, s.metaLine, indicatorRow, h.label)
	}
}

// chatMessageGeometryItem is what follows the body: a chip, or the status and
// time of an outgoing message, apart where they don't fit together.
type chatMessageGeometryItem struct {
	width        float32
	chip         *chatMessageGeometryChip
	status, time bool
}

// chatMessageGeometryIsEmoji reports a lone emoji: one character as seen,
// which is a pictograph.
func chatMessageGeometryIsEmoji(text string) bool {
	first, _ := utf8.DecodeRuneInString(text)

	return len(graphemeEnds(text)) == 1 && first >= 0x2000 && (first >= 0x1F000 || unicode.Is(unicode.So, first))
}

// chatMessageGeometryChipFor lays out a chip at the origin, not wider than room.
func chatMessageGeometryChipFor(chip chatMessageGeometryChip, s chatMessageGeometrySizes, room float32) *chatMessageGeometryChip {
	pad, apart, iconGap := 7*s.scale, 4*s.scale, 3*s.scale
	rest := chip.Count
	if chip.Attempt {
		rest = chip.Label
	}
	restW := chatMessageGeometryWidth(rest, s.meta, fyne.TextStyle{})
	iconW := float32(0)
	if chip.Attempt {
		iconW = s.glyphW
	}
	extra := func() float32 {
		w := float32(0)
		if iconW > 0 {
			w += apart + iconW
		}
		if restW > 0 {
			w += iconGap + restW
		}

		return w
	}
	// The count or label goes before the reaction itself does.
	side := chatMessageRowEmojiSize * s.scale
	if 2*pad+extra()+side > room {
		rest, restW = "", 0
	}
	pad = min(pad, room/8)
	limit := min(chatMessageGeometryMaxReaction*s.scale, room-2*pad-extra())
	var shown string
	var emojiW, emojiH float32
	if chip.Picture = chatEmojiResource(chip.Raw); chip.Picture != nil {
		emojiW = max(min(side, limit), 0)
		emojiH = emojiW
	} else {
		// Words are read at the size of the metadata. An emoji without a
		// picture stays as large as the others.
		chip.Size, emojiH = s.meta, s.metaLine
		if chatMessageGeometryIsEmoji(chip.Raw) {
			chip.Size, emojiH = s.emoji, s.emojiLine
		}
		shown, emojiW = chatMessageGeometryFit(chip.Raw, limit, chip.Size, fyne.TextStyle{})
		if chip.Size == s.emoji && shown != "" {
			shown = chatEmojiText(shown)
		}
	}
	content := emojiW + extra()
	width := min(max(content+2*pad, 31*s.scale), room)
	chip.Box = chatMessageGeometryBox{0, 0, width, s.chip}

	x := (width - content) / 2
	if emojiW > 0 {
		chip.Emoji = chatMessageGeometryText{Text: shown, Box: chatMessageGeometryBox{x, (s.chip - emojiH) / 2, emojiW, emojiH}}
	}
	x += emojiW
	if iconW > 0 {
		x += apart
		chip.Icon = chatMessageGeometryBox{x, (s.chip - iconW) / 2, iconW, iconW}
		x += iconW
	}
	if restW > 0 {
		x += iconGap
		chip.Tail = chatMessageGeometryText{Text: rest, Box: chatMessageGeometryBox{x, (s.chip - s.metaLine) / 2, restW, s.metaLine}}
	}

	return &chip
}

func chatMessageGeometryChips(data chatMessageData, s chatMessageGeometrySizes, room float32) []chatMessageGeometryItem {
	var items []chatMessageGeometryItem
	add := func(chip chatMessageGeometryChip) {
		laid := chatMessageGeometryChipFor(chip, s, room)
		items = append(items, chatMessageGeometryItem{width: laid.Box.W, chip: laid})
	}
	for _, reaction := range data.Reactions {
		if len(reaction.Voters) > 0 {
			chip := chatMessageGeometryChip{Raw: reaction.Emoji, Own: reaction.Own}
			if len(reaction.Voters) > 1 {
				chip.Count = strconv.Itoa(len(reaction.Voters))
			}
			add(chip)
		}
		if status := reaction.Attempt.Status; status != 0 {
			chip := chatMessageGeometryChip{Raw: reaction.Emoji, Attempt: true, Status: status, Label: "Pending"}
			if status == domain.MessageStatusFailed {
				chip.Label = "Failed"
			}
			add(chip)
		}
	}

	return items
}

// flowAfter wraps what follows a line of the width used into rows of room. The
// first row is beside that line.
func flowAfter(
	items []chatMessageGeometryItem, used, room float32, s chatMessageGeometrySizes,
) ([][]chatMessageGeometryItem, []float32) {
	flow, flowW := [][]chatMessageGeometryItem{nil}, []float32{used}
	spacing := 6 * s.scale
	for _, item := range items {
		row := len(flow) - 1
		gap := spacing
		// The first item keeps off the text.
		if row == 0 && len(flow[row]) == 0 {
			gap = 8 * s.scale
			if item.chip == nil {
				gap = 16 * s.scale
			}
		}
		if flowW[row]+gap+item.width > room && flowW[row] > 0 {
			flow, flowW = append(flow, []chatMessageGeometryItem{item}), append(flowW, item.width)

			continue
		}
		flow[row] = append(flow[row], item)
		flowW[row] += gap + item.width
	}

	return flow, flowW
}

// chatMessageGeometryFor lays out a row of the width. Measuring and drawing both
// use it, so that they can't disagree.
func chatMessageGeometryFor(data chatMessageData, width, textSize float32) chatMessageGeometry {
	var g chatMessageGeometry
	s := chatMessageGeometrySizesFor(textSize)
	insetX := chatMessageGeometryInsetX * s.scale
	maxInner := max(chatMessageGeometryMax(width, s.scale)-2*insetX, 1)

	header := chatMessageGeometryMeasureHeader(data, s, maxInner)
	// A tab is as wide as its place in a string makes it, which the parts of a
	// line don't keep.
	body := strings.ReplaceAll(data.Message.Body, "\t", "    ")
	lines := wrapChatText(body, maxInner, s.body, fyne.TextStyle{})

	// What follows the body goes after its last line, else on lines below.
	items := chatMessageGeometryChips(data, s, maxInner)
	timeText, timeW, statusW := "", float32(0), float32(0)
	if data.outgoing() {
		timeText, timeW = chatMessageGeometryFit(messageTimeLabel(data.Message.At), maxInner, s.meta, fyne.TextStyle{})
		if chatMessageGeometryStatusGlyph(data.Message.Status) != "" {
			statusW = s.status
		}
		together := statusW + timeW
		if statusW > 0 && timeW > 0 {
			together += 8 * s.scale
		}
		switch {
		case together == 0:
		case together <= maxInner:
			items = append(items, chatMessageGeometryItem{width: together, status: statusW > 0, time: timeW > 0})
		default:
			items = append(items,
				chatMessageGeometryItem{width: statusW, status: true},
				chatMessageGeometryItem{width: timeW, time: true})
		}
	}
	// flow[0] shares the last line of the body.
	spacing := 6 * s.scale
	flow, flowW := flowAfter(items, lines[len(lines)-1].Width, maxInner, s)

	// The button has a line below the body, which what follows may share.
	button := chatWaypointButtonFor(data, s, maxInner)
	if button.Box.W > 0 {
		flow, flowW = flowAfter(items, button.Box.W, maxInner, s)
	}

	inner := header.width
	for _, line := range lines {
		inner = max(inner, line.Width)
	}
	for _, w := range flowW {
		inner = max(inner, w)
	}
	var quoteSender, quoteText string
	if quote := data.Quote; quote != nil {
		quoteSender, quoteText = compactWhitespace(quote.Sender), quote.Excerpt
		if !quote.Available {
			quoteSender, quoteText = "", "Original message unavailable"
		}
		natural := 16*s.scale + chatMessageGeometryWidth(quoteText, s.meta, fyne.TextStyle{})
		if quoteSender != "" {
			natural += 8*s.scale + chatMessageGeometryWidth(quoteSender, s.meta, fyne.TextStyle{Bold: true})
		}
		inner = max(inner, min(natural, maxInner, chatMessageGeometryMaxQuote*s.scale))
	}
	inner = min(inner, maxInner)

	bubbleW := inner + 2*insetX
	g.Bubble = chatMessageGeometryBox{X: chatMessageGeometryGutter, W: bubbleW}
	if data.outgoing() {
		g.Bubble.X = width - chatMessageGeometryGutter - bubbleW
	}
	x := g.Bubble.X + insetX

	y := chatMessageGeometryInsetPlain * s.scale
	if header.height > 0 || data.Quote != nil {
		y = chatMessageGeometryInsetTop * s.scale
	}
	if header.height > 0 {
		header.place(&g, s, x, y, inner)
		y += header.height + 3*s.scale
	}
	if data.Quote != nil {
		g.Quote = chatMessageGeometryBox{x, y, inner, s.quote}
		left, right := x+8*s.scale, x+inner-8*s.scale
		top := y + (s.quote-s.metaLine)/2
		place := func(text string, room float32, style fyne.TextStyle) chatMessageGeometryText {
			shown, w := chatMessageGeometryFit(text, room, s.meta, style)

			return chatMessageGeometryText{Text: shown, Box: chatMessageGeometryBox{left, top, w, s.metaLine}}
		}
		if quoteSender != "" {
			bold := fyne.TextStyle{Bold: true}
			g.QuoteSender = place(quoteSender, min((right-left)*0.5, chatMessageGeometryWidth(quoteSender, s.meta, bold)), bold)
			if g.QuoteSender.Box.W > 0 {
				left += g.QuoteSender.Box.W + 8*s.scale
			}
		}
		g.QuoteText = place(quoteText, right-left, fyne.TextStyle{})
		y += s.quote + 3*s.scale
	}

	mentions := chatMentionPattern.FindAllStringIndex(body, -1)
	g.Body = make([]chatMessageGeometryLine, len(lines))
	for i, line := range lines {
		g.Body[i] = chatMessageGeometryLine{
			chatMessageGeometryText: chatMessageGeometryText{Text: line.Text, Box: chatMessageGeometryBox{x, y + float32(i)*s.bodyLine, line.Width, s.bodyLine}},
			Parts:                   chatMessageGeometryParts(line, x, s.body, mentions),
		}
	}
	lastTop := y + float32(len(lines)-1)*s.bodyLine
	y += float32(len(lines)) * s.bodyLine
	lineHeight := s.bodyLine
	if button.Box.W > 0 {
		y += 4 * s.scale
		button.moveTo(x, y)
		g.Waypoint = button
		lastTop, lineHeight = y, button.Box.H
		y += button.Box.H
	}

	for row, rowItems := range flow {
		if len(rowItems) == 0 {
			continue
		}
		top, height := lastTop, lineHeight
		if row > 0 {
			y += 3 * s.scale
			top = y
			y += s.bodyLine
		}
		// The row beside the text ends at the right edge. The chips of the
		// rows below start at the left, the status and time stay at the right.
		right, left := x+inner, x
		for i := len(rowItems) - 1; i >= 0; i-- {
			item := rowItems[i]
			if item.chip != nil {
				if row == 0 {
					item.chip.moveTo(right-item.width, top+(height-s.chip)/2)
					right -= item.width + spacing
				}

				continue
			}
			end := right
			if item.time {
				// The time stands on the baseline of the text.
				g.Time = chatMessageGeometryText{Text: timeText, Box: chatMessageGeometryBox{end - timeW, top + height - s.metaLine - (height-s.metaLine)*0.25, timeW, s.metaLine}}
			}
			if item.status {
				g.Status = chatMessageGeometryBox{end - item.width, top + (height-s.status)/2, s.status, s.status}
			}
			right -= item.width + spacing
		}
		for _, item := range rowItems {
			if item.chip == nil {
				continue
			}
			if row > 0 {
				item.chip.moveTo(left, top+(height-s.chip)/2)
				left += item.width + spacing
			}
			g.Chips = append(g.Chips, *item.chip)
		}
	}

	g.Height = y + chatMessageGeometryInsetEnd*s.scale
	g.Bubble.H = g.Height
	g.placeActions(data, s, width)

	return g
}

// chatMessageGeometryParts divides a line at the mentions, which are byte ranges
// of the whole body.
func chatMessageGeometryParts(line chatLine, x, size float32, mentions [][]int) []chatMessageGeometryPart {
	var parts []chatMessageGeometryPart
	add := func(from, to int, mention bool) {
		if to <= from {
			return
		}
		left := x + chatMessageGeometryWidth(line.Text[:from], size, fyne.TextStyle{})
		parts = append(parts, chatMessageGeometryPart{X: left, Text: line.Text[from:to], Mention: mention})
	}
	done := 0
	for _, m := range mentions {
		from, to := max(m[0], line.Start)-line.Start, min(m[1], line.End)-line.Start
		if from >= to {
			continue
		}
		add(done, from, false)
		add(from, to, true)
		done = to
	}
	add(done, len(line.Text), false)

	return parts
}

// placeActions puts the actions beside the bubble, on its inward side. With
// little room Reply goes first, then React.
func (g *chatMessageGeometry) placeActions(data chatMessageData, s chatMessageGeometrySizes, width float32) {
	button, pad, gap := chatMessageGeometryButton*s.scale, chatMessageGeometryButtonPad*s.scale, chatMessageGeometryButtonGap*s.scale
	room := width - 2*chatMessageGeometryGutter - g.Bubble.W - gap
	// Nothing can be sent for a message without both.
	sendable := data.Actions.React || data.Actions.Reply
	fits := func(n int) bool { return float32(n)*button+2*pad <= room+0.01 }
	react, reply := sendable && fits(2), sendable && fits(3)
	count := 1
	for _, shown := range []bool{react, reply} {
		if shown {
			count++
		}
	}
	// More stays, also over the gutter if it must.
	total := float32(count)*button + 2*pad
	x := g.Bubble.X + g.Bubble.W + gap
	if data.outgoing() {
		x = g.Bubble.X - gap - total
	}
	x = max(min(x, width-total), 0)
	height := min(button+2*pad, g.Height)
	g.Actions = chatMessageGeometryBox{x, 0, total, height}
	left := x + pad
	next := func(shown bool) chatMessageGeometryBox {
		if !shown {
			return chatMessageGeometryBox{}
		}
		box := chatMessageGeometryBox{left, (height - min(button, height)) / 2, button, min(button, height)}
		left += button

		return box
	}
	g.React = next(react)
	g.Reply = next(reply)
	g.More = next(true)
}
