package ui

import (
	"slices"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/resources"
)

const (
	overviewUnavailableText = "Node information is unavailable."
	overviewNoLocalIDText   = "The local node ID isn't known yet."
	overviewSparseText      = "No telemetry or position received."
)

// overviewCardWidgets is a built card, kept while its shape holds.
type overviewCardWidgets struct {
	shape   string
	object  fyne.CanvasObject
	updates []func(overviewData)
	// control and second are the card's focusable controls, if it has them.
	control, second fyne.Focusable
}

// overviewBody collects the parts of a body and how to fill in their values.
type overviewBody struct {
	view    *nodeOverview
	updates []func(overviewData)
	cards   map[string]overviewCardWidgets
	// control and second are set by the card being built.
	control, second fyne.Focusable
}

func (b *overviewBody) onUpdate(update func(overviewData)) { b.updates = append(b.updates, update) }

// keep returns the card built before if it has the same shape, else a new one.
// The shape covers everything but the values and the layout mode.
func (b *overviewBody) keep(name, shape string, build func() fyne.CanvasObject) fyne.CanvasObject {
	if b.view.narrow {
		shape += " narrow"
	}
	card, ok := b.view.cards[name]
	if ok && card.shape == shape {
		b.updates = append(b.updates, card.updates...)
	} else {
		start := len(b.updates)
		b.control, b.second = nil, nil
		card = overviewCardWidgets{shape: shape, object: build()}
		card.updates, card.control, card.second = slices.Clone(b.updates[start:]), b.control, b.second
	}
	b.cards[name] = card

	return card.object
}

func overviewLabels(fields []overviewField) string {
	var b strings.Builder
	for _, field := range fields {
		b.WriteString("|" + field.Label)
	}

	return b.String()
}

// buildBody makes the widgets for the shape of data, keeping the cards which
// don't change. New ones are empty until the returned updates run.
func (o *nodeOverview) buildBody(data overviewData) ([]fyne.CanvasObject, []func(overviewData)) {
	b := &overviewBody{view: o, cards: map[string]overviewCardWidgets{}}
	if !data.present {
		o.cards = b.cards
		text := overviewUnavailableText
		if data.id == "" {
			text = overviewNoLocalIDText
		}

		return []fyne.CanvasObject{overviewNote(text)}, nil
	}

	objects := []fyne.CanvasObject{
		b.keep("summary", overviewLabels(data.summary.Fields), func() fyne.CanvasObject { return b.summaryCard(data) }),
		b.keep("device", "", b.deviceCard),
	}
	var pair []fyne.CanvasObject
	both := len(data.power.fields) > 0 && len(data.radio.fields) > 0
	for _, group := range []struct {
		name string
		of   func(overviewData) overviewCardData
	}{
		{"power", func(d overviewData) overviewCardData { return d.power }},
		{"radio", func(d overviewData) overviewCardData { return d.radio }},
	} {
		card := group.of(data)
		if len(card.fields) == 0 {
			continue
		}
		shape := overviewLabels(card.fields)
		switch {
		case !both:
			// Alone, a group has the width for its values side by side.
			objects = append(objects, b.keep(group.name, "alone"+shape, func() fyne.CanvasObject {
				return b.columnsCard(card, group.of, []float32{1, 1}, o.spacing.valueSize)
			}))
		default:
			object := b.keep(group.name, "both"+shape, func() fyne.CanvasObject { return b.listCard(card, group.of) })
			if o.narrow {
				objects = append(objects, object)
			} else {
				pair = append(pair, object)
			}
		}
	}
	if len(pair) > 0 {
		objects = append(objects, newOverviewColumns(o.spacing.gap, 0, overviewEvenWeights(2), pair...))
	}
	if len(data.position.fields) > 0 {
		objects = append(objects, b.keep("position", overviewLabels(data.position.fields),
			func() fyne.CanvasObject { return b.positionCard(data) }))
	}
	if len(data.environment.fields) > 0 {
		columns := 2
		if o.narrow {
			columns = 1
		}
		objects = append(objects, b.keep("environment", overviewLabels(data.environment.fields), func() fyne.CanvasObject {
			return b.pairsCard(data.environment,
				func(d overviewData) overviewCardData { return d.environment }, columns)
		}))
	}
	if len(data.airQuality.fields) > 0 {
		objects = append(objects, b.keep("air quality", "", func() fyne.CanvasObject {
			return b.listCard(data.airQuality, func(d overviewData) overviewCardData { return d.airQuality })
		}))
	}
	if data.sparse() {
		// 20 below the card above, more than the cards are apart.
		objects = append(objects, container.New(
			layout.NewCustomPaddedLayout(20-o.spacing.gap, 0, 0, 0), overviewNote(overviewSparseText)))
	}
	o.cards = b.cards

	return objects, b.updates
}

func overviewNote(text string) fyne.CanvasObject {
	icon := widget.NewIcon(theme.NewColoredResource(theme.InfoIcon(), theme.ColorNamePlaceHolder))

	return container.NewHBox(icon, newThemedText(text, nodeColorMuted))
}

func (b *overviewBody) card(content fyne.CanvasObject) fyne.CanvasObject {
	return newNodeCard(content, b.view.spacing.cardX, b.view.spacing.cardY)
}

func overviewFieldLabel(text string) *themedText {
	label := newThemedText(text, nodeColorMuted)
	label.SizeOffset = -1
	label.Truncate = true

	return label
}

// overviewReading shows a measurement, with an icon for a battery level. Its
// color is one of the node views', which Fyne's widgets don't know.
type overviewReading struct {
	text   *themedText
	icon   *nodeBattery
	object fyne.CanvasObject
}

const overviewReadingGap = 6

func newOverviewReading(field overviewField, size float32, bold bool) *overviewReading {
	r := &overviewReading{text: newThemedText("", theme.ColorNameForeground)}
	r.text.SizeOffset = size
	r.text.Style.Bold = bold
	r.text.Truncate = true
	r.object = r.text
	if field.Battery.Kind != nodePowerUnknown || field.Label == "Battery" {
		r.icon = newNodeBattery(nodePowerView{})
		r.object = container.New(overviewIconLayout{}, r.icon, r.text)
	}

	return r
}

func (r *overviewReading) set(field overviewField) {
	color := field.Color
	if color == "" {
		color = theme.ColorNameForeground
	}
	if r.icon != nil {
		setObjectShown(r.icon, field.Battery.Kind == nodePowerPercent)
		r.icon.setPower(field.Battery)
	}
	r.text.SetColorName(color)
	r.text.SetText(field.Value)
}

// width is what shows the whole value.
func (r *overviewReading) width() float32 {
	look := r.text.look()
	// One unit more, so that rounding doesn't cut a text that fits.
	width := fyne.MeasureText(r.text.Text, look.textSize, r.text.Style).Width + 1
	if r.icon != nil && r.icon.Visible() {
		width += r.icon.MinSize().Width + overviewReadingGap
	}

	return width
}

func (b *overviewBody) summaryCard(data overviewData) fyne.CanvasObject {
	const inset = 16
	columns := len(data.summary.Fields)
	if b.view.narrow {
		columns = 2
	}
	cells := make([]fyne.CanvasObject, 0, len(data.summary.Fields))
	for i, field := range data.summary.Fields {
		value := newOverviewReading(field, b.view.spacing.valueSize, true)
		b.onUpdate(func(d overviewData) { value.set(d.summary.Fields[i]) })
		cell := container.New(layout.NewCustomPaddedLayout(0, 0, inset, inset),
			container.New(layout.NewCustomPaddedVBoxLayout(4), overviewFieldLabel(field.Label), value.object))
		if i%columns == 0 {
			cells = append(cells, cell)
		} else {
			cells = append(cells, container.NewBorder(nil, nil, newOverviewLine(), nil, cell))
		}
	}

	return newNodeCard(
		newOverviewColumns(0, b.view.spacing.gap, overviewEvenWeights(columns), cells...),
		0, b.view.spacing.cardY+2,
	)
}

func overviewCardTitle(glyph resources.Glyph, title string, trailing ...fyne.CanvasObject) fyne.CanvasObject {
	text := newThemedText(title, theme.ColorNameForeground)
	text.SizeOffset = 1
	text.Style.Bold = true
	row := []fyne.CanvasObject{newNodeGlyphIcon(glyph, theme.ColorNamePrimary), text, layout.NewSpacer()}

	return container.New(layout.NewCustomPaddedHBoxLayout(8), append(row, trailing...)...)
}

func (b *overviewBody) titledCard(title fyne.CanvasObject, content fyne.CanvasObject) fyne.CanvasObject {
	return b.card(newOverviewStack(10, title, content))
}

// listCard has a line for each field, with its value at the right.
func (b *overviewBody) listCard(card overviewCardData, of func(overviewData) overviewCardData) fyne.CanvasObject {
	return b.pairsCard(card, of, 1)
}

func (b *overviewBody) pairsCard(
	card overviewCardData,
	of func(overviewData) overviewCardData,
	columns int,
) fyne.CanvasObject {
	rows := make([]fyne.CanvasObject, 0, len(card.fields))
	for i, field := range card.fields {
		value := newOverviewReading(field, 0, false)
		b.onUpdate(func(d overviewData) { value.set(of(d).fields[i]) })
		label := newThemedText(field.Label, nodeColorMuted)
		label.Truncate = true
		rows = append(rows, container.New(overviewPairLayout{value: value}, label, value.object))
	}

	return b.titledCard(
		overviewCardTitle(card.glyph, card.title),
		newOverviewColumns(30, 8, overviewEvenWeights(columns), rows...),
	)
}

// columnsCard has each value under its label.
func (b *overviewBody) columnsCard(
	card overviewCardData,
	of func(overviewData) overviewCardData,
	weights []float32,
	valueSize float32,
	trailing ...fyne.CanvasObject,
) fyne.CanvasObject {
	cells := make([]fyne.CanvasObject, 0, len(card.fields))
	for i, field := range card.fields {
		value := newOverviewReading(field, valueSize, valueSize > 0)
		b.onUpdate(func(d overviewData) { value.set(of(d).fields[i]) })
		cells = append(cells, container.New(
			layout.NewCustomPaddedVBoxLayout(4), overviewFieldLabel(field.Label), value.object))
	}

	return b.titledCard(
		overviewCardTitle(card.glyph, card.title, trailing...),
		newOverviewColumns(12, b.view.spacing.gap, weights, cells...),
	)
}

func (b *overviewBody) positionCard(data overviewData) fyne.CanvasObject {
	link := newOverviewLink("Open map", b.view.escape())
	b.control = link
	open := container.NewHBox(newNodeGlyphIcon(resources.GlyphExternalLink, theme.ColorNamePrimary), newOverviewTight(link))
	onMap := newOverviewLink("Show on map", b.view.escape())
	onMap.OnTapped = func() { b.view.dispatch(NodeActionShowOnMap) }
	b.second = onMap
	show := container.NewHBox(newNodeGlyphIcon(resources.GlyphPin, theme.ColorNamePrimary), newOverviewTight(onMap))
	b.onUpdate(func(d overviewData) {
		setObjectShown(open, d.mapURL != nil)
		link.SetURL(d.mapURL)
		setObjectShown(show, d.showOnMap)
	})
	// As many in a row as fit, the same way for every node.
	columns := len(data.position.fields)
	if b.view.narrow {
		columns = 2
	}

	return b.columnsCard(data.position,
		func(d overviewData) overviewCardData { return d.position },
		overviewEvenWeights(columns), 0, show, open)
}

func (b *overviewBody) deviceCard() fyne.CanvasObject {
	o := b.view
	board, role := newOverviewEnum(o.tooltipManager), newOverviewEnum(o.tooltipManager)
	firmware := newOverviewLabel(fyne.TextStyle{}, fyne.TextWrapWord)
	cell := func(label string, value fyne.CanvasObject) fyne.CanvasObject {
		return newOverviewStack(4, overviewFieldLabel(label), value)
	}
	weights := []float32{1.3, 1, 1}
	if o.narrow {
		weights = []float32{1, 1}
	}
	facts := newOverviewColumns(12, o.spacing.gap, weights,
		cell("Board", board), cell("Role", role), cell("Firmware", newOverviewTight(firmware)))

	key := newOverviewLabel(fyne.TextStyle{Monospace: true}, fyne.TextWrapBreak)
	// 13, between the theme's text and caption sizes.
	keyText := container.NewThemeOverride(newOverviewTight(key), overviewSmallerText{})
	copyKey := newOverviewButton("Copy", theme.ContentCopyIcon(), o.escape(), func() {
		o.copy("public key", o.data.key)
	})
	b.control = copyKey
	keyLabel := overviewFieldLabel("Public key")
	// It takes its own width beside the key.
	keyLabel.Truncate = false
	var keyRow fyne.CanvasObject
	if o.narrow {
		keyRow = newOverviewStack(6,
			container.NewBorder(nil, nil, keyLabel, copyKey),
			keyText,
		)
	} else {
		keyRow = container.New(overviewKeyLayout{gap: 16}, keyLabel, keyText, copyKey)
	}
	signing := newOverviewLabel(fyne.TextStyle{}, fyne.TextWrapWord)
	signingRow := cell("Signing", newOverviewTight(signing))
	b.onUpdate(func(d overviewData) {
		board.set(d.node.BoardModel)
		role.set(d.node.Role)
		version := d.node.FirmwareVersion
		if version == "" {
			version = nodeMissingText
		}
		firmware.SetText(version)
		signed := d.node.HasXeddsaSigned != nil && *d.node.HasXeddsaSigned
		// The local node usually has no verdict about itself.
		setObjectShown(signingRow, signed || d.locality != nodeLocal)
		// Unknown is not the same as never: older firmware can't tell.
		if signed {
			signing.SetText("Signed packets seen")
		} else {
			signing.SetText("Not seen")
		}
		if d.key == "" {
			key.SetText(nodeMissingText)
			copyKey.Hide()
		} else {
			key.SetText(d.key)
			copyKey.Show()
		}
	})

	return b.titledCard(
		overviewCardTitle(resources.GlyphBoard, "Device"),
		newOverviewStack(10, facts, newOverviewLine(), keyRow, signingRow),
	)
}
