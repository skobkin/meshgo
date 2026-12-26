//nolint:unused // The tab of the later stage uses it.
package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatEmptyPadding     float32 = 16
	chatEmptyNoticeMin   float32 = 54
	chatEmptyNoticeIcon  float32 = 19
	chatEmptyNoticeIconX float32 = 20
	chatEmptyNoticeTextX float32 = 50
)

// chatEmptyKind says why the place of the timeline has nothing to show.
type chatEmptyKind int

const (
	chatEmptyNoSelection chatEmptyKind = iota // no chat is open
	chatEmptyNoChats                          // and there is none to open
	chatEmptyNoMessages                       // the open chat has none
)

func (k chatEmptyKind) text() string {
	switch k {
	case chatEmptyNoChats:
		return "Channels and direct messages will appear here"
	case chatEmptyNoMessages:
		return "No messages yet"
	default:
		return "Select a chat"
	}
}

// chatEmptyText is muted text which wraps to the width of its widget.
type chatEmptyText struct {
	lines []*canvas.Text
}

// wrap splits the text for the width and returns the lines' size.
func (t *chatEmptyText) wrap(text string, width float32, th fyne.Theme, alignment fyne.TextAlign) fyne.Size {
	textSize := smallTextSize(th.Size(theme.SizeNameText))
	wrapped := wrapChatText(text, width, textSize, fyne.TextStyle{})
	lineHeight := fyne.MeasureText("Ag", textSize, fyne.TextStyle{}).Height
	t.lines = t.lines[:0]
	for _, line := range wrapped {
		drawn := canvas.NewText(line.Text, nodeThemeColor(th, widgets.WindowColorMuted))
		drawn.TextSize = textSize
		drawn.Alignment = alignment
		drawn.Resize(fyne.NewSize(max(width, line.Width), lineHeight))
		t.lines = append(t.lines, drawn)
	}

	return fyne.NewSize(width, lineHeight*float32(len(wrapped)))
}

// place moves the lines under each other.
func (t *chatEmptyText) place(position fyne.Position) {
	for _, line := range t.lines {
		line.Move(position)
		position.Y += line.Size().Height
	}
}

// chatEmptyHint is a centred hint where the timeline would be.
type chatEmptyHint struct {
	widget.BaseWidget

	kind chatEmptyKind
}

func newChatEmptyHint() *chatEmptyHint {
	h := &chatEmptyHint{}
	h.ExtendBaseWidget(h)

	return h
}

// SetKind changes which hint is shown.
func (h *chatEmptyHint) SetKind(kind chatEmptyKind) {
	h.kind = kind
	h.Refresh()
}

func (h *chatEmptyHint) CreateRenderer() fyne.WidgetRenderer {
	r := &chatEmptyHintRenderer{hint: h, background: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type chatEmptyHintRenderer struct {
	hint       *chatEmptyHint
	background *canvas.Rectangle
	text       chatEmptyText
}

func (r *chatEmptyHintRenderer) Destroy() {}

func (r *chatEmptyHintRenderer) Objects() []fyne.CanvasObject {
	objects := []fyne.CanvasObject{r.background}
	for _, line := range r.text.lines {
		objects = append(objects, line)
	}

	return objects
}

func (r *chatEmptyHintRenderer) MinSize() fyne.Size {
	return fyne.NewSquareSize(2 * chatEmptyPadding)
}

func (r *chatEmptyHintRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)
	width := max(size.Width-2*chatEmptyPadding, 0)
	text := r.text.wrap(r.hint.kind.text(), width, r.hint.Theme(), fyne.TextAlignCenter)
	r.text.place(fyne.NewPos(chatEmptyPadding, max((size.Height-text.Height)/2, 0)))
}

func (r *chatEmptyHintRenderer) Refresh() {
	r.background.FillColor = nodeThemeColor(r.hint.Theme(), widgets.ChatColorBackground)
	r.Layout(r.hint.Size())
	canvas.Refresh(r.hint)
}

// chatEmptyReadOnly stands in place of the composer of a removed channel.
type chatEmptyReadOnly struct {
	widget.BaseWidget
}

func newChatEmptyReadOnly() *chatEmptyReadOnly {
	n := &chatEmptyReadOnly{}
	n.ExtendBaseWidget(n)

	return n
}

func (n *chatEmptyReadOnly) CreateRenderer() fyne.WidgetRenderer {
	r := &chatEmptyReadOnlyRenderer{
		notice:     n,
		background: canvas.NewRectangle(color.Transparent),
		divider:    canvas.NewRectangle(color.Transparent),
		icon:       newNodeGlyphIcon(resources.GlyphArchive, widgets.WindowColorMuted),
	}
	r.Refresh()

	return r
}

type chatEmptyReadOnlyRenderer struct {
	notice              *chatEmptyReadOnly
	background, divider *canvas.Rectangle
	icon                *nodeGlyphIcon
	text                chatEmptyText
}

func (r *chatEmptyReadOnlyRenderer) Destroy() {}

func (r *chatEmptyReadOnlyRenderer) Objects() []fyne.CanvasObject {
	objects := []fyne.CanvasObject{r.background, r.divider, r.icon}
	for _, line := range r.text.lines {
		objects = append(objects, line)
	}

	return objects
}

// MinSize is as high as the text needs at the present width.
func (r *chatEmptyReadOnlyRenderer) MinSize() fyne.Size {
	var height float32
	for _, line := range r.text.lines {
		height += line.Size().Height
	}

	return fyne.NewSize(chatEmptyNoticeTextX+4*chatEmptyPadding, max(chatEmptyNoticeMin, height+2*chatEmptyPadding))
}

func (r *chatEmptyReadOnlyRenderer) Layout(size fyne.Size) {
	r.background.Resize(size)
	r.divider.Resize(fyne.NewSize(size.Width, 1))
	// Without a width yet, the text stays on one line.
	var width float32
	if size.Width > 0 {
		width = max(size.Width-chatEmptyNoticeTextX-chatEmptyPadding, 1)
	}
	text := r.text.wrap(removedChannelNotice, width, r.notice.Theme(), fyne.TextAlignLeading)
	top := max((size.Height-text.Height)/2, 0)
	r.text.place(fyne.NewPos(chatEmptyNoticeTextX, top))
	r.icon.Resize(fyne.NewSquareSize(chatEmptyNoticeIcon))
	r.icon.Move(fyne.NewPos(chatEmptyNoticeIconX, (size.Height-chatEmptyNoticeIcon)/2))
}

func (r *chatEmptyReadOnlyRenderer) Refresh() {
	th := r.notice.Theme()
	r.background.FillColor = nodeThemeColor(th, widgets.WindowColorContent)
	r.divider.FillColor = nodeThemeColor(th, widgets.WindowColorDivider)
	r.icon.sync()
	r.Layout(r.notice.Size())
	canvas.Refresh(r.notice)
}
