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
	chatButtonGlyphSize float32 = 18
	chatButtonPadding   float32 = 6
	chatButtonGap       float32 = 4
	chatButtonRadius    float32 = 6
)

// chatButtonLook is what a chat button shows. Zero values take the defaults.
type chatButtonLook struct {
	Glyph resources.Glyph // optional next to Text
	Text  string
	// GlyphSize and TextSize default to 18 and the theme's text size.
	GlyphSize float32
	TextSize  float32
	// Size is the smallest size. The content may need more.
	Size fyne.Size
	Bold bool
	// Leading puts the content at the left, for buttons which line up in a list.
	Leading bool
	// TextSizeOffset is added to the theme's text size if TextSize is zero.
	TextSizeOffset float32
	// Color is of the glyph and the text, the muted color by default, or the
	// text color for a button with a text.
	Color fyne.ThemeColorName
	// Fill and Border draw a face, for example that of Send.
	Fill   fyne.ThemeColorName
	Border fyne.ThemeColorName
	Radius float32
}

// chatButton is a compact button of the chat views. widget.Button and the
// sidebar's button have sizes and marks of their own, and take no part in
// giving the focus back. Its hover, pressed and focus marks are drawn over the
// face, so they never move anything.
type chatButton struct {
	widget.DisableableWidget

	look  chatButtonLook
	label string
	// tooltip is shown on hover and keyboard focus, if a manager is set.
	tooltip string
	// tooltipIsLabel is set until SetTooltip replaces the default.
	tooltipIsLabel bool
	tooltips       *widgets.HoverTooltipManager
	// tooltipBeside is for a button with others above and below it.
	tooltipBeside bool
	// activate gets the widget which should have the focus after what it opens
	// is closed, or nil.
	activate func(restore fyne.Focusable)
	// onEscape and onKey get Escape and the other keys which the button has no
	// use for. Both may be nil.
	onEscape func()
	// onPress is told of the primary mouse button going down. It may be nil.
	onPress func(*desktop.MouseEvent)
	onKey   func(*fyne.KeyEvent)

	hovered, focused, pressed bool
	beforePress               fyne.Focusable
	// armed is the key pressed on the button and not yet acted on. Repeats of a
	// held key come without a KeyDown, so they don't activate or escape. It is
	// cleared by acting, so a release which arrives elsewhere leaves nothing.
	armed fyne.KeyName
	// byKey is set while a key activates the button.
	byKey bool
}

var (
	_ fyne.Tappable     = (*chatButton)(nil)
	_ fyne.Focusable    = (*chatButton)(nil)
	_ fyne.Disableable  = (*chatButton)(nil)
	_ desktop.Keyable   = (*chatButton)(nil)
	_ fyne.Accessible   = (*chatButton)(nil)
	_ desktop.Hoverable = (*chatButton)(nil)
	_ desktop.Mouseable = (*chatButton)(nil)
)

// newChatButton makes a button. The label is its accessible name, and also its
// tooltip if it shows no text.
func newChatButton(label string, look chatButtonLook, activate func(restore fyne.Focusable)) *chatButton {
	b := &chatButton{look: look, label: label, activate: activate}
	if look.Text == "" {
		b.tooltip, b.tooltipIsLabel = label, true
	}
	b.ExtendBaseWidget(b)

	return b
}

// SetLook replaces what the button shows.
func (b *chatButton) SetLook(look chatButtonLook) {
	b.look = look
	b.Refresh()
}

// SetTooltips sets where the tooltip is shown; nil turns it off.
func (b *chatButton) SetTooltips(manager *widgets.HoverTooltipManager) {
	b.tooltips.Hide(b)
	b.tooltips = manager
}

// SetLabel replaces the accessible name, and the tooltip where it shows that.
func (b *chatButton) SetLabel(label string) {
	b.label = label
	if b.tooltipIsLabel {
		b.changeTooltip(label)
	}
}

// SetTooltip replaces the text of the tooltip; empty turns it off. A tooltip
// which is open stays open with the new text.
func (b *chatButton) SetTooltip(text string) {
	b.tooltipIsLabel = false
	b.changeTooltip(text)
}

func (b *chatButton) changeTooltip(text string) {
	if b.tooltip == text {
		return
	}
	added := b.tooltip == ""
	b.tooltip = text
	if text == "" {
		b.tooltips.Hide(b)

		return
	}
	// There is nothing to update yet under a pointer or focus which rests here.
	if added && (b.hovered || b.focused) {
		b.showTooltip()

		return
	}
	b.tooltips.Update(b, widget.NewLabel(text))
}

func (b *chatButton) AccessibilityLabel() string { return b.label }

func (b *chatButton) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleButton }

// Disable also gives up the focus, which Fyne would leave on the button. Under
// an overlay the canvas does not show that focus, so it is given up at the next
// key, or when a chat pop-up closes.
func (b *chatButton) Disable() {
	b.armed, b.pressed = "", false
	b.unfocus()
	b.DisableableWidget.Disable()
}

// Hide also drops the focus and tooltip, which would otherwise outlive the button.
func (b *chatButton) Hide() {
	b.tooltips.Hide(b)
	b.hovered, b.pressed = false, false
	b.unfocus()
	b.DisableableWidget.Hide()
}

// Show refreshes the colors, which a hidden button may have missed.
func (b *chatButton) Show() {
	b.DisableableWidget.Show()
	b.Refresh()
}

// MouseDown remembers the focus: the driver drops it right after this call.
func (b *chatButton) MouseDown(event *desktop.MouseEvent) {
	if c := fyne.CurrentApp().Driver().CanvasForObject(b); c != nil {
		b.beforePress = c.Focused()
	}
	if event.Button == desktop.MouseButtonPrimary && !b.Disabled() {
		b.pressed = true
		b.Refresh()
		if b.onPress != nil {
			b.onPress(event)
		}
	}
}

func (b *chatButton) MouseUp(*desktop.MouseEvent) { b.release() }

func (b *chatButton) Tapped(*fyne.PointEvent) {
	restore := b.beforePress
	b.beforePress = nil
	b.act(restore)
}

// clickAfterDrag ends a press which the driver has made a drag of what lies below
// the button. It does so after 2 px, and then sends neither release nor click.
func (b *chatButton) clickAfterDrag() {
	// A pointer which has left the button has cleared the press.
	if !b.pressed {
		return
	}
	b.release()
	b.Tapped(nil)
}

func (b *chatButton) FocusGained() {
	if b.Disabled() {
		b.unfocus()

		return
	}
	b.focused = true
	b.Refresh()
	b.showTooltip()
}

func (b *chatButton) FocusLost() {
	b.focused = false
	b.armed, b.pressed = "", false
	b.Refresh()
	b.hideTooltipIfLeft()
}

// TypedRune activates for Space: the driver sends its character after the key,
// to what has the focus then, which would be what the button has opened.
func (b *chatButton) TypedRune(r rune) {
	if r != ' ' || b.armed != fyne.KeySpace || !b.Visible() {
		return
	}
	b.armed = ""
	b.actByKey()
}

func (b *chatButton) KeyDown(event *fyne.KeyEvent) {
	if b.dropDisabledFocus() {
		return
	}
	b.armed = event.Name
	if isChatActivationKey(event.Name) {
		b.pressed = true
		b.Refresh()
	}
}

func (b *chatButton) KeyUp(*fyne.KeyEvent) {
	b.armed = ""
	b.release()
}

func (b *chatButton) TypedKey(event *fyne.KeyEvent) {
	// A dialog can keep the focus on a button which got hidden meanwhile.
	if b.dropDisabledFocus() || !b.Visible() {
		return
	}
	armed := b.armed
	if event.Name == fyne.KeySpace {
		return // its character follows
	}
	b.armed = ""
	switch {
	case event.Name == fyne.KeyEscape:
		if armed == fyne.KeyEscape && b.onEscape != nil {
			b.onEscape()
		}
	case isChatActivationKey(event.Name):
		if event.Name == armed {
			b.actByKey()
		}
	case b.onKey != nil:
		b.onKey(event)
	}
}

// dropDisabledFocus gives up a focus which came back to a disabled button, and
// reports whether the button is disabled.
func (b *chatButton) dropDisabledFocus() bool {
	if !b.Disabled() {
		return false
	}
	b.unfocus()

	return true
}

func (b *chatButton) MouseIn(*desktop.MouseEvent) {
	b.hovered = true
	b.Refresh()
	b.showTooltip()
}

func (b *chatButton) MouseMoved(*desktop.MouseEvent) {
	if !b.focused {
		b.tooltips.PointerMoved(b, b.showTooltip)
	}
}

func (b *chatButton) MouseOut() {
	b.hovered, b.pressed = false, false
	b.Refresh()
	b.hideTooltipIfLeft()
}

// actByKey gives the button back the focus: a key pressed it.
func (b *chatButton) actByKey() {
	b.byKey = true
	defer func() { b.byKey = false }()
	b.act(b)
}

func (b *chatButton) act(restore fyne.Focusable) {
	if b.Disabled() {
		return
	}
	b.tooltips.Hide(b)
	if b.activate != nil {
		b.activate(restore)
	}
}

func (b *chatButton) release() {
	if b.pressed {
		b.pressed = false
		b.Refresh()
	}
}

func (b *chatButton) unfocus() {
	if c := fyne.CurrentApp().Driver().CanvasForObject(b); c != nil && c.Focused() == fyne.Focusable(b) {
		c.Unfocus()
	}
}

func (b *chatButton) showTooltip() {
	if b.tooltip == "" {
		return
	}
	show := b.tooltips.Show
	if b.tooltipBeside {
		show = b.tooltips.ShowBeside
	}
	show(b, widget.NewLabel(b.tooltip))
	if !b.focused {
		b.tooltips.HideWhenIdle(b)
	}
}

// hideTooltipIfLeft keeps the tooltip while the pointer or the focus is on the button.
func (b *chatButton) hideTooltipIfLeft() {
	switch {
	case b.focused:
	case b.hovered:
		b.tooltips.HideWhenIdle(b)
	default:
		b.tooltips.Hide(b)
	}
}

func isChatActivationKey(name fyne.KeyName) bool {
	return name == fyne.KeyReturn || name == fyne.KeyEnter || name == fyne.KeySpace
}

func (b *chatButton) CreateRenderer() fyne.WidgetRenderer {
	r := &chatButtonRenderer{
		button: b,
		face:   canvas.NewRectangle(color.Transparent),
		mark:   canvas.NewRectangle(color.Transparent),
		image:  &canvas.Image{FillMode: canvas.ImageFillContain},
		text:   canvas.NewText("", color.Transparent),
	}
	r.Refresh()

	return r
}

type chatButtonRenderer struct {
	button     *chatButton
	face, mark *canvas.Rectangle
	image      *canvas.Image
	text       *canvas.Text
	glyph      *nodeGlyphResource
}

func (r *chatButtonRenderer) Destroy() {}

func (r *chatButtonRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face, r.mark, r.image, r.text}
}

func (r *chatButtonRenderer) glyphSize() float32 {
	if r.button.look.Glyph == "" {
		return 0
	}
	if size := r.button.look.GlyphSize; size > 0 {
		return size
	}

	return chatButtonGlyphSize
}

func (r *chatButtonRenderer) measure(text string) fyne.Size {
	return fyne.MeasureText(text, r.text.TextSize, r.text.TextStyle)
}

// contentSize is that of the glyph and the text side by side.
func (r *chatButtonRenderer) contentSize(shown string) fyne.Size {
	size := fyne.NewSquareSize(r.glyphSize())
	if shown == "" {
		return size
	}
	text := r.measure(shown)
	if size.Width > 0 {
		size.Width += chatButtonGap
	}

	return fyne.NewSize(size.Width+text.Width, max(size.Height, text.Height))
}

func (r *chatButtonRenderer) MinSize() fyne.Size {
	return r.contentSize(r.button.look.Text).AddWidthHeight(2*chatButtonPadding, 2*chatButtonPadding).Max(r.button.look.Size)
}

func (r *chatButtonRenderer) Layout(size fyne.Size) {
	r.face.Resize(size)
	r.mark.Resize(size)

	look := r.button.look
	glyph := r.glyphSize()
	r.text.Text = look.Text
	x := (size.Width - r.contentSize(r.text.Text).Width) / 2
	if look.Leading {
		x = chatButtonPadding
	}
	r.image.Resize(fyne.NewSquareSize(glyph))
	r.image.Move(fyne.NewPos(x, (size.Height-glyph)/2))
	if glyph > 0 {
		x += glyph + chatButtonGap
	}
	text := r.measure(r.text.Text)
	r.text.Resize(text)
	r.text.Move(fyne.NewPos(x, (size.Height-text.Height)/2))
}

func (r *chatButtonRenderer) Refresh() {
	b := r.button
	th := b.Theme()
	look := b.look
	named := func(name fyne.ThemeColorName) color.Color {
		if name == "" {
			return color.Transparent
		}

		return nodeThemeColor(th, name)
	}
	colorName := look.Color
	switch {
	case b.Disabled():
		colorName = widgets.WindowColorDisabled
	case colorName != "":
	case look.Text != "":
		colorName = widgets.WindowColorText
	default:
		colorName = widgets.WindowColorMuted
	}
	radius := look.Radius
	if radius == 0 {
		radius = chatButtonRadius
	}

	fill := look.Fill
	if b.Disabled() && fill != "" {
		fill = widgets.WindowColorDivider
	}
	r.face.FillColor = named(fill)
	r.face.StrokeColor = named(look.Border)
	r.face.StrokeWidth = 0
	if look.Border != "" {
		r.face.StrokeWidth = 1
	}
	r.face.CornerRadius = radius

	// The marks are the text color, faint, so that they show on any face.
	tint := toNRGBA(nodeThemeColor(th, widgets.WindowColorText))
	tint.A = 0
	if !b.Disabled() {
		switch {
		case b.pressed:
			tint.A = 0x40
		case b.hovered:
			tint.A = 0x1c
		}
	}
	r.mark.FillColor = tint
	r.mark.StrokeColor = named(widgets.WindowColorFocusBorder)
	r.mark.StrokeWidth = 0
	if b.focused {
		r.mark.StrokeWidth = 2
	}
	r.mark.CornerRadius = radius

	if look.Glyph == "" {
		r.glyph = nil
		r.image.Resource = nil
	} else {
		if r.glyph == nil || r.glyph.glyph != look.Glyph || r.glyph.colorName != colorName {
			r.glyph = newNodeGlyph(look.Glyph, colorName)
		}
		r.image.Resource = r.glyph
	}
	r.image.Hidden = look.Glyph == ""

	r.text.Color = named(colorName)
	r.text.TextStyle = fyne.TextStyle{Bold: look.Bold}
	r.text.TextSize = look.TextSize
	if r.text.TextSize == 0 {
		r.text.TextSize = th.Size(theme.SizeNameText) + look.TextSizeOffset
	}

	r.Layout(b.Size())
	r.face.Refresh()
	r.mark.Refresh()
	r.image.Refresh()
	r.text.Refresh()
}
