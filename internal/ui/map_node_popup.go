package ui

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapPopupPadding float32 = 12
	// mapPopupSectionGap parts the header, the values and the buttons.
	mapPopupSectionGap   float32 = 10
	mapPopupRowGap       float32 = 2
	mapPopupButtonHeight float32 = 30
)

// mapNodeActions is what the card and the menu of a pin can do with a node.
type mapNodeActions struct {
	Canvas   fyne.Canvas
	Allowed  func(nodeID string, action NodeAction) bool
	Dispatch func(nodeID string, action NodeAction)
	Menu     func(nodeID string, position fyne.Position)
}

// mapPopupModel is all that the card shows. An empty field is left out.
type mapPopupModel struct {
	identity                   nodeIdentityView
	about                      string
	heard, signal              string
	quality                    domain.SignalQuality
	power                      nodePowerView
	position, altitude, offset string
	message                    bool
}

func mapPopupModelFor(
	node domain.Node,
	nodes []domain.Node,
	localID string,
	now time.Time,
) mapPopupModel {
	model := mapPopupModel{identity: nodeIdentity(node, localID), power: nodePower(node.BatteryLevel)}

	var about []string
	for _, raw := range []string{node.Role, node.BoardModel} {
		if strings.TrimSpace(raw) != "" {
			about = append(about, nodeEnumText(raw))
		}
	}
	model.about = strings.Join(about, " · ")

	ago := func(at time.Time) string {
		if at.IsZero() {
			return ""
		}

		return nodeAgeText(at, now) + " ago"
	}
	model.heard = ago(node.LastHeardAt)
	signal := nodeSignal(node.RSSI, node.SNR)
	model.signal, model.quality = signal.raw(), signal.Quality
	if at, ok := node.PositionCurrentAt(now); ok {
		model.position = ago(at)
	}
	if node.Altitude != nil {
		model.altitude = fmt.Sprintf("%d m", *node.Altitude)
	}
	model.offset = mapDistanceFromOwn(node, nodes, localID)

	return model
}

// mapDistanceFromOwn is empty without both places.
func mapDistanceFromOwn(node domain.Node, nodes []domain.Node, localID string) string {
	to, ok := nodeCoordinate(node)
	if !ok || localID == "" || node.NodeID == localID {
		return ""
	}
	for _, own := range nodes {
		if own.NodeID != localID {
			continue
		}
		if from, ok := nodeCoordinate(own); ok {
			return distanceLabel(mapwidgets.DistanceMeters(from, to))
		}
	}

	return ""
}

// mapNodeCard is the content of the popup about a node.
type mapNodeCard struct {
	tab    *mapTabWidget
	nodeID string
	model  mapPopupModel

	card            *nodeCard
	badge           *nodeShortBadge
	name, id, about *themedText
	localTag        *nodeTag
	star            *nodeGlyphIcon
	// badgeBox and marks are hidden when empty, or their gaps would stay.
	badgeBox, marks, idRow fyne.CanvasObject
	rows                   []*mapPopupRow
	heard, position        *mapPopupRow
	signal, battery        *mapPopupRow
	altitude, offset       *mapPopupRow
	bars                   *nodeSignalBars
	signalText             *themedText
	batteryReading         *overviewReading
	details, message, more *chatButton
}

var _ mapPopupContent = (*mapNodeCard)(nil)

// mapPopupRow is a label with its value beside it.
type mapPopupRow struct {
	object fyne.CanvasObject
	text   *themedText
}

// mapPopupRowLayout gives all labels the same width, so the values line up.
type mapPopupRowLayout struct{}

func (mapPopupRowLayout) labelWidth(label fyne.CanvasObject) float32 {
	size := theme.TextSize()
	if t, ok := label.(*themedText); ok {
		size = t.look().textSize
	}

	return fyne.MeasureText("Last heard", size, fyne.TextStyle{}).Width + 2*mapPopupGap
}

func (l mapPopupRowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	value := objects[1].MinSize()

	return fyne.NewSize(l.labelWidth(objects[0])+value.Width, max(objects[0].MinSize().Height, value.Height))
}

func (l mapPopupRowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	left := l.labelWidth(objects[0])
	objects[0].Move(fyne.NewPos(0, 0))
	objects[0].Resize(fyne.NewSize(left, size.Height))
	objects[1].Move(fyne.NewPos(left, 0))
	objects[1].Resize(fyne.NewSize(max(0, size.Width-left), size.Height))
}

func newMapNodeCard(tab *mapTabWidget, nodeID string) *mapNodeCard {
	p := &mapNodeCard{tab: tab, nodeID: nodeID}

	text := func(color fyne.ThemeColorName, size float32) *themedText {
		t := newThemedText("", color)
		t.SizeOffset = size
		t.Truncate = true

		return t
	}
	p.badge = newNodeShortBadge(false)
	p.name = text(theme.ColorNameForeground, 1)
	p.name.Style.Bold = true
	p.id = text(nodeColorMuted, -2)
	p.id.Style.Monospace = true
	p.about = text(nodeColorMuted, -1)
	p.localTag = newNodeTag(nodeTagLocal)
	p.star = newNodeGlyphIcon(resources.GlyphStar, nodeColorFair)

	row := func(label string, value fyne.CanvasObject, shown *themedText) *mapPopupRow {
		name := text(nodeColorMuted, -1)
		name.Text = label
		r := &mapPopupRow{object: container.New(mapPopupRowLayout{}, name, value), text: shown}
		p.rows = append(p.rows, r)

		return r
	}
	plain := func(label string) *mapPopupRow {
		value := text(theme.ColorNameForeground, -1)

		return row(label, value, value)
	}
	p.heard = plain("Last heard")
	p.bars = newNodeSignalBars(domain.SignalQuality(0))
	p.signalText = text(theme.ColorNameForeground, -1)
	p.signal = row("Signal", container.New(overviewIconLayout{}, p.bars, p.signalText), p.signalText)
	p.batteryReading = newOverviewReading(overviewField{Label: "Battery"}, -1, false)
	p.battery = row("Battery", p.batteryReading.object, p.batteryReading.text)
	p.position = plain("Position")
	p.altitude = plain("Altitude")
	p.offset = plain("Distance")

	textLook := func(label string, fill, ink, border fyne.ThemeColorName) chatButtonLook {
		return chatButtonLook{
			Text: label, Size: fyne.NewSize(84, mapPopupButtonHeight),
			Color: ink, Fill: fill, Border: border,
		}
	}
	p.details = tab.newPopupButton("Details",
		textLook("Details", widgets.WindowColorHeader, widgets.WindowColorText, widgets.WindowColorDivider),
		func() { p.dispatch(NodeActionInfo) })
	p.message = tab.newPopupButton("Message",
		textLook("Message", widgets.ChatColorSend, widgets.ChatColorSendIcon, ""),
		func() { p.dispatch(NodeActionDirectMessage) })
	p.more = tab.newPopupButton("More actions", chatButtonLook{
		Glyph: resources.GlyphMore, Size: fyne.NewSquareSize(mapPopupButtonHeight),
		Color: widgets.WindowColorText, Fill: widgets.WindowColorHeader, Border: widgets.WindowColorDivider,
	}, p.openMenu)
	p.more.SetTooltips(tab.tooltipManager)

	p.marks = container.New(layout.NewCustomPaddedHBoxLayout(mapPopupGap), p.localTag, p.star)
	p.idRow = container.NewBorder(nil, nil, p.marks, nil, p.id)
	title := container.New(layout.NewCustomPaddedVBoxLayout(mapPopupRowGap), p.name, p.idRow)
	p.badgeBox = container.New(layout.NewCustomPaddedLayout(0, 0, 0, mapPopupGap), p.badge)
	// The row gap is there already.
	section := mapPopupSectionGap - mapPopupRowGap
	content := []fyne.CanvasObject{
		container.New(layout.NewCustomPaddedLayout(0, section, 0, 0),
			container.NewBorder(nil, nil, p.badgeBox, nil,
				container.NewVBox(layout.NewSpacer(), title, layout.NewSpacer()))),
		p.about,
	}
	for _, r := range p.rows {
		content = append(content, r.object)
	}
	content = append(content, container.New(layout.NewCustomPaddedLayout(section, 0, 0, 0),
		container.NewBorder(nil, nil,
			container.New(layout.NewCustomPaddedHBoxLayout(mapPopupGap), p.details, p.message),
			p.more)))
	p.card = newNodeCard(
		container.New(layout.NewCustomPaddedVBoxLayout(mapPopupRowGap), content...),
		mapPopupPadding, mapPopupPadding)

	return p
}

func (p *mapNodeCard) body() *nodeCard { return p.card }

func (p *mapNodeCard) buttons() []*chatButton {
	return []*chatButton{p.details, p.message, p.more}
}

// refresh reads the node again.
func (p *mapNodeCard) refresh() (changed, found bool) {
	t := p.tab
	for _, node := range t.nodes {
		if node.NodeID != p.nodeID || t.pins[node.NodeID] == nil {
			continue
		}
		model := mapPopupModelFor(node, t.nodes, localNodeIDValue(t.localNodeID), t.now())
		model.message = t.actions.Allowed != nil && t.actions.Allowed(node.NodeID, NodeActionDirectMessage)
		if model == p.model {
			return false, true
		}
		p.apply(model)

		return true, true
	}

	return false, false
}

// apply shows the model. It changes the card's content only, never the map.
func (p *mapNodeCard) apply(model mapPopupModel) {
	p.model = model
	id := model.identity
	setObjectShown(p.badgeBox, id.ShortName != "")
	p.badge.set(id.ShortName, id.Local)
	p.name.SetText(id.title())
	p.id.SetText(id.subtitle())
	setObjectShown(p.localTag, id.Local)
	setObjectShown(p.star, id.Favorite)
	setObjectShown(p.marks, id.Local || id.Favorite)
	setObjectShown(p.idRow, id.subtitle() != "" || id.Local || id.Favorite)
	p.about.SetText(model.about)
	setObjectShown(p.about, model.about != "")

	set := func(r *mapPopupRow, value string) {
		r.text.SetText(value)
		setObjectShown(r.object, value != "")
	}
	set(p.heard, model.heard)
	set(p.signal, model.signal)
	p.bars.setQuality(model.quality)
	setObjectShown(p.bars, signalLevelLabel(model.quality) != "")
	if model.power.Kind != nodePowerUnknown {
		p.batteryReading.set(overviewField{Label: "Battery", Value: model.power.long(), Battery: model.power})
	}
	setObjectShown(p.battery.object, model.power.Kind != nodePowerUnknown)
	set(p.position, model.position)
	set(p.altitude, model.altitude)
	set(p.offset, model.offset)
	setObjectShown(p.message, model.message)

	// Neither texts nor hidden rows lay the content out again by themselves.
	p.card.content.Refresh()
}

func (p *mapNodeCard) dispatch(action NodeAction) {
	if p.tab.actions.Dispatch != nil {
		p.tab.actions.Dispatch(p.nodeID, action)
	}
}

func (p *mapNodeCard) openMenu() {
	if p.tab.actions.Menu == nil {
		return
	}
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(p.more)
	p.tab.actions.Menu(p.nodeID, at.AddXY(0, p.more.Size().Height))
}

// labelRoom is the height of the short name under a node's pin.
func (t *mapTabWidget) labelRoom(nodeID string) float32 {
	node := t.pins[nodeID]
	if node == nil || node.label == nil || node.name == "" {
		return 0
	}

	return mapLabelTipGap + node.label.face.Size().Height
}

// showNode centres the map on a node, closer if its precision allows, and opens
// its popup. The tab may not have been shown or laid out yet.
func (t *mapTabWidget) showNode(nodeID string) {
	// The list may be behind the store.
	if t.readNodes != nil {
		t.setNodes(t.readNodes())
	}
	node := t.pins[nodeID]
	if node == nil {
		mapLogger.Debug("show on map ignored: the node has no position", "node_id", nodeID)

		return
	}
	zoom := float64(nodePositionLinkZoomLevel(node.coordinate.Latitude, node.node.PositionPrecisionBits))
	t.showItem(nodeSelection(nodeID), node.coordinate, zoom)
}

// showItem centres the map on an item, at least at the zoom, and opens its card.
func (t *mapTabWidget) showItem(item mapSelection, coordinate mapwidgets.Coordinate, zoom float64) {
	t.halt()
	view := mapwidgets.NewViewport(coordinate, max(zoom, t.motion.TargetView().Zoom))
	// As a move by the user, so that no later position replaces the view.
	t.autoCentered = true
	t.setSelection(item)
	t.openPopup(item, false)
	view = t.makeRoom(view, item)
	t.markViewMoved()
	t.move(func(now time.Time) {
		if t.Size().IsZero() {
			t.motion.SetView(view)

			return
		}
		t.motion.MoveTo(view, now)
	})
	if t.popup != nil {
		// Keeps the card above the pin on the way.
		t.popup.settling = t.motion.TargetView() != t.motion.View()
		t.placePopup()
	}
}
