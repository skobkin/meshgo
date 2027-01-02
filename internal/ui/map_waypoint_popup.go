package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/ui/widgets"
	mapwidgets "github.com/skobkin/meshgo/internal/ui/widgets/map"
)

const (
	// mapWaypointDescriptionLines bounds what a stranger can make of the card.
	mapWaypointDescriptionLines         = 5
	mapWaypointPictureSize      float32 = 28
)

// mapWaypointModel is all that the card shows. An empty field is left out.
type mapWaypointModel struct {
	icon                       uint32
	name, author, description  string
	channel, expires, distance string
	lock                       string
	editable, actions          bool
}

// mapWaypointCard is the content of the popup about a waypoint.
type mapWaypointCard struct {
	tab   *mapTabWidget
	id    uint32
	model mapWaypointModel
	shown bool

	card              *nodeCard
	picture           *canvas.Image
	name, author      *themedText
	description       *fyne.Container
	rows              []*mapPopupRow
	channel, expires  *mapPopupRow
	distance, lockRow *mapPopupRow
	edit, remove      *chatButton
}

var _ mapPopupContent = (*mapWaypointCard)(nil)

func newMapWaypointCard(tab *mapTabWidget, id uint32) *mapWaypointCard {
	p := &mapWaypointCard{tab: tab, id: id}
	text := func(color fyne.ThemeColorName, size float32) *themedText {
		t := newThemedText("", color)
		t.SizeOffset = size
		t.Truncate = true

		return t
	}
	p.name = text(theme.ColorNameForeground, 1)
	p.name.Style.Bold = true
	p.author = text(nodeColorMuted, -1)
	p.picture = &canvas.Image{FillMode: canvas.ImageFillContain}
	p.picture.SetMinSize(fyne.NewSquareSize(mapWaypointPictureSize))
	p.description = container.New(layout.NewCustomPaddedVBoxLayout(0))

	row := func(label string) *mapPopupRow {
		name := text(nodeColorMuted, -1)
		name.Text = label
		value := text(theme.ColorNameForeground, -1)
		r := &mapPopupRow{object: container.New(mapPopupRowLayout{}, name, value), text: value}
		p.rows = append(p.rows, r)

		return r
	}
	p.channel, p.expires, p.distance, p.lockRow = row("Channel"), row("Expires"), row("Distance"), row("Lock")

	title := container.New(layout.NewCustomPaddedVBoxLayout(mapPopupRowGap), p.name, p.author)
	section := mapPopupSectionGap - mapPopupRowGap
	content := []fyne.CanvasObject{
		container.New(layout.NewCustomPaddedLayout(0, section, 0, 0),
			container.NewBorder(nil, nil,
				container.New(layout.NewCustomPaddedLayout(0, 0, 0, mapPopupGap), p.picture), nil,
				container.NewVBox(layout.NewSpacer(), title, layout.NewSpacer()))),
		p.description,
	}
	for _, r := range p.rows {
		content = append(content, r.object)
	}
	look := func(label string) chatButtonLook {
		return chatButtonLook{
			Text: label, Size: fyne.NewSize(84, mapPopupButtonHeight),
			Color: widgets.WindowColorText, Fill: widgets.WindowColorHeader, Border: widgets.WindowColorDivider,
		}
	}
	p.edit = tab.newPopupButton("Edit", look("Edit"), func() {
		if tab.wp.ui != nil {
			stored, ok := tab.wp.source.Get(p.id)
			if ok {
				showWaypointDialog(tab.wp.ui, p.id, stored.Latitude, stored.Longitude)
			}
		}
	})
	p.remove = tab.newPopupButton("Delete", look("Delete"), func() {
		if tab.wp.ui != nil {
			showWaypointDeleteDialog(tab.wp.ui, p.id)
		}
	})
	content = append(content, container.New(layout.NewCustomPaddedLayout(section, 0, 0, 0),
		container.NewHBox(p.edit, p.remove)))
	p.card = newNodeCard(
		container.New(layout.NewCustomPaddedVBoxLayout(mapPopupRowGap), content...),
		mapPopupPadding, mapPopupPadding)

	return p
}

func (p *mapWaypointCard) body() *nodeCard { return p.card }

func (p *mapWaypointCard) buttons() []*chatButton {
	return []*chatButton{p.edit, p.remove}
}

// refresh reads the waypoint again.
func (p *mapWaypointCard) refresh() (changed, found bool) {
	t := p.tab
	item := t.wp.items[p.id]
	if item == nil {
		return false, false
	}
	model := t.waypointModel(item.waypoint)
	if p.shown && model == p.model {
		return false, true
	}
	p.shown = true
	p.apply(model)

	return true, true
}

func (t *mapTabWidget) waypointModel(w domain.Waypoint) mapWaypointModel {
	local := localNodeIDValue(t.localNodeID)
	name := func(nodeID string) string {
		if nodeID == local && local != "" {
			return "you"
		}
		if t.wp.nodeName != nil {
			if known := compactWhitespace(strings.Map(waypointCleanRune, t.wp.nodeName(nodeID))); known != "" {
				return known
			}
		}

		return nodeID
	}
	model := mapWaypointModel{
		icon: w.Icon, name: waypointName(w), author: "From " + name(w.From),
		description: waypointDescription(w.Description),
		expires:     "Never",
		editable:    w.EditableBy(local), actions: t.wp.ui != nil,
		distance: t.distanceFromOwn(mapwidgets.Coordinate{Latitude: w.Latitude, Longitude: w.Longitude}),
	}
	if t.wp.channelTitle != nil {
		model.channel = t.wp.channelTitle(w.ChatKey)
	}
	if !w.Expire.IsZero() {
		model.expires = waypointTime(w.Expire)
	}
	if w.LockedTo != "" {
		model.lock = "Only " + name(w.LockedTo) + " can change it"
	}

	return model
}

// distanceFromOwn is empty without a place of the own node.
func (t *mapTabWidget) distanceFromOwn(to mapwidgets.Coordinate) string {
	local := localNodeIDValue(t.localNodeID)
	for _, node := range t.nodes {
		if local == "" || node.NodeID != local {
			continue
		}
		if from, ok := nodeCoordinate(node); ok {
			return distanceLabel(mapwidgets.DistanceMeters(from, to))
		}
	}

	return ""
}

// apply shows the model. It changes the card's content only, never the map.
func (p *mapWaypointCard) apply(model mapWaypointModel) {
	p.model = model
	p.picture.Resource = waypointPicture(model.icon)
	p.picture.Refresh()
	p.name.SetText(model.name)
	p.author.SetText(model.author)
	p.describe(model.description)
	set := func(r *mapPopupRow, value string) {
		r.text.SetText(value)
		setObjectShown(r.object, value != "")
	}
	set(p.channel, model.channel)
	set(p.expires, model.expires)
	set(p.distance, model.distance)
	set(p.lockRow, model.lock)
	setObjectShown(p.edit, model.actions && model.editable)
	setObjectShown(p.remove, model.actions)
	// Neither texts nor hidden rows lay the content out again by themselves.
	p.card.content.Refresh()
}

// describe wraps the description into a bounded number of lines.
func (p *mapWaypointCard) describe(text string) {
	p.description.RemoveAll()
	setObjectShown(p.description, text != "")
	if text == "" {
		return
	}
	th := p.card.Theme()
	size := th.Size(theme.SizeNameText)
	width := mapPopupWidth*nodeTextScale(th) - 2*mapPopupPadding
	lines := wrapChatText(text, width, size, fyne.TextStyle{})
	if len(lines) > mapWaypointDescriptionLines {
		lines = lines[:mapWaypointDescriptionLines]
		lines[len(lines)-1].Text += "…"
	}
	for _, line := range lines {
		t := newThemedText(line.Text, theme.ColorNameForeground)
		t.Truncate = true
		p.description.Add(t)
	}
	p.description.Add(verticalGap(mapPopupGap))
}

func verticalGap(height float32) fyne.CanvasObject {
	gap := canvas.NewRectangle(nil)
	gap.SetMinSize(fyne.NewSize(0, height))

	return gap
}
