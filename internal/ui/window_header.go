package ui

import (
	"image/color"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	headerStatusTitle = "Connection status"
	mqttProxyTitle    = "MQTT Proxy"
	headerLocalWord   = "Local"
	headerDot         = "·"

	headerButtonHeight float32 = 25
	headerSplitHeight  float32 = 16
	headerAreaInset    float32 = 2
	headerTooltipWidth float32 = 420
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
	// Disconnect ends the connection from the status dialog, or is nil.
	Disconnect func()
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
	// windowHidden is set while the window of the header is not shown.
	windowHidden bool

	background, bottom, split, track, fill *canvas.Rectangle
	glyph, cloud                           *canvas.Image
	chevron                                [2]*canvas.Line
	bell                                   *canvas.Image

	transportText, dotText, targetText, stageText, detailText *themedText
	wordText, nameText, idText, retryText                     *themedText
	unreadText                                                *themedText

	statusArea, cloudArea, bellArea, nodeArea, retryArea *headerArea
	// details is the open dialog of the status or the MQTT proxy, or nil.
	details *headerDetails

	// pulses are the icons which blink on packet activity, pictures their colors.
	pulses   [headerPulseSlots]headerPulse
	pictures map[resources.UIIcon]*headerPulsePictures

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
		cloud:         &canvas.Image{FillMode: canvas.ImageFillContain},
		chevron:       [2]*canvas.Line{canvas.NewLine(color.Transparent), canvas.NewLine(color.Transparent)},
		transportText: text(widgets.WindowColorText, -1, true),
		dotText:       text(widgets.WindowColorMuted, -1, false),
		targetText:    text(widgets.WindowColorText, -1, false),
		stageText:     text(widgets.WindowColorWarn, -1, true),
		detailText:    text(widgets.WindowColorMuted, -1, false),
		wordText:      text(widgets.WindowColorMuted, -2, false),
		nameText:      text(widgets.WindowColorText, -1, true),
		idText:        text(widgets.WindowColorMuted, -2, false),
		retryText:     text(widgets.WindowColorAccent, -2, true),
		bell:          &canvas.Image{FillMode: canvas.ImageFillContain},
		unreadText:    text(widgets.WindowColorWarn, -2, true),
	}
	h.pictures = map[resources.UIIcon]*headerPulsePictures{}
	for i, image := range [headerPulseSlots]*canvas.Image{h.glyph, h.cloud} {
		h.pulses[i] = headerPulse{image: image, clock: headerPulseClock{now: time.Now}}
	}
	h.transportText.Truncate = true
	h.targetText.Truncate = true
	h.stageText.Truncate = true
	h.detailText.Truncate = true
	h.dotText.Text = headerDot
	h.nameText.Truncate = true
	h.retryText.Alignment = fyne.TextAlignCenter
	h.retryText.Text = connectText
	h.wordText.Text = headerLocalWord

	h.statusArea = newHeaderArea(func() string {
		return headerStatusTitle + ": " + strings.ReplaceAll(h.state.fullText(), "\n", ", ") + ". Show details"
	}, h.showStatus)
	h.withTooltip(h.statusArea, h.statusText)
	h.cloudArea = newHeaderArea(func() string {
		return h.cloudTooltipText() + ". Show details"
	}, h.showProxy)
	h.withTooltip(h.cloudArea, h.cloudTooltipText)
	h.bellArea = newHeaderArea(func() string {
		return "Node notices: " + h.state.noticesText() + ". Show details"
	}, h.showNotices)
	h.withTooltip(h.bellArea, h.bellTooltipText)
	h.nodeArea = newHeaderArea(func() string {
		return "Open local node " + h.state.nodeName + " " + h.state.nodeID
	}, h.openNode)
	h.retryArea = newHeaderArea(func() string { return connectText }, func(fyne.Focusable) {
		h.actions.Retry()
	})
	h.retryArea.button = true

	h.objects = []fyne.CanvasObject{
		h.background, h.bottom,
		// The areas come before what is drawn over them. Their order is the focus order.
		h.statusArea, h.cloudArea, h.bellArea, h.nodeArea, h.retryArea,
		h.glyph, h.transportText, h.dotText, h.targetText, h.split, h.cloud,
		h.stageText, h.detailText, h.track, h.fill,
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
	h.updateDetails()
	if h.statusArea.hovered {
		h.changeTooltip(h.statusArea, h.statusText)
	}
	if h.cloudArea.hovered {
		h.changeTooltip(h.cloudArea, h.cloudTooltipText)
	}
	if h.bellArea.hovered {
		h.changeTooltip(h.bellArea, h.bellTooltipText)
	}
}

func (h *windowHeader) State() windowHeaderState { return h.state }

// ApplyTheme redraws the glyphs and colors after a theme change.
func (h *windowHeader) ApplyTheme() { h.Refresh() }

// Hide also ends the pulses, and the animation which Show starts again.
func (h *windowHeader) Hide() {
	h.endPulses()
	h.stopAnimation()
	h.BaseWidget.Hide()
}

func (h *windowHeader) Show() {
	h.BaseWidget.Show()
	h.layout(h.Size())
}

// stop ends the animations for good.
func (h *windowHeader) stop() {
	h.stopped = true
	h.endPulses()
	h.stopAnimation()
}

// apply takes colors, the glyphs and fixed texts from the state and theme.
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
	h.drawIcons()
	h.transportText.SetText(state.transport)
	h.targetText.SetText(state.target)
	h.stageText.SetColorName(state.tone)
	h.detailText.SetText(state.errorLine)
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

// drawIcons is the only place which picks the glyphs of the node and the cloud.
// A change of them needs no layout. A running pulse keeps its icon unless the
// glyph changes or it may no longer blink.
func (h *windowHeader) drawIcons() {
	variant := theme.VariantLight
	if widgets.IsDarkTheme(h.Theme()) {
		variant = theme.VariantDark
	}
	animations := fyne.CurrentApp().Settings().ShowAnimations()
	for i, glyph := range [headerPulseSlots]resources.UIIcon{h.state.glyph, h.state.cloud} {
		pulse := &h.pulses[i]
		if glyph != pulse.glyph {
			stopPulse(pulse)
			pulse.glyph = glyph
			pulse.clock.since = pulse.clock.now()
		}
		// A blinking icon rests on its idle color.
		icon := glyph
		if blinking, ok := headerPulseIcons[glyph]; ok && pulse.blink && animations {
			icon = blinking.idle
		} else {
			stopPulse(pulse)
		}
		if pulse.animation != nil {
			continue
		}
		var resource fyne.Resource
		if icon != "" {
			resource = resources.UIIconResource(icon, variant)
		}
		image := pulse.image
		if image.Resource != resource || (resource == nil && image.Image != nil) {
			// Without the picture which a pulse may have left.
			image.Resource, image.Image = resource, nil
			image.Refresh()
		}
	}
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
		glyph:     state.glyph != "",
		transport: min(measure(h.transportText, state.transport), headerTransportMax*s),
		dot:       measure(h.dotText, headerDot),
		target:    measure(h.targetText, state.target),
		cloud:     state.cloud != "",
		detail:    measure(h.detailText, state.errorLine),
		bar:       state.bar != progressBarNone,
	}
	forms := [headerStageForms]string{state.stage, state.shortStage, state.shortestStage}
	if state.counts {
		forms = [headerStageForms]string{
			headerCountsTemplate, headerShortCountsTemplate, headerShortestCountsTemplate,
		}
	}
	for i, form := range forms {
		w.stage[i] = measure(h.stageText, form)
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
		w.button = measure(h.retryText, connectText) + 2*headerButtonPadding*s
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

	center(h.glyph, fit.glyph, headerIconSize*s)
	center(h.cloud, fit.cloud, headerIconSize*s)
	center(h.split, fit.divider, headerSplitHeight*s)

	forms := [headerStageForms]string{h.state.stage, h.state.shortStage, h.state.shortestStage}
	stage := forms[fit.stageForm]
	if stage == "" {
		fit.stage.w = 0
	}
	h.stageText.SetText(stage)

	center(h.transportText, fit.transport, row)
	center(h.dotText, fit.dot, row)
	center(h.targetText, fit.target, row)
	center(h.stageText, fit.stage, row)
	center(h.detailText, fit.detail, row)
	center(h.wordText, fit.word, row)
	center(h.nameText, fit.name, row)
	center(h.idText, fit.id, row)
	h.layoutChevron(fit.chevron, row, s)

	inset := headerAreaInset * s
	place(h.statusArea, fit.groupArea, inset, row-2*inset)
	place(h.cloudArea, fit.cloudArea, inset, row-2*inset)
	local := fit.localArea
	if !h.canOpen() {
		local = headerSpan{}
	}
	place(h.nodeArea, local, inset, row-2*inset)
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

func (h *windowHeader) cloudTooltipText() string {
	if h.state.cloud == "" {
		return ""
	}
	status, _ := mqttProxyStatusWord(h.state)

	return mqttProxyTitle + ": " + status
}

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

// AccessibilityLabel names the cross, which has no text.
func (b *headerDialogButton) AccessibilityLabel() string {
	if b.Text == "" {
		return headerDetailsClose
	}

	return b.Text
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

// Refresh follows a change of the theme or of Fyne's settings, which ends the
// pulses.
func (r *windowHeaderRenderer) Refresh() {
	h := r.header
	h.endPulses()
	h.apply()
	h.layout(h.Size())
	for _, object := range h.objects {
		object.Refresh()
	}
	h.updateDetails()
}
