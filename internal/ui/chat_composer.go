package ui

import (
	"fmt"
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatComposerInsetSide   float32 = 14
	chatComposerInsetTop    float32 = 10
	chatComposerInsetBottom float32 = 11
	chatComposerGap         float32 = 10
	// Between the reply strip and the frame.
	chatComposerStripGap    float32 = 14
	chatComposerSendWidth   float32 = 44
	chatComposerFrameHeight float32 = 40
	chatComposerFrameRadius float32 = 7
	// The entry lies this far inside the frame, which puts its text 12 in.
	chatComposerEntryInset float32 = 4
	// A frame which grows with the entry is this much taller than it, to have its
	// border clear of what is painted over the entry.
	chatComposerEntryMargin float32 = 5
	// This much of the entry's edge is painted over, which hides the border it
	// draws itself: the frame is its border.
	chatComposerCover        float32 = 4
	chatComposerMaxLines             = 5
	chatComposerWarnBytes            = 180
	chatComposerCounterGap   float32 = 8
	chatComposerCounterRight float32 = 12
	chatComposerCounterSize  float32 = -2 // next to the theme's text size
	// chatComposerWidestCount sizes the counter's column, which is always
	// there so that the text doesn't rewrap when the counter appears.
	chatComposerWidestCount = "999 / 200 B"
)

// chatComposer is the entry with its counter, send button and reply strip.
type chatComposer struct {
	widget.BaseWidget

	events   chatComposerEvents
	tooltips *widgets.HoverTooltipManager
	state    chatComposerState
	prepared preparedOutgoingText
	focused  bool

	entry *chatComposerEntry
	// override makes the entry's box invisible, so that the frame shows.
	override *container.ThemeOverride
	// covers lie over the four edges of the entry.
	covers [4]*canvas.Rectangle
	// outline is the frame's border, of the color which border names. It lies
	// over the covers, which reach over the frame's edge.
	outline *canvas.Rectangle
	border  fyne.ThemeColorName
	frame   *chatComposerFrame
	counter *themedText
	over    *themedText
	send    *chatButton
	strip   *chatComposerStrip
	// lines is never shown. Fyne keeps the wrapped lines of an entry private,
	// so this text of the same width and content tells their height.
	lines *widget.RichText

	entryHeight float32
	// height is the minimum height the canvas was last told about.
	height float32
}

// newChatComposer makes a composer which can neither type nor send until it
// gets a state. tooltips may be nil.
func newChatComposer(events chatComposerEvents, tooltips *widgets.HoverTooltipManager) *chatComposer {
	c := &chatComposer{events: events, tooltips: tooltips}
	c.entry = newChatComposerEntry(c)
	c.override = container.NewThemeOverride(c.entry, chatComposerTheme{})
	// Filled and square cornered, so that every painter puts them exactly here.
	// A border or a stroke would not do: the painters place those differently.
	for i := range c.covers {
		c.covers[i] = canvas.NewRectangle(color.Transparent)
	}
	c.frame = newChatComposerFrame(c.Focus)
	c.outline = canvas.NewRectangle(color.Transparent)
	c.outline.StrokeWidth = 1
	c.outline.CornerRadius = chatComposerFrameRadius
	c.counter = newThemedText("", widgets.WindowColorMuted)
	c.counter.SizeOffset = chatComposerCounterSize
	c.counter.Alignment = fyne.TextAlignTrailing
	c.counter.Hide()
	c.over = newThemedText("", widgets.WindowColorBad)
	c.over.SizeOffset = chatComposerCounterSize
	c.over.Hide()
	c.send = newChatButton("Send", chatButtonLook{
		Glyph:  resources.GlyphSend,
		Size:   fyne.NewSize(chatComposerSendWidth, chatComposerFrameHeight),
		Color:  widgets.ChatColorSendIcon,
		Fill:   widgets.ChatColorSend,
		Radius: chatComposerFrameRadius,
	}, func(fyne.Focusable) {
		c.submit()
		// The click has taken the focus off the entry.
		c.Focus()
	})
	c.send.onEscape = c.escape
	c.send.SetTooltips(tooltips)
	c.strip = newChatComposerStrip(c, tooltips)
	c.strip.Hide()
	c.lines = widget.NewRichText(&widget.TextSegment{Style: widget.RichTextStyleInline})
	c.lines.Wrapping = fyne.TextWrapWord
	c.ExtendBaseWidget(c)
	c.entry.Disable()
	c.textChanged(false)

	return c
}

func (c *chatComposer) Text() string { return c.entry.Text }

func (c *chatComposer) SetText(text string) { c.entry.SetText(text) }

// SetReply shows the reply strip; nil hides it.
func (c *chatComposer) SetReply(reply *chatComposerReply) {
	if reply == nil {
		c.strip.cancel.Hide()
		c.strip.Hide()
	} else {
		c.strip.bind(*reply)
		c.strip.cancel.Show()
		c.strip.Show()
	}
	c.relayout()
}

func (c *chatComposer) SetState(state chatComposerState) {
	typed := c.state.CanType
	c.state = state
	if state.CanType {
		c.entry.Enable()
	} else {
		// Only once: the focus may have been put here since.
		if typed {
			c.unfocus(c.entry)
		}
		c.entry.Disable()
	}
	c.updateFrame()
	c.updateSend()
}

// Recount prepares the text again after a setting has changed.
func (c *chatComposer) Recount() {
	c.count()
	c.relayout()
}

// Focus gives the entry the focus, if the composer is on a canvas.
func (c *chatComposer) Focus() {
	if c.entry.Disabled() || !c.Visible() {
		return
	}
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(c.entry); canvas != nil {
		canvas.Focus(c.entry)
	}
}

// Hide also drops the focus and the tooltips, which Fyne would leave.
func (c *chatComposer) Hide() {
	c.entry.armed = ""
	c.unfocus(c.entry)
	c.unfocus(c.send)
	c.unfocus(c.strip.cancel)
	c.tooltips.Hide(c.strip)
	c.tooltips.Hide(c.send)
	c.BaseWidget.Hide()
}

func (c *chatComposer) unfocus(object fyne.Focusable) {
	drawn, ok := object.(fyne.CanvasObject)
	if !ok {
		return
	}
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(drawn); canvas != nil && canvas.Focused() == object {
		canvas.Unfocus()
	}
}

// A dialog can leave the focus on a composer which got hidden under it, so
// whatever takes input asks whether it is visible.
func (c *chatComposer) escape() {
	if c.Visible() && c.events.Escape != nil {
		c.events.Escape()
	}
}

func (c *chatComposer) canSend() bool {
	return c.state.CanType && c.state.CanSend &&
		c.prepared.byteCount > 0 && c.prepared.byteCount <= maxTextMessageBytes
}

// submit is for Enter and the button.
func (c *chatComposer) submit() {
	if !c.Visible() {
		return
	}
	// A setting may have changed since the text did.
	c.Recount()
	if c.canSend() && c.events.Send != nil {
		c.events.Send()
	}
}

func (c *chatComposer) textChanged(report bool) {
	c.count()
	c.relayout()
	if report && c.events.Changed != nil {
		c.events.Changed()
	}
}

// count prepares the text and shows its size.
func (c *chatComposer) count() {
	if c.events.Prepare != nil {
		c.prepared = c.events.Prepare(c.entry.Text)
	} else {
		c.prepared = prepareOutgoingText(c.entry.Text, false)
	}
	size := c.prepared.byteCount
	over := size - maxTextMessageBytes

	c.counter.Text = fmt.Sprintf("%d / %d B", size, maxTextMessageBytes)
	c.counter.Style = fyne.TextStyle{Bold: over > 0}
	switch {
	case over > 0:
		c.counter.ColorName = widgets.WindowColorBad
	case size >= chatComposerWarnBytes:
		c.counter.ColorName = widgets.WindowColorWarn
	default:
		c.counter.ColorName = widgets.WindowColorMuted
	}
	c.counter.Hidden = size == 0
	c.counter.Refresh()

	unit := "bytes"
	if over == 1 {
		unit = "byte"
	}
	c.over.Text = fmt.Sprintf("%d %s over the limit", over, unit)
	c.over.Hidden = over <= 0
	c.over.Refresh()
	c.updateFrame()
	c.updateSend()
}

func (c *chatComposer) updateSend() {
	if c.canSend() {
		c.send.Enable()
	} else {
		c.send.Disable()
	}
}

func (c *chatComposer) updateFrame() {
	border := widgets.WindowColorDivider
	switch {
	case c.prepared.byteCount > maxTextMessageBytes:
		border = widgets.WindowColorBad
	case c.focused && !c.entry.Disabled():
		border = widgets.WindowColorFocusBorder
	}
	c.border = border
	th := c.frame.Theme()
	c.outline.StrokeColor = nodeThemeColor(th, border)
	c.outline.Refresh()
	for _, cover := range c.covers {
		cover.FillColor = nodeThemeColor(th, widgets.ChatColorInput)
		cover.Refresh()
	}
}

// relayout places the parts again.
func (c *chatComposer) relayout() {
	c.layout(c.Size())
	c.announce()
}

// announce marks the canvas dirty if the minimum height has changed. The driver
// then lays out the parent.
func (c *chatComposer) announce() {
	height := c.MinSize().Height
	if height == c.height {
		return
	}
	c.height = height
	if c.events.Resized != nil {
		c.events.Resized()
	}
	if canvas := fyne.CurrentApp().Driver().CanvasForObject(c); canvas != nil {
		canvas.Refresh(c)
	}
}

func (c *chatComposer) counterColumn() float32 {
	size := theme.SizeForWidget(theme.SizeNameText, c) + chatComposerCounterSize
	widest := fyne.MeasureText(chatComposerWidestCount, size, fyne.TextStyle{Bold: true}).Width

	return chatComposerCounterGap + widest + chatComposerCounterRight
}

// linesHeight is the height an entry of the width needs to show the text.
func (c *chatComposer) linesHeight(text string, width float32) float32 {
	segment, ok := c.lines.Segments[0].(*widget.TextSegment)
	if !ok {
		return 0
	}
	// Without a width nothing wraps.
	c.lines.Resize(fyne.NewSize(width, c.lines.Size().Height))
	segment.Text = text
	c.lines.Refresh()

	return c.lines.MinSize().Height
}

// stripGap is what follows the reply strip: the frame, or the line above it.
func (c *chatComposer) stripGap() float32 {
	if c.over.Visible() {
		return theme.Padding()
	}

	return chatComposerStripGap
}

func (c *chatComposer) frameWidth(width float32) float32 {
	return max(width-2*chatComposerInsetSide-chatComposerGap-chatComposerSendWidth, 0)
}

func (c *chatComposer) entryWidth(width float32) float32 {
	return max(c.frameWidth(width)-chatComposerEntryInset-c.counterColumn(), 0)
}

func (c *chatComposer) frameHeight() float32 {
	// One line fits the frame as designed.
	if c.entryHeight+chatComposerEntryInset <= chatComposerFrameHeight {
		return chatComposerFrameHeight
	}

	return c.entryHeight + chatComposerEntryMargin
}

func (c *chatComposer) layout(size fyne.Size) {
	entryWidth := c.entryWidth(size.Width)
	// One to five lines, of the height the lines really have.
	one := c.linesHeight("", entryWidth)
	five := c.linesHeight(strings.Repeat("\n", chatComposerMaxLines-1), entryWidth)
	c.entryHeight = min(max(c.linesHeight(c.entry.Text, entryWidth), one), five)

	inner := max(size.Width-2*chatComposerInsetSide, 0)
	y := chatComposerInsetTop
	if c.strip.Visible() {
		height := c.strip.MinSize().Height
		c.strip.Move(fyne.NewPos(chatComposerInsetSide, y))
		c.strip.Resize(fyne.NewSize(inner, height))
		y += height + c.stripGap()
	}
	if c.over.Visible() {
		height := c.over.MinSize().Height
		c.over.Move(fyne.NewPos(chatComposerInsetSide, y))
		c.over.Resize(fyne.NewSize(inner, height))
		y += height + theme.Padding()
	}

	frame := fyne.NewSize(c.frameWidth(size.Width), c.frameHeight())
	c.frame.Move(fyne.NewPos(chatComposerInsetSide, y))
	c.outline.Move(fyne.NewPos(chatComposerInsetSide, y))
	c.frame.Resize(frame)
	c.outline.Resize(frame)

	entry := fyne.NewSize(entryWidth, c.entryHeight)
	position := fyne.NewPos(chatComposerInsetSide+chatComposerEntryInset, y+(frame.Height-entry.Height)/2)
	c.override.Move(position)
	c.override.Resize(entry)
	c.cover(position, entry)

	// The counter stays level with the last line.
	counter := c.counter.MinSize()
	column := c.counterColumn() - chatComposerCounterRight
	c.counter.Resize(fyne.NewSize(column, counter.Height))
	c.counter.Move(fyne.NewPos(
		chatComposerInsetSide+frame.Width-chatComposerCounterRight-column,
		y+frame.Height-(chatComposerFrameHeight+counter.Height)/2,
	))

	c.send.Resize(fyne.NewSize(chatComposerSendWidth, chatComposerFrameHeight))
	c.send.Move(fyne.NewPos(chatComposerInsetSide+frame.Width+chatComposerGap, y+frame.Height-chatComposerFrameHeight))
}

// cover paints over the edges of the entry, whose place is given.
func (c *chatComposer) cover(position fyne.Position, size fyne.Size) {
	edge := min(chatComposerCover, size.Width/2, size.Height/2)
	// The GL painter can round the top of the entry's border to the pixel above
	// the entry.
	const above = 1
	across := fyne.NewSize(size.Width, edge)
	down := fyne.NewSize(edge, size.Height+above)
	places := [...]struct {
		at   fyne.Position
		size fyne.Size
	}{
		{position.SubtractXY(0, above), across.AddWidthHeight(0, above)},
		{position.AddXY(0, size.Height-edge), across},
		{position.SubtractXY(0, above), down},
		{position.AddXY(size.Width-edge, -above), down},
	}
	for i, place := range places {
		c.covers[i].Move(place.at)
		c.covers[i].Resize(place.size)
	}
}

func (c *chatComposer) CreateRenderer() fyne.WidgetRenderer {
	return &chatComposerRenderer{composer: c}
}

type chatComposerRenderer struct {
	composer *chatComposer
}

func (r *chatComposerRenderer) Destroy() {}

// Objects are in the order of the keyboard focus.
func (r *chatComposerRenderer) Objects() []fyne.CanvasObject {
	c := r.composer

	objects := []fyne.CanvasObject{c.strip, c.over, c.frame, c.override}
	for _, cover := range c.covers {
		objects = append(objects, cover)
	}

	return append(objects, c.outline, c.counter, c.send)
}

func (r *chatComposerRenderer) MinSize() fyne.Size {
	c := r.composer
	height := chatComposerInsetTop + c.frameHeight() + chatComposerInsetBottom
	if c.strip.Visible() {
		height += c.strip.MinSize().Height + c.stripGap()
	}
	if c.over.Visible() {
		height += c.over.MinSize().Height + theme.Padding()
	}
	width := 2*chatComposerInsetSide + chatComposerGap + chatComposerSendWidth +
		c.counterColumn() + 2*chatComposerFrameHeight

	return fyne.NewSize(width, height)
}

func (r *chatComposerRenderer) Layout(size fyne.Size) {
	r.composer.layout(size)
	// Another width may wrap differently.
	r.composer.announce()
}

func (r *chatComposerRenderer) Refresh() {
	c := r.composer
	c.count()
	c.entry.Refresh()
	c.frame.Refresh()
	c.send.Refresh()
	c.strip.Refresh()
	c.relayout()
}

// chatComposerEntry is a multiline entry where Enter sends and Tab leaves.
type chatComposerEntry struct {
	widget.Entry

	composer *chatComposer
	// modifiers reports the held keys, which key events don't carry.
	modifiers func() fyne.KeyModifier
	// armed is the Return, Enter or Escape pressed on the entry and not yet
	// acted on. Repeats of a held key, and a press which gave the entry the
	// focus, come to TypedKey without a KeyDown, so they neither send nor close
	// one layer after another.
	armed fyne.KeyName
	// edited is set until the scroll offset has been checked after a change.
	edited bool
}

var _ fyne.Tabbable = (*chatComposerEntry)(nil)

func newChatComposerEntry(composer *chatComposer) *chatComposerEntry {
	e := &chatComposerEntry{composer: composer, modifiers: nodesKeyModifiers}
	e.MultiLine = true
	e.Wrapping = fyne.TextWrapWord
	e.PlaceHolder = "Write a message…"
	e.ExtendBaseWidget(e)
	e.SetMinRowsVisible(1)
	e.OnChanged = func(string) {
		composer.textChanged(true)
		e.edited = true
	}
	e.OnCursorChanged = e.clampScroll

	return e
}

// clampScroll pulls the text down after it got shorter. Fyne's scroll checks
// its offset only when it is resized, which an entry of the same size isn't,
// and OnChanged is too early: the text still has its old size then. This runs
// after the refresh.
func (e *chatComposerEntry) clampScroll() {
	if !e.edited {
		return
	}
	e.edited = false
	size := e.Size()
	e.Resize(size.AddWidthHeight(0, 1))
	e.Resize(size)
}

// AcceptsTab makes the driver move the focus on Tab.
func (e *chatComposerEntry) AcceptsTab() bool { return false }

func (e *chatComposerEntry) FocusGained() {
	e.Entry.FocusGained()
	e.composer.focused = true
	e.composer.updateFrame()
}

func (e *chatComposerEntry) FocusLost() {
	e.Entry.FocusLost()
	e.armed = ""
	e.composer.focused = false
	e.composer.updateFrame()
}

func (e *chatComposerEntry) KeyDown(event *fyne.KeyEvent) {
	switch event.Name {
	case fyne.KeyReturn, fyne.KeyEnter, fyne.KeyEscape:
		if e.composer.Visible() {
			e.armed = event.Name
		}
	}
	e.Entry.KeyDown(event)
}

func (e *chatComposerEntry) KeyUp(event *fyne.KeyEvent) {
	if event.Name == e.armed {
		e.armed = ""
	}
	e.Entry.KeyUp(event)
}

func (e *chatComposerEntry) TypedRune(r rune) {
	if e.composer.Visible() {
		e.Entry.TypedRune(r)
	}
}

func (e *chatComposerEntry) TypedKey(event *fyne.KeyEvent) {
	if !e.composer.Visible() {
		return
	}
	switch event.Name {
	case fyne.KeyEscape:
		armed := e.armed == event.Name
		e.armed = ""
		if armed {
			e.composer.escape()
		}
	case fyne.KeyTab:
	case fyne.KeyReturn, fyne.KeyEnter:
		// Fyne has it the other way round: with OnSubmitted unset, its Enter
		// always breaks the line.
		armed := e.armed == event.Name
		e.armed = ""
		if e.modifiers()&fyne.KeyModifierShift != 0 {
			e.Entry.TypedKey(event)
		} else if armed && !e.Disabled() && (e.composer.events.HoldEnter == nil || !e.composer.events.HoldEnter()) {
			e.composer.submit()
		}
	default:
		e.Entry.TypedKey(event)
	}
}

// TypedShortcut takes Ctrl+R: Fyne gives shortcuts to the focused entry only.
func (e *chatComposerEntry) TypedShortcut(shortcut fyne.Shortcut) {
	if !e.composer.Visible() {
		return
	}
	switch s := shortcut.(type) {
	case *desktop.CustomShortcut:
		// The driver called KeyDown for this key first. With the modifier
		// released first, its repeats must not count as that press.
		e.armed = ""
		if s.KeyName == fyne.KeyR && s.Modifier == fyne.KeyModifierControl {
			if e.composer.events.Reply != nil {
				e.composer.events.Reply()
			}

			return
		}
	case *fyne.ShortcutPaste:
		shortcut = &fyne.ShortcutPaste{Clipboard: chatComposerClipboard{s.Clipboard}, Secondary: s.Secondary}
	}
	e.Entry.TypedShortcut(shortcut)
}

// chatComposerClipboard gives pasted text the line breaks of the entry: a CR
// would count as a byte and stay in the message.
type chatComposerClipboard struct {
	fyne.Clipboard
}

func (c chatComposerClipboard) Content() string {
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(c.Clipboard.Content())
}

// chatComposerTheme is the app's theme with an invisible box around the entry
// and the chats' text colors.
type chatComposerTheme struct{}

func (chatComposerTheme) base() fyne.Theme { return fyne.CurrentApp().Settings().Theme() }

func (t chatComposerTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNameInputBackground:
		return color.Transparent
	case theme.ColorNameForeground:
		return nodeThemeColor(t.base(), widgets.WindowColorText)
	// Disabled covers the draft during a send, which has to stay readable.
	case theme.ColorNamePlaceHolder, theme.ColorNameDisabled:
		return nodeThemeColor(t.base(), widgets.WindowColorMuted)
	default:
		return t.base().Color(name, variant)
	}
}

func (t chatComposerTheme) Font(style fyne.TextStyle) fyne.Resource { return t.base().Font(style) }

func (t chatComposerTheme) Icon(name fyne.ThemeIconName) fyne.Resource { return t.base().Icon(name) }

func (t chatComposerTheme) Size(name fyne.ThemeSizeName) float32 { return t.base().Size(name) }

// chatComposerFrame is the face of the entry and the counter. A click on it
// outside the entry goes to the entry too.
type chatComposerFrame struct {
	widget.BaseWidget

	tapped func()
}

var _ fyne.Tappable = (*chatComposerFrame)(nil)

func newChatComposerFrame(tapped func()) *chatComposerFrame {
	f := &chatComposerFrame{tapped: tapped}
	f.ExtendBaseWidget(f)

	return f
}

func (f *chatComposerFrame) Tapped(*fyne.PointEvent) { f.tapped() }

func (f *chatComposerFrame) CreateRenderer() fyne.WidgetRenderer {
	r := &chatComposerFrameRenderer{frame: f, face: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type chatComposerFrameRenderer struct {
	frame *chatComposerFrame
	face  *canvas.Rectangle
}

func (r *chatComposerFrameRenderer) Destroy() {}

func (r *chatComposerFrameRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face}
}

func (r *chatComposerFrameRenderer) MinSize() fyne.Size { return fyne.Size{} }

func (r *chatComposerFrameRenderer) Layout(size fyne.Size) { r.face.Resize(size) }

func (r *chatComposerFrameRenderer) Refresh() {
	th := r.frame.Theme()
	r.face.FillColor = nodeThemeColor(th, widgets.ChatColorInput)
	r.face.CornerRadius = chatComposerFrameRadius
	r.face.Refresh()
}
