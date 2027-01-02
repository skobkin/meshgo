package ui

import (
	"image/color"
	"slices"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const chatPopupRadius float32 = 8

// chatPopupControls is what the content of a pop-up gets from it.
type chatPopupControls struct {
	// Close closes the pop-up. Focusable content calls it for Escape, once per
	// press, as chatButton does.
	Close func()
	// Tooltips shows tooltips over the pop-up. Those of the window would be
	// under it.
	Tooltips *widgets.HoverTooltipManager
	// SetPadding sets the room inside the face, which is compact by default.
	// The content adds none of its own then.
	SetPadding func(padding float32)
	// SetFace replaces the colors of the face, which are those of a dialog.
	SetFace func(colors chatPopupColors)
	// ScrollBy moves content which is higher than the canvas.
	ScrollBy func(dy float32)
	// SetKeys gets the keys while nothing is focused.
	SetKeys func(func(*fyne.KeyEvent))
	// Resize fits the pop-up to content which has changed.
	Resize func()
}

// chatPopupColors are of the face of a pop-up.
type chatPopupColors func(th fyne.Theme) (fill, border color.Color)

func chatDialogColors(th fyne.Theme) (fill, border color.Color) {
	return nodeThemeColor(th, widgets.ChatColorDialog), nodeThemeColor(th, widgets.ChatColorDialogBorder)
}

// openChatPopup shows content below or above the anchor, inside the canvas. It
// closes on a click outside, on Escape, and by the returned function, which is
// safe to call again. closed is called once however it closed; giving the focus
// back is up to it. build returns the content and what gets the focus with
// takeFocus, which may be nil.
//
// widget.PopUp is not used because it does not tell when a click outside closes
// it. As with it, closing also removes overlays opened on top since.
func openChatPopup(
	fyneCanvas fyne.Canvas,
	at chatAnchor,
	takeFocus bool,
	build func(chatPopupControls) (fyne.CanvasObject, fyne.Focusable),
	closed func(),
) (closePopup func()) {
	p := &chatPopup{canvas: fyneCanvas, anchor: at, layer: container.NewWithoutLayout(), closed: closed}
	p.padding = theme.Padding()
	p.colors = chatDialogColors
	p.tooltips = widgets.NewHoverTooltipManager(p.layer)
	if fyneCanvas == nil {
		p.close()

		return p.close
	}
	var keys func(*fyne.KeyEvent)
	content, first := build(chatPopupControls{
		SetKeys: func(typed func(*fyne.KeyEvent)) { keys = typed },
		Resize:  p.fit,
		Close:   p.close, Tooltips: p.tooltips,
		SetPadding: func(padding float32) { p.padding = padding },
		SetFace:    func(colors chatPopupColors) { p.colors = colors },
		ScrollBy: func(dy float32) {
			if p.frame != nil {
				p.frame.scroll.ScrollToOffset(p.frame.scroll.Offset.AddXY(0, dy))
			}
		},
	})
	if p.done {
		return p.close
	}
	p.frame = newChatPopupFrame(content, p.padding, p.colors)
	p.ExtendBaseWidget(p)
	fyneCanvas.Overlays().Add(p)
	p.removeEscape = addOverviewEscape(fyneCanvas, p, p.close)
	setOverviewKeys(fyneCanvas, p, keys)
	if takeFocus && first != nil {
		fyneCanvas.Focus(first)
	}

	return p.close
}

// chatPopup is the overlay of a pop-up. It covers the canvas, to take the
// clicks outside.
type chatPopup struct {
	widget.BaseWidget

	canvas       fyne.Canvas
	anchor       chatAnchor
	frame        *chatPopupFrame
	layer        *fyne.Container // of the tooltips
	tooltips     *widgets.HoverTooltipManager
	closed       func()
	removeEscape func()
	done         bool
	padding      float32
	colors       chatPopupColors
	// placedOn is the canvas size for which the face was given its place.
	placedOn fyne.Size
}

var (
	_ fyne.Tappable          = (*chatPopup)(nil)
	_ fyne.SecondaryTappable = (*chatPopup)(nil)
)

func (p *chatPopup) Tapped(*fyne.PointEvent) { p.close() }

func (p *chatPopup) TappedSecondary(*fyne.PointEvent) { p.close() }

func (p *chatPopup) close() {
	if p.done {
		return
	}
	p.done = true
	// Without a remover the pop-up was never shown.
	if p.removeEscape != nil {
		p.tooltips.Hide(nil)
		p.closeAbove()
		// Removing the overlay drops its focus, so the content would not learn
		// that it lost it.
		if p.canvas.Overlays().Top() == fyne.CanvasObject(p) && p.canvas.Focused() != nil {
			p.canvas.Unfocus()
		}
		p.canvas.Overlays().Remove(p)
		p.removeEscape()
		// A button under the pop-up may have been disabled meanwhile.
		if b, ok := p.canvas.Focused().(*chatButton); ok && b.Disabled() {
			p.canvas.Unfocus()
		}
	}
	if p.closed != nil {
		p.closed()
	}
}

// closeAbove closes the pop-ups opened over this one, from the top. Removing its
// overlay would drop theirs without telling them.
func (p *chatPopup) closeAbove() {
	overlays := p.canvas.Overlays().List()
	at := slices.Index(overlays, fyne.CanvasObject(p))
	if at < 0 {
		return
	}
	for _, overlay := range slices.Backward(slices.Clone(overlays[at+1:])) {
		if popup, ok := overlay.(*chatPopup); ok {
			popup.close()
		}
	}
}

// fit sizes the face to content which has changed.
func (p *chatPopup) fit() {
	if p.done || p.frame == nil {
		return
	}
	p.place(p.Size())
	p.frame.Refresh()
}

// wantedSize is that of the content, or less on a canvas too small for it.
func (p *chatPopup) wantedSize(size fyne.Size) fyne.Size {
	edge := theme.Padding()

	return p.frame.MinSize().Min(size.SubtractWidthHeight(2*edge, 2*edge)).Max(fyne.Size{})
}

// place puts the face beside the bubble of the anchor if there is room, else
// below the anchor, or above it if only there is room or the anchor prefers it.
// A canvas too small for the content gets a smaller face, which scrolls.
func (p *chatPopup) place(size fyne.Size) {
	if size.IsZero() {
		return
	}
	edge := theme.Padding()
	want := p.wantedSize(size)
	// Placed on this canvas already, only the content has changed: the face
	// stays where it is, as far as the canvas allows.
	if p.placedOn == size {
		p.frame.Resize(want)
		p.frame.Move(reactionPickerPosition(p.frame.Position(), want, size))

		return
	}
	p.placedOn = size
	anchor := p.anchor.Position.Subtract(p.Position())
	below := anchor.Y + p.anchor.Size.Height + edge
	above := anchor.Y - want.Height - edge
	y := below
	spaceUnder := size.Height - anchor.Y - p.anchor.Size.Height
	tooLow := below+want.Height > size.Height-edge
	if p.anchor.Above && above >= edge || tooLow && (above >= edge || anchor.Y > spaceUnder) {
		y = above
	}
	p.frame.Resize(want)
	if b := p.anchor.Beside; b != nil {
		bubble := b.Position.Subtract(p.Position())
		x := bubble.X + b.Size.Width + edge
		if b.Left {
			x = bubble.X - edge - want.Width
		}
		if x >= edge && x+want.Width <= size.Width-edge {
			p.frame.Move(reactionPickerPosition(fyne.NewPos(x, bubble.Y), want, size))

			return
		}
	}
	x := anchor.X
	if p.anchor.AlignRight {
		x += p.anchor.Size.Width - want.Width
	}
	p.frame.Move(reactionPickerPosition(fyne.NewPos(x, y), want, size))
}

func (p *chatPopup) CreateRenderer() fyne.WidgetRenderer {
	return &chatPopupRenderer{popup: p}
}

type chatPopupRenderer struct {
	popup *chatPopup
}

func (r *chatPopupRenderer) Destroy() {}

func (r *chatPopupRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.popup.frame, r.popup.layer}
}

// MinSize is zero: the pop-up must not make the window larger.
func (r *chatPopupRenderer) MinSize() fyne.Size { return fyne.Size{} }

func (r *chatPopupRenderer) Layout(size fyne.Size) {
	r.popup.layer.Resize(size)
	r.popup.place(size)
}

func (r *chatPopupRenderer) Refresh() {
	r.popup.frame.Refresh()
	r.popup.place(r.popup.Size())
}

// chatPopupFrame is the face of a pop-up. It takes the clicks on itself, so
// that only those outside close the pop-up.
type chatPopupFrame struct {
	widget.BaseWidget

	content fyne.CanvasObject
	scroll  *container.Scroll
	padding float32
	colors  chatPopupColors
}

var (
	_ fyne.Tappable          = (*chatPopupFrame)(nil)
	_ fyne.SecondaryTappable = (*chatPopupFrame)(nil)
)

func newChatPopupFrame(content fyne.CanvasObject, padding float32, colors chatPopupColors) *chatPopupFrame {
	f := &chatPopupFrame{content: content, scroll: container.NewScroll(content), padding: padding, colors: colors}
	f.ExtendBaseWidget(f)

	return f
}

func (f *chatPopupFrame) Tapped(*fyne.PointEvent) {}

func (f *chatPopupFrame) TappedSecondary(*fyne.PointEvent) {}

func (f *chatPopupFrame) CreateRenderer() fyne.WidgetRenderer {
	r := &chatPopupFrameRenderer{frame: f, face: canvas.NewRectangle(color.Transparent)}
	r.Refresh()

	return r
}

type chatPopupFrameRenderer struct {
	frame *chatPopupFrame
	face  *canvas.Rectangle
}

func (r *chatPopupFrameRenderer) Destroy() {}

func (r *chatPopupFrameRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.face, r.frame.scroll}
}

// MinSize is what the whole content needs.
func (r *chatPopupFrameRenderer) MinSize() fyne.Size {
	pad := r.frame.padding

	return r.frame.content.MinSize().AddWidthHeight(2*pad, 2*pad)
}

func (r *chatPopupFrameRenderer) Layout(size fyne.Size) {
	pad := r.frame.padding
	r.face.Resize(size)
	r.frame.scroll.Move(fyne.NewPos(pad, pad))
	r.frame.scroll.Resize(size.SubtractWidthHeight(2*pad, 2*pad).Max(fyne.Size{}))
}

func (r *chatPopupFrameRenderer) Refresh() {
	th := r.frame.Theme()
	r.face.FillColor, r.face.StrokeColor = r.frame.colors(th)
	r.face.StrokeWidth = 1
	r.face.CornerRadius = chatPopupRadius
	r.face.Refresh()
	r.frame.scroll.Refresh()
}
