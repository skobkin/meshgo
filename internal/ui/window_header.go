package ui

import (
	"image/color"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	headerStatusTitle = "Connection status"
	headerLocalWord   = "Local"

	headerButtonHeight     float32 = 25
	headerSplitHeight      float32 = 16
	headerAreaInset        float32 = 2
	headerTooltipWidth     float32 = 420
	headerDialogTextWidth  float32 = 360
	headerDialogTextHeight float32 = 120
	// Text given exactly its measured width can lose its end to float rounding.
	headerTextSlack float32 = 0.5
	// The moving chunk of an endless bar, as a part of the bar.
	headerChunk       float32 = 44.0 / 160
	headerChunkPeriod         = 3 * time.Second
)

type windowHeaderActions struct {
	// OpenLocalNode opens the overview of the node; onClose runs when it is closed.
	OpenLocalNode func(nodeID string, onClose func())
	Retry         func()
	// Notices is what the bell opens, or nil.
	Notices FirmwareNoticeLog
}

// windowHeader is the row above the tabs which shows a windowHeaderState. Use it
// only on the UI thread.
type windowHeader struct {
	widget.BaseWidget

	window   fyne.Window
	tooltips *widgets.HoverTooltipManager
	actions  windowHeaderActions

	state   windowHeaderState
	stopped bool

	background, bottom, split, track, fill *canvas.Rectangle
	glyph                                  *canvas.Image
	chevron                                [2]*canvas.Line
	bell                                   *canvas.Image

	stateText, transportText, targetText, stageText *themedText
	wordText, nameText, idText, retryText           *themedText
	unreadText                                      *themedText

	statusArea, bellArea, nodeArea, retryArea *headerArea

	// animation moves fill over track, only while an endless bar is shown.
	animation *fyne.Animation
	chunkAt   float32 // from 0 to 1, the way of the chunk over the track

	objects []fyne.CanvasObject
}

func newWindowHeader(
	window fyne.Window,
	tooltips *widgets.HoverTooltipManager,
	actions windowHeaderActions,
) *windowHeader {
	text := func(color fyne.ThemeColorName, sizeOffset float32, bold bool) *themedText {
		t := newThemedText("", color)
		t.SizeOffset = sizeOffset
		t.Style.Bold = bold

		return t
	}
	h := &windowHeader{
		window:        window,
		tooltips:      tooltips,
		actions:       actions,
		background:    canvas.NewRectangle(color.Transparent),
		bottom:        canvas.NewRectangle(color.Transparent),
		split:         canvas.NewRectangle(color.Transparent),
		track:         canvas.NewRectangle(color.Transparent),
		fill:          canvas.NewRectangle(color.Transparent),
		glyph:         &canvas.Image{FillMode: canvas.ImageFillContain},
		chevron:       [2]*canvas.Line{canvas.NewLine(color.Transparent), canvas.NewLine(color.Transparent)},
		stateText:     text(widgets.WindowColorMuted, -1, true),
		transportText: text(widgets.WindowColorText, -1, false),
		targetText:    text(widgets.WindowColorMuted, -1, false),
		stageText:     text(widgets.WindowColorWarn, -1, true),
		wordText:      text(widgets.WindowColorMuted, -2, false),
		nameText:      text(widgets.WindowColorText, -1, true),
		idText:        text(widgets.WindowColorMuted, -2, false),
		retryText:     text(widgets.WindowColorAccent, -2, true),
		bell:          &canvas.Image{FillMode: canvas.ImageFillContain},
		unreadText:    text(widgets.WindowColorWarn, -2, true),
	}
	h.targetText.Truncate = true
	h.stageText.Truncate = true
	h.nameText.Truncate = true
	h.retryText.Alignment = fyne.TextAlignCenter
	h.retryText.Text = connectAgainText
	h.wordText.Text = headerLocalWord

	h.statusArea = newHeaderArea(func() string {
		return headerStatusTitle + ": " + strings.ReplaceAll(h.state.fullText(), "\n", ", ") + ". Show details"
	}, h.showStatus)
	h.withTooltip(h.statusArea, h.statusText)
	h.bellArea = newHeaderArea(func() string {
		return "Node notices: " + h.state.noticesText() + ". Show details"
	}, h.showNotices)
	h.withTooltip(h.bellArea, h.bellTooltipText)
	h.nodeArea = newHeaderArea(func() string {
		return "Open local node " + h.state.nodeName + " " + h.state.nodeID
	}, h.openNode)
	h.retryArea = newHeaderArea(func() string { return connectAgainText }, func(fyne.Focusable) {
		h.actions.Retry()
	})
	h.retryArea.button = true

	h.objects = []fyne.CanvasObject{
		h.background, h.bottom,
		// The areas come before what is drawn over them. Their order is the focus order.
		h.statusArea, h.bellArea, h.nodeArea, h.retryArea,
		h.glyph, h.split, h.stateText, h.transportText, h.targetText, h.stageText,
		h.track, h.fill,
		h.wordText, h.nameText, h.idText, h.chevron[0], h.chevron[1], h.retryText,
		h.bell, h.unreadText,
	}
	h.ExtendBaseWidget(h)
	h.apply()

	return h
}

// SetState shows a new state.
func (h *windowHeader) SetState(state windowHeaderState) {
	if state == h.state {
		return
	}
	h.state = state
	h.apply()
	h.layout(h.Size())
	h.rescueFocus()
	if h.statusArea.hovered {
		h.changeTooltip(h.statusArea, h.statusText)
	}
	if h.bellArea.hovered {
		h.changeTooltip(h.bellArea, h.bellTooltipText)
	}
}

func (h *windowHeader) State() windowHeaderState { return h.state }

// ApplyTheme redraws the glyph and colors after a theme change.
func (h *windowHeader) ApplyTheme() { h.Refresh() }

// Hide also ends the animation, which Show starts again.
func (h *windowHeader) Hide() {
	h.stopAnimation()
	h.BaseWidget.Hide()
}

func (h *windowHeader) Show() {
	h.BaseWidget.Show()
	h.layout(h.Size())
}

// stop ends the animation for good.
func (h *windowHeader) stop() {
	h.stopped = true
	h.stopAnimation()
}

// apply takes colors, the glyph and fixed texts from the state and theme.
func (h *windowHeader) apply() {
	th := h.Theme()
	h.background.FillColor = nodeThemeColor(th, widgets.WindowColorHeader)
	h.bottom.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
	h.split.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
	h.track.FillColor = nodeThemeColor(th, widgets.WindowColorProgressTrack)
	h.fill.FillColor = nodeThemeColor(th, widgets.WindowColorWarn)
	for _, line := range h.chevron {
		line.StrokeColor = nodeThemeColor(th, widgets.WindowColorMuted)
		line.StrokeWidth = 1.2
	}

	state := h.state
	variant := theme.VariantLight
	if widgets.IsDarkTheme(th) {
		variant = theme.VariantDark
	}
	h.glyph.Resource = nil
	if state.glyph != "" {
		h.glyph.Resource = resources.UIIconResource(state.glyph, variant)
	}
	h.stateText.SetColorName(state.tone)
	h.stateText.SetText(state.text)
	h.transportText.SetText(state.transport)
	h.stageText.SetColorName(state.tone)
	h.stageText.Style.Bold = state.errorLine == ""
	h.nameText.SetText(state.nodeName)
	h.idText.SetText(state.nodeID)

	bellColor := widgets.WindowColorMuted
	if state.unread > 0 {
		bellColor = widgets.WindowColorWarn
	}
	// A new one each time, as the theme may have changed.
	h.bell.Resource = newNodeGlyph(resources.GlyphBell, bellColor)
	h.unreadText.SetText(state.unreadText())
}

// widths measures the parts of the current state.
func (h *windowHeader) widths(s float32) headerWidths {
	textSize := h.Theme().Size(theme.SizeNameText)
	measure := func(t *themedText, text string) float32 {
		if text == "" {
			return 0
		}

		return fyne.MeasureText(text, textSize+t.SizeOffset, t.Style).Width + headerTextSlack
	}
	state := h.state
	w := headerWidths{
		state:     measure(h.stateText, state.text),
		transport: measure(h.transportText, state.transport),
		target:    measure(h.targetText, state.target),
		dot:       measure(h.targetText, "· "),
		bar:       state.bar != progressBarNone,
	}
	switch {
	case state.counts:
		w.stage = measure(h.stageText, headerCountsTemplate)
		w.shortStage = measure(h.stageText, headerShortCountsTemplate)
	case state.errorLine != "":
		full := measure(h.stageText, state.errorLine)
		w.stage = min(full, (headerColumn-headerColumnGap)*s)
		w.shortStage = min(full, headerErrorMin*s)
	default:
		w.stage = measure(h.stageText, state.stage)
		w.shortStage = measure(h.stageText, state.shortStage)
	}
	if state.nodeID != "" {
		w.word = measure(h.wordText, headerLocalWord)
		w.name = measure(h.nameText, state.nodeName)
		if state.nodeID != state.nodeName {
			w.id = measure(h.idText, state.nodeID)
		}
		w.chevron = h.canOpen()
	}
	if h.canRetry() {
		w.button = measure(h.retryText, connectAgainText) + 2*headerButtonPadding*s
	}
	if h.hasBell() {
		w.bell = (headerBellSize + 2*headerBellPadding) * s
		if unread := state.unreadText(); unread != "" {
			w.bell += headerBellCountGap*s + measure(h.unreadText, unread)
		}
	}

	return w
}

func (h *windowHeader) canOpen() bool { return h.state.canOpen && h.actions.OpenLocalNode != nil }

func (h *windowHeader) canRetry() bool { return h.state.retry && h.actions.Retry != nil }

func (h *windowHeader) hasBell() bool { return h.state.notices > 0 && h.actions.Notices != nil }

func (h *windowHeader) scale() float32 {
	return h.Theme().Size(theme.SizeNameText) / theme.DefaultTheme().Size(theme.SizeNameText)
}

// layout places everything in a header of this size.
func (h *windowHeader) layout(size fyne.Size) {
	s := h.scale()
	fit := fitWindowHeader(size.Width, s, h.widths(s))
	row := size.Height - 1

	h.background.Resize(size)
	h.bottom.Move(fyne.NewPos(0, row))
	h.bottom.Resize(fyne.NewSize(size.Width, 1))

	place := func(object fyne.CanvasObject, span headerSpan, y, height float32) {
		object.Move(fyne.NewPos(span.x, y))
		object.Resize(fyne.NewSize(span.w, height))
		setVisible(span.w > 0, object)
	}
	center := func(object fyne.CanvasObject, span headerSpan, height float32) {
		place(object, span, (row-height)/2, height)
	}

	glyph := headerSpan{headerGlyphX * s, headerGlyphSize * s}
	if h.glyph.Resource == nil {
		glyph.w = 0
	}
	center(h.glyph, glyph, headerGlyphSize*s)
	h.glyph.Refresh()
	center(h.split, fit.divider, headerSplitHeight*s)

	target := h.state.target
	if fit.transport.w > 0 && target != "" {
		target = "· " + target
	}
	h.targetText.SetText(target)
	stage := h.state.stage
	if fit.shortStage {
		stage = h.state.shortStage
	}
	if h.state.errorLine != "" {
		stage = h.state.errorLine
	}
	if stage == "" {
		fit.stage.w = 0
	}
	h.stageText.SetText(stage)

	center(h.stateText, fit.state, row)
	center(h.transportText, fit.transport, row)
	center(h.targetText, fit.target, row)
	center(h.stageText, fit.stage, row)
	center(h.wordText, fit.word, row)
	center(h.nameText, fit.name, row)
	center(h.idText, fit.id, row)
	h.layoutChevron(fit.chevron, row, s)

	inset := headerAreaInset * s
	place(h.statusArea, headerSpan{inset, max(fit.statusEnd-2*inset, 0)}, inset, row-2*inset)
	node := headerSpan{}
	if h.canOpen() {
		node.x = fit.chevron.x
		for _, span := range []headerSpan{fit.word, fit.name, fit.id} {
			if span.w > 0 {
				node.x = min(node.x, span.x)
			}
		}
		node.x -= headerGap * s / 2
		node.w = size.Width - inset - node.x
	}
	place(h.nodeArea, node, inset, row-2*inset)
	center(h.retryArea, fit.button, headerButtonHeight*s)
	center(h.retryText, fit.button, headerButtonHeight*s)
	h.layoutBell(fit.bell, row, s)

	h.layoutBar(fit.bar, row, s)
}

func (h *windowHeader) layoutBell(span headerSpan, row, s float32) {
	inset := headerAreaInset * s
	h.bellArea.Move(fyne.NewPos(span.x, inset))
	h.bellArea.Resize(fyne.NewSize(span.w, row-2*inset))
	setVisible(span.w > 0, h.bellArea, h.bell)

	size := headerBellSize * s
	x := span.x + headerBellPadding*s
	h.bell.Move(fyne.NewPos(x, (row-size)/2))
	h.bell.Resize(fyne.NewSquareSize(size))
	h.bell.Refresh()
	x += size + headerBellCountGap*s
	h.unreadText.Move(fyne.NewPos(x, 0))
	h.unreadText.Resize(fyne.NewSize(max(span.end()-headerBellPadding*s-x, 0), row))
	setVisible(span.w > 0 && h.unreadText.Text != "", h.unreadText)
}

func (h *windowHeader) layoutChevron(span headerSpan, row, s float32) {
	top := (row - headerChevron*s) / 2
	tip := fyne.NewPos(span.x+10.5*s, top+8*s)
	for i, y := range []float32{3.5, 12.5} {
		h.chevron[i].Position1 = fyne.NewPos(span.x+6*s, top+y*s)
		h.chevron[i].Position2 = tip
		setVisible(span.w > 0, h.chevron[i])
		h.chevron[i].Refresh()
	}
}

func (h *windowHeader) layoutBar(span headerSpan, row, s float32) {
	kind := h.state.bar
	if span.w == 0 {
		kind = progressBarNone
	}
	height := progressBarHeight * s
	pos := fyne.NewPos(span.x, (row-height)/2)
	for _, rect := range []*canvas.Rectangle{h.track, h.fill} {
		rect.CornerRadius = height / 2
		setVisible(kind != progressBarNone, rect)
	}
	h.track.Move(pos)
	h.track.Resize(fyne.NewSize(span.w, height))

	switch kind {
	case progressBarValue:
		h.stopAnimation()
		h.fill.Move(pos)
		h.fill.Resize(fyne.NewSize(span.w*float32(h.state.value), height))
	case progressBarAnimated:
		h.fill.Resize(fyne.NewSize(span.w*headerChunk, height))
		h.animate()
	default:
		h.stopAnimation()
	}
}

// animate keeps the chunk of an endless bar moving, or shows it still.
func (h *windowHeader) animate() {
	switch {
	case h.stopped || !h.Visible() || !fyne.CurrentApp().Settings().ShowAnimations():
		h.stopAnimation()
		h.placeChunk(0.5)
	case h.animation == nil:
		h.animation = fyne.NewAnimation(headerChunkPeriod, h.placeChunk)
		h.animation.Curve = fyne.AnimationLinear
		h.animation.AutoReverse = true
		h.animation.RepeatCount = fyne.AnimationRepeatForever
		h.placeChunk(0)
		h.animation.Start()
	default:
		h.placeChunk(h.chunkAt)
	}
}

func (h *windowHeader) placeChunk(at float32) {
	h.chunkAt = at
	way := h.track.Size().Width - h.fill.Size().Width
	h.fill.Move(h.track.Position().AddXY(way*at, 0))
}

func (h *windowHeader) stopAnimation() {
	if h.animation == nil {
		return
	}
	h.animation.Stop()
	h.animation = nil
}

// rescueFocus moves the focus off an area which the state has hidden.
func (h *windowHeader) rescueFocus() {
	if h.window == nil {
		return
	}
	canvas := h.window.Canvas()
	focused := canvas.Focused()
	area, ok := focused.(*headerArea)
	if ok && area != h.statusArea && !area.Visible() {
		canvas.Focus(h.statusArea)
	}
}

func (h *windowHeader) openNode(restore fyne.Focusable) {
	if !h.canOpen() {
		return
	}
	h.actions.OpenLocalNode(h.state.nodeID, func() { h.restoreFocus(restore) })
}

// restoreFocus gives the focus back after a dialog of the header's areas.
func (h *windowHeader) restoreFocus(restore fyne.Focusable) {
	if restore != nil && h.window != nil {
		if area, ok := restore.(*headerArea); ok && !area.Visible() {
			restore = h.statusArea
		}
		h.window.Canvas().Focus(restore)
	}
	h.rescueFocus()
}

// withTooltip shows the text while the pointer is on the area.
func (h *windowHeader) withTooltip(area *headerArea, text func() string) {
	area.hover = func(in bool) { h.hover(area, text, in) }
	area.moved = func() {
		h.tooltips.FollowPointer(area, area.pointerX)
		h.tooltips.PointerMoved(area, func() { h.hover(area, text, true) })
	}
}

func (h *windowHeader) statusText() string { return h.state.fullText() }

func (h *windowHeader) bellTooltipText() string {
	if !h.hasBell() {
		return ""
	}

	return h.state.noticesText()
}

func (h *windowHeader) hover(area *headerArea, text func() string, in bool) {
	if !in {
		h.tooltips.Hide(area)

		return
	}
	if content := h.tooltip(area, text()); content != nil {
		h.tooltips.ShowAtPointer(area, content, area.pointerX)
		h.tooltips.HideWhenIdle(area)
	}
}

// changeTooltip follows a new state. It never opens the tooltip: the pointer may
// have left the window.
func (h *windowHeader) changeTooltip(area *headerArea, text func() string) {
	if content := h.tooltip(area, text()); content != nil {
		h.tooltips.Update(area, content)
	}
}

// tooltip is the tooltip of an area. If there must be none, it hides the open
// one and returns nil.
func (h *windowHeader) tooltip(area *headerArea, text string) fyne.CanvasObject {
	// A state change must not bring the tooltip up behind a dialog.
	covered := h.window != nil && h.window.Canvas().Overlays().Top() != nil
	if text == "" || covered {
		h.tooltips.Hide(area)

		return nil
	}
	label := widget.NewLabel(text)
	width := min(label.MinSize().Width, headerTooltipWidth)
	label.Wrapping = fyne.TextWrapWord
	label.Resize(fyne.NewSize(width, 0))

	return container.NewGridWrap(fyne.NewSize(width, label.MinSize().Height), label)
}

// showStatus opens the full status in a dialog.
func (h *windowHeader) showStatus(restore fyne.Focusable) {
	if h.window == nil {
		return
	}
	h.tooltips.Hide(h.statusArea)

	text := h.state.fullText()
	message := widget.NewLabel(text)
	message.Wrapping = fyne.TextWrapWord
	scroll := container.NewVScroll(message)
	// The wrapped text has no width of its own, so this sizes the dialog.
	scroll.SetMinSize(fyne.NewSize(headerDialogTextWidth, headerDialogTextHeight))
	details := dialog.NewCustomWithoutButtons(headerStatusTitle, scroll, h.window)
	// A selectable label would take the focus on a click and swallow Escape.
	copyButton := newHeaderDialogButton("Copy", theme.ContentCopyIcon(), func() {
		fyne.CurrentApp().Clipboard().SetContent(text)
	}, details.Hide)
	details.SetButtons([]fyne.CanvasObject{
		copyButton, newHeaderDialogButton("Close", nil, details.Hide, details.Hide),
	})
	details.Show()
	remove := addOverviewEscape(h.window.Canvas(), h.window.Canvas().Overlays().Top(), details.Hide)
	details.SetOnClosed(func() {
		remove()
		h.restoreFocus(restore)
	})
}

// headerDialogButton is a button which leaves Escape to its dialog. A focused
// button otherwise keeps it from the canvas.
type headerDialogButton struct {
	widget.Button

	escape func()
}

func newHeaderDialogButton(label string, icon fyne.Resource, tapped, escape func()) *headerDialogButton {
	b := &headerDialogButton{escape: escape}
	b.Text, b.Icon, b.OnTapped = label, icon, tapped
	b.ExtendBaseWidget(b)

	return b
}

func (b *headerDialogButton) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape {
		b.escape()

		return
	}
	b.Button.TypedKey(event)
}

func (h *windowHeader) CreateRenderer() fyne.WidgetRenderer {
	return &windowHeaderRenderer{header: h}
}

type windowHeaderRenderer struct{ header *windowHeader }

func (r *windowHeaderRenderer) Destroy() {}

func (r *windowHeaderRenderer) Objects() []fyne.CanvasObject { return r.header.objects }

// MinSize doesn't depend on the texts, so they can't widen the window.
func (r *windowHeaderRenderer) MinSize() fyne.Size {
	s := r.header.scale()

	return fyne.NewSize(headerMinWidth*s, headerHeight*s)
}

func (r *windowHeaderRenderer) Layout(size fyne.Size) { r.header.layout(size) }

func (r *windowHeaderRenderer) Refresh() {
	h := r.header
	h.apply()
	h.layout(h.Size())
	for _, object := range h.objects {
		object.Refresh()
	}
}
