package ui

import (
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	uiwidgets "github.com/skobkin/meshgo/internal/ui/widgets"
)

type nodeOverviewHost int

const (
	overviewHostDialog nodeOverviewHost = iota
	// overviewHostEmbedded is the Node settings page: no footer and no close
	// button, and Logs in the header.
	overviewHostEmbedded
)

// nodeOverviewOptions separates where the overview is shown from whom it shows.
type nodeOverviewOptions struct {
	Host      nodeOverviewHost
	NodeStore *domain.NodeStore
	Bus       bus.MessageBus
	// NodeID, LocalNodeID and Allowed are asked on every render.
	NodeID      func() string
	LocalNodeID func() string
	// Allowed reports whether a node's action is available; nil allows all.
	Allowed func(nodeID string, action NodeAction) bool
	// Dispatch runs an action; nil leaves the controls disabled.
	Dispatch       func(nodeID string, action NodeAction)
	PositionMapURL func(domain.Node) *url.URL
	// OnClose closes the dialog.
	OnClose func()
}

// Measurements in units at the default text size.
const (
	overviewEmbeddedMaxWidth = 1080
	overviewHeaderHeight     = 72
	overviewFooterHeight     = 60
)

// Below this width, times the text scale, the cards stack. It must hold all
// columns of the wide layout with long values.
var overviewNarrowWidths = map[nodeOverviewHost]float32{
	overviewHostDialog:   660,
	overviewHostEmbedded: 760,
}

type nodeOverviewSpacing struct {
	inset, gap, cardX, cardY float32
	valueSize                float32
}

var overviewSpacings = map[nodeOverviewHost]nodeOverviewSpacing{
	overviewHostDialog:   {inset: 16, gap: 12, cardX: 16, cardY: 12, valueSize: 3},
	overviewHostEmbedded: {inset: 24, gap: 16, cardX: 18, cardY: 16, valueSize: 6},
}

// overviewCardData is one group of measurements.
type overviewCardData struct {
	title  string
	glyph  resources.Glyph
	fields []overviewField
}

// overviewData is all that one render shows.
type overviewData struct {
	present bool
	// id is the target; empty while the embedded page doesn't know our ID.
	id       string
	node     domain.Node
	identity nodeIdentityView
	locality nodeLocality
	summary  overviewSummary
	// Power and radio share a row. The other groups follow in order.
	power, radio, position, environment, airQuality overviewCardData
	mapURL                                          *url.URL
	showOnMap                                       bool
	key                                             string
}

func (d overviewData) sparse() bool {
	return !d.summary.Promoted && len(d.power.fields)+len(d.radio.fields)+len(d.position.fields)+
		len(d.environment.fields)+len(d.airQuality.fields) == 0
}

// shape is what the body is built for. Values change in place while it holds.
func (d overviewData) shape(narrow bool) string {
	if !d.present {
		return "missing " + d.id
	}
	var b strings.Builder
	if narrow {
		b.WriteString("narrow")
	}
	for _, field := range d.summary.Fields {
		b.WriteString("|" + field.Label)
	}
	for _, card := range []overviewCardData{d.power, d.radio, d.position, d.environment, d.airQuality} {
		b.WriteString("#")
		for _, field := range card.fields {
			b.WriteString("|" + field.Label)
		}
	}
	if d.sparse() {
		b.WriteString("#sparse")
	}

	return b.String()
}

// nodeOverview is the content of both hosts.
type nodeOverview struct {
	widget.BaseWidget

	opts    nodeOverviewOptions
	spacing nodeOverviewSpacing
	narrow  bool
	data    overviewData

	badge               *nodeShortBadge
	title               *widget.Label
	localTag, infraTag  *nodeTag
	star                *nodeGlyphIcon
	subtitle            *themedText
	copyID, closeButton *overviewButton
	idRow, titleRow     *fyne.Container
	header, trailing    *fyne.Container
	headerLine          *overviewLine
	footer              *fyne.Container
	footerLine          *overviewLine
	footerShape         string
	logsButton          *overviewButton
	logsMenu            *fyne.Container
	requestButton       *overviewButton
	traceButton         *overviewButton
	chatButton          *overviewButton
	settingsButton      *overviewButton
	body                *fyne.Container
	bodyShape           string
	bodyUpdates         []func(overviewData)
	cards               map[string]overviewCardWidgets
	footerControls      map[string]fyne.Focusable
	scroll              *container.Scroll
	tooltips            *fyne.Container
	tooltipManager      *uiwidgets.HoverTooltipManager
	clickGuard          *overviewClickGuard
}

func newNodeOverviewContent(opts nodeOverviewOptions) (fyne.CanvasObject, func()) {
	o := newNodeOverview(opts)
	stop := listenNodeStoreChanges(opts.Bus, o.render)
	o.render()

	return o, stop
}

func newNodeOverview(opts nodeOverviewOptions) *nodeOverview {
	o := &nodeOverview{opts: opts, spacing: overviewSpacings[opts.Host]}
	o.ExtendBaseWidget(o)

	o.badge = newNodeShortBadge(true)
	o.title = newOverviewLabel(fyne.TextStyle{Bold: true}, fyne.TextWrapWord)
	o.title.SizeName = theme.SizeNameSubHeadingText
	o.localTag = newNodeTag(nodeTagLocal)
	o.infraTag = newNodeTag(nodeTagInfra)
	o.star = newNodeGlyphIcon(resources.GlyphStar, nodeColorFair)
	o.subtitle = newThemedText("", nodeColorMuted)
	o.subtitle.Style.Monospace = true
	o.subtitle.SizeOffset = -1
	o.copyID = newOverviewButton("", theme.ContentCopyIcon(), o.escape(), func() {
		o.copy("node ID", o.data.id)
	})
	o.copyID.Importance = widget.LowImportance
	o.closeButton = newOverviewButton("", theme.CancelIcon(), o.escape(), opts.OnClose)
	o.closeButton.Importance = widget.LowImportance

	o.titleRow = container.New(overviewTitleLayout{gap: 8}, newOverviewTight(o.title), o.localTag, o.infraTag, o.star)
	o.idRow = container.New(overviewIDLayout{gap: 2}, o.subtitle)
	o.logsButton = newOverviewButton("Logs", newNodeGlyph(resources.GlyphLogs, theme.ColorNameForeground), o.escape(), nil)
	o.logsButton.OnTapped = func() {
		o.openMenu(overviewLogEntries, o.logsButton, opts.Host == overviewHostDialog)
	}
	o.logsMenu = newOverviewMenuButton(o.logsButton)
	if opts.Host == overviewHostEmbedded {
		o.trailing = container.NewCenter(o.logsMenu)
	} else {
		o.trailing = container.NewCenter(o.closeButton)
	}
	o.header = container.New(&overviewHeaderLayout{gap: 12},
		o.badge, newOverviewStack(2, o.titleRow, o.idRow), o.trailing)
	o.headerLine = newOverviewLine()
	o.footer = container.NewStack()
	o.footerLine = newOverviewLine()

	o.tooltips = container.NewWithoutLayout()
	o.tooltipManager = uiwidgets.NewHoverTooltipManager(o.tooltips)
	o.clickGuard = newOverviewClickGuard()
	o.body = newOverviewStack(o.spacing.gap)
	page := overviewInsetLayout{side: o.spacing.inset, top: o.spacing.inset, bottom: o.spacing.inset}
	if opts.Host == overviewHostEmbedded {
		page.top, page.maxWidth = 8, overviewEmbeddedMaxWidth
	}
	o.scroll = container.NewVScroll(container.New(page, o.body))
	o.scroll.OnScrolled = func(fyne.Position) { o.tooltipManager.Hide(nil) }

	return o
}

// escape is what Escape does on a focused control: nothing for the page.
func (o *nodeOverview) escape() func() {
	if o.opts.Host != overviewHostDialog {
		return nil
	}

	return o.opts.OnClose
}

func (o *nodeOverview) copy(what, value string) {
	if value == "" {
		return
	}
	if err := copyTextToClipboard(value); err != nil {
		nodeSettingsTabLogger.Debug("copy from node overview failed", "what", what, "error", err)
	}
}

func (o *nodeOverview) allowed(action NodeAction) bool {
	return o.opts.Dispatch != nil && o.data.present &&
		(o.opts.Allowed == nil || o.opts.Allowed(o.data.id, action))
}

func (o *nodeOverview) dispatch(action NodeAction) {
	if o.opts.Dispatch != nil {
		o.opts.Dispatch(o.data.id, action)
	}
}

func (o *nodeOverview) openMenu(entries []overviewMenuEntry, button fyne.CanvasObject, above bool) {
	id := o.data.id
	menu := overviewMenu(entries,
		func(action NodeAction) bool {
			return o.opts.Dispatch != nil && (o.opts.Allowed == nil || o.opts.Allowed(id, action))
		},
		func(action NodeAction) { o.opts.Dispatch(id, action) },
	)
	showOverviewMenu(menu, button, above)
}

func (o *nodeOverview) read() overviewData {
	var data overviewData
	if o.opts.NodeID != nil {
		data.id = strings.TrimSpace(o.opts.NodeID())
	}
	if data.id == "" || o.opts.NodeStore == nil {
		return data
	}
	data.node, data.present = o.opts.NodeStore.Get(data.id)
	if !data.present {
		return data
	}
	var localID string
	if o.opts.LocalNodeID != nil {
		localID = strings.TrimSpace(o.opts.LocalNodeID())
	}
	node, now := data.node, time.Now()
	data.identity = nodeIdentity(node, localID)
	data.locality = nodeLocalityOf(node.NodeID, localID)
	data.summary = overviewSummaryOf(node, data.locality == nodeLocal, now)
	data.power = overviewCardData{"Power", resources.GlyphPower, overviewPowerFields(node, data.summary.Promoted)}
	data.radio = overviewCardData{"Radio usage", resources.GlyphAir, overviewRadioFields(node)}
	data.position = overviewCardData{"Position", resources.GlyphPin, overviewPositionFields(node, now)}
	data.environment = overviewCardData{"Environment", resources.GlyphThermometer, overviewEnvironmentFields(node)}
	data.airQuality = overviewCardData{"Air quality", resources.GlyphWind, overviewAirQualityFields(node)}
	if o.opts.PositionMapURL != nil && len(data.position.fields) > 0 {
		data.mapURL = o.opts.PositionMapURL(node)
	}
	data.showOnMap = o.opts.Dispatch != nil &&
		(o.opts.Allowed == nil || o.opts.Allowed(data.id, NodeActionShowOnMap))
	data.key = encodeNodeSettingsKeyBase64(node.PublicKey)

	return data
}

// render reads everything again and shows it, keeping what didn't change.
func (o *nodeOverview) render() {
	defer o.keepFocus()()
	o.data = o.read()
	o.renderHeader()
	o.renderFooter()
	if shape := o.data.shape(o.narrow); shape != o.bodyShape {
		o.bodyShape = shape
		o.tooltipManager.Hide(nil)
		o.body.Objects, o.bodyUpdates = o.buildBody(o.data)
	}
	for _, update := range o.bodyUpdates {
		update(o.data)
	}
	o.relayout()
}

// controls are the focusable controls which a render can replace.
func (o *nodeOverview) controls() map[string]fyne.Focusable {
	controls := maps.Clone(o.footerControls)
	if controls == nil {
		controls = map[string]fyne.Focusable{}
	}
	for name, card := range o.cards {
		if card.control != nil {
			controls[name] = card.control
		}
		if card.second != nil {
			controls[name+" second"] = card.second
		}
	}

	return controls
}

// keepFocus notes the focused control. The returned function moves the focus to
// the control's replacement, if it got one.
func (o *nodeOverview) keepFocus() (restore func()) {
	canvas := fyne.CurrentApp().Driver().CanvasForObject(o)
	if canvas == nil || canvas.Focused() == nil {
		return func() {}
	}
	focused := canvas.Focused()
	for name, control := range o.controls() {
		if control != focused {
			continue
		}

		return func() {
			switch next := o.controls()[name]; next {
			case focused:
			case nil:
				canvas.Unfocus()
			default:
				canvas.Focus(next)
			}
		}
	}

	return func() {}
}

// relayout places everything again after texts changed. It must not refresh
// the widget itself: render also runs before a new size is set.
func (o *nodeOverview) relayout() {
	// Neither a card's Refresh nor a resize to the same size lays its content
	// out again, so new texts would keep the old ones' room.
	for _, card := range o.cards {
		if surface, ok := card.object.(*nodeCard); ok {
			surface.content.Refresh()
		}
	}
	o.header.Refresh()
	o.body.Refresh()
	o.place(o.Size())
	o.scroll.Refresh()
}

func (o *nodeOverview) renderHeader() {
	d := o.data
	title, subtitle := d.id, ""
	if d.present {
		title, subtitle = d.identity.title(), d.identity.subtitle()
	}
	if title == "" {
		title = "Unknown node"
	}
	o.title.SetText(title)
	setObjectShown(o.badge, d.present && d.identity.ShortName != "")
	o.badge.set(d.identity.ShortName, d.identity.Local)
	setObjectShown(o.localTag, d.identity.Local)
	setObjectShown(o.infraTag, d.identity.Infra)
	setObjectShown(o.star, d.identity.Favorite)
	o.localTag.sync()
	o.infraTag.sync()
	o.star.sync()
	o.subtitle.SetText(subtitle)
	setObjectShown(o.idRow, subtitle != "")
	// An unnamed node has its ID as the title, so the copy button joins that.
	wantIDRow := []fyne.CanvasObject{o.subtitle}
	wantTitle := []fyne.CanvasObject{o.titleRow.Objects[0], o.localTag, o.infraTag, o.star}
	if subtitle != "" {
		wantIDRow = append(wantIDRow, o.copyID)
	} else if d.present {
		wantTitle = append(wantTitle, o.copyID)
	}
	if !slices.Equal(o.idRow.Objects, wantIDRow) {
		o.idRow.Objects, o.titleRow.Objects = wantIDRow, wantTitle
	} else if !slices.Equal(o.titleRow.Objects, wantTitle) {
		o.titleRow.Objects = wantTitle
	}
	if o.opts.Host == overviewHostEmbedded {
		setObjectShown(o.trailing, d.present)
		o.enable(o.logsButton, resources.GlyphLogs, o.opts.Dispatch != nil)
	}
}

// enable also keeps the glyph in the color of the button's state.
func (o *nodeOverview) enable(button *overviewButton, glyph resources.Glyph, enabled bool) {
	if button.Disabled() == !enabled {
		return
	}
	if enabled {
		button.Enable()
	} else {
		button.Disable()
	}
	setNodeButtonGlyph(&button.Button, glyph)
}

// renderFooter rebuilds the footer only for another set of buttons or layout,
// so that the focus survives updates.
func (o *nodeOverview) renderFooter() {
	d := o.data
	shown := o.opts.Host == overviewHostDialog && d.present
	setObjectShown(o.footer, shown)
	setObjectShown(o.footerLine, shown)
	if !shown {
		o.footerShape, o.footerControls = "", nil

		return
	}
	local := d.locality == nodeLocal
	shape := "remote"
	if local {
		shape = "local"
	}
	if o.narrow {
		shape += " narrow"
	}
	if shape != o.footerShape {
		o.footerShape = shape
		o.footer.Objects = []fyne.CanvasObject{o.buildFooter(local)}
		o.footer.Refresh()
	}
	o.enable(o.logsButton, resources.GlyphLogs, o.opts.Dispatch != nil)
	if local {
		o.enable(o.settingsButton, resources.GlyphNodeSettings, o.allowed(NodeActionSettings))

		return
	}
	o.enable(o.requestButton, resources.GlyphSend, o.opts.Dispatch != nil)
	o.enable(o.traceButton, resources.GlyphTrace, o.allowed(NodeActionTraceroute))
	o.enable(o.chatButton, resources.GlyphChats, o.allowed(NodeActionDirectMessage))
}

func (o *nodeOverview) footerButton(label string, glyph resources.Glyph, primary bool, onTapped func()) *overviewButton {
	button := newOverviewButton(label, nil, o.escape(), onTapped)
	if primary {
		button.Importance = widget.HighImportance
	}
	setNodeButtonGlyph(&button.Button, glyph)

	return button
}

// alignMenuButton keeps a stretched menu button like its neighbours.
func (o *nodeOverview) alignMenuButton(button *overviewButton) {
	button.Alignment = widget.ButtonAlignLeading
	if o.narrow {
		button.Alignment = widget.ButtonAlignCenter
	}
	button.Refresh()
}

func (o *nodeOverview) buildFooter(local bool) fyne.CanvasObject {
	o.alignMenuButton(o.logsButton)
	if local {
		o.settingsButton = o.footerButton("Node settings", resources.GlyphNodeSettings, true, func() {
			o.dispatch(NodeActionSettings)
		})
		o.footerControls = map[string]fyne.Focusable{"logs": o.logsButton, "settings": o.settingsButton}
		if o.narrow {
			return container.NewVBox(o.logsMenu, o.settingsButton)
		}

		return container.NewHBox(o.logsMenu, layout.NewSpacer(), o.settingsButton)
	}
	o.requestButton = o.footerButton("Request", resources.GlyphSend, false, nil)
	o.requestButton.OnTapped = func() { o.openMenu(overviewRequestEntries, o.requestButton, true) }
	requestMenu := newOverviewMenuButton(o.requestButton)
	o.alignMenuButton(o.requestButton)
	o.traceButton = o.footerButton("Traceroute", resources.GlyphTrace, false, func() {
		o.dispatch(NodeActionTraceroute)
	})
	o.chatButton = o.footerButton("Chat", resources.GlyphChats, true, func() {
		o.dispatch(NodeActionDirectMessage)
	})
	o.footerControls = map[string]fyne.Focusable{
		"logs": o.logsButton, "request": o.requestButton, "traceroute": o.traceButton, "chat": o.chatButton,
	}
	const gap = 8
	if o.narrow {
		return container.NewVBox(
			newOverviewColumns(gap, 0, overviewEvenWeights(2), o.logsMenu, requestMenu),
			newOverviewColumns(gap, 0, overviewEvenWeights(2), o.traceButton, o.chatButton),
		)
	}

	return container.New(layout.NewCustomPaddedHBoxLayout(gap),
		o.logsMenu, requestMenu, layout.NewSpacer(), o.traceButton, o.chatButton)
}

// applyWidth picks the layout for a width. It is called when the host is
// resized or the theme changes, never from a layout.
func (o *nodeOverview) applyWidth(width float32) {
	if width <= 0 {
		return
	}
	if o.opts.Host == overviewHostEmbedded {
		width = min(width, overviewEmbeddedMaxWidth)
	}
	narrow := width < overviewNarrowWidths[o.opts.Host]*nodeTextScale(o.Theme())
	if narrow == o.narrow {
		return
	}
	o.narrow = narrow
	o.render()
}

func (o *nodeOverview) Resize(size fyne.Size) {
	if size == o.Size() {
		return
	}
	o.applyWidth(size.Width)
	o.BaseWidget.Resize(size)
	// Wrapped texts have their heights now.
	o.scroll.Refresh()
}

func (o *nodeOverview) CreateRenderer() fyne.WidgetRenderer {
	return &nodeOverviewRenderer{view: o}
}

type nodeOverviewRenderer struct{ view *nodeOverview }

func (r *nodeOverviewRenderer) Destroy() {}

func (r *nodeOverviewRenderer) Objects() []fyne.CanvasObject {
	o := r.view

	return []fyne.CanvasObject{o.header, o.headerLine, o.scroll, o.footerLine, o.footer, o.tooltips, o.clickGuard}
}

// MinSize doesn't depend on the content: the body scrolls.
func (r *nodeOverviewRenderer) MinSize() fyne.Size {
	return fyne.NewSize(overviewDialogMinWidth, overviewDialogMinHeight)
}

func (r *nodeOverviewRenderer) Layout(size fyne.Size) { r.view.place(size) }

// Refresh also runs when the theme changed, which can change the text size.
func (r *nodeOverviewRenderer) Refresh() {
	o := r.view
	o.applyWidth(o.Size().Width)
	o.place(o.Size())
	o.header.Refresh()
}

func (o *nodeOverview) place(size fyne.Size) {
	if size.IsZero() {
		return
	}
	o.tooltips.Resize(size)
	o.clickGuard.Resize(size)
	width, x := size.Width, float32(0)
	var headerTop, headerHeight float32
	if o.opts.Host == overviewHostEmbedded {
		width = min(width, overviewEmbeddedMaxWidth)
		x = (size.Width - width) / 2
		headerTop = o.spacing.inset
	}
	inner := width - 2*o.spacing.inset
	// Twice: the title learns its height after the first pass gave it a width.
	for range 2 {
		headerHeight = overviewHeightFor(o.header, inner)
		o.header.Resize(fyne.NewSize(inner, headerHeight))
	}
	if o.opts.Host == overviewHostDialog {
		full := max(overviewHeaderHeight, headerHeight+24)
		headerTop = (full - headerHeight) / 2
		o.header.Move(fyne.NewPos(x+o.spacing.inset, headerTop))
		o.headerLine.Show()
		o.headerLine.Move(fyne.NewPos(0, full))
		o.headerLine.Resize(fyne.NewSize(size.Width, 1))
		headerHeight = full + 1
	} else {
		o.header.Move(fyne.NewPos(x+o.spacing.inset, headerTop))
		o.headerLine.Hide()
		headerHeight += headerTop + 8
	}
	var footerHeight float32
	if o.footer.Visible() {
		height := overviewHeightFor(o.footer, inner)
		footerHeight = max(overviewFooterHeight, height+24)
		top := size.Height - footerHeight
		o.footer.Move(fyne.NewPos(o.spacing.inset, top+(footerHeight-height)/2))
		o.footer.Resize(fyne.NewSize(inner, height))
		o.footerLine.Move(fyne.NewPos(0, top))
		o.footerLine.Resize(fyne.NewSize(size.Width, 1))
	}
	o.scroll.Move(fyne.NewPos(0, headerHeight))
	o.scroll.Resize(fyne.NewSize(size.Width, max(0, size.Height-headerHeight-footerHeight)))
}

func newNodeOverviewSettingsPage(dep RuntimeDependencies) fyne.CanvasObject {
	nav := nodeNavigation{showOnMap: dep.showOnMap}
	content, _ := newNodeOverviewContent(nodeOverviewOptions{
		Host:        overviewHostEmbedded,
		NodeStore:   dep.Data.NodeStore,
		Bus:         dep.Data.Bus,
		NodeID:      func() string { return currentLocalNodeID(dep) },
		LocalNodeID: func() string { return currentLocalNodeID(dep) },
		Allowed: func(id string, action NodeAction) bool {
			return nodeNavActionAvailable(dep, nav, id, action)
		},
		Dispatch: func(id string, action NodeAction) {
			dispatchNodeAction(nil, dep, nav, id, action)
		},
		PositionMapURL: func(target domain.Node) *url.URL { return overviewNodePositionURL(dep, target) },
	})

	return content
}

func overviewNodePositionURL(dep RuntimeDependencies, node domain.Node) *url.URL {
	if node.Latitude == nil || node.Longitude == nil {
		return nil
	}

	parsed, err := nodePositionMapURL(
		currentMapLinkProvider(dep),
		*node.Latitude,
		*node.Longitude,
		node.PositionPrecisionBits,
	)
	if err != nil {
		return nil
	}

	return parsed
}
