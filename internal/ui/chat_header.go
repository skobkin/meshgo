//nolint:unused // The tab of the later stage uses it.
package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatHeaderMinHeight    float32 = 44
	chatHeaderPaddingY     float32 = 8
	chatHeaderPaddingLeft  float32 = 16
	chatHeaderPaddingRight float32 = 15
	chatHeaderIconSize     float32 = 18
	chatHeaderIconGap      float32 = 10
	chatHeaderGap          float32 = 14
	chatHeaderButtonSize   float32 = 32
	chatHeaderButtonGap    float32 = 3
	chatHeaderGlyphSize    float32 = 19

	chatHeaderTitleSize    float32 = 4 // added to the text size
	chatHeaderSubtitleSize float32 = -2
	chatHeaderPausedSize   float32 = -1

	chatHeaderPausedText = "Send paused"
	// chatHeaderTitleMin is as much as the narrowest header shows of a title.
	chatHeaderTitleMin = "Mmm" + textEllipsis
)

// chatHeaderHeight is shared with the heading of the chat list, which lines up
// with the header.
func chatHeaderHeight(th fyne.Theme) float32 {
	title := fyne.MeasureText("Ag", th.Size(theme.SizeNameText)+chatHeaderTitleSize, fyne.TextStyle{Bold: true})

	return max(chatHeaderMinHeight, title.Height+2*chatHeaderPaddingY*nodeTextScale(th))
}

// chatHeaderBar is the header above the timeline. Its buttons get the focus
// which the user had before a press back before they report it, so whatever the
// tab opens gives the focus back there when it closes.
type chatHeaderBar struct {
	widget.BaseWidget

	events   chatHeaderEvents
	tooltips *widgets.HoverTooltipManager
	state    chatHeaderState

	icon            *nodeGlyphIcon
	title, subtitle *themedText
	// titleHover shows a cut title; titleButton lies over the title of a peer
	// and opens the node info instead.
	titleHover                            *chatHeaderHover
	titleButton, pausedButton             *chatButton
	searchButton, shareButton, infoButton *chatButton
	moreButton                            *chatButton
	background, divider                   *canvas.Rectangle
}

var _ chatHeaderView = (*chatHeaderBar)(nil)

// newChatHeaderBar makes the header. tooltips may be nil.
func newChatHeaderBar(events chatHeaderEvents, tooltips *widgets.HoverTooltipManager) *chatHeaderBar {
	h := &chatHeaderBar{
		events:     events,
		tooltips:   tooltips,
		icon:       newNodeGlyphIcon(resources.GlyphChannel, widgets.WindowColorMuted),
		title:      newThemedText("", widgets.WindowColorText),
		subtitle:   newThemedText("", widgets.WindowColorMuted),
		background: canvas.NewRectangle(color.Transparent),
		divider:    canvas.NewRectangle(color.Transparent),
	}
	h.title.SizeOffset, h.title.Style, h.title.Truncate = chatHeaderTitleSize, fyne.TextStyle{Bold: true}, true
	h.subtitle.SizeOffset = chatHeaderSubtitleSize
	h.titleHover = newChatHeaderHover(tooltips)

	button := func(label string, look chatButtonLook, activate func(restore fyne.Focusable)) *chatButton {
		b := newChatButton(label, look, activate)
		b.onEscape = h.escape
		b.SetTooltips(tooltips)

		return b
	}
	glyph := func(name resources.Glyph) chatButtonLook {
		return chatButtonLook{
			Glyph: name, GlyphSize: chatHeaderGlyphSize, Size: fyne.NewSquareSize(chatHeaderButtonSize),
		}
	}
	h.titleButton = button("Node info", chatButtonLook{}, func(restore fyne.Focusable) {
		h.report(restore, h.events.Menu.NodeInfo)
	})
	// A press hides the tooltip, which is all this control has to tell.
	h.pausedButton = button(chatHeaderPausedText, chatButtonLook{
		Text: chatHeaderPausedText, Bold: true, TextSizeOffset: chatHeaderPausedSize, Color: widgets.WindowColorWarn,
	}, func(restore fyne.Focusable) {
		h.restoreFocus(restore)
		h.pausedButton.showTooltip()
	})
	h.searchButton = button("Search", glyph(resources.GlyphSearch), nil)
	h.searchButton.Disable()
	h.shareButton = button("Share channel", glyph(resources.GlyphShare), func(restore fyne.Focusable) {
		h.report(restore, h.events.Menu.Share)
	})
	h.infoButton = button("Node info", glyph(resources.GlyphInfo), func(restore fyne.Focusable) {
		h.report(restore, h.events.Menu.NodeInfo)
	})
	h.moreButton = button("More", glyph(resources.GlyphMore), h.showMenu)
	h.ExtendBaseWidget(h)

	return h
}

// SetState shows another chat, or none.
func (h *chatHeaderBar) SetState(state chatHeaderState) {
	moved := state.ChatKey != h.state.ChatKey
	if moved {
		h.tooltips.Hide(nil)
	}
	reason := moved || state.PausedReason != h.state.PausedReason
	h.state = state

	glyph := chatListGlyph(state.Kind)
	if h.icon.resource.glyph != glyph {
		h.icon.resource = newNodeGlyph(glyph, widgets.WindowColorMuted)
		h.icon.Refresh()
	}
	h.title.SetText(compactWhitespace(state.Title))
	h.subtitle.SetText(state.Subtitle)
	h.titleButton.SetLabel("Node info: " + state.Title)
	if state.PausedReason != "" {
		h.pausedButton.SetLabel(chatHeaderPausedText + ": " + state.PausedReason)
		h.pausedButton.SetTooltip(state.PausedReason)
	}
	if state.Menu.ShareDisabled {
		h.shareButton.Disable()
	} else {
		h.shareButton.Enable()
	}
	h.Refresh()
	// Shown after the layout, which may have moved the control.
	paused := h.pausedButton
	if reason && state.PausedReason != "" && (paused.focused || paused.hovered) {
		paused.showTooltip()
	}
}

// Leave drops what a hidden header must not keep: the focus, the tooltips and
// the pointer's marks. Hide does it; call it when only a parent gets hidden.
func (h *chatHeaderBar) Leave() {
	for _, button := range h.buttons() {
		button.unfocus()
		button.MouseOut()
	}
	h.tooltips.Hide(h.titleHover)
}

func (h *chatHeaderBar) Hide() {
	h.Leave()
	h.BaseWidget.Hide()
}

func (h *chatHeaderBar) buttons() []*chatButton {
	return []*chatButton{
		h.titleButton, h.pausedButton, h.searchButton, h.shareButton, h.infoButton, h.moreButton,
	}
}

func (h *chatHeaderBar) escape() {
	if h.events.Escape != nil {
		h.events.Escape()
	}
}

// restoreFocus gives the focus back to what had it before a press.
func (h *chatHeaderBar) restoreFocus(restore fyne.Focusable) {
	object, ok := restore.(fyne.CanvasObject)
	if !ok {
		return
	}
	if c := fyne.CurrentApp().Driver().CanvasForObject(object); c != nil {
		c.Focus(restore)
	}
}

func (h *chatHeaderBar) report(restore fyne.Focusable, event func(string, uint64)) {
	// Focusing may run the tab's code, so the chat is taken first.
	state := h.state
	h.restoreFocus(restore)
	if event != nil {
		event(state.ChatKey, state.Revision)
	}
}

// showMenu opens the menu under the overflow button.
func (h *chatHeaderBar) showMenu(restore fyne.Focusable) {
	state := h.state
	h.restoreFocus(restore)
	driver := fyne.CurrentApp().Driver()
	position := driver.AbsolutePositionForObject(h.moreButton)
	chatMenuShow(
		driver.CanvasForObject(h), position.AddXY(h.moreButton.Size().Width, h.moreButton.Size().Height), true,
		chatMenuFor(state.Menu, state.ChatKey, state.Revision, true, h.events.Menu),
	)
}

func (h *chatHeaderBar) CreateRenderer() fyne.WidgetRenderer {
	r := &chatHeaderRenderer{header: h}
	r.Refresh()

	return r
}

type chatHeaderRenderer struct {
	header *chatHeaderBar
}

func (r *chatHeaderRenderer) Destroy() {}

// Objects are in the order in which Tab visits the buttons.
func (r *chatHeaderRenderer) Objects() []fyne.CanvasObject {
	h := r.header

	return []fyne.CanvasObject{
		h.background, h.divider, h.icon, h.title, h.subtitle,
		h.titleHover, h.titleButton, h.pausedButton,
		h.searchButton, h.shareButton, h.infoButton, h.moreButton,
	}
}

// MinSize leaves room for what always stays. It is the same in every state, so
// that the window doesn't change with the chat.
func (r *chatHeaderRenderer) MinSize() fyne.Size {
	h := r.header
	th := h.Theme()
	title := fyne.MeasureText(chatHeaderTitleMin, th.Size(theme.SizeNameText)+chatHeaderTitleSize, h.title.Style)

	return fyne.NewSize(
		chatHeaderPaddingLeft+chatHeaderIconSize+chatHeaderIconGap+title.Width+
			chatHeaderGap+h.pausedWidth()+chatHeaderGap+h.moreButton.MinSize().Width+chatHeaderPaddingRight,
		chatHeaderHeight(th),
	)
}

// pausedWidth is that of the words "Send paused", without the button's padding.
func (h *chatHeaderBar) pausedWidth() float32 {
	return h.pausedButton.MinSize().Width - 2*chatButtonPadding
}

// chatHeaderFit is which of the parts that may go are shown.
type chatHeaderFit struct {
	Search, Action, Subtitle bool
	// TitleWidth is what the title gets.
	TitleWidth float32
}

// chatHeaderWidths is what the parts of the header need.
type chatHeaderWidths struct {
	Title, Subtitle float32
	// Paused is zero while sending is not paused.
	Paused, Button float32
	HasAction      bool
}

// fit drops what may go until the title fits: search first, then Share or Node
// info, then the subtitle. After that the title is cut.
func (w chatHeaderWidths) fit(width float32) chatHeaderFit {
	fit := chatHeaderFit{Search: true, Action: w.HasAction, Subtitle: w.Subtitle > 0}
	room := func() float32 {
		room := width - chatHeaderPaddingLeft - chatHeaderIconSize - chatHeaderIconGap -
			chatHeaderPaddingRight - w.Button - chatHeaderGap
		// With search the middle place is kept, so that it doesn't move from one
		// chat to another.
		if fit.Search {
			room -= 2 * (w.Button + chatHeaderButtonGap)
		} else if fit.Action {
			room -= w.Button + chatHeaderButtonGap
		}
		if w.Paused > 0 {
			room -= w.Paused + chatHeaderGap
		}

		return room
	}
	fits := func() bool {
		need := w.Title
		if fit.Subtitle {
			need += chatHeaderGap + w.Subtitle
		}

		return need <= room()
	}
	for _, shown := range []*bool{&fit.Search, &fit.Action, &fit.Subtitle} {
		if fits() {
			break
		}
		*shown = false
	}
	left := room()
	if fit.Subtitle {
		left -= chatHeaderGap + w.Subtitle
	}
	fit.TitleWidth = max(min(w.Title, left), 0)

	return fit
}

func (r *chatHeaderRenderer) Layout(size fyne.Size) {
	h := r.header
	th := h.Theme()
	textSize := th.Size(theme.SizeNameText)
	height := size.Height - 1
	place := func(object fyne.CanvasObject, x, width, objectHeight float32) {
		object.Move(fyne.NewPos(x, (height-objectHeight)/2))
		object.Resize(fyne.NewSize(max(width, 0), objectHeight))
	}
	// Rounded up, so that a text which fits is not cut.
	measure := func(text *themedText) fyne.Size {
		if text.Text == "" {
			return fyne.Size{}
		}
		measured := fyne.MeasureText(text.Text, textSize+text.SizeOffset, text.Style)

		return fyne.NewSize(measured.Width+1, measured.Height)
	}
	h.background.Resize(size)
	h.divider.Resize(fyne.NewSize(size.Width, 1))
	h.divider.Move(fyne.NewPos(0, height))

	open := h.state.ChatKey != ""
	kind := h.state.Kind
	action := h.shareButton
	hasAction := kind == chatKindChannel && h.state.Menu.Share
	if kind == chatKindDM {
		action, hasAction = h.infoButton, h.state.Menu.NodeInfo
	}
	title, subtitle := measure(h.title), measure(h.subtitle)
	widths := chatHeaderWidths{
		Title:     title.Width,
		Subtitle:  subtitle.Width,
		Button:    h.moreButton.MinSize().Width,
		HasAction: hasAction,
	}
	if h.state.PausedReason != "" {
		widths.Paused = h.pausedWidth()
	}
	fit := widths.fit(size.Width)

	chatHeaderSetShown(h.icon, open)
	chatHeaderSetShown(h.title, open)
	chatHeaderSetShown(h.subtitle, open && fit.Subtitle)
	chatHeaderSetShown(h.pausedButton, open && widths.Paused > 0)
	chatHeaderSetShown(h.moreButton, open)
	chatHeaderSetShown(h.searchButton, open && fit.Search)
	chatHeaderSetShown(h.shareButton, open && fit.Action && action == h.shareButton)
	chatHeaderSetShown(h.infoButton, open && fit.Action && action == h.infoButton)
	named := open && kind == chatKindDM && h.state.Menu.NodeInfo
	cut := open && fit.TitleWidth < title.Width
	chatHeaderSetShown(h.titleButton, named)
	chatHeaderSetShown(h.titleHover, cut && !named)

	x := chatHeaderPaddingLeft
	place(h.icon, x, chatHeaderIconSize, chatHeaderIconSize)
	x += chatHeaderIconSize + chatHeaderIconGap
	place(h.title, x, fit.TitleWidth, title.Height)
	place(h.titleHover, x, fit.TitleWidth, title.Height)
	// The marks of the button go around the title.
	place(h.titleButton, x-chatButtonPadding/2, fit.TitleWidth+chatButtonPadding, title.Height+chatButtonPadding)
	place(h.subtitle, x+fit.TitleWidth+chatHeaderGap, subtitle.Width, subtitle.Height)

	tooltip := ""
	if cut {
		tooltip = h.state.Title
	}
	h.titleHover.text = tooltip
	if named && cut {
		h.titleButton.SetTooltip(tooltip + "\nNode info")
	} else {
		h.titleButton.SetTooltip("Node info")
	}

	button := widths.Button
	x = size.Width - chatHeaderPaddingRight - button
	place(h.moreButton, x, button, button)
	step := button + chatHeaderButtonGap
	if fit.Search || fit.Action {
		x -= step
		place(h.shareButton, x, button, button)
		place(h.infoButton, x, button, button)
	}
	if fit.Search {
		x -= step
		place(h.searchButton, x, button, button)
	}
	paused := h.pausedButton.MinSize()
	x -= chatHeaderGap + h.pausedWidth()
	place(h.pausedButton, x-chatButtonPadding, paused.Width, min(paused.Height, button))
}

func chatHeaderSetShown(object fyne.CanvasObject, shown bool) {
	if object.Visible() != shown {
		setObjectShown(object, shown)
	}
}

func (r *chatHeaderRenderer) Refresh() {
	h := r.header
	th := h.Theme()
	h.background.FillColor = nodeThemeColor(th, widgets.WindowColorContent)
	h.divider.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
	h.icon.sync()
	h.title.sync()
	h.subtitle.sync()
	for _, button := range h.buttons() {
		button.Refresh()
	}
	r.Layout(h.Size())
	canvas.Refresh(h.background)
	canvas.Refresh(h.divider)
}

// chatHeaderHover shows a text on hover where there is nothing to press.
type chatHeaderHover struct {
	widget.BaseWidget

	tooltips *widgets.HoverTooltipManager
	text     string
}

var _ desktop.Hoverable = (*chatHeaderHover)(nil)

func newChatHeaderHover(tooltips *widgets.HoverTooltipManager) *chatHeaderHover {
	h := &chatHeaderHover{tooltips: tooltips}
	h.ExtendBaseWidget(h)

	return h
}

func (h *chatHeaderHover) MouseIn(*desktop.MouseEvent) { h.show() }

func (h *chatHeaderHover) MouseMoved(*desktop.MouseEvent) { h.tooltips.PointerMoved(h, h.show) }

func (h *chatHeaderHover) MouseOut() { h.tooltips.Hide(h) }

func (h *chatHeaderHover) Hide() {
	h.tooltips.Hide(h)
	h.BaseWidget.Hide()
}

func (h *chatHeaderHover) show() {
	if h.text == "" {
		return
	}
	h.tooltips.Show(h, widget.NewLabel(h.text))
	h.tooltips.HideWhenIdle(h)
}

func (h *chatHeaderHover) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}
