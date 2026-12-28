package ui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	mapPopupWidth   float32 = 280
	mapPopupPadding float32 = 12
	// mapPopupSectionGap parts the header, the values and the buttons.
	mapPopupSectionGap   float32 = 10
	mapPopupGap          float32 = 6
	mapPopupRowGap       float32 = 2
	mapPopupButtonHeight float32 = 30
)

// mapNodeActions is what the popup and the menu of a pin can do with a node.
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

// mapNodePopup is the card about the selected node. It takes the input on
// itself, or a click on its background would reach the map.
type mapNodePopup struct {
	widget.BaseWidget

	tab    *mapTabWidget
	nodeID string
	model  mapPopupModel
	// settling keeps the card above the pin while the map makes room for it.
	settling  bool
	stopTimer func()

	card            *nodeCard
	scroll          *mapPopupScroll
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

var (
	_ fyne.Tappable          = (*mapNodePopup)(nil)
	_ fyne.SecondaryTappable = (*mapNodePopup)(nil)
	_ fyne.Draggable         = (*mapNodePopup)(nil)
	_ desktop.Mouseable      = (*mapNodePopup)(nil)
	_ desktop.Hoverable      = (*mapNodePopup)(nil)
)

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

func newMapNodePopup(tab *mapTabWidget, nodeID string) *mapNodePopup {
	p := &mapNodePopup{tab: tab, nodeID: nodeID}
	p.ExtendBaseWidget(p)
	p.scroll = &mapPopupScroll{popup: p}
	p.scroll.ExtendBaseWidget(p.scroll)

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

	button := func(label string, look chatButtonLook, action func()) *chatButton {
		b := newChatButton(label, look, func(fyne.Focusable) { action() })
		b.onEscape = tab.closePopup
		// Or a glide could take the card from under the pointer.
		b.onPress = func(event *desktop.MouseEvent) {
			driver := fyne.CurrentApp().Driver()
			tab.stopMovement(event.AbsolutePosition.Subtract(driver.AbsolutePositionForObject(tab)))
		}

		return b
	}
	textLook := func(label string, fill, ink, border fyne.ThemeColorName) chatButtonLook {
		return chatButtonLook{
			Text: label, Size: fyne.NewSize(84, mapPopupButtonHeight),
			Color: ink, Fill: fill, Border: border,
		}
	}
	p.details = button("Details",
		textLook("Details", widgets.WindowColorHeader, widgets.WindowColorText, widgets.WindowColorDivider),
		func() { p.dispatch(NodeActionInfo) })
	p.message = button("Message",
		textLook("Message", widgets.ChatColorSend, widgets.ChatColorSendIcon, ""),
		func() { p.dispatch(NodeActionDirectMessage) })
	p.more = button("More actions", chatButtonLook{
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

func (p *mapNodePopup) CreateRenderer() fyne.WidgetRenderer {
	// The scroll catcher lies below the card, which takes no scrolling.
	return widget.NewSimpleRenderer(container.NewStack(p.scroll, p.card))
}

// mapPopupScroll zooms the map by scrolling over the card. It is apart from the
// popup because Fyne clips a scrollable widget to its bounds, which would cut
// the card's border.
type mapPopupScroll struct {
	widget.BaseWidget

	popup *mapNodePopup
}

var _ fyne.Scrollable = (*mapPopupScroll)(nil)

func (s *mapPopupScroll) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (s *mapPopupScroll) Scrolled(event *fyne.ScrollEvent) {
	onMap := *event
	onMap.Position = event.Position.Add(s.popup.Position())
	s.popup.tab.input.Scrolled(&onMap)
}

// apply shows the model. It changes the card's content only, never the map.
func (p *mapNodePopup) apply(model mapPopupModel) {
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

func (p *mapNodePopup) dispatch(action NodeAction) {
	if p.tab.actions.Dispatch != nil {
		p.tab.actions.Dispatch(p.nodeID, action)
	}
}

func (p *mapNodePopup) openMenu() {
	if p.tab.actions.Menu == nil {
		return
	}
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(p.more)
	p.tab.actions.Menu(p.nodeID, at.AddXY(0, p.more.Size().Height))
}

// wantedSize is the card's size on a tab of this size.
func (p *mapNodePopup) wantedSize(tab fyne.Size) fyne.Size {
	width := min(mapPopupWidth*nodeTextScale(p.Theme()), tab.Width-2*mapEdgeGap)

	return fyne.NewSize(max(0, width), p.card.MinSize().Height)
}

func (p *mapNodePopup) buttons() []*chatButton {
	return []*chatButton{p.details, p.message, p.more}
}

// focused is the card's button which has the focus, or nil.
func (p *mapNodePopup) focused(c fyne.Canvas) *chatButton {
	for _, b := range p.buttons() {
		if c.Focused() == fyne.Focusable(b) {
			return b
		}
	}

	return nil
}

func (p *mapNodePopup) Tapped(*fyne.PointEvent) {}

func (p *mapNodePopup) TappedSecondary(*fyne.PointEvent) {}

// MouseDown stops a glide, as a press on the map does.
func (p *mapNodePopup) MouseDown(event *desktop.MouseEvent) {
	p.tab.startPress(p.Position().Add(event.Position), "")
}

func (p *mapNodePopup) MouseUp(*desktop.MouseEvent) { p.tab.releasePress() }

// Dragged keeps a drag on the card from the map below.
func (p *mapNodePopup) Dragged(*fyne.DragEvent) {}

func (p *mapNodePopup) DragEnd() {
	p.tab.releasePress()
	for _, button := range p.buttons() {
		button.clickAfterDrag()
	}
}

// Being hoverable keeps the pins under the card quiet.
func (p *mapNodePopup) MouseIn(*desktop.MouseEvent) {}

func (p *mapNodePopup) MouseMoved(*desktop.MouseEvent) {}

func (p *mapNodePopup) MouseOut() {}

// mapPopupPlace puts the card above the pin, else below it, else beside it,
// inside the tab. labelRoom is what a name under the pin takes. fits is false if
// no side has room, or the pin reaches out of the tab.
func mapPopupPlace(
	pin fyne.Position,
	pinSize, card, tab fyne.Size,
	labelRoom float32,
) (at fyne.Position, fits bool) {
	inside := func(value, size, limit float32) float32 {
		return max(mapEdgeGap, min(value, limit-mapEdgeGap-size))
	}
	x := inside(pin.X+pinSize.Width/2-card.Width/2, card.Width, tab.Width)
	y := inside(pin.Y+pinSize.Height/2-card.Height/2, card.Height, tab.Height)
	above := pin.Y - mapPopupGap - card.Height
	below := pin.Y + pinSize.Height + labelRoom + mapPopupGap
	right := pin.X + pinSize.Width + mapPopupGap
	left := pin.X - mapPopupGap - card.Width

	pinInside := pin.X >= 0 && pin.Y >= 0 &&
		pin.X+pinSize.Width <= tab.Width && pin.Y+pinSize.Height <= tab.Height
	roomForHeight := card.Height <= tab.Height-2*mapEdgeGap
	switch {
	case above >= mapEdgeGap:
		return fyne.NewPos(x, above), pinInside
	case below+card.Height <= tab.Height-mapEdgeGap:
		return fyne.NewPos(x, below), pinInside
	case roomForHeight && right+card.Width <= tab.Width-mapEdgeGap:
		return fyne.NewPos(right, y), pinInside
	case roomForHeight && left >= mapEdgeGap:
		return fyne.NewPos(left, y), pinInside
	default:
		return fyne.NewPos(x, inside(above, card.Height, tab.Height)), false
	}
}

// mapPopupRoom is where the pin has to be for the card to fit above it.
func mapPopupRoom(pin fyne.Position, pinSize, card, tab fyne.Size) fyne.Position {
	lowest := tab.Height - mapEdgeGap - pinSize.Height
	highest := min(mapEdgeGap+card.Height+mapPopupGap, lowest)

	return fyne.NewPos(
		max(mapEdgeGap, min(pin.X, tab.Width-mapEdgeGap-pinSize.Width)),
		max(highest, min(pin.Y, lowest)),
	)
}

// labelRoom is the height of the short name under a node's pin.
func (t *mapTabWidget) labelRoom(nodeID string) float32 {
	node := t.pins[nodeID]
	if node == nil || node.label == nil || node.name == "" {
		return 0
	}

	return mapLabelTipGap + node.label.face.Size().Height
}

// nodeSelected follows the selection made on the map.
func (t *mapTabWidget) nodeSelected(nodeID string) {
	switch {
	case nodeID == "", t.popup != nil && t.popup.nodeID == nodeID:
		t.closePopup()
	default:
		t.openPopup(nodeID, true)
	}
}

// openPopup shows the card of a node. makeRoom moves the map if the card
// doesn't fit beside the pin.
func (t *mapTabWidget) openPopup(nodeID string, makeRoom bool) {
	t.removePopup()
	t.setSelectedNode(nodeID)
	popup := newMapNodePopup(t, nodeID)
	t.popup = popup
	t.popupLayer.Objects = []fyne.CanvasObject{popup}
	t.refreshPopup()
	if t.popup != popup {
		return
	}
	t.keepPopupAge(popup)

	position, size, ok := t.pinRect(nodeID)
	if !makeRoom || !ok {
		return
	}
	card := popup.wantedSize(t.Size())
	if _, fits := mapPopupPlace(position, size, card, t.Size(), t.labelRoom(nodeID)); fits {
		return
	}
	move := mapPopupRoom(position, size, card, t.Size()).Subtract(position)
	if move.IsZero() {
		return
	}
	popup.settling = true
	t.panBy(float64(move.X), float64(move.Y))
}

// makeRoom is the view which shows the node's place in its middle, or lower or
// to the side if the card of its pin doesn't fit there.
func (t *mapTabWidget) makeRoom(view mapwidgets.Viewport, nodeID string) mapwidgets.Viewport {
	size := t.Size()
	node := t.pins[nodeID]
	if size.IsZero() || t.popup == nil || node == nil {
		return view
	}
	pinSize := node.pin.Size()
	pin := fyne.NewPos(size.Width/2-pinSize.Width/2, size.Height/2-pinSize.Height)
	card := t.popup.wantedSize(size)
	if _, fits := mapPopupPlace(pin, pinSize, card, size, t.labelRoom(nodeID)); fits {
		return view
	}
	move := mapPopupRoom(pin, pinSize, card, size).Subtract(pin)

	return view.PanBy(float64(move.X), float64(move.Y), t.tileSize)
}

// refreshPopup reads the node again, and closes the card of a node which is gone.
func (t *mapTabWidget) refreshPopup() {
	popup := t.popup
	if popup == nil {
		return
	}
	for _, node := range t.nodes {
		if node.NodeID != popup.nodeID || t.pins[node.NodeID] == nil {
			continue
		}
		model := mapPopupModelFor(node, t.nodes, localNodeIDValue(t.localNodeID), t.now())
		model.message = t.actions.Allowed != nil && t.actions.Allowed(node.NodeID, NodeActionDirectMessage)
		if model != popup.model {
			held := t.popupFocus()
			popup.apply(model)
			// The focused button may be gone.
			if held == popup.message && !model.message {
				t.focusMap()
			}
			t.placePopup()
		}

		return
	}
	t.closePopup()
}

// keepPopupAge renews the ages once a minute.
func (t *mapTabWidget) keepPopupAge(popup *mapNodePopup) {
	popup.stopTimer = startMapAgeTimer(mapAgeInterval, func() {
		if t.popup != popup {
			return
		}
		t.refreshPopup()
		if t.popup == popup {
			t.keepPopupAge(popup)
		}
	})
}

// placePopup moves the card with its pin, and hides it while the pin is out of
// view. It runs in every frame of a movement.
func (t *mapTabWidget) placePopup() {
	popup := t.popup
	if popup == nil {
		return
	}
	tab := t.Size()
	pin, size, ok := t.pinRect(popup.nodeID)
	if !ok || pin.X+size.Width <= 0 || pin.Y+size.Height <= 0 || pin.X >= tab.Width || pin.Y >= tab.Height {
		if t.popupFocus() != nil {
			t.focusMap()
		}
		setShown(popup, false)

		return
	}
	card := popup.wantedSize(tab)
	at, _ := mapPopupPlace(pin, size, card, tab, t.labelRoom(popup.nodeID))
	popup.settling = popup.settling && t.motion.Active()
	if popup.settling {
		// Or the card would jump between the sides on the way.
		at.Y = max(mapEdgeGap, pin.Y-mapPopupGap-card.Height)
	}
	popup.Resize(card)
	popup.Move(at)
	setShown(popup, true)
}

func (t *mapTabWidget) popupFocus() *chatButton {
	c := t.canvas()
	if t.popup == nil || c == nil {
		return nil
	}

	return t.popup.focused(c)
}

// canvas is the window's. The driver only knows the canvas of an object which
// was painted lately, so it is the last resort.
func (t *mapTabWidget) canvas() fyne.Canvas {
	if t.window != nil {
		return t.window
	}

	return fyne.CurrentApp().Driver().CanvasForObject(t.input)
}

// focusMap gives the map the keys, unless a dialog or a menu is above it.
func (t *mapTabWidget) focusMap() {
	c := t.canvas()
	if c == nil || c.Overlays().Top() != nil {
		return
	}
	if !t.Visible() {
		c.Unfocus()

		return
	}
	c.Focus(t.input)
}

// removePopup takes the card away, and keeps the selection.
func (t *mapTabWidget) removePopup() {
	popup := t.popup
	if popup == nil {
		return
	}
	held := t.popupFocus() != nil
	// Under a dialog or a menu the focus of the content is out of reach. A
	// disabled button gives it up at the next key.
	for _, button := range popup.buttons() {
		button.Disable()
	}
	if popup.stopTimer != nil {
		popup.stopTimer()
	}
	t.tooltipManager.Hide(nil)
	t.popup = nil
	t.popupLayer.Objects = nil
	if held {
		t.focusMap()
	}
	canvas.Refresh(t.repaint)
}

// takeEscape closes the popup for an Escape with nothing focused, and tells
// whether the map is in front.
func (t *mapTabWidget) takeEscape() bool {
	if !t.Visible() {
		return false
	}
	if c := t.canvas(); c != nil && c.Overlays().Top() == nil {
		t.closePopup()
	}

	return true
}

// closePopup also ends the selection.
func (t *mapTabWidget) closePopup() {
	if t.popup == nil {
		return
	}
	t.removePopup()
	t.setSelectedNode("")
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
	t.halt()

	zoom := float64(nodePositionLinkZoomLevel(node.coordinate.Latitude, node.node.PositionPrecisionBits))
	view := mapwidgets.NewViewport(node.coordinate, max(zoom, t.motion.TargetView().Zoom))
	// As a move by the user, so that no later position replaces the view.
	t.autoCentered = true
	t.setSelectedNode(nodeID)
	t.openPopup(nodeID, false)
	view = t.makeRoom(view, nodeID)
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
