package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatMessageRowRadius     float32 = 11
	chatMessageRowTailRadius float32 = 4
	chatMessageRowMark       float32 = 2
	// chatMessageRowEmojiSize is that of a lone emoji beside text of size 14.
	chatMessageRowEmojiSize float32 = 17
)

// chatEmojiText is what to draw and to measure for an emoji alone which has no
// picture (chatEmojiResource).
// Fyne places a string by the highest ascent of its runs, and sets the baseline
// of a text of emoji alone by the emoji font, whose ascent and descent are
// smaller than the text font's, so the emoji would sit too high. A zero width
// space in front brings the text font's.
func chatEmojiText(emoji string) string {
	return "\u200b" + emoji
}

// chatMessageRowKind is the message row for the timeline.
func chatMessageRowKind() chatRowKind {
	return chatRowKind{
		New: func() chatRowView { return newChatMessageRow() },
		Height: func(data chatMessageData, width float32) float32 {
			return chatMessageGeometryFor(data, width, theme.Size(theme.SizeNameText)).Height
		},
	}
}

// chatMessageRow draws one message. Everything it draws is set anew by Bind,
// and only what the message has is among its objects, so nothing of an earlier
// message can remain.
type chatMessageRow struct {
	widget.BaseWidget

	data     chatMessageData
	state    chatRowState
	geometry chatMessageGeometry

	highlightBar, bubble, quoteBack, quoteBar, actionsFace *canvas.Rectangle
	hoverMark                                              *canvas.Rectangle
	nameText, labelText, timeText, quoteSender, quoteText  *canvas.Text
	transportIcon, statusIcon, shieldIcon                  chatMessageRowIcon
	reactIcon, replyIcon, moreIcon                         chatMessageRowIcon
	bars                                                   [3]*canvas.Rectangle
	waypointFace                                           *canvas.Rectangle
	waypointText                                           *canvas.Text
	waypointIcon                                           chatMessageRowIcon
	// body and chips grow as needed and are reused.
	body  []*canvas.Text
	chips []*chatMessageRowChip

	objects []fyne.CanvasObject
}

type chatMessageRowChip struct {
	face         *canvas.Rectangle
	picture      *canvas.Image
	emoji, label *canvas.Text
	icon         chatMessageRowIcon
}

// chatMessageRowIcon is a glyph image with a resource of its own.
type chatMessageRowIcon struct {
	image    *canvas.Image
	resource *nodeGlyphResource
}

func (i *chatMessageRowIcon) set(glyph resources.Glyph, colorName fyne.ThemeColorName) *canvas.Image {
	if i.image == nil {
		i.image = &canvas.Image{FillMode: canvas.ImageFillContain}
	}
	if i.resource == nil || i.resource.glyph != glyph || i.resource.colorName != colorName || i.resource.stale() {
		i.resource = newNodeGlyph(glyph, colorName)
		i.image.Resource = i.resource
		i.image.Refresh()
	}

	return i.image
}

func newChatMessageRow() *chatMessageRow {
	rect := func() *canvas.Rectangle { return canvas.NewRectangle(color.Transparent) }
	text := func() *canvas.Text { return canvas.NewText("", color.Transparent) }
	r := &chatMessageRow{
		highlightBar: rect(), bubble: rect(), quoteBack: rect(), quoteBar: rect(), actionsFace: rect(),
		nameText: text(), labelText: text(), timeText: text(), quoteSender: text(), quoteText: text(),
		bars: [3]*canvas.Rectangle{rect(), rect(), rect()}, hoverMark: rect(),
		waypointFace: rect(), waypointText: text(),
	}
	r.ExtendBaseWidget(r)

	return r
}

// Bind shows the message in the width the row has.
func (r *chatMessageRow) Bind(data chatMessageData, state chatRowState) {
	r.data, r.state = data, state
	r.draw()
}

func (r *chatMessageRow) actionsShown() bool {
	return r.state.Hovered || r.state.Active
}

func (r *chatMessageRow) draw() {
	th := r.Theme()
	textSize := theme.Size(theme.SizeNameText)
	g := chatMessageGeometryFor(r.data, r.Size().Width, textSize)
	s := chatMessageGeometrySizesFor(textSize)
	r.geometry = g
	r.objects = r.objects[:0]

	named := func(name fyne.ThemeColorName) color.Color { return nodeThemeColor(th, name) }
	add := func(object fyne.CanvasObject, box chatMessageGeometryBox) {
		object.Move(box.position())
		object.Resize(box.size())
		object.Refresh()
		r.objects = append(r.objects, object)
	}
	rect := func(object *canvas.Rectangle, box chatMessageGeometryBox, fill color.Color, radius float32) {
		object.FillColor, object.CornerRadius = fill, radius
		object.TopLeftCornerRadius, object.TopRightCornerRadius = 0, 0
		object.StrokeColor, object.StrokeWidth = color.Transparent, 0
		add(object, box)
	}
	text := func(object *canvas.Text, part chatMessageGeometryText, name fyne.ThemeColorName, size float32, bold bool) {
		if part.Box.W <= 0 {
			return
		}
		object.Text, object.Color, object.TextSize = part.Text, named(name), size
		object.TextStyle = fyne.TextStyle{Bold: bold}
		add(object, part.Box)
	}

	outgoing := r.data.outgoing()
	fill, quoteFill, muted := widgets.ChatColorBubbleIn, widgets.ChatColorQuoteIn, widgets.WindowColorMuted
	if outgoing {
		fill, quoteFill, muted = widgets.ChatColorBubbleOut, widgets.ChatColorQuoteOut, widgets.ChatColorMetaOut
	}

	// The bar in the gutter and the outline tell the marks apart by shape.
	if r.state.Highlighted {
		x := g.Bubble.X - 9
		if outgoing {
			x = g.Bubble.X + g.Bubble.W + 6
		}
		rect(r.highlightBar, chatMessageGeometryBox{x, 0, 3, g.Height}, named(widgets.WindowColorAccent), 1.5)
	}
	rect(r.bubble, g.Bubble, named(fill), chatMessageRowRadius*s.scale)
	// The sharp corner is on the sender's side.
	if outgoing {
		r.bubble.TopRightCornerRadius = chatMessageRowTailRadius * s.scale
	} else {
		r.bubble.TopLeftCornerRadius = chatMessageRowTailRadius * s.scale
	}
	if r.state.Active || r.state.Highlighted {
		r.bubble.StrokeColor, r.bubble.StrokeWidth = named(widgets.WindowColorFocusBorder), chatMessageRowMark
	}
	r.bubble.Refresh()

	author := widgets.WindowColorMuted
	if r.data.SenderID != "" {
		author = widgets.ChatAuthorColor(r.data.SenderID)
	}
	text(r.nameText, g.Name, author, s.name, true)
	if g.Shield.W > 0 {
		add(r.shieldIcon.set(resources.GlyphShield, widgets.WindowColorGood), g.Shield)
	}
	if g.Transport.W > 0 {
		glyph, colorName := resources.GlyphRadio, muted
		if r.data.Transport == chatTransportMQTT {
			glyph, colorName = resources.GlyphCloud, widgets.ChatColorAuthor3
		}
		add(r.transportIcon.set(glyph, colorName), g.Transport)
	}
	if g.Bars.W > 0 {
		r.drawBars(th, g.Bars, add)
	}
	text(r.labelText, g.Label, muted, s.meta, false)

	if quote := r.data.Quote; quote != nil {
		side := widgets.WindowColorMuted
		if quote.Available && quote.SenderID != "" {
			side = widgets.ChatAuthorColor(quote.SenderID)
		}
		rect(r.quoteBack, g.Quote, named(quoteFill), 4*s.scale)
		rect(r.quoteBar, chatMessageGeometryBox{g.Quote.X, g.Quote.Y, 2 * s.scale, g.Quote.H}, named(side), 1)
		text(r.quoteSender, g.QuoteSender, side, s.meta, true)
		text(r.quoteText, g.QuoteText, muted, s.meta, false)
	}

	used := 0
	for _, line := range g.Body {
		for _, part := range line.Parts {
			if used == len(r.body) {
				r.body = append(r.body, canvas.NewText("", color.Transparent))
			}
			colorName := widgets.WindowColorText
			if part.Mention {
				colorName = widgets.WindowColorAccent
			}
			box := line.Box
			box.W, box.X = line.Box.X+line.Box.W-part.X, part.X
			text(r.body[used], chatMessageGeometryText{Box: box, Text: part.Text}, colorName, s.body, false)
			used++
		}
	}

	for i, chip := range g.Chips {
		if i == len(r.chips) {
			r.chips = append(r.chips, &chatMessageRowChip{
				face:  canvas.NewRectangle(color.Transparent),
				emoji: canvas.NewText("", color.Transparent),
				label: canvas.NewText("", color.Transparent),
			})
		}
		r.drawChip(r.chips[i], chip, s, rect, text, add)
	}

	if g.Waypoint.Box.W > 0 {
		r.drawWaypointButton(th, s, add)
	}

	text(r.timeText, g.Time, muted, s.meta, false)
	if g.Status.W > 0 {
		status := r.data.Message.Status
		colorName := widgets.WindowColorAccent
		switch status {
		case domain.MessageStatusPending:
			colorName = muted
		case domain.MessageStatusFailed:
			colorName = widgets.WindowColorBad
		}
		add(r.statusIcon.set(chatMessageGeometryStatusGlyph(status), colorName), g.Status)
	}

	if r.actionsShown() {
		r.drawActions(th, s, rect, add)
	}
	canvas.Refresh(r)
}

func (r *chatMessageRow) drawBars(th fyne.Theme, box chatMessageGeometryBox, add func(fyne.CanvasObject, chatMessageGeometryBox)) {
	quality, _ := signalQualityFromMetrics(r.data.RSSI, r.data.SNR)
	lit := nodeThemeColor(th, nodeSignalColorName(signalThemeColorForQuality(quality)))
	reached := map[domain.SignalQuality]int{domain.SignalBad: 1, domain.SignalFair: 2, domain.SignalGood: 3}[quality]
	// Three bars of 3 with gaps of 2, and 5, 9 and 13 high.
	unit := box.W / 13
	for i, bar := range r.bars {
		bar.FillColor = nodeThemeColor(th, widgets.ChatColorSignalDim)
		if i < reached {
			bar.FillColor = lit
		}
		bar.CornerRadius = unit
		height := float32(5+4*i) * unit
		add(bar, chatMessageGeometryBox{box.X + float32(5*i)*unit, box.Y + box.H - height, 3 * unit, height})
	}
}

func (r *chatMessageRow) drawChip(
	objects *chatMessageRowChip,
	chip chatMessageGeometryChip,
	s chatMessageGeometrySizes,
	rect func(*canvas.Rectangle, chatMessageGeometryBox, color.Color, float32),
	text func(*canvas.Text, chatMessageGeometryText, fyne.ThemeColorName, float32, bool),
	add func(fyne.CanvasObject, chatMessageGeometryBox),
) {
	th := r.Theme()
	border, width := widgets.ChatColorChipBorder, float32(1)
	label := widgets.WindowColorMuted
	switch {
	case chip.Status == domain.MessageStatusFailed:
		border, label = widgets.WindowColorBad, widgets.WindowColorBad
	// Own participation is also a heavier outline.
	case chip.Own:
		border, width = widgets.WindowColorAccent, chatMessageRowMark
	}
	rect(objects.face, chip.Box, nodeThemeColor(th, widgets.ChatColorChip), chip.Box.H/2)
	objects.face.StrokeColor, objects.face.StrokeWidth = nodeThemeColor(th, border), width
	objects.face.Refresh()

	if chip.Picture == nil {
		text(objects.emoji, chip.Emoji, widgets.WindowColorText, chip.Size, false)
	} else if chip.Emoji.Box.W > 0 {
		if objects.picture == nil {
			objects.picture = &canvas.Image{FillMode: canvas.ImageFillContain}
		}
		objects.picture.Resource = chip.Picture
		add(objects.picture, chip.Emoji.Box)
	}
	if chip.Icon.W > 0 {
		glyph := resources.GlyphClock
		if chip.Status == domain.MessageStatusFailed {
			glyph = resources.GlyphWarning
		}
		add(objects.icon.set(glyph, label), chip.Icon)
	}
	text(objects.label, chip.Tail, label, s.meta, false)
}

func (r *chatMessageRow) drawActions(
	th fyne.Theme,
	s chatMessageGeometrySizes,
	rect func(*canvas.Rectangle, chatMessageGeometryBox, color.Color, float32),
	add func(fyne.CanvasObject, chatMessageGeometryBox),
) {
	g := r.geometry
	rect(r.actionsFace, g.Actions, nodeThemeColor(th, widgets.ChatColorBubbleIn), 6*s.scale)
	r.actionsFace.StrokeColor, r.actionsFace.StrokeWidth = nodeThemeColor(th, widgets.ChatColorChipBorder), 1
	r.actionsFace.Refresh()
	// A face and an outline under the hovered action; a dimmed one has none.
	var hovered chatMessageGeometryBox
	switch {
	case r.state.HoverArea == chatRowReact && r.canReact():
		hovered = g.React
	case r.state.HoverArea == chatRowReply && r.data.Actions.Reply:
		hovered = g.Reply
	case r.state.HoverArea == chatRowMore:
		hovered = g.More
	}
	if hovered.W > 0 {
		// The tint of a hovered chatButton.
		tint := toNRGBA(nodeThemeColor(th, widgets.WindowColorText))
		tint.A = 0x1c
		rect(r.hoverMark, hovered, tint, 6*s.scale)
		r.hoverMark.StrokeColor, r.hoverMark.StrokeWidth = nodeThemeColor(th, widgets.ChatColorChipBorder), 1
		r.hoverMark.Refresh()
	}
	draw := func(icon *chatMessageRowIcon, glyph resources.Glyph, box chatMessageGeometryBox, enabled bool, colorName fyne.ThemeColorName) {
		if box.W == 0 {
			return
		}
		if !enabled {
			colorName = widgets.WindowColorDisabled
		}
		size := min(18*s.scale, box.H)
		add(icon.set(glyph, colorName), chatMessageGeometryBox{box.X + (box.W-size)/2, box.Y + (box.H-size)/2, size, size})
	}
	draw(&r.reactIcon, resources.GlyphReact, g.React, r.canReact(), widgets.WindowColorAccent)
	draw(&r.replyIcon, resources.GlyphReply, g.Reply, r.data.Actions.Reply, widgets.WindowColorMuted)
	draw(&r.moreIcon, resources.GlyphMore, g.More, true, widgets.WindowColorMuted)
}

func (r *chatMessageRow) canReact() bool {
	return r.data.Actions.React && !r.state.SendBlocked
}

// areas lists the parts which can be pointed at, the upper ones first.
func (r *chatMessageRow) areas() []chatMessageRowArea {
	g, data := r.geometry, r.data
	var areas []chatMessageRowArea
	add := func(area chatRowArea, box chatMessageGeometryBox, emoji string, tooltip func() []chatMessageTooltipLine) {
		if box.W <= 0 || box.H <= 0 {
			return
		}
		hit := chatRowHit{Area: area, Position: box.position(), Size: box.size(), Emoji: emoji}
		if tooltip != nil {
			hit.Tooltip = func() fyne.CanvasObject { return chatMessageTooltipContent(tooltip()) }
		}
		areas = append(areas, chatMessageRowArea{hit: hit, box: box})
	}
	label := func(text string) func() []chatMessageTooltipLine {
		return func() []chatMessageTooltipLine { return []chatMessageTooltipLine{chatMessageTooltipPlain(text)} }
	}
	add(chatRowReact, g.React, "", label("React"))
	add(chatRowReply, g.Reply, "", label("Reply"))
	add(chatRowMore, g.More, "", label("More"))
	for _, chip := range g.Chips {
		area := chatRowReaction
		if chip.Attempt {
			area = chatRowAttempt
		}
		add(area, chip.Box, chip.Raw, func() []chatMessageTooltipLine { return chatMessageTooltipChip(data, chip.Raw, chip.Attempt) })
	}
	// A gone one has no action, and the click is the bubble's.
	if !data.WaypointGone {
		add(chatRowWaypoint, g.Waypoint.Box, "", nil)
	}
	add(chatRowSender, g.Name.Box, "", func() []chatMessageTooltipLine { return chatMessageTooltipSender(data) })
	add(chatRowQuote, g.Quote, "", func() []chatMessageTooltipLine { return chatMessageTooltipQuote(data) })
	add(chatRowIndicator, g.Shield.union(g.Transport).union(g.Bars).union(g.Label.Box), "", func() []chatMessageTooltipLine { return chatMessageTooltipIndicator(data) })
	add(chatRowStatus, g.Status, "", func() []chatMessageTooltipLine { return chatMessageTooltipStatus(data) })
	add(chatRowTime, g.Time.Box, "", func() []chatMessageTooltipLine { return chatMessageTooltipTime(data) })
	add(chatRowBubble, g.Bubble, "", nil)

	return areas
}

type chatMessageRowArea struct {
	hit chatRowHit
	box chatMessageGeometryBox
}

// Hit tells what is at the position. Actions count only while they are shown.
func (r *chatMessageRow) Hit(position fyne.Position) chatRowHit {
	for _, area := range r.areas() {
		if !area.box.contains(position) {
			continue
		}
		switch area.hit.Area {
		case chatRowReact, chatRowReply, chatRowMore:
			if !r.actionsShown() {
				continue
			}
			// A dimmed action does nothing.
			if (area.hit.Area == chatRowReact && !r.canReact()) || (area.hit.Area == chatRowReply && !r.data.Actions.Reply) {
				hit, _ := r.AreaBounds(chatRowBubble)

				return hit
			}
		}

		return area.hit
	}

	return chatRowHit{}
}

// AreaBounds also knows the actions of a row which does not show them.
func (r *chatMessageRow) AreaBounds(wanted chatRowArea) (chatRowHit, bool) {
	for _, area := range r.areas() {
		if area.hit.Area == wanted {
			return area.hit, true
		}
	}

	return chatRowHit{}, false
}

func (r *chatMessageRow) CreateRenderer() fyne.WidgetRenderer {
	return &chatMessageRowRenderer{row: r}
}

type chatMessageRowRenderer struct {
	row *chatMessageRow
}

func (r *chatMessageRowRenderer) Destroy() {}

func (r *chatMessageRowRenderer) Objects() []fyne.CanvasObject { return r.row.objects }

func (r *chatMessageRowRenderer) MinSize() fyne.Size { return fyne.Size{} }

// Layout has nothing to do: the timeline calls Bind after it sizes the row.
func (r *chatMessageRowRenderer) Layout(fyne.Size) {}

// Refresh does nothing either: the timeline calls Bind again after a change of
// the theme.
func (r *chatMessageRowRenderer) Refresh() {}
