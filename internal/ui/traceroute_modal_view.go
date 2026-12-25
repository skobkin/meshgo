package ui

// The widgets around the route diagram and their layout. The stock layouts add
// padding the diagram needs: at the dialog's size four rows of cards just fit.

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// Sizes at the default text size; larger text scales them up.
const (
	tracerouteHeaderHeight = 52
	tracerouteLegendHeight = 28
	tracerouteFooterHeight = 58
	// The least the diagram keeps in a very small window.
	tracerouteMinBodyHeight = 80

	tracerouteHeaderLeftInset  = 18
	tracerouteHeaderRightInset = 20
	tracerouteTitleGap         = 18
	tracerouteStatusGap        = 14
	tracerouteIconGap          = 5
	tracerouteDividerGap       = 10
	tracerouteDividerHeight    = 18
	tracerouteIconSize         = 16
	// In text sizes: the least of a long target name worth showing.
	tracerouteMinNameChars = 5

	tracerouteButtonHeight    = 36
	tracerouteButtonGap       = 10
	tracerouteButtonInset     = 19
	tracerouteCopyButtonWidth = 146
	tracerouteCloseWidth      = 90

	tracerouteLegendArrowHeight = 14
	tracerouteLegendArrowWidth  = 8
	tracerouteLegendArrowStroke = 1.9
	tracerouteLegendGap         = 10

	tracerouteSpinnerSize     = 30
	tracerouteMessageGap      = 18
	tracerouteMessageLineGap  = 4
	tracerouteMessageSideRoom = 16
)

type tracerouteDialogParts struct {
	// shownTarget is the target's name before truncation.
	shownTarget string

	title, name, status, elapsed *canvas.Text
	statusIcon                   *widget.Icon
	statusDivider                *canvas.Rectangle
	spinner                      *widget.Activity
	headerLine, footerLine       *canvas.Rectangle
	errorLabel                   *widget.Label
	// errorScroll holds the label, which can be taller than a small window.
	errorScroll *container.Scroll
	// legend is indexed by tracerouteDirection.
	legend                      [2]tracerouteLegendLane
	messageTitle, messageDetail *canvas.Text
	copyButton, closeButton     *widget.Button
}

func newTracerouteDialogParts(onCopy, onClose func()) tracerouteDialogParts {
	text := func(style fyne.TextStyle) *canvas.Text {
		t := canvas.NewText("", color.Transparent)
		t.TextStyle = style

		return t
	}
	bold := fyne.TextStyle{Bold: true}
	line := func() *canvas.Rectangle { return canvas.NewRectangle(color.Transparent) }

	p := tracerouteDialogParts{
		title:         text(fyne.TextStyle{}),
		name:          text(bold),
		status:        text(bold),
		elapsed:       text(fyne.TextStyle{}),
		statusIcon:    widget.NewIcon(theme.NewSuccessThemedResource(theme.ConfirmIcon())),
		statusDivider: line(),
		spinner:       widget.NewActivity(),
		headerLine:    line(),
		footerLine:    line(),
		errorLabel:    widget.NewLabel(""),
		messageTitle:  text(bold),
		messageDetail: text(fyne.TextStyle{}),
		copyButton:    widget.NewButtonWithIcon(tracerouteCopyText, theme.ContentCopyIcon(), onCopy),
		closeButton:   widget.NewButton(tracerouteCloseText, onClose),
	}
	p.title.Text = tracerouteTitleText
	p.elapsed.Alignment = fyne.TextAlignTrailing
	p.errorLabel.Wrapping = fyne.TextWrapWord
	p.errorLabel.Importance = widget.DangerImportance
	p.errorScroll = container.NewVScroll(p.errorLabel)
	p.closeButton.Importance = widget.HighImportance
	for i := range p.legend {
		lane := &p.legend[i]
		for j := range lane.arrow {
			lane.arrow[j] = canvas.NewLine(color.Transparent)
		}
		lane.name = text(bold)
		lane.note = text(fyne.TextStyle{})
	}

	return p
}

// tracerouteLegendLane heads one side of the diagram.
type tracerouteLegendLane struct {
	// arrow is a shaft and two head strokes.
	arrow [3]*canvas.Line
	name  *canvas.Text
	// note is the hop count, or says that the route is missing. noteText is it
	// before truncation.
	note     *canvas.Text
	noteText string
	// titled and noted say what there is to show; the layout hides it all when
	// there is no room.
	titled, noted bool
}

// show sets the texts. Without any route at all the body says so, and the legend
// stays out of the way.
func (l *tracerouteLegendLane) show(direction tracerouteDirection, route []string, hasRoute, finished bool) {
	name, kind := "Outbound", "outbound"
	if direction == tracerouteReturn {
		name, kind = "Return", "return"
	}
	missing := len(route) == 0

	l.name.Text = name
	switch {
	case !missing && len(route) == 2:
		l.noteText = "1 hop"
	case !missing:
		l.noteText = fmt.Sprintf("%d hops", len(route)-1)
	case finished:
		l.noteText = fmt.Sprintf("No %s route received", kind)
	default:
		l.noteText = fmt.Sprintf("Waiting for %s route…", kind)
	}
	l.note.Text = l.noteText

	l.titled, l.noted = hasRoute && !missing, hasRoute
}

func (l *tracerouteLegendLane) setVisible(fits bool) {
	setTracerouteVisible(l.name, fits && l.titled)
	for _, line := range l.arrow {
		setTracerouteVisible(line, fits && l.titled)
	}
	setTracerouteVisible(l.note, fits && l.noted)
}

// tracerouteDialogFrame is the dialog's content.
type tracerouteDialogFrame struct {
	widget.BaseWidget

	dialog *tracerouteDialog
}

func newTracerouteDialogFrame(dialog *tracerouteDialog) *tracerouteDialogFrame {
	f := &tracerouteDialogFrame{dialog: dialog}
	f.ExtendBaseWidget(f)

	return f
}

func (f *tracerouteDialogFrame) CreateRenderer() fyne.WidgetRenderer {
	d := f.dialog
	objects := []fyne.CanvasObject{
		d.scroll, d.headerLine, d.footerLine,
		d.title, d.name, d.spinner, d.statusIcon, d.status, d.statusDivider, d.elapsed,
		d.errorScroll,
	}
	for _, lane := range d.legend {
		for _, line := range lane.arrow {
			objects = append(objects, line)
		}
		objects = append(objects, lane.name, lane.note)
	}
	objects = append(objects, d.messageTitle, d.messageDetail, d.copyButton, d.closeButton)

	r := &tracerouteDialogRenderer{frame: f, objects: objects}
	r.Refresh()

	return r
}

type tracerouteDialogRenderer struct {
	frame   *tracerouteDialogFrame
	objects []fyne.CanvasObject
}

func (r *tracerouteDialogRenderer) Destroy() {}

func (r *tracerouteDialogRenderer) Objects() []fyne.CanvasObject { return r.objects }

func (r *tracerouteDialogRenderer) Refresh() {
	d := r.frame.dialog
	th := r.frame.Theme()
	variant := fyne.CurrentApp().Settings().ThemeVariant()
	palette := currentTraceroutePalette(th)
	themed := func(name fyne.ThemeColorName) color.Color { return th.Color(name, variant) }
	foreground, muted := themed(theme.ColorNameForeground), themed(theme.ColorNamePlaceHolder)
	textSize := th.Size(theme.SizeNameText)
	smallSize := tracerouteSmallTextSize(textSize)
	set := func(text *canvas.Text, size float32, textColor color.Color) {
		text.TextSize, text.Color = size, textColor
	}

	set(d.title, textSize+2, muted)
	set(d.name, textSize+2, foreground)
	statusColor := palette.outbound
	switch d.update.Status {
	case busmsg.TracerouteStatusCompleted:
		statusColor = themed(theme.ColorNameSuccess)
	case busmsg.TracerouteStatusTimedOut:
		statusColor = themed(theme.ColorNameWarning)
	case busmsg.TracerouteStatusFailed:
		statusColor = themed(theme.ColorNameError)
	}
	set(d.status, textSize, statusColor)
	set(d.elapsed, smallSize, muted)
	set(d.messageTitle, textSize+2, foreground)
	set(d.messageDetail, textSize, muted)
	for i := range d.legend {
		lane := &d.legend[i]
		stroke := palette.direction(tracerouteDirection(i))
		set(lane.name, textSize, stroke)
		set(lane.note, smallSize, muted)
		for _, line := range lane.arrow {
			line.StrokeColor, line.StrokeWidth = stroke, tracerouteLegendArrowStroke
		}
	}
	// The theme's separator color is nearly black on a dark background.
	separator := themed(theme.ColorNameInputBorder)
	for _, line := range []*canvas.Rectangle{d.headerLine, d.footerLine, d.statusDivider} {
		line.FillColor = separator
	}

	r.Layout(r.frame.Size())
	for _, object := range r.objects {
		// The diagram refreshes itself; going through the scroll area would redo it.
		if object != d.scroll {
			object.Refresh()
		}
	}
	canvas.Refresh(r.frame)
}

// tracerouteDialogBands are the heights of the fixed parts.
type tracerouteDialogBands struct {
	scale                          float32
	header, legend, footer, button float32
}

// scale follows larger text.
func (r *tracerouteDialogRenderer) scale() float32 {
	return max(1, r.frame.Theme().Size(theme.SizeNameText)/tracerouteBaseTextSize)
}

func (r *tracerouteDialogRenderer) bands() tracerouteDialogBands {
	d := r.frame.dialog
	scale := r.scale()
	button := max(tracerouteButtonHeight, d.copyButton.MinSize().Height, d.closeButton.MinSize().Height)

	return tracerouteDialogBands{
		scale:  scale,
		header: tracerouteHeaderHeight * scale,
		legend: tracerouteLegendHeight * scale,
		footer: max(tracerouteFooterHeight*scale, button+tracerouteFooterHeight-tracerouteButtonHeight),
		button: button,
	}
}

func (r *tracerouteDialogRenderer) MinSize() fyne.Size {
	d := r.frame.dialog
	bands := r.bands()
	copyWidth, closeWidth := r.buttonWidths()
	footer := copyWidth + closeWidth + tracerouteButtonGap + 2*tracerouteButtonInset
	// Room for the title and at least an ellipsis of the target's name. In a
	// narrower dialog the header drops the title.
	ellipsis := fyne.MeasureText("…", d.name.TextSize, d.name.TextStyle).Width
	header := tracerouteHeaderLeftInset + d.title.MinSize().Width + tracerouteTitleGap + ellipsis +
		tracerouteStatusGap + r.statusWidth() + tracerouteHeaderRightInset

	return fyne.NewSize(max(footer, header), bands.header+bands.footer+tracerouteMinBodyHeight)
}

func (r *tracerouteDialogRenderer) buttonWidths() (copyWidth, closeWidth float32) {
	d := r.frame.dialog

	return max(tracerouteCopyButtonWidth, d.copyButton.MinSize().Width),
		max(tracerouteCloseWidth, d.closeButton.MinSize().Width)
}

// elapsedWidth is fixed, so that ticks don't move anything.
func (r *tracerouteDialogRenderer) elapsedWidth() float32 {
	d := r.frame.dialog

	return max(
		fyne.MeasureText("60 / 60 s", d.elapsed.TextSize, d.elapsed.TextStyle).Width,
		fyne.MeasureText("000.0 s", d.elapsed.TextSize, d.elapsed.TextStyle).Width,
	)
}

// statusWidth covers the status, its marks and the time.
func (r *tracerouteDialogRenderer) statusWidth() float32 {
	d := r.frame.dialog
	width := d.status.MinSize().Width + tracerouteStatusGap + 1 + tracerouteDividerGap + r.elapsedWidth()
	mark := tracerouteIconSize*r.scale() + tracerouteIconGap
	if d.statusIcon.Visible() {
		width += mark
	}
	if d.spinner.Visible() && d.scroll.Visible() {
		width += mark
	}

	return width
}

func (r *tracerouteDialogRenderer) Layout(size fyne.Size) {
	bands := r.bands()
	d := r.frame.dialog

	r.layoutHeader(size.Width, bands.header)
	d.headerLine.Move(fyne.NewPos(0, bands.header-1))
	d.headerLine.Resize(fyne.NewSize(size.Width, 1))

	footerTop := size.Height - bands.footer
	d.footerLine.Move(fyne.NewPos(0, footerTop))
	d.footerLine.Resize(fyne.NewSize(size.Width, 1))
	copyWidth, closeWidth := r.buttonWidths()
	buttonTop := footerTop + (bands.footer-bands.button)/2
	closeLeft := size.Width - tracerouteButtonInset - closeWidth
	d.closeButton.Move(fyne.NewPos(closeLeft, buttonTop))
	d.closeButton.Resize(fyne.NewSize(closeWidth, bands.button))
	d.copyButton.Move(fyne.NewPos(closeLeft-tracerouteButtonGap-copyWidth, buttonTop))
	d.copyButton.Resize(fyne.NewSize(copyWidth, bands.button))

	top := bands.header
	if d.errorScroll.Visible() {
		// The label's own padding brings the text in line with the title.
		inset := tracerouteHeaderLeftInset - r.frame.Theme().Size(theme.SizeNameInnerPadding)
		width := size.Width - 2*inset
		// A wrapping label knows its height only once it has a width.
		d.errorLabel.Resize(fyne.NewSize(width, d.errorLabel.Size().Height))
		// A long error leaves half of the space to the route or the message.
		height := min(d.errorLabel.MinSize().Height, max((footerTop-top)/2, 0))
		d.errorScroll.Move(fyne.NewPos(inset, top))
		d.errorScroll.Resize(fyne.NewSize(width, height))
		top += height
	}
	// In a very small window the legend makes way: the diagram keeps at least as
	// much height as the legend takes.
	legendFits := top+2*bands.legend <= footerTop
	r.layoutLegend(size.Width, top, bands, legendFits)
	if d.scroll.Visible() {
		if legendFits {
			top += bands.legend
		}
		d.scroll.Move(fyne.NewPos(0, top))
		d.scroll.Resize(fyne.NewSize(size.Width, max(footerTop-top, 0)))
		d.centerDiagram()

		return
	}
	r.layoutMessage(size.Width, top, footerTop)
}

// layoutHeader places the right side first: the target's name gets what is left.
func (r *tracerouteDialogRenderer) layoutHeader(width, height float32) {
	d := r.frame.dialog
	place := func(object fyne.CanvasObject, x float32, size fyne.Size) {
		object.Move(fyne.NewPos(x, (height-size.Height)/2))
		object.Resize(size)
	}

	elapsed := fyne.NewSize(r.elapsedWidth(), d.elapsed.MinSize().Height)
	x := width - tracerouteHeaderRightInset - elapsed.Width
	place(d.elapsed, x, elapsed)
	x -= tracerouteDividerGap + 1
	place(d.statusDivider, x, fyne.NewSize(1, tracerouteDividerHeight))
	x -= tracerouteStatusGap + d.status.MinSize().Width
	place(d.status, x, d.status.MinSize())
	mark := fyne.NewSquareSize(tracerouteIconSize * r.scale())
	if d.statusIcon.Visible() {
		x -= tracerouteIconGap + mark.Width
		place(d.statusIcon, x, mark)
	}
	// With a route on screen the spinner moves up here.
	if d.spinner.Visible() && d.scroll.Visible() {
		x -= tracerouteIconGap + mark.Width
		place(d.spinner, x, mark)
	}

	nameRight := x - tracerouteStatusGap
	nameLeft := tracerouteHeaderLeftInset + d.title.MinSize().Width + tracerouteTitleGap
	// Where the name would be cut to a stub, the title makes way for it.
	stub := min(
		fyne.MeasureText(d.shownTarget, d.name.TextSize, d.name.TextStyle).Width,
		tracerouteMinNameChars*d.name.TextSize,
	)
	titled := nameRight-nameLeft >= stub
	setTracerouteVisible(d.title, titled)
	if titled {
		place(d.title, tracerouteHeaderLeftInset, d.title.MinSize())
	} else {
		nameLeft = tracerouteHeaderLeftInset
	}
	d.name.Text = truncateTracerouteText(d.shownTarget, nameRight-nameLeft, d.name.TextSize, d.name.TextStyle)
	place(d.name, nameLeft, d.name.MinSize())
}

// layoutLegend centers each side over its lane of the diagram, within its half
// of the width.
func (r *tracerouteDialogRenderer) layoutLegend(width, top float32, bands tracerouteDialogBands, fits bool) {
	offset := min(tracerouteLaneOffset*bands.scale, width/4)
	for i := range r.frame.dialog.legend {
		lane := &r.frame.dialog.legend[i]
		direction := tracerouteDirection(i)
		center := width/2 - offset
		if direction == tracerouteReturn {
			center = width/2 + offset
		}
		lane.setVisible(fits)
		layoutTracerouteLegendLane(lane, direction, center, top+bands.legend, width/2-tracerouteLegendGap, bands.scale)
	}
}

func layoutTracerouteLegendLane(
	lane *tracerouteLegendLane,
	direction tracerouteDirection,
	center, bottom, maxWidth, scale float32,
) {
	arrowWidth, arrowHeight := tracerouteLegendArrowWidth*scale, tracerouteLegendArrowHeight*scale
	driver := fyne.CurrentApp().Driver()
	_, nameBaseline := driver.RenderedTextSize(lane.name.Text, lane.name.TextSize, lane.name.TextStyle, nil)
	_, noteBaseline := driver.RenderedTextSize(lane.note.Text, lane.note.TextSize, lane.note.TextStyle, nil)
	nameSize := lane.name.MinSize()
	y := bottom - nameSize.Height

	var width float32
	if lane.titled {
		width = arrowWidth + tracerouteLegendGap + nameSize.Width + tracerouteLegendGap
	}
	lane.note.Text = truncateTracerouteText(lane.noteText, maxWidth-width, lane.note.TextSize, lane.note.TextStyle)
	noteSize := lane.note.MinSize()
	// A cut hop count says nothing, unlike the start of a longer note.
	if lane.titled && lane.note.Text != lane.noteText {
		lane.note.Hide()
		width -= tracerouteLegendGap
		noteSize.Width = 0
	}
	x := center - (width+noteSize.Width)/2

	if lane.titled {
		middle := x + arrowWidth/2
		tail, tip := y+(nameSize.Height-arrowHeight)/2, y+(nameSize.Height+arrowHeight)/2
		if direction == tracerouteReturn {
			tail, tip = tip, tail
		}
		// The head's strokes reach half the arrow's width back from the tip.
		back := tip - arrowWidth/2
		if direction == tracerouteReturn {
			back = tip + arrowWidth/2
		}
		ends := [3]fyne.Position{{X: middle, Y: tail}, {X: x, Y: back}, {X: x + arrowWidth, Y: back}}
		for i, line := range lane.arrow {
			line.Position1, line.Position2 = ends[i], fyne.NewPos(middle, tip)
		}
		lane.name.Move(fyne.NewPos(x+arrowWidth+tracerouteLegendGap, y))
		lane.name.Resize(nameSize)
	}
	lane.note.Move(fyne.NewPos(x+width, y+nameBaseline-noteBaseline))
	lane.note.Resize(noteSize)
}

// layoutMessage centers what stands in for the diagram while there is no route.
func (r *tracerouteDialogRenderer) layoutMessage(width, top, bottom float32) {
	d := r.frame.dialog
	d.messageDetail.Text = truncateTracerouteText("Request sent to "+d.shownTarget,
		width-2*tracerouteMessageSideRoom, d.messageDetail.TextSize, d.messageDetail.TextStyle)

	height := d.messageTitle.MinSize().Height
	if d.spinner.Visible() {
		height += tracerouteSpinnerSize + tracerouteMessageGap
	}
	// In a very small window the detail line makes way.
	detailHeight := tracerouteMessageLineGap + d.messageDetail.MinSize().Height
	detail := !isTracerouteFinished(d.update.Status) && height+detailHeight <= bottom-top
	if detail {
		height += detailHeight
	}
	setTracerouteVisible(d.messageDetail, detail)
	y := top + max((bottom-top-height)/2, 0)
	place := func(object fyne.CanvasObject, size fyne.Size) {
		object.Move(fyne.NewPos((width-size.Width)/2, y))
		object.Resize(size)
		y += size.Height
	}

	if d.spinner.Visible() {
		place(d.spinner, fyne.NewSquareSize(tracerouteSpinnerSize))
		y += tracerouteMessageGap
	}
	place(d.messageTitle, d.messageTitle.MinSize())
	y += tracerouteMessageLineGap
	place(d.messageDetail, d.messageDetail.MinSize())
}
