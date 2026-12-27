package ui

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatNoticeInsetSide float32 = 14
	chatNoticeInsetTop  float32 = 5
	// With the composer's inset this makes 16.
	chatNoticeInsetBottom float32 = 6
	chatNoticeHeight      float32 = 34
	chatNoticeRadius      float32 = 5
	chatNoticePadding     float32 = 10
	chatNoticeIconSize    float32 = 17
	chatNoticeButton      float32 = 28
	chatNoticeMaxLines            = 3
	// For this long after the rows have changed, their buttons do nothing: the
	// second click of a pair would hit what has taken the place of the first.
	chatNoticeSettle = 500 * time.Millisecond
)

// chatNoticeList shows the notices above the composer. It has one row for each
// kind, so that a focused button never changes what it does.
//
// Without notices it takes no height but stays visible: Fyne knows the canvas
// only of what it has seen visible, and could not repaint a hidden view. So it
// goes into a box without spacing.
type chatNoticeList struct {
	widget.BaseWidget

	rows  [chatNoticeKinds]*chatNoticeRow // by chatNoticeKind
	shown []*chatNoticeRow                // in the order given

	now func() time.Time
	// changed is when a row last appeared, moved or got other content, keyed
	// when a button was last pressed by key.
	changed, keyed time.Time
}

// newChatNoticeList makes an empty view. tooltips may be nil.
func newChatNoticeList(events chatNoticeEvents, tooltips *widgets.HoverTooltipManager) *chatNoticeList {
	l := &chatNoticeList{now: time.Now}
	for kind := range chatNoticeKinds {
		l.rows[kind] = newChatNoticeRow(l, kind, events, tooltips)
		l.rows[kind].Hide()
	}
	l.ExtendBaseWidget(l)

	return l
}

// moved is for whatever has moved the rows on the screen.
func (l *chatNoticeList) moved() { l.changed = l.now() }

func (l *chatNoticeList) settled() bool { return l.now().Sub(l.changed) >= chatNoticeSettle }

// typed ends the hold of a button's key: what follows new text is meant.
func (l *chatNoticeList) typed() { l.keyed = time.Time{} }

// justKeyed reports that a button was pressed by key a moment ago, after which
// the focus may be somewhere else.
func (l *chatNoticeList) justKeyed() bool { return l.now().Sub(l.keyed) < chatNoticeSettle }

func (l *chatNoticeList) Move(position fyne.Position) {
	if position != l.Position() {
		l.moved()
	}
	l.BaseWidget.Move(position)
}

// content is what the rows show.
func (l *chatNoticeList) content() (content [chatNoticeKinds]chatNotice) {
	for kind, row := range l.rows {
		if row.Visible() {
			content[kind] = chatNotice{Text: row.text.text, Retry: row.retry.Visible()}
		}
	}

	return content
}

// SetNotices replaces what is shown.
func (l *chatNoticeList) SetNotices(notices []chatNotice) {
	before := l.MinSize()
	content := l.content()
	defer func() {
		if l.content() != content {
			l.moved()
		}
	}()
	l.shown = l.shown[:0]
	var used [chatNoticeKinds]bool
	for _, notice := range notices {
		if notice.Kind < 0 || int(notice.Kind) >= len(l.rows) {
			continue
		}
		row := l.rows[notice.Kind]
		if !used[notice.Kind] {
			l.shown = append(l.shown, row)
			used[notice.Kind] = true
		}
		row.bind(notice)
	}
	for kind, row := range l.rows {
		if !used[kind] {
			row.hide()
		}
	}
	l.Refresh()
	l.notify(before)
}

// Hide also drops the focus and the tooltips of the rows.
func (l *chatNoticeList) Hide() {
	for _, row := range l.rows {
		row.leave()
	}
	l.BaseWidget.Hide()
}

// notify marks the canvas dirty if the height changed, for the driver to lay
// out the parent.
func (l *chatNoticeList) notify(before fyne.Size) {
	if l.MinSize() == before {
		return
	}
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(l); canvas != nil {
		canvas.Refresh(l)
	}
}

func (l *chatNoticeList) CreateRenderer() fyne.WidgetRenderer {
	return &chatNoticeListRenderer{list: l}
}

type chatNoticeListRenderer struct {
	list *chatNoticeList
}

func (r *chatNoticeListRenderer) Destroy() {}

func (r *chatNoticeListRenderer) Objects() []fyne.CanvasObject {
	// The order of Tab is that of the screen.
	return []fyne.CanvasObject{
		r.list.rows[chatNoticeResend], r.list.rows[chatNoticeReaction], r.list.rows[chatNoticeMessage],
	}
}

func (r *chatNoticeListRenderer) MinSize() fyne.Size {
	if len(r.list.shown) == 0 {
		return fyne.Size{}
	}
	gaps := float32(len(r.list.shown)-1) * theme.Padding()
	size := fyne.NewSize(0, chatNoticeInsetTop+gaps+chatNoticeInsetBottom)
	for _, row := range r.list.shown {
		rowSize := row.MinSize()
		size.Width = max(size.Width, rowSize.Width+2*chatNoticeInsetSide)
		size.Height += rowSize.Height
	}

	return size
}

func (r *chatNoticeListRenderer) Layout(size fyne.Size) {
	before := r.MinSize()
	width := max(size.Width-2*chatNoticeInsetSide, 0)
	y := chatNoticeInsetTop
	for _, row := range r.list.shown {
		// The width decides the number of lines, and with it the height.
		row.Resize(fyne.NewSize(width, row.Size().Height))
		height := row.MinSize().Height
		size, position := fyne.NewSize(width, height), fyne.NewPos(chatNoticeInsetSide, y)
		if size != row.placed || position != row.Position() {
			row.placed = size
			r.list.moved()
		}
		row.Resize(size)
		row.Move(position)
		y += height + theme.Padding()
	}
	r.list.notify(before)
}

func (r *chatNoticeListRenderer) Refresh() {
	for _, row := range r.list.shown {
		row.Refresh()
	}
	r.Layout(r.list.Size())
}

// chatNoticeRow is one notice.
type chatNoticeRow struct {
	widget.BaseWidget

	face           *canvas.Rectangle
	icon           *nodeGlyphIcon
	text           *chatNoticeText
	retry, dismiss *chatButton
	// placed is the size which the list gave the row last.
	placed fyne.Size
}

func newChatNoticeRow(
	list *chatNoticeList,
	kind chatNoticeKind,
	events chatNoticeEvents,
	tooltips *widgets.HoverTooltipManager,
) *chatNoticeRow {
	r := &chatNoticeRow{
		face: canvas.NewRectangle(color.Transparent),
		icon: newNodeGlyphIcon(resources.GlyphWarning, widgets.WindowColorBad),
		text: newChatNoticeText(tooltips),
	}
	button := func(label string, look chatButtonLook, report func(chatNoticeKind)) *chatButton {
		var b *chatButton
		b = newChatButton(label, look, func(restore fyne.Focusable) {
			if report != nil && list.settled() {
				if b.byKey {
					list.keyed = list.now()
				}
				report(kind)
			}
			chatNoticeRestoreFocus(b, restore)
		})
		b.onEscape = events.Escape
		b.SetTooltips(tooltips)

		return b
	}
	r.retry = button("Retry", chatButtonLook{
		Text:           "Retry",
		Bold:           true,
		TextSizeOffset: -1,
		Color:          widgets.WindowColorBad,
	}, events.Retry)
	r.dismiss = button("Dismiss", chatButtonLook{
		Glyph:     resources.GlyphClose,
		GlyphSize: chatComposerIconSize,
		Color:     widgets.WindowColorBad,
		Size:      fyne.NewSquareSize(chatNoticeButton),
	}, events.Dismiss)
	r.ExtendBaseWidget(r)

	return r
}

// chatNoticeRestoreFocus gives the focus back to what had it before a click.
func chatNoticeRestoreFocus(from *chatButton, to fyne.Focusable) {
	drawn, ok := to.(fyne.CanvasObject)
	if !ok || to == fyne.Focusable(from) || !drawn.Visible() {
		return
	}
	if disabled, ok := to.(fyne.Disableable); ok && disabled.Disabled() {
		return
	}
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(drawn); canvas != nil {
		canvas.Focus(to)
	}
}

func (r *chatNoticeRow) bind(notice chatNotice) {
	r.text.setText(notice.Text)
	if notice.Retry {
		r.retry.Show()
	} else {
		r.retry.Hide()
	}
	r.dismiss.Show()
	r.Show()
}

// leave drops the focus and tooltips, which a hidden parent would keep.
func (r *chatNoticeRow) leave() {
	r.text.tooltips.Hide(r.text)
	for _, button := range []*chatButton{r.retry, r.dismiss} {
		button.tooltips.Hide(button)
		button.unfocus()
	}
}

func (r *chatNoticeRow) hide() {
	r.leave()
	r.retry.Hide()
	r.dismiss.Hide()
	r.Hide()
}

func (r *chatNoticeRow) CreateRenderer() fyne.WidgetRenderer {
	renderer := &chatNoticeRowRenderer{row: r}
	renderer.Refresh()

	return renderer
}

type chatNoticeRowRenderer struct {
	row *chatNoticeRow
}

func (r *chatNoticeRowRenderer) Destroy() {}

func (r *chatNoticeRowRenderer) Objects() []fyne.CanvasObject {
	row := r.row

	return []fyne.CanvasObject{row.face, row.icon, row.text, row.retry, row.dismiss}
}

// sides is the width left and right of the text.
func (r *chatNoticeRowRenderer) sides() (left, right float32) {
	left = 2*chatNoticePadding + chatNoticeIconSize
	right = chatNoticeButton + 2*theme.Padding()
	if r.row.retry.Visible() {
		right += r.row.retry.MinSize().Width + theme.Padding()
	}

	return left, right
}

func (r *chatNoticeRowRenderer) textWidth(width float32) float32 {
	left, right := r.sides()

	return max(width-left-right, 0)
}

func (r *chatNoticeRowRenderer) MinSize() fyne.Size {
	left, right := r.sides()
	text := r.row.text.height(r.textWidth(r.row.Size().Width))

	return fyne.NewSize(left+right+2*chatNoticeButton, max(chatNoticeHeight, text+2*theme.Padding()))
}

func (r *chatNoticeRowRenderer) Layout(size fyne.Size) {
	row := r.row
	row.face.Resize(size)
	// The icon and the buttons stay level with the first line.
	top := (chatNoticeHeight - chatNoticeIconSize) / 2
	row.icon.Resize(fyne.NewSquareSize(chatNoticeIconSize))
	row.icon.Move(fyne.NewPos(chatNoticePadding, top))

	left, _ := r.sides()
	width := r.textWidth(size.Width)
	height := row.text.height(width)
	// The buttons take the focus, the text doesn't: a keyboard user reads a cut
	// text from Dismiss.
	tooltip := row.dismiss.label
	if row.text.cut(width) {
		tooltip += "\n" + chatComposerTooltipText(row.text.text, row.Theme())
	}
	row.dismiss.SetTooltip(tooltip)
	row.text.Resize(fyne.NewSize(width, height))
	row.text.Move(fyne.NewPos(left, max((size.Height-height)/2, 0)))

	buttonTop := (chatNoticeHeight - chatNoticeButton) / 2
	x := size.Width - chatNoticeButton - theme.Padding()
	row.dismiss.Resize(fyne.NewSquareSize(chatNoticeButton))
	row.dismiss.Move(fyne.NewPos(x, buttonTop))
	retry := row.retry.MinSize()
	row.retry.Resize(fyne.NewSize(retry.Width, chatNoticeButton))
	row.retry.Move(fyne.NewPos(x-retry.Width-theme.Padding(), buttonTop))
}

func (r *chatNoticeRowRenderer) Refresh() {
	row := r.row
	th := row.Theme()
	row.face.FillColor = nodeThemeColor(th, widgets.ChatColorNotice)
	row.face.CornerRadius = chatNoticeRadius
	row.face.Refresh()
	row.retry.Refresh()
	row.dismiss.Refresh()
	row.icon.Refresh()
	row.text.Refresh()
	r.Layout(row.Size())
}

// chatNoticeText is the reason, on at most a few lines, with all of it on hover.
type chatNoticeText struct {
	widget.BaseWidget

	text     string
	tooltips *widgets.HoverTooltipManager
}

var _ desktop.Hoverable = (*chatNoticeText)(nil)

func newChatNoticeText(tooltips *widgets.HoverTooltipManager) *chatNoticeText {
	t := &chatNoticeText{tooltips: tooltips}
	t.ExtendBaseWidget(t)

	return t
}

func (t *chatNoticeText) setText(text string) {
	if t.text == text {
		return
	}
	t.text = text
	t.tooltips.Hide(t)
	t.Refresh()
}

func (t *chatNoticeText) textSize() float32 {
	return t.Theme().Size(theme.SizeNameText) - 1
}

// lines wraps the text. The last line which fits ends with an ellipsis if there
// is more.
func (t *chatNoticeText) lines(width float32) []string {
	size := t.textSize()
	wrapped := wrapChatText(t.text, width, size, fyne.TextStyle{})
	count := min(len(wrapped), chatNoticeMaxLines)
	lines := make([]string, count)
	for i := range lines {
		lines[i] = wrapped[i].Text
	}
	if len(wrapped) > count && width > 0 {
		lines[count-1] = shortenChatLine(t.text[wrapped[count-1].Start:], width, size, fyne.TextStyle{})
	}

	return lines
}

// cut reports that not all of the text is shown.
func (t *chatNoticeText) cut(width float32) bool {
	return len(wrapChatText(t.text, width, t.textSize(), fyne.TextStyle{})) > chatNoticeMaxLines
}

func (t *chatNoticeText) lineHeight() float32 {
	return fyne.MeasureText("M", t.textSize(), fyne.TextStyle{}).Height
}

func (t *chatNoticeText) height(width float32) float32 {
	return float32(len(t.lines(width))) * t.lineHeight()
}

func (t *chatNoticeText) MouseIn(*desktop.MouseEvent) { t.showTooltip() }

func (t *chatNoticeText) MouseMoved(*desktop.MouseEvent) {
	t.tooltips.PointerMoved(t, t.showTooltip)
}

func (t *chatNoticeText) MouseOut() { t.tooltips.Hide(t) }

func (t *chatNoticeText) showTooltip() {
	t.tooltips.Show(t, chatComposerTooltip(t.text, t.Theme()))
	t.tooltips.HideWhenIdle(t)
}

func (t *chatNoticeText) CreateRenderer() fyne.WidgetRenderer {
	return &chatNoticeTextRenderer{text: t}
}

type chatNoticeTextRenderer struct {
	text  *chatNoticeText
	drawn []fyne.CanvasObject
}

func (r *chatNoticeTextRenderer) Destroy() {}

func (r *chatNoticeTextRenderer) Objects() []fyne.CanvasObject { return r.drawn }

func (r *chatNoticeTextRenderer) MinSize() fyne.Size { return fyne.Size{} }

func (r *chatNoticeTextRenderer) Layout(size fyne.Size) {
	t := r.text
	lines := t.lines(size.Width)
	ink := nodeThemeColor(t.Theme(), widgets.WindowColorBad)
	r.drawn = r.drawn[:0]
	for i, line := range lines {
		text := canvas.NewText(line, ink)
		text.TextSize = t.textSize()
		text.Move(fyne.NewPos(0, float32(i)*t.lineHeight()))
		text.Resize(fyne.NewSize(size.Width, t.lineHeight()))
		r.drawn = append(r.drawn, text)
	}
}

func (r *chatNoticeTextRenderer) Refresh() {
	r.Layout(r.text.Size())
	canvas.Refresh(r.text)
}
