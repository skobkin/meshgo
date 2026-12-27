package ui

import (
	"image/color"
	"slices"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	headerDetailsCopy  = "Copy"
	headerDetailsClose = "Close"
	headerDisconnect   = "Disconnect"
	headerUnknown      = "Unknown"

	// Geometry at the default text size.
	headerDetailsWidth       float32 = 448
	headerDetailsMargin      float32 = 8 // kept free around the dialog
	headerDetailsLabel       float32 = 151
	headerDetailsRowGap      float32 = 6
	headerDetailsButtonWidth float32 = 85
	// That of an action on the left. The row still fits the narrowest window.
	headerDetailsActionWidth float32 = 114
	headerDetailsButtonGap   float32 = 10
	// The dialog's padding. With that of a label it is the reference's inset.
	headerDetailsPadding float32 = 12
	headerDetailsIconGap float32 = 8
)

// headerDetailRow is a line of a details dialog. A tone colors the value, which
// then has to be short.
type headerDetailRow struct {
	label, value string
	tone         fyne.ThemeColorName
}

// headerDetailAction is a button of a dialog besides Copy and Close, on the
// left. It is there while the view has it.
type headerDetailAction struct {
	text string
	tone fyne.ThemeColorName // of the text
	// closes marks an action which closes the dialog before it runs.
	closes bool
	run    func()
}

// headerDetailsView is what a details dialog shows for a state.
type headerDetailsView struct {
	icon    resources.UIIcon
	rows    []headerDetailRow
	actions []headerDetailAction
}

func (v *headerDetailsView) add(label, value string) {
	if value != "" {
		v.rows = append(v.rows, headerDetailRow{label: label, value: value})
	}
}

// nodeDetails is what the dialog of the node's connection shows.
func nodeDetails(state windowHeaderState) headerDetailsView {
	view := headerDetailsView{icon: state.glyph}
	if state.text != "" {
		view.rows = append(view.rows, headerDetailRow{label: "Status", value: state.text, tone: state.tone})
	}
	view.add("Transport", state.transportName)
	switch state.transport {
	case "BLE":
		view.add("Device", state.target)
	case "IP":
		view.add("Address", state.target)
	case "Serial":
		view.add("Port", state.target)
	default:
		view.add("Target", state.target)
	}
	if state.nodeID != "" {
		node := state.nodeName
		if state.nodeID != node {
			node += " · " + state.nodeID
		}
		view.add("Local node", node)
	}
	if state.connected {
		channels := "Ready"
		if state.syncing {
			channels = "Not ready"
			view.add("Stage", syncStageText(state.stage))
		}
		view.add("Channels", channels)
	}
	view.add("Error", state.fullError)

	return view
}

// syncStageText is the stage without the word which the channels row stands for.
func syncStageText(stage string) string {
	stage = strings.TrimPrefix(stage, "Syncing · ")
	// A count alone doesn't say what is counted.
	if stage != "" && stage[0] >= '0' && stage[0] <= '9' {
		return "Loading nodes · " + strings.TrimSuffix(stage, " nodes")
	}

	return stage
}

// mqttProxyStatusWord names the state of a shown proxy.
func mqttProxyStatusWord(state windowHeaderState) (string, fyne.ThemeColorName) {
	switch state.cloud {
	case resources.UIIconMQTTProxyConnecting:
		return "Connecting", widgets.WindowColorAccent
	case resources.UIIconMQTTProxyConnected:
		return "Connected", widgets.WindowColorGood
	case resources.UIIconMQTTProxyLimited:
		return "Connected, downlink limited", widgets.WindowColorWarn
	case resources.UIIconMQTTProxyRetrying:
		return "Retrying", widgets.WindowColorWarn
	default:
		return "Failed", widgets.WindowColorBad
	}
}

// mqttProxyDetails is what the dialog of the MQTT proxy shows. It never shows
// the raw error of the status.
func mqttProxyDetails(state windowHeaderState) headerDetailsView {
	status := state.proxy
	word, tone := mqttProxyStatusWord(state)
	view := headerDetailsView{icon: state.cloud, rows: []headerDetailRow{{label: "Status", value: word, tone: tone}}}
	known := func(value string) string {
		if value == "" {
			return headerUnknown
		}

		return value
	}
	view.add("Broker", known(status.Broker))
	switch status.TLS {
	case busmsg.MQTTProxyTLSOn:
		view.add("TLS", "Enabled")
	case busmsg.MQTTProxyTLSOff:
		view.add("TLS", "Disabled")
	default:
		view.add("TLS", headerUnknown)
	}
	view.add("Root topic", known(status.Root))

	// The subscriptions are only known while connected.
	if status.State == busmsg.MQTTProxyConnected {
		var downlink []string
		if status.Subscriptions > 0 {
			downlink = append(downlink, countedSubscriptions(status.Subscriptions)+" accepted")
		}
		if status.Refused > 0 {
			downlink = append(downlink, countedSubscriptions(status.Refused)+" refused by the broker")
		}
		switch {
		case len(downlink) > 0:
			view.add("Downlink", strings.Join(downlink, " · "))
		case status.Skipped > 0:
			view.add("Downlink", "No subscriptions")
		default:
			view.add("Downlink", "Off · No subscriptions")
		}
	}
	view.add("Skipped", describeMQTTProxySkipped(status.Skipped))

	switch status.State {
	case busmsg.MQTTProxyRetrying:
		view.add("Problem", describeMQTTProxyFailure(status))
		view.add("Retries", "Continuing automatically")
	case busmsg.MQTTProxyFailed:
		view.add("Problem", describeMQTTProxyFailure(status))
		view.add("Retries", "Stopped")
	}

	return view
}

func countedSubscriptions(count int) string {
	if count == 1 {
		return "1 subscription"
	}

	return strconv.Itoa(count) + " subscriptions"
}

// headerDetails is an open details dialog. It follows the header's state until
// the connection it was opened for is replaced.
type headerDetails struct {
	header *windowHeader
	view   func(windowHeaderState) headerDetailsView
	// cloud marks the dialog of the MQTT proxy, which goes away with the cloud.
	cloud bool

	// The connection it was opened for. nodeID is adopted once known.
	transport, target, nodeID string

	popup *widget.PopUp
	// overlay is what the popup has put on the canvas.
	overlay fyne.CanvasObject
	content fyne.CanvasObject
	icon    *canvas.Image
	rows    *fyne.Container
	scroll  *container.Scroll
	cells   map[string]headerDetailCell
	shown   []headerDetailRow
	// height is that of the rows which the dialog was last sized for.
	height float32

	// buttons holds those of the actions before fixed, which are always there.
	buttons    *fyne.Container
	fixed      []fyne.CanvasObject
	copyButton *headerDialogButton
	actions    map[string]headerDetailButton
	shownTexts []string

	// textScale is what the sizes are for, and scaled sets them anew.
	textScale float32
	scaled    []func(s float32)

	restore      fyne.Focusable
	removeEscape func()
}

type headerDetailButton struct {
	button *headerDialogButton
	object fyne.CanvasObject
	action headerDetailAction
}

type headerDetailCell struct {
	label *themedText
	value fyne.CanvasObject
}

// showStatus opens the dialog of the node's connection.
func (h *windowHeader) showStatus(restore fyne.Focusable) {
	if h.window == nil {
		return
	}
	h.tooltips.Hide(h.statusArea)
	h.showDetails(headerStatusTitle, false, h.statusDetails, restore)
}

// statusDetails is nodeDetails with what the user can do about the connection.
func (h *windowHeader) statusDetails(state windowHeaderState) headerDetailsView {
	view := nodeDetails(state)
	if state.disconnect && h.actions.Disconnect != nil {
		view.actions = []headerDetailAction{{
			text: headerDisconnect, tone: widgets.WindowColorBad, closes: true, run: h.actions.Disconnect,
		}}
	}

	return view
}

// showProxy opens the dialog of the MQTT proxy.
func (h *windowHeader) showProxy(restore fyne.Focusable) {
	if h.state.cloud == "" {
		return
	}
	h.tooltips.Hide(h.cloudArea)
	h.showDetails(mqttProxyTitle, true, mqttProxyDetails, restore)
}

func (h *windowHeader) showDetails(
	title string,
	cloud bool,
	view func(windowHeaderState) headerDetailsView,
	restore fyne.Focusable,
) {
	if h.window == nil || h.details != nil {
		return
	}
	d := &headerDetails{
		header: h, view: view, cloud: cloud, restore: restore,
		transport: h.state.transportName, target: h.state.target, nodeID: h.state.nodeID,
		icon:      &canvas.Image{FillMode: canvas.ImageFillContain},
		cells:     map[string]headerDetailCell{},
		actions:   map[string]headerDetailButton{},
		textScale: h.scale(),
	}
	rows := &headerDetailLayout{}
	d.onScale(func(s float32) {
		d.icon.SetMinSize(fyne.NewSquareSize(headerIconSize * s))
		rows.scale = s
	})
	d.rows = container.New(rows)
	textColor := recoloredTheme{theme.ColorNameForeground: widgets.WindowColorText}
	// Gives the labels of the values the header's text color.
	d.scroll = container.NewVScroll(container.NewThemeOverride(d.rows, textColor))

	heading := newThemedText(title, widgets.WindowColorText)
	heading.Style.Bold = true
	heading.SizeOffset = 3
	cross := newHeaderDialogButton("", theme.CancelIcon(), d.close, d.close)
	cross.Importance = widget.LowImportance
	// padded keeps the given inner paddings around an object, as a theme changes
	// them.
	padded := func(object fyne.CanvasObject, top, bottom float32) *fyne.Container {
		box := container.NewStack(object)
		d.onScale(func(float32) {
			inset := theme.InnerPadding()
			box.Layout = layout.NewCustomPaddedLayout(top*inset, bottom*inset, inset, inset)
		})

		return box
	}
	d.onScale(func(float32) {
		heading.Refresh()
		cross.Refresh()
	})
	line := func() fyne.CanvasObject {
		return container.NewThemeOverride(
			padded(widget.NewSeparator(), 1, 1),
			recoloredTheme{theme.ColorNameSeparator: widgets.WindowColorDivider},
		)
	}
	space := canvas.NewRectangle(color.Transparent)
	d.onScale(func(s float32) { space.SetMinSize(fyne.NewSize(headerDetailsIconGap*s, 0)) })
	top := container.NewVBox(
		// The heading lines up with the text of the labels below.
		container.NewBorder(nil, nil,
			padded(container.NewHBox(container.NewCenter(d.icon), space, heading), 0, 0),
			container.NewThemeOverride(cross, textColor),
		),
		line(),
	)

	d.copyButton = newHeaderDialogButton(headerDetailsCopy, nil, func() {
		fyne.CurrentApp().Clipboard().SetContent(d.text())
	}, d.close)
	closeButton := newHeaderDialogButton(headerDetailsClose, nil, d.close, d.close)
	d.fixed = []fyne.CanvasObject{
		layout.NewSpacer(),
		d.dialogButton(d.copyButton, headerDetailsButtonWidth, widgets.WindowColorText),
		d.dialogButton(closeButton, headerDetailsButtonWidth, widgets.WindowColorAccent),
	}
	d.buttons = container.NewWithoutLayout(d.fixed...)
	d.onScale(func(s float32) {
		d.buttons.Layout = layout.NewCustomPaddedHBoxLayout(headerDetailsButtonGap * s)
	})
	bottom := container.NewVBox(line(), padded(d.buttons, 0, 0))

	content := container.NewStack(container.NewBorder(top, bottom, nil, nil, d.scroll))
	d.onScale(func(s float32) {
		padding := headerDetailsPadding * s
		content.Layout = layout.NewCustomPaddedLayout(padding, padding, padding, padding)
	})
	d.content = content
	d.popup = widget.NewModalPopUp(d.content, h.window.Canvas())
	h.details = d
	d.apply(d.view(h.state))
	d.popup.Show()
	d.resize()
	d.overlay = h.window.Canvas().Overlays().Top()
	d.removeEscape = addOverviewEscape(h.window.Canvas(), d.overlay, d.close)
}

// onScale sets sizes which depend on the text size, now and after it changes.
func (d *headerDetails) onScale(set func(s float32)) {
	d.scaled = append(d.scaled, set)
	set(d.textScale)
}

// rescale applies another text size to the open dialog.
func (d *headerDetails) rescale(s float32) {
	d.textScale = s
	for _, set := range d.scaled {
		set(s)
	}
	d.content.Refresh()
	d.resize()
}

// dialogButton dresses a button of the dialog's bottom row.
func (d *headerDetails) dialogButton(
	button *headerDialogButton,
	width float32,
	text fyne.ThemeColorName,
) fyne.CanvasObject {
	least := canvas.NewRectangle(color.Transparent)
	d.onScale(func(s float32) {
		least.SetMinSize(fyne.NewSize(width*s, 0))
		button.Refresh()
	})

	return container.NewThemeOverride(container.NewStack(least, button), recoloredTheme{
		theme.ColorNameButton:     widgets.ChatColorDialogButton,
		theme.ColorNameForeground: text,
	})
}

// applyActions shows the buttons of the actions which the view has.
func (d *headerDetails) applyActions(actions []headerDetailAction) {
	texts := make([]string, len(actions))
	for i, action := range actions {
		texts[i] = action.text
		button, ok := d.actions[action.text]
		if !ok {
			text := action.text
			button.button = newHeaderDialogButton(text, nil, func() { d.press(text) }, d.close)
			button.object = d.dialogButton(button.button, headerDetailsActionWidth, action.tone)
		}
		button.action = action
		d.actions[action.text] = button
	}
	if slices.Equal(texts, d.shownTexts) {
		return
	}
	canvas := d.header.window.Canvas()
	// The focus must not stay on a button which is gone.
	lost := slices.ContainsFunc(d.shownTexts, func(text string) bool {
		return !slices.Contains(texts, text) && canvas.Focused() == fyne.Focusable(d.actions[text].button)
	})
	d.shownTexts = texts
	objects := make([]fyne.CanvasObject, 0, len(texts)+len(d.fixed))
	for _, text := range texts {
		objects = append(objects, d.actions[text].object)
	}
	objects = append(objects, d.fixed...)
	d.buttons.Objects = objects
	d.buttons.Refresh()
	if lost {
		canvas.Focus(d.copyButton)
	}
}

// press runs the action of a button, unless its dialog is closed already.
func (d *headerDetails) press(text string) {
	if d.header.details != d {
		return
	}
	action := d.actions[text].action
	if action.closes {
		d.close()
	}
	action.run()
}

// updateDetails shows the new state in the open dialog, or closes a dialog which
// is about a connection that is gone.
func (h *windowHeader) updateDetails() {
	d := h.details
	if d == nil {
		return
	}
	state := h.state
	otherNode := d.nodeID != "" && state.nodeID != "" && state.nodeID != d.nodeID
	if state.transportName != d.transport || state.target != d.target || otherNode || (d.cloud && state.cloud == "") {
		d.close()

		return
	}
	if state.nodeID != "" {
		d.nodeID = state.nodeID
	}
	d.apply(d.view(state))
	if s := h.scale(); s != d.textScale {
		d.rescale(s)
	}
}

// apply shows a view. The widgets of the rows are kept, so that the focus and
// the scroll position stay.
func (d *headerDetails) apply(view headerDetailsView) {
	variant := theme.VariantLight
	if widgets.IsDarkTheme(d.header.Theme()) {
		variant = theme.VariantDark
	}
	var icon fyne.Resource
	if view.icon != "" {
		icon = resources.UIIconResource(view.icon, variant)
	}
	if d.icon.Resource != icon {
		d.icon.Resource = icon
		d.icon.Refresh()
	}

	sameRows := slices.EqualFunc(d.shown, view.rows, func(a, b headerDetailRow) bool { return a.label == b.label })
	d.shown = view.rows
	d.applyActions(view.actions)
	objects := make([]fyne.CanvasObject, 0, 2*len(view.rows))
	for _, row := range view.rows {
		cell, ok := d.cells[row.label]
		if !ok {
			cell.label = newThemedText(row.label, widgets.WindowColorMuted)
			if row.tone == "" {
				value := widget.NewLabel("")
				value.Wrapping = fyne.TextWrapWord
				cell.value = value
			} else {
				cell.value = newThemedText("", row.tone)
			}
			d.cells[row.label] = cell
		}
		switch value := cell.value.(type) {
		case *widget.Label:
			if value.Text != row.value {
				value.SetText(row.value)
			}
		case *themedText:
			value.SetColorName(row.tone)
			value.SetText(row.value)
		}
		objects = append(objects, cell.label, cell.value)
	}
	if !sameRows {
		d.rows.Objects = objects
	}
	d.rows.Refresh()
	// This also gives new labels the color of the others.
	d.scroll.Refresh()
	// Other rows, or a longer value, need another height.
	if d.popup.Visible() && d.rows.MinSize().Height != d.height {
		d.resize()
	}
}

// resize makes the dialog as high as its rows, within the window.
func (d *headerDetails) resize() {
	s := d.header.scale()
	offset := d.scroll.Offset
	area := d.header.window.Canvas().Size().SubtractWidthHeight(2*headerDetailsMargin, 2*headerDetailsMargin)
	width := min(headerDetailsWidth*s, area.Width)
	// The wrapped values know their height only once they have their width.
	d.popup.Resize(fyne.NewSize(width, area.Height))
	d.rows.Refresh()
	chrome := d.content.MinSize().Height - d.scroll.MinSize().Height
	d.height = d.rows.MinSize().Height
	d.popup.Resize(fyne.NewSize(width, min(chrome+d.height, area.Height)))
	d.scroll.ScrollToOffset(offset)
}

// text is what is shown, one row per line.
func (d *headerDetails) text() string {
	lines := make([]string, len(d.shown))
	for i, row := range d.shown {
		lines[i] = row.label + ": " + row.value
	}

	return strings.Join(lines, "\n")
}

func (d *headerDetails) close() {
	h := d.header
	if h.details != d {
		return
	}
	h.details = nil
	overlays := h.window.Canvas().Overlays()
	// Removing an overlay drops those above it, such as a prompt which came up
	// meanwhile, so they are put back.
	var above []fyne.CanvasObject
	list := overlays.List()
	if i := slices.Index(list, d.overlay); i >= 0 {
		above = slices.Clone(list[i+1:])
	}
	// A canvas forgets the focus of an overlay which is taken away.
	var focused fyne.Focusable
	if len(above) > 0 {
		focused = h.window.Canvas().Focused()
		h.window.Canvas().Unfocus()
	}
	d.popup.Hide()
	for _, overlay := range above {
		overlays.Add(overlay)
	}
	if focused != nil {
		h.window.Canvas().Focus(focused)
	}
	d.removeEscape()
	if len(above) == 0 {
		h.restoreFocus(d.restore)
	}
}

// headerDetailLayout places pairs of a label and a value in two columns.
type headerDetailLayout struct{ scale float32 }

func (l *headerDetailLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	height := headerDetailsRowGap * l.scale
	for i := 0; i+1 < len(objects); i += 2 {
		height += l.rowHeight(objects[i+1])
	}

	return fyne.NewSize(headerDetailsLabel*l.scale, height)
}

// rowHeight leaves out the padding of a label, which would keep rows too far
// apart.
func (l *headerDetailLayout) rowHeight(value fyne.CanvasObject) float32 {
	height := value.MinSize().Height
	if _, ok := value.(*widget.Label); ok {
		height -= 2 * theme.InnerPadding()
	}

	return height + headerDetailsRowGap*l.scale
}

func (l *headerDetailLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	column := min(headerDetailsLabel*l.scale, size.Width*0.4)
	y := headerDetailsRowGap * l.scale
	for i := 0; i+1 < len(objects); i += 2 {
		label, value := objects[i], objects[i+1]
		label.Move(fyne.NewPos(theme.InnerPadding(), y))
		label.Resize(fyne.NewSize(column-theme.InnerPadding(), label.MinSize().Height))
		var inset float32
		if _, ok := value.(*widget.Label); ok {
			inset = theme.InnerPadding()
		}
		width := size.Width - column + inset
		value.Move(fyne.NewPos(column-inset, y-inset))
		// Twice: the first gives a wrapped text its width, and with it its height.
		value.Resize(fyne.NewSize(width, value.MinSize().Height))
		value.Resize(fyne.NewSize(width, value.MinSize().Height))
		y += l.rowHeight(value)
	}
}

// recoloredTheme is the app's theme with some colors taken by others, for a part
// of a dialog.
type recoloredTheme map[fyne.ThemeColorName]fyne.ThemeColorName

func (t recoloredTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	th := fyne.CurrentApp().Settings().Theme()
	if to, ok := t[name]; ok {
		return nodeThemeColor(th, to)
	}

	return th.Color(name, variant)
}

func (recoloredTheme) Font(style fyne.TextStyle) fyne.Resource {
	return fyne.CurrentApp().Settings().Theme().Font(style)
}

func (recoloredTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return fyne.CurrentApp().Settings().Theme().Icon(name)
}

func (recoloredTheme) Size(name fyne.ThemeSizeName) float32 {
	return fyne.CurrentApp().Settings().Theme().Size(name)
}
