package ui

import (
	"slices"
	"testing"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

func layersFixture(t *testing.T, layers config.MapLayersConfig) (*mapFixture, *[]config.MapLayersConfig) {
	t.Helper()
	f := newMapFixture(t, mapFixtureOptions{})
	saved := &[]config.MapLayersConfig{}
	f.tab.setMapLayers(layers, func(l config.MapLayersConfig) { *saved = append(*saved, l) })

	return f, saved
}

// openMapLayers clicks the button and returns the panel.
func (f *mapFixture) openMapLayers() *mapLayersPanel {
	f.t.Helper()
	f.tab.controls.layers.Tapped(&fyne.PointEvent{})

	return f.layersPanel()
}

func (f *mapFixture) layersPanel() *mapLayersPanel {
	f.t.Helper()
	popup, ok := f.window.Canvas().Overlays().Top().(*chatPopup)
	if !ok {
		f.t.Fatalf("no panel, the top overlay is %T", f.window.Canvas().Overlays().Top())
	}

	return popup.frame.content.(*mapLayersPanel)
}

func (f *mapFixture) expectNoPanel() {
	f.t.Helper()
	if top := f.window.Canvas().Overlays().Top(); top != nil || f.tab.closeLayers != nil {
		f.t.Fatalf("the panel is still open: %T", top)
	}
}

func checked(b *chatButton) bool { return b.look.Glyph == resources.GlyphBoxChecked }

func TestMapLayers_PanelShowsTheSavedLayers(t *testing.T) {
	f, saved := layersFixture(t, config.MapLayersConfig{Connections: config.MapConnectionsAll, Activity: true})

	p := f.openMapLayers()

	if p.connections[2].look.Fill == "" || p.connections[0].look.Fill != "" || p.connections[1].look.Fill != "" {
		t.Fatal("All is not the marked choice")
	}
	if checked(p.waypoints) || !checked(p.activity) {
		t.Fatal("the switches don't show the saved layers")
	}
	if len(*saved) != 0 {
		t.Fatalf("saved %v without a change", *saved)
	}
}

func TestMapLayers_ASwitchIsAppliedAndSaved(t *testing.T) {
	f, saved := layersFixture(t, config.Default().UI.MapLayers)
	p := f.openMapLayers()

	p.connections[0].Tapped(&fyne.PointEvent{})
	p.waypoints.Tapped(&fyne.PointEvent{})
	p.activity.Tapped(&fyne.PointEvent{})
	// The choice which is marked already.
	p.connections[0].Tapped(&fyne.PointEvent{})

	want := []config.MapLayersConfig{
		{Connections: config.MapConnectionsOff, Waypoints: true, Activity: true},
		{Connections: config.MapConnectionsOff, Activity: true},
		{Connections: config.MapConnectionsOff},
	}
	if !slices.Equal(*saved, want) || f.tab.layers != want[2] {
		t.Fatalf("saved %+v, the map has %+v", *saved, f.tab.layers)
	}
	if p.connections[0].look.Fill == "" || checked(p.waypoints) || checked(p.activity) {
		t.Fatal("the panel shows the old layers")
	}
}

func TestMapLayers_Closes(t *testing.T) {
	f, _ := layersFixture(t, config.Default().UI.MapLayers)

	f.openMapLayers()
	// The pop-up covers the canvas, so a second click on the button is one
	// outside, like any other.
	f.window.Canvas().Overlays().Top().(*chatPopup).Tapped(&fyne.PointEvent{})
	f.expectNoPanel()

	f.openMapLayers()
	f.window.Canvas().OnTypedKey()(&fyne.KeyEvent{Name: fyne.KeyEscape})
	f.expectNoPanel()

	f.openMapLayers()
	f.tab.Hide()
	f.expectNoPanel()
}

func TestMapLayers_Keyboard(t *testing.T) {
	f, saved := layersFixture(t, config.Default().UI.MapLayers)
	c := f.window.Canvas()
	button := f.tab.controls.layers
	c.Focus(button)
	press := func(b *chatButton, key fyne.KeyName) {
		event := &fyne.KeyEvent{Name: key}
		b.KeyDown(event)
		b.TypedKey(event)
	}

	press(button, fyne.KeyReturn)
	p := f.layersPanel()
	if c.Focused() != fyne.Focusable(p.connections[0]) {
		t.Fatalf("focused %T", c.Focused())
	}
	// The experimental mark is a stop between the choices and the switches.
	c.FocusNext()
	c.FocusNext()
	c.FocusNext()
	c.FocusNext()
	if c.Focused() != fyne.Focusable(p.waypoints) {
		t.Fatalf("Tab does not reach the switches: focused %v", c.Focused())
	}
	press(p.waypoints, fyne.KeyReturn)
	if len(*saved) != 1 || (*saved)[0].Waypoints {
		t.Fatalf("saved %+v", *saved)
	}

	press(p.waypoints, fyne.KeyEscape)
	f.expectNoPanel()
	if c.Focused() != fyne.Focusable(button) {
		t.Fatalf("the focus did not come back: %T", c.Focused())
	}
}

// Fyne makes a drag of a press which moves by 2 px, and drops its click.
func TestMapLayers_ShortDragOnASwitchIsAClick(t *testing.T) {
	f, saved := layersFixture(t, config.Default().UI.MapLayers)
	p := f.openMapLayers()

	p.activity.MouseDown(primaryAt(fyne.NewPos(5, 5)))
	p.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(3, 0)})
	p.MouseUp(primaryAt(fyne.NewPos(5, 5)))
	p.DragEnd()

	if len(*saved) != 1 || (*saved)[0].Activity {
		t.Fatalf("saved %+v", *saved)
	}
}

// The button moves with the edge of the tab, and the panel would stay behind.
func TestMapLayers_AResizeClosesThePanel(t *testing.T) {
	f, _ := layersFixture(t, config.Default().UI.MapLayers)
	f.openMapLayers()

	f.tab.Refresh()
	f.layersPanel()

	f.window.Resize(fyne.NewSize(1000, 600))
	f.expectNoPanel()
}

func TestMapLayers_FocusGoesToTheMapIfItsPlaceIsGone(t *testing.T) {
	f, _ := popupFixture(t)
	c := f.window.Canvas()
	f.clickPin(popupTestNode)
	details := nodeCardOf(f.tab).details
	c.Focus(details)
	button := f.tab.controls.layers
	button.MouseDown(primaryAt(fyne.NewPos(5, 5)))
	button.MouseUp(primaryAt(fyne.NewPos(5, 5)))
	button.Tapped(&fyne.PointEvent{})
	f.layersPanel()

	f.tab.showNodes(nil)
	f.tab.hideLayers()

	if c.Focused() != fyne.Focusable(f.tab.input) {
		t.Fatalf("focused %T", c.Focused())
	}
}
