package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

const (
	mapLayersPadding float32 = 10
	mapLayersGap     float32 = 4
	// mapLayersFocusRoom keeps the borders of the buttons off the edges of the
	// pop-up's scroller, which clips them.
	mapLayersFocusRoom float32 = 3
	// mapLayersAlpha is denser than that of the chips, as the panel has more to read.
	mapLayersAlpha uint8 = 0xf2
)

// setMapLayers shows the saved layers and sets how a change of them is saved,
// which may be nil.
func (t *mapTabWidget) setMapLayers(layers config.MapLayersConfig, save func(config.MapLayersConfig)) {
	t.saveLayers = save
	t.applyMapLayers(layers)
}

// applyMapLayers draws the layers which are switched on.
func (t *mapTabWidget) applyMapLayers(layers config.MapLayersConfig) {
	// Each layer which is drawn adds its part here.
	t.layers = layers
	t.reloadWaypoints()
	if !layers.Activity {
		t.clearActivity()
	}
	t.relink()
}

// changeMapLayers is a switch of the panel.
func (t *mapTabWidget) changeMapLayers(change func(*config.MapLayersConfig)) {
	layers := t.layers
	change(&layers)
	if layers == t.layers {
		return
	}
	mapLogger.Debug("changing map layers",
		"connections", layers.Connections, "waypoints", layers.Waypoints, "activity", layers.Activity)
	t.applyMapLayers(layers)
	if t.saveLayers != nil {
		t.saveLayers(layers)
	}
}

// openLayers shows the panel beside its button. restore gets the focus when it
// closes, and takeFocus puts it on the first switch, for the keyboard.
func (t *mapTabWidget) openLayers(restore fyne.Focusable, takeFocus bool) {
	c := t.canvas()
	if c == nil {
		return
	}
	button := t.controls.layers
	at := fyne.CurrentApp().Driver().AbsolutePositionForObject(button)
	anchor := chatAnchor{
		Position: at, Size: button.Size(),
		Beside: &chatBubbleSide{Position: at, Size: button.Size(), Left: true},
	}
	closePanel := openChatPopup(c, anchor, takeFocus, func(controls chatPopupControls) (fyne.CanvasObject, fyne.Focusable) {
		controls.SetPadding(mapLayersPadding - mapLayersFocusRoom)
		controls.SetFace(mapLayersColors)
		panel := newMapLayersPanel(t, controls.Close, controls.Tooltips)

		return panel, panel.connections[0]
	}, func() {
		t.closeLayers = nil
		if !t.Visible() || c.Overlays().Top() != nil {
			return
		}
		if restore != nil {
			c.Focus(restore)
		}
		// What had the focus may be gone, with the card of a node.
		if c.Focused() == nil {
			t.focusMap()
		}
	})
	t.closeLayers, t.layersSize = closePanel, t.Size()
}

// hideLayers closes the panel, if it is open.
func (t *mapTabWidget) hideLayers() {
	if t.closeLayers != nil {
		t.closeLayers()
	}
}

// mapLayersColors are those of the other boxes over the tiles.
func mapLayersColors(th fyne.Theme) (fill, border color.Color) {
	overlay, _ := mapOverlayColors(th)
	backing := toNRGBA(overlay)
	backing.A = mapLayersAlpha

	return backing, nodeThemeColor(th, widgets.WindowColorDivider)
}

// mapLayersPanel is the content of the Layers pop-up.
type mapLayersPanel struct {
	widget.BaseWidget

	tab     *mapTabWidget
	content fyne.CanvasObject
	// connections are in the order of mapConnectionChoices.
	connections         []*chatButton
	waypoints, activity *chatButton
	// add is nil where waypoints can't be sent.
	add *chatButton
}

var (
	_ fyne.Draggable    = (*mapLayersPanel)(nil)
	_ desktop.Mouseable = (*mapLayersPanel)(nil)
)

var mapConnectionChoices = []struct {
	value config.MapConnections
	text  string
}{
	{config.MapConnectionsOff, "Off"},
	{config.MapConnectionsSelected, "Selected node"},
	{config.MapConnectionsAll, "All"},
}

func newMapLayersPanel(
	tab *mapTabWidget,
	closePanel func(),
	tooltips *widgets.HoverTooltipManager,
) *mapLayersPanel {
	p := &mapLayersPanel{tab: tab}
	p.ExtendBaseWidget(p)

	button := func(label string, action func()) *chatButton {
		b := newChatButton(label, chatButtonLook{}, func(fyne.Focusable) {
			action()
			p.sync()
		})
		b.onEscape = closePanel

		return b
	}
	var choices []fyne.CanvasObject
	for _, choice := range mapConnectionChoices {
		b := button(choice.text, func() {
			tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Connections = choice.value })
		})
		p.connections = append(p.connections, b)
		choices = append(choices, b)
	}
	p.waypoints = button("Waypoints", func() {
		tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Waypoints = !l.Waypoints })
	})
	p.activity = button("Packet activity", func() {
		tab.changeMapLayers(func(l *config.MapLayersConfig) { l.Activity = !l.Activity })
	})

	if tab.wp.ui != nil {
		p.add = button("Add waypoint at center", func() {
			closePanel()
			tab.addWaypointAtCenter()
		})
		p.add.SetLook(chatButtonLook{
			Text: "Add waypoint at center", Glyph: resources.GlyphPlus, Leading: true,
			Size: fyne.NewSize(0, mapButtonSize), Color: widgets.WindowColorText,
		})
	}
	small := func(text string) *themedText {
		line := newThemedText(text, widgets.WindowColorMuted)
		line.SizeOffset = -1

		return line
	}
	title := small("Connections")
	mark := newExperimentalMark(RuntimeDependencies{tooltips: tooltips}, experimentalConnections)
	mark.onEscape = closePanel
	choices = append(choices, mark)
	rows := container.New(layout.NewCustomPaddedVBoxLayout(mapLayersGap),
		title,
		container.New(layout.NewCustomPaddedHBoxLayout(mapLayersGap), choices...),
		// Two lines of their own, as a wrapped label would not set the panel's width.
		container.New(layout.NewCustomPaddedVBoxLayout(0),
			small("Without Neighbor Info on your node, MeshGo"),
			small("shows only what it hears and traceroutes."),
		),
		p.waypoints,
		p.activity,
	)
	if p.add != nil {
		rows.Add(p.add)
	}
	p.content = container.New(layout.NewCustomPaddedLayout(
		mapLayersFocusRoom, mapLayersFocusRoom, mapLayersFocusRoom, mapLayersFocusRoom), rows)
	p.sync()

	return p
}

// sync shows on the buttons what is switched on.
func (p *mapLayersPanel) sync() {
	layers := p.tab.layers
	for i, choice := range mapConnectionChoices {
		look := chatButtonLook{
			Text: choice.text, Size: fyne.NewSize(0, mapButtonSize),
			Color: widgets.WindowColorText, Border: widgets.WindowColorDivider,
		}
		label := choice.text
		if layers.Connections == choice.value {
			look.Color, look.Fill, look.Border = widgets.ChatColorSendIcon, widgets.ChatColorSend, ""
			label += ", selected"
		}
		p.connections[i].SetLook(look)
		p.connections[i].SetLabel("Connections: " + label)
	}
	for _, s := range []struct {
		button *chatButton
		text   string
		on     bool
	}{
		{p.waypoints, "Waypoints", layers.Waypoints},
		{p.activity, "Packet activity", layers.Activity},
	} {
		look := chatButtonLook{
			Text: s.text, Glyph: resources.GlyphBoxEmpty, Leading: true,
			Size: fyne.NewSize(0, mapButtonSize), Color: widgets.WindowColorText,
		}
		state := "off"
		if s.on {
			look.Glyph, state = resources.GlyphBoxChecked, "on"
		}
		s.button.SetLook(look)
		s.button.SetLabel(s.text + ": " + state)
	}
}

func (p *mapLayersPanel) buttons() []*chatButton {
	buttons := append([]*chatButton{p.waypoints, p.activity}, p.connections...)
	if p.add != nil {
		buttons = append(buttons, p.add)
	}

	return buttons
}

func (p *mapLayersPanel) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(p.content)
}

// MouseDown and MouseUp are for Fyne to send the release of a drag here, so that
// it leaves the button pressed for DragEnd.
func (p *mapLayersPanel) MouseDown(*desktop.MouseEvent) {}

func (p *mapLayersPanel) MouseUp(*desktop.MouseEvent) {}

// Dragged takes the drag which Fyne makes of a click which moves a little.
func (p *mapLayersPanel) Dragged(*fyne.DragEvent) {}

func (p *mapLayersPanel) DragEnd() {
	for _, button := range p.buttons() {
		button.clickAfterDrag()
	}
}
