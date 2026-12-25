package ui

import (
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	uiwidgets "github.com/skobkin/meshgo/internal/ui/widgets"
)

// newOverviewLabel is a wrapping label.
func newOverviewLabel(style fyne.TextStyle, wrapping fyne.TextWrap) *widget.Label {
	label := widget.NewLabelWithStyle("", fyne.TextAlignLeading, style)
	label.Wrapping = wrapping

	return label
}

// overviewButton passes Escape on while it has the focus.
type overviewButton struct {
	widget.Button

	onEscape func()
}

func newOverviewButton(text string, icon fyne.Resource, onEscape, onTapped func()) *overviewButton {
	b := &overviewButton{onEscape: onEscape}
	b.Text, b.Icon, b.OnTapped = text, icon, onTapped
	b.ExtendBaseWidget(b)

	return b
}

func (b *overviewButton) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape && b.onEscape != nil {
		b.onEscape()

		return
	}
	b.Button.TypedKey(event)
}

// overviewLink is overviewButton for a hyperlink.
type overviewLink struct {
	widget.Hyperlink

	onEscape func()
}

func newOverviewLink(text string, onEscape func()) *overviewLink {
	l := &overviewLink{onEscape: onEscape}
	l.Text = text
	l.TextStyle = fyne.TextStyle{Bold: true}
	l.ExtendBaseWidget(l)

	return l
}

func (l *overviewLink) TypedKey(event *fyne.KeyEvent) {
	if event.Name == fyne.KeyEscape && l.onEscape != nil {
		l.onEscape()

		return
	}
	l.Hyperlink.TypedKey(event)
}

// overviewMenuButtonLayout puts a chevron at the right end of a button.
type overviewMenuButtonLayout struct{}

func (overviewMenuButtonLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	return objects[0].MinSize().AddWidthHeight(theme.IconInlineSize()+theme.Padding(), 0)
}

func (overviewMenuButtonLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	objects[0].Resize(size)
	icon := theme.IconInlineSize()
	objects[1].Resize(fyne.NewSquareSize(icon))
	objects[1].Move(fyne.NewPos(size.Width-icon-theme.InnerPadding(), (size.Height-icon)/2))
}

func newOverviewMenuButton(button *overviewButton) *fyne.Container {
	button.Alignment = widget.ButtonAlignLeading

	return container.New(overviewMenuButtonLayout{}, button, widget.NewIcon(theme.MenuDropDownIcon()))
}

// overviewEnum is a readable enum name, with the protocol's one as a tooltip.
type overviewEnum struct {
	widget.BaseWidget

	label   *widget.Label
	raw     string
	manager *uiwidgets.HoverTooltipManager
}

var _ desktop.Hoverable = (*overviewEnum)(nil)

func newOverviewEnum(manager *uiwidgets.HoverTooltipManager) *overviewEnum {
	e := &overviewEnum{label: newOverviewLabel(fyne.TextStyle{}, fyne.TextWrapWord), manager: manager}
	e.ExtendBaseWidget(e)

	return e
}

func (e *overviewEnum) set(raw string) {
	e.raw = raw
	e.label.SetText(nodeEnumText(raw))
}

// tooltip is empty when the shown text says it all.
func (e *overviewEnum) tooltip() string {
	if e.raw == "" || e.raw == e.label.Text {
		return ""
	}

	return e.raw
}

func (e *overviewEnum) MouseIn(*desktop.MouseEvent) {
	if text := e.tooltip(); text != "" {
		e.manager.Show(e, widget.NewLabel(text))
	}
}

func (e *overviewEnum) MouseMoved(*desktop.MouseEvent) {}

func (e *overviewEnum) MouseOut() { e.manager.Hide(e) }

func (e *overviewEnum) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(newOverviewTight(e.label))
}

// overviewClickGuard takes the taps on a dialog that has just opened. A node opens
// on the first click, so the second one of a double click would press whatever
// the dialog has under the pointer.
type overviewClickGuard struct {
	widget.BaseWidget

	until time.Time
}

var _ fyne.Tappable = (*overviewClickGuard)(nil)

func newOverviewClickGuard() *overviewClickGuard {
	g := &overviewClickGuard{}
	g.ExtendBaseWidget(g)

	return g
}

// start guards for as long as a second click counts as a double one.
func (g *overviewClickGuard) start() {
	g.until = time.Now().Add(fyne.CurrentApp().Driver().DoubleTapDelay())
}

// Visible needs no timer: it is asked on every click, and nothing is drawn.
func (g *overviewClickGuard) Visible() bool { return time.Now().Before(g.until) }

func (g *overviewClickGuard) Tapped(*fyne.PointEvent) {}

func (g *overviewClickGuard) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewWithoutLayout())
}

// overviewLine is a separator in the cards' border color; the theme's separator
// is black in the dark variant.
type overviewLine struct{ widget.BaseWidget }

func newOverviewLine() *overviewLine {
	l := &overviewLine{}
	l.ExtendBaseWidget(l)

	return l
}

func (l *overviewLine) CreateRenderer() fyne.WidgetRenderer {
	r := &overviewLineRenderer{line: l, drawn: canvas.NewRectangle(nil)}
	r.Refresh()

	return r
}

type overviewLineRenderer struct {
	line  *overviewLine
	drawn *canvas.Rectangle
}

func (r *overviewLineRenderer) Destroy() {}

func (r *overviewLineRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.drawn} }

func (r *overviewLineRenderer) MinSize() fyne.Size { return fyne.NewSquareSize(1) }

func (r *overviewLineRenderer) Layout(size fyne.Size) { r.drawn.Resize(size) }

func (r *overviewLineRenderer) Refresh() {
	r.drawn.FillColor = currentNodePalette(r.line.Theme()).cardBorder
	r.drawn.Refresh()
}

// overviewSmallerText is the app's theme with text one unit smaller.
type overviewSmallerText struct{}

func (overviewSmallerText) base() fyne.Theme { return fyne.CurrentApp().Settings().Theme() }

func (t overviewSmallerText) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	return t.base().Color(name, variant)
}

func (t overviewSmallerText) Font(style fyne.TextStyle) fyne.Resource { return t.base().Font(style) }

func (t overviewSmallerText) Icon(name fyne.ThemeIconName) fyne.Resource { return t.base().Icon(name) }

func (t overviewSmallerText) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameText {
		return smallTextSize(t.base().Size(name))
	}

	return t.base().Size(name)
}
