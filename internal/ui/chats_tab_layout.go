package ui

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	chatSplitDivider float32 = 1
	// The divider takes the pointer from a little before the line, to leave the
	// list its scrollbar, to further into the gutter of the chat.
	chatSplitGripBefore float32 = 1
	chatSplitGripAfter  float32 = 6
)

// chatsTabWidget is the tab as the sidebar sees it, so that the tab hears of
// being hidden and shown.
type chatsTabWidget struct {
	widget.BaseWidget

	tab     *chatsTab
	content *fyne.Container
}

func newChatsTabWidget(tab *chatsTab, content *fyne.Container) *chatsTabWidget {
	w := &chatsTabWidget{tab: tab, content: content}
	w.ExtendBaseWidget(w)

	return w
}

func (w *chatsTabWidget) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(w.content)
}

func (w *chatsTabWidget) Hide() {
	w.tab.leave()
	w.BaseWidget.Hide()
}

// OnShow is called by the sidebar. The times in the list may be from yesterday.
func (w *chatsTabWidget) OnShow() { w.tab.list.Refresh() }

// chatSplit puts the chat list beside the open chat, with a line between them
// which can be dragged. Fyne's split makes its pointer area as thin as its
// divider, and keeps a share rather than a width.
type chatSplit struct {
	widget.BaseWidget

	leading, trailing fyne.CanvasObject
	// width is what the leading side gets if there is room.
	width float32
}

func newChatSplit(leading, trailing fyne.CanvasObject, width float32) *chatSplit {
	s := &chatSplit{leading: leading, trailing: trailing, width: width}
	s.ExtendBaseWidget(s)

	return s
}

func (s *chatSplit) leadingWidth(total float32) float32 {
	room := max(total-chatSplitDivider, 0)

	return max(min(s.width, room-s.trailing.MinSize().Width), s.leading.MinSize().Width)
}

// drag moves the divider to x.
func (s *chatSplit) drag(x float32) {
	if s.Size().Width <= chatSplitDivider {
		return
	}
	s.width = x
	// What the minimum sizes allow, so that dragging back takes effect at once.
	s.width = s.leadingWidth(s.Size().Width)
	s.Refresh()
}

func (s *chatSplit) CreateRenderer() fyne.WidgetRenderer {
	r := &chatSplitRenderer{split: s, grip: newChatSplitGrip(s), line: canvas.NewRectangle(color.Transparent)}
	r.paint()

	return r
}

type chatSplitRenderer struct {
	split *chatSplit
	line  *canvas.Rectangle
	grip  *chatSplitGrip
}

func (r *chatSplitRenderer) Destroy() {}

func (r *chatSplitRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.split.leading, r.split.trailing, r.line, r.grip}
}

func (r *chatSplitRenderer) MinSize() fyne.Size {
	leading, trailing := r.split.leading.MinSize(), r.split.trailing.MinSize()

	return fyne.NewSize(leading.Width+chatSplitDivider+trailing.Width, max(leading.Height, trailing.Height))
}

func (r *chatSplitRenderer) Layout(size fyne.Size) {
	width := r.split.leadingWidth(size.Width)
	r.split.leading.Move(fyne.NewPos(0, 0))
	r.split.leading.Resize(fyne.NewSize(width, size.Height))
	r.line.Move(fyne.NewPos(width, 0))
	r.line.Resize(fyne.NewSize(chatSplitDivider, size.Height))
	r.grip.Move(fyne.NewPos(width-chatSplitGripBefore, 0))
	r.grip.Resize(fyne.NewSize(chatSplitGripBefore+chatSplitDivider+chatSplitGripAfter, size.Height))
	r.split.trailing.Move(fyne.NewPos(width+chatSplitDivider, 0))
	r.split.trailing.Resize(fyne.NewSize(max(size.Width-width-chatSplitDivider, 0), size.Height))
}

func (r *chatSplitRenderer) paint() {
	name := widgets.WindowColorDivider
	if r.grip.active {
		name = widgets.WindowColorFocusBorder
	}
	r.line.FillColor = nodeThemeColor(r.split.Theme(), name)
}

func (r *chatSplitRenderer) Refresh() {
	r.paint()
	r.Layout(r.split.Size())
	r.line.Refresh()
}

// chatSplitGrip takes the pointer around the divider. It draws nothing.
type chatSplitGrip struct {
	widget.BaseWidget

	split           *chatSplit
	hovered, active bool
}

var (
	_ fyne.Draggable     = (*chatSplitGrip)(nil)
	_ desktop.Hoverable  = (*chatSplitGrip)(nil)
	_ desktop.Cursorable = (*chatSplitGrip)(nil)
)

func newChatSplitGrip(split *chatSplit) *chatSplitGrip {
	g := &chatSplitGrip{split: split}
	g.ExtendBaseWidget(g)

	return g
}

func (g *chatSplitGrip) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (g *chatSplitGrip) Cursor() desktop.Cursor { return desktop.HResizeCursor }

func (g *chatSplitGrip) Dragged(event *fyne.DragEvent) {
	g.mark(g.hovered, true)
	g.split.drag(g.Position().X + event.Position.X - chatSplitDivider/2)
}

func (g *chatSplitGrip) DragEnd() { g.mark(g.hovered, false) }

func (g *chatSplitGrip) MouseIn(*desktop.MouseEvent) { g.mark(true, g.active) }

func (g *chatSplitGrip) MouseMoved(*desktop.MouseEvent) {}

func (g *chatSplitGrip) MouseOut() { g.mark(false, false) }

func (g *chatSplitGrip) mark(hovered, dragging bool) {
	active := hovered || dragging
	g.hovered = hovered
	if g.active != active {
		g.active = active
		g.split.Refresh()
	}
}

// chatBackground is the surface behind the open chat.
type chatBackground struct {
	widget.BaseWidget
}

func newChatBackground() *chatBackground {
	b := &chatBackground{}
	b.ExtendBaseWidget(b)

	return b
}

func (b *chatBackground) CreateRenderer() fyne.WidgetRenderer {
	r := &chatBackgroundRenderer{surface: b, fill: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type chatBackgroundRenderer struct {
	surface *chatBackground
	fill    *canvas.Rectangle
}

func (r *chatBackgroundRenderer) Destroy() {}

func (r *chatBackgroundRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.fill} }

func (r *chatBackgroundRenderer) MinSize() fyne.Size { return fyne.Size{} }

func (r *chatBackgroundRenderer) Layout(size fyne.Size) { r.fill.Resize(size) }

func (r *chatBackgroundRenderer) Refresh() {
	r.fill.FillColor = nodeThemeColor(r.surface.Theme(), widgets.ChatColorBackground)
	r.fill.Refresh()
}

// onNewDays calls onNewDay for the first tick of each day after that of start.
// The times in the list name the day once it is over, and nothing else is sure
// to redraw them then. Ticks, unlike a timer set for midnight, also come in time
// after the computer was asleep.
func onNewDays(ticks <-chan time.Time, start time.Time, onNewDay func()) {
	day := start.Format(time.DateOnly)
	for now := range ticks {
		if next := now.Format(time.DateOnly); next != day {
			day = next
			onNewDay()
		}
	}
}
