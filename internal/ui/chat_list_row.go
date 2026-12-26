//nolint:unused // The tab of the later stage uses it.
package ui

import (
	"image/color"
	"strings"
	"time"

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
	chatListRowMinHeight float32 = 70
	chatListRowPaddingY  float32 = 13
	chatListRowLineGap   float32 = 4
	chatListRowX         float32 = 16
	chatListIconSize     float32 = 16
	chatListTitleX       float32 = 39
	chatListRowRight     float32 = 15
	chatListDotSize      float32 = 7
	chatListDotGap       float32 = 10
	chatListMarkerWidth  float32 = 3
	chatListOutlineInset float32 = 4

	chatListTooltipWidth float32 = 320
)

const chatListTooltipLines = 8

// chatListRowHeight is the height of every row at the theme's text size.
func chatListRowHeight(th fyne.Theme) float32 {
	textSize := th.Size(theme.SizeNameText)
	title := fyne.MeasureText("Ag", textSize, fyne.TextStyle{Bold: true}).Height
	preview := fyne.MeasureText("Ag", smallTextSize(textSize), fyne.TextStyle{}).Height

	return max(chatListRowMinHeight, title+preview+chatListRowLineGap+2*chatListRowPaddingY*nodeTextScale(th))
}

func chatListGlyph(kind chatKind) resources.Glyph {
	switch kind {
	case chatKindDM:
		return resources.GlyphPerson
	case chatKindRemoved:
		return resources.GlyphArchive
	default:
		return resources.GlyphChannel
	}
}

type chatListRowState struct {
	Open, Highlighted bool
}

// chatListRow is a recycled row of the chat list.
type chatListRow struct {
	widget.BaseWidget

	list  *chatListRows
	item  chatListItem
	state chatListRowState
	// stamp is the time as shown.
	stamp   string
	hovered bool

	fill, marker, outline, divider *canvas.Rectangle
	dot                            *canvas.Circle
	icon                           *nodeGlyphIcon
	title, at, preview             *themedText
}

var (
	_ fyne.Tappable          = (*chatListRow)(nil)
	_ fyne.SecondaryTappable = (*chatListRow)(nil)
	_ desktop.Hoverable      = (*chatListRow)(nil)
	_ fyne.Scrollable        = (*chatListRow)(nil)
	_ fyne.Accessible        = (*chatListRow)(nil)
)

func newChatListRowWidget(list *chatListRows) *chatListRow {
	text := func(colorName fyne.ThemeColorName, offset float32, style fyne.TextStyle) *themedText {
		t := newThemedText("", colorName)
		t.SizeOffset, t.Style, t.Truncate = offset, style, true

		return t
	}
	r := &chatListRow{
		list:    list,
		fill:    canvas.NewRectangle(color.Transparent),
		marker:  canvas.NewRectangle(color.Transparent),
		outline: canvas.NewRectangle(color.Transparent),
		divider: canvas.NewRectangle(color.Transparent),
		dot:     canvas.NewCircle(color.Transparent),
		icon:    newNodeGlyphIcon(resources.GlyphChannel, widgets.WindowColorMuted),
		title:   text(widgets.WindowColorText, 0, fyne.TextStyle{Bold: true}),
		at:      text(widgets.WindowColorMuted, -2, fyne.TextStyle{}),
		preview: text(widgets.WindowColorMuted, -1, fyne.TextStyle{}),
	}
	r.at.Alignment = fyne.TextAlignTrailing
	r.ExtendBaseWidget(r)

	return r
}

// bind shows a chat. It sets everything, as the row may have shown another one.
func (r *chatListRow) bind(item chatListItem, state chatListRowState, now time.Time) {
	if r.item.Chat.Key != item.Chat.Key {
		// The pointer and the tooltip were for the chat shown before.
		r.hovered = false
		r.list.tooltips.Hide(r)
	}
	changed := r.item != item
	r.item, r.state = item, state

	glyph, iconColor := chatListGlyph(chatKindOf(item.Chat)), widgets.WindowColorMuted
	previewColor := widgets.WindowColorMuted
	if state.Open {
		iconColor, previewColor = widgets.WindowColorAccent, widgets.ChatColorMetaOut
	}
	if r.icon.resource.glyph != glyph || r.icon.resource.colorName != iconColor {
		r.icon.resource = newNodeGlyph(glyph, iconColor)
		r.icon.Refresh()
	} else {
		r.icon.sync()
	}
	r.title.SetText(compactWhitespace(item.Title))
	r.stamp = chatListTime(item.At, now)
	r.at.SetText(r.stamp)
	r.preview.SetColorName(previewColor)
	r.preview.SetText(chatListPreview(item))
	r.Refresh()
	if changed && r.hovered {
		r.list.tooltips.Update(r, r.tooltipContent())
	}
}

func (r *chatListRow) AccessibilityLabel() string {
	parts := []string{chatTypeLabel(r.item.Chat), r.item.Title}
	if r.state.Open {
		parts = append(parts, "open")
	}
	if r.item.Unread {
		parts = append(parts, "unread")
	}
	if r.stamp != "" {
		parts = append(parts, r.stamp)
	}

	return strings.Join(append(parts, chatListPreview(r.item)), ", ")
}

func (r *chatListRow) AccessibilityRole() fyne.AccessibleRole { return fyne.AccessibleRoleButton }

func (r *chatListRow) Tapped(*fyne.PointEvent) {
	key := r.item.Chat.Key
	r.list.moveTo(key)
	r.list.open(key)
}

func (r *chatListRow) TappedSecondary(event *fyne.PointEvent) {
	// The focus may redraw the rows, so the item is taken first.
	item := r.item
	r.list.moveTo(item.Chat.Key)
	r.list.menu(item, event.AbsolutePosition)
}

func (r *chatListRow) MouseIn(*desktop.MouseEvent) {
	r.hovered, r.list.pointed = true, r
	r.paint()
	r.showTooltip()
}

// MouseMoved brings the hover back if the row got another chat, or was scrolled,
// under a resting pointer.
func (r *chatListRow) MouseMoved(event *desktop.MouseEvent) {
	if !r.hovered {
		r.MouseIn(event)

		return
	}
	r.list.tooltips.PointerMoved(r, r.showTooltip)
}

func (r *chatListRow) MouseOut() {
	r.hovered = false
	r.paint()
	r.list.tooltips.Hide(r)
}

// Scrolled scrolls the list, in whose place the row gets the wheel. A scroll
// sends no hover event, so the tooltip would stay behind.
func (r *chatListRow) Scrolled(event *fyne.ScrollEvent) {
	r.list.tooltips.Hide(r)
	r.hovered = false
	r.paint()
	r.list.ScrollToOffset(r.list.GetScrollOffset() - event.Scrolled.DY)
}

func (r *chatListRow) showTooltip() {
	r.list.tooltips.ShowBeside(r, r.tooltipContent())
	// The list is at the window's edge.
	r.list.tooltips.HideWhenIdle(r)
}

// tooltipContent has the full values of what the row may cut.
func (r *chatListRow) tooltipContent() fyne.CanvasObject {
	textSize := r.Theme().Size(theme.SizeNameText)
	label := func(text string, style fyne.TextStyle) fyne.CanvasObject {
		var lines []string
		for _, line := range wrapChatText(text, chatListTooltipWidth, textSize, style) {
			if len(lines) == chatListTooltipLines {
				lines[len(lines)-1] += textEllipsis

				break
			}
			lines = append(lines, line.Text)
		}

		return widget.NewLabelWithStyle(strings.Join(lines, "\n"), fyne.TextAlignLeading, style)
	}
	kind := chatTypeLabel(r.item.Chat)
	if !r.item.At.IsZero() {
		kind += " · " + r.item.At.In(r.list.now().Location()).Format("2 January 2006, 15:04")
	}

	return container.NewVBox(
		label(r.item.Title, fyne.TextStyle{Bold: true}),
		label(kind, fyne.TextStyle{}),
		label(chatListPreview(r.item), fyne.TextStyle{}),
	)
}

func (r *chatListRow) Refresh() {
	r.paint()
	r.BaseWidget.Refresh()
}

// paint sets the colors of the marks.
func (r *chatListRow) paint() {
	th := r.Theme()
	named := func(name fyne.ThemeColorName) color.Color { return nodeThemeColor(th, name) }

	fill := widgets.WindowColorContent
	switch {
	case r.state.Open:
		fill = widgets.WindowColorSelected
	case r.hovered || r.state.Highlighted:
		fill = widgets.WindowColorHover
	}
	r.fill.FillColor = named(fill)
	r.marker.FillColor = named(widgets.WindowColorAccent)
	r.marker.Hidden = !r.state.Open
	r.outline.FillColor = color.Transparent
	r.outline.StrokeColor = named(widgets.WindowColorFocusBorder)
	r.outline.StrokeWidth = 2
	r.outline.Hidden = !r.state.Highlighted
	r.divider.FillColor = named(widgets.WindowColorDivider)
	r.dot.FillColor = named(widgets.WindowColorAccent)
	r.dot.Hidden = !r.item.Unread
	for _, object := range []fyne.CanvasObject{r.fill, r.marker, r.outline, r.divider, r.dot} {
		canvas.Refresh(object)
	}
}

func (r *chatListRow) CreateRenderer() fyne.WidgetRenderer {
	r.paint()

	return &chatListRowRenderer{row: r}
}

type chatListRowRenderer struct {
	row *chatListRow
}

func (r *chatListRowRenderer) Destroy() {}

func (r *chatListRowRenderer) Objects() []fyne.CanvasObject {
	row := r.row

	return []fyne.CanvasObject{
		row.fill, row.marker, row.divider, row.outline,
		row.icon, row.title, row.dot, row.at, row.preview,
	}
}

func (r *chatListRowRenderer) MinSize() fyne.Size {
	return fyne.NewSize(chatListMinWidth, chatListRowHeight(r.row.Theme()))
}

func (r *chatListRowRenderer) Layout(size fyne.Size) {
	row := r.row
	th := row.Theme()
	textSize := th.Size(theme.SizeNameText)
	titleHeight := fyne.MeasureText("Ag", textSize, fyne.TextStyle{Bold: true}).Height
	previewHeight := fyne.MeasureText("Ag", smallTextSize(textSize), fyne.TextStyle{}).Height
	top := (size.Height - 1 - titleHeight - chatListRowLineGap - previewHeight) / 2
	place := func(object fyne.CanvasObject, x, y, width, height float32) {
		object.Move(fyne.NewPos(x, y))
		object.Resize(fyne.NewSize(max(width, 0), height))
	}

	place(row.fill, 0, 0, size.Width, size.Height)
	place(row.marker, 0, 0, chatListMarkerWidth, size.Height)
	place(row.divider, 0, size.Height-1, size.Width, 1)
	place(row.outline, chatListOutlineInset, chatListOutlineInset,
		size.Width-2*chatListOutlineInset, size.Height-2*chatListOutlineInset)
	place(row.icon, chatListRowX, top+(titleHeight-chatListIconSize)/2, chatListIconSize, chatListIconSize)

	// The time is never cut, the title is.
	end := size.Width - chatListRowRight
	var timeWidth float32
	if row.stamp != "" {
		timeWidth = fyne.MeasureText(row.stamp, textSize+row.at.SizeOffset, row.at.Style).Width + 1
	}
	place(row.at, end-timeWidth, top, timeWidth, titleHeight)
	end -= timeWidth
	if row.item.Unread {
		end -= chatListDotGap + chatListDotSize
		place(row.dot, end, top+(titleHeight-chatListDotSize)/2, chatListDotSize, chatListDotSize)
	}
	place(row.title, chatListTitleX, top, end-chatListDotGap-chatListTitleX, titleHeight)
	place(row.preview, chatListRowX, top+titleHeight+chatListRowLineGap,
		size.Width-chatListRowRight-chatListRowX, previewHeight)
}

func (r *chatListRowRenderer) Refresh() {
	r.Layout(r.row.Size())
	r.row.title.sync()
	r.row.at.sync()
	r.row.preview.sync()
}
