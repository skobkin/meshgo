package ui

import (
	"image/color"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type onShowCanvasObject struct {
	fyne.CanvasObject
	showCalls int
}

func (o *onShowCanvasObject) OnShow() {
	o.showCalls++
}

func TestBuildSidebarLayoutSwitchesTabsAndCallsOnShow(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	chatsTab := widget.NewLabel("Chats")
	nodesTab := &onShowCanvasObject{CanvasObject: widget.NewLabel("Nodes")}
	updateButton := widgets.NewIconNavButton(nil, nil)

	tabContent := map[string]fyne.CanvasObject{
		"Chats": chatsTab,
		"Nodes": nodesTab,
	}
	order := []string{"Chats", "Nodes"}
	tabIcons := map[string]resources.UIIcon{
		"Chats": resources.UIIconChats,
		"Nodes": resources.UIIconNodes,
	}

	layout := buildSidebarLayout(
		theme.VariantLight,
		tabContent,
		order,
		tabIcons,
		updateButton,
	)

	if layout.left == nil || layout.rightStack == nil {
		t.Fatalf("expected sidebar containers to be initialized")
	}
	if !chatsTab.Visible() {
		t.Fatalf("expected first tab to be visible")
	}
	if nodesTab.Visible() {
		t.Fatalf("expected inactive tab to be hidden")
	}

	layout.nav["Nodes"].Tapped(nil)

	if chatsTab.Visible() {
		t.Fatalf("expected previous tab to be hidden after switch")
	}
	if !nodesTab.Visible() {
		t.Fatalf("expected selected tab to be visible")
	}
	if nodesTab.showCalls != 1 {
		t.Fatalf("expected OnShow to be called once, got %d", nodesTab.showCalls)
	}

	layout.applyTheme(theme.VariantDark)
}

func TestSidebarLayoutSwitchTab_SwitchesProgrammatically(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	chatsTab := widget.NewLabel("Chats")
	nodesTab := &onShowCanvasObject{CanvasObject: widget.NewLabel("Nodes")}
	updateButton := widgets.NewIconNavButton(nil, nil)

	layout := buildSidebarLayout(
		theme.VariantLight,
		map[string]fyne.CanvasObject{
			"Chats": chatsTab,
			"Nodes": nodesTab,
		},
		[]string{"Chats", "Nodes"},
		map[string]resources.UIIcon{
			"Chats": resources.UIIconChats,
			"Nodes": resources.UIIconNodes,
		},
		updateButton,
	)

	layout.SwitchTab("Nodes")

	if chatsTab.Visible() {
		t.Fatalf("expected chats tab to be hidden after programmatic switch")
	}
	if !nodesTab.Visible() {
		t.Fatalf("expected nodes tab to be visible after programmatic switch")
	}
	if nodesTab.showCalls != 1 {
		t.Fatalf("expected OnShow to be called once, got %d", nodesTab.showCalls)
	}
}

var (
	sidebarTabs  = []string{"Chats", "Nodes", "Map", "Node", "App"}
	sidebarIcons = map[string]resources.UIIcon{
		"Chats": resources.UIIconChats,
		"Nodes": resources.UIIconNodes,
		"Map":   resources.UIIconMap,
		"Node":  resources.UIIconNodeSettings,
		"App":   resources.UIIconAppSettings,
	}
)

func availableUpdate(version string) updates.Result {
	return updates.Result{
		CurrentVersion: "0.6.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: version},
	}
}

type sidebarFixture struct {
	layout  sidebarLayout
	window  fyne.Window
	update  *updateIndicator
	outside *widget.Entry
	entries map[string]*widget.Entry
	tabs    map[string]*fyne.Container
	tips    *fyne.Container
}

func newSidebarFixture(t *testing.T) sidebarFixture {
	t.Helper()
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	f := sidebarFixture{
		update:  newUpdateIndicator(theme.VariantDark, false, nil),
		outside: widget.NewEntry(),
		entries: map[string]*widget.Entry{},
		tabs:    map[string]*fyne.Container{},
		tips:    container.NewWithoutLayout(),
	}
	content := map[string]fyne.CanvasObject{}
	for _, name := range sidebarTabs {
		f.entries[name] = widget.NewEntry()
		// Nested, as real tabs are.
		f.tabs[name] = container.NewVBox(f.entries[name])
		content[name] = f.tabs[name]
	}
	f.layout = buildSidebarLayout(
		theme.VariantDark, content, sidebarTabs, sidebarIcons, f.update.Button(),
	)
	f.window = fynetest.NewTempWindow(t, container.NewStack(
		container.NewBorder(f.outside, nil, f.layout.left, nil, f.layout.rightStack),
		f.tips,
	))
	f.window.SetPadded(false)
	f.window.Resize(fyne.NewSize(1000, 700))

	return f
}

func (f sidebarFixture) focus(o fyne.Focusable) { f.window.Canvas().Focus(o) }

func (f sidebarFixture) focused() fyne.Focusable { return f.window.Canvas().Focused() }

func TestSidebarGeometry(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := newSidebarFixture(t)

	if width := f.layout.left.Size().Width; width != 61 {
		t.Fatalf("expected a 61 unit sidebar, got %v", width)
	}
	// The window content starts below the field kept outside the tabs.
	for i, name := range sidebarTabs {
		button := f.layout.nav[name]
		want := fyne.NewPos(7, 11+float32(i)*51)
		if button.Position() != want || button.Size() != fyne.NewSquareSize(46) {
			t.Fatalf("%s: got %v %v, want %v", name, button.Position(), button.Size(), want)
		}
	}
}

func TestSidebarAccessibleNamesAndSelectedIcons(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	content := map[string]fyne.CanvasObject{}
	for _, name := range sidebarTabs {
		content[name] = widget.NewLabel(name)
	}
	layout := buildSidebarLayout(
		theme.VariantDark, content, sidebarTabs, sidebarIcons,
		widgets.NewIconNavButton(nil, nil),
	)

	names := map[string]string{
		"Chats": "Chats", "Nodes": "Nodes", "Map": "Map", "Node": "Node settings", "App": "App settings",
	}
	for internal, want := range names {
		if got := layout.nav[internal].AccessibilityLabel(); got != want {
			t.Fatalf("%s: accessible name %q, want %q", internal, got, want)
		}
	}

	assertIcon := func(name string, icon resources.UIIcon, variant fyne.ThemeVariant) {
		t.Helper()
		if got, want := layout.nav[name].Icon(), resources.UIIconResource(icon, variant); got != want {
			t.Fatalf("%s: icon %s, want %s", name, got.Name(), want.Name())
		}
	}
	assertIcon("Chats", resources.UIIconChatsSelected, theme.VariantDark)
	assertIcon("Map", resources.UIIconMap, theme.VariantDark)

	layout.SwitchTab("Map")
	assertIcon("Chats", resources.UIIconChats, theme.VariantDark)
	assertIcon("Map", resources.UIIconMapSelected, theme.VariantDark)

	layout.applyTheme(theme.VariantLight)
	assertIcon("Chats", resources.UIIconChats, theme.VariantLight)
	assertIcon("Map", resources.UIIconMapSelected, theme.VariantLight)

	layout.SwitchTab("App")
	assertIcon("Map", resources.UIIconMap, theme.VariantLight)
	assertIcon("App", resources.UIIconAppSettingsSelected, theme.VariantLight)
}

func TestSidebarKeyboardSwitchesButFocusDoesNot(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := newSidebarFixture(t)
	button := f.layout.nav["Nodes"]

	f.focus(button)
	if !f.tabs["Chats"].Visible() || f.tabs["Nodes"].Visible() {
		t.Fatal("focus alone must not switch tabs")
	}

	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	if !f.tabs["Nodes"].Visible() {
		t.Fatal("expected Enter to switch")
	}
	if f.focused() != button {
		t.Fatalf("expected the nav button to keep focus, got %T", f.focused())
	}
}

func TestSidebarSwitchClearsFocusOnlyInsideHiddenTab(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := newSidebarFixture(t)

	f.focus(f.entries["Chats"])
	f.layout.SwitchTab("Nodes")
	if f.focused() != nil {
		t.Fatalf("expected focus to leave the hidden tab, got %T", f.focused())
	}

	f.focus(f.entries["Nodes"])
	fynetest.Tap(f.layout.nav["Map"])
	if f.focused() != nil {
		t.Fatalf("expected a click to leave nothing hidden focused, got %T", f.focused())
	}

	f.focus(f.layout.nav["App"])
	f.layout.SwitchTab("Chats")
	if f.focused() != f.layout.nav["App"] {
		t.Fatalf("expected the nav button to keep focus, got %T", f.focused())
	}

	f.focus(f.outside)
	f.layout.SwitchTab("Nodes")
	if f.focused() != f.outside {
		t.Fatalf("expected outside focus to stay, got %T", f.focused())
	}

	f.focus(f.entries["Nodes"])
	f.layout.SwitchTab("Nodes")
	if f.focused() != f.entries["Nodes"] {
		t.Fatal("expected selecting the current tab to do nothing")
	}

	dialogEntry := widget.NewEntry()
	popup := widget.NewModalPopUp(dialogEntry, f.window.Canvas())
	popup.Show()
	f.focus(dialogEntry)
	f.layout.SwitchTab("Map")
	if f.focused() != dialogEntry {
		t.Fatalf("expected the overlay's focus to stay, got %T", f.focused())
	}
}

func TestSidebarCallsOnShowOncePerSwitch(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	nodes := &onShowCanvasObject{CanvasObject: widget.NewLabel("Nodes")}
	layout := buildSidebarLayout(
		theme.VariantDark,
		map[string]fyne.CanvasObject{"Chats": widget.NewLabel("Chats"), "Nodes": nodes},
		[]string{"Chats", "Nodes"},
		sidebarIcons,
		widgets.NewIconNavButton(nil, nil),
	)

	layout.nav["Nodes"].Tapped(nil)
	layout.nav["Nodes"].Tapped(nil)
	layout.nav["Nodes"].TypedKey(&fyne.KeyEvent{Name: fyne.KeySpace})
	layout.SwitchTab("Nodes")
	if nodes.showCalls != 1 {
		t.Fatalf("expected one OnShow, got %d", nodes.showCalls)
	}

	layout.SwitchTab("Chats")
	layout.SwitchTab("Nodes")
	if nodes.showCalls != 2 {
		t.Fatalf("expected a second OnShow, got %d", nodes.showCalls)
	}
}

func TestSidebarTooltips(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := newSidebarFixture(t)
	tooltips := widgets.NewHoverTooltipManager(f.tips)
	f.layout.SetTooltips(tooltips)
	button := f.layout.nav["Node"]
	assertTip := func(want string) {
		t.Helper()
		var got []string
		for _, object := range f.tips.Objects {
			for _, drawn := range fynetest.LaidOutObjects(object) {
				if label, ok := drawn.(*widget.Label); ok {
					got = append(got, label.Text)
				}
			}
		}
		if strings.Join(got, "|") != want {
			t.Fatalf("tooltip %q, want %q", strings.Join(got, "|"), want)
		}
	}

	button.MouseIn(nil)
	assertTip("Node settings")
	button.MouseOut()
	assertTip("")

	f.focus(button)
	assertTip("Node settings")
	f.focus(f.outside)
	assertTip("")

	f.focus(button)
	button.TypedKey(&fyne.KeyEvent{Name: fyne.KeyReturn})
	assertTip("")

	// The tooltip stays while the pointer or the focus is left on the button.
	f.focus(f.outside)
	f.focus(button)
	button.MouseIn(nil)
	button.MouseOut()
	assertTip("Node settings")
	button.MouseIn(nil)
	f.focus(f.outside)
	assertTip("Node settings")
	button.MouseOut()
	assertTip("")

	// A move brings an expired tooltip back, but not one closed by a click.
	button.MouseIn(nil)
	tooltips.Expire()
	assertTip("")
	button.MouseMoved(nil)
	assertTip("Node settings")
	button.Tapped(nil)
	button.MouseMoved(nil)
	assertTip("")
	button.MouseOut()

	// Another button's focus tooltip doesn't make the expired one forgotten.
	button.MouseIn(nil)
	tooltips.Expire()
	f.focus(f.layout.nav["Map"])
	f.focus(f.outside)
	assertTip("")
	button.MouseMoved(nil)
	assertTip("Node settings")
	button.MouseOut()
	assertTip("")

	f.focus(button)
	f.layout.applyTheme(theme.VariantDark)
	assertTip("")

	f.update.ApplySnapshot(availableUpdate("0.7.0"))
	f.layout.left.Refresh()
	f.focus(f.update.Button())
	assertTip("Update available: 0.7.0")
	bubble := f.tips.Objects[0]
	if right := f.update.Button().Position().X + f.update.Button().Size().Width; bubble.Position().X < right {
		t.Fatalf("expected the tooltip beside the button, got x=%v, button ends at %v", bubble.Position().X, right)
	}
	f.layout.applyTheme(theme.VariantLight)
	assertTip("")
	f.focus(f.outside)
	f.focus(f.update.Button())
	f.update.ApplySnapshot(updates.Result{Status: updates.StatusUpToDate})
	assertTip("")
	if f.focused() != nil {
		t.Fatalf("expected the hidden update button to drop focus, got %T", f.focused())
	}
}

func TestSidebarUpdateButtonKeepsWidth(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := newSidebarFixture(t)
	hidden := f.layout.left.MinSize()

	// No Refresh: the button has to be in place as soon as it is shown.
	f.update.ApplySnapshot(availableUpdate(strings.Repeat("9.", 80) + "0-very-long-prerelease"))

	shown := f.layout.left.MinSize()
	if shown.Width != 61 || hidden.Width != 61 {
		t.Fatalf("expected a 61 unit sidebar, got %v and %v", hidden, shown)
	}
	if shown.Height != hidden.Height+51 {
		t.Fatalf("expected room for the button only while shown: %v, %v", hidden, shown)
	}
	button := f.update.Button()
	want := fyne.NewPos(7, f.layout.left.Size().Height-14-46)
	if button.Position() != want || button.Size() != fyne.NewSquareSize(46) {
		t.Fatalf("unexpected update button geometry %v %v, want %v", button.Position(), button.Size(), want)
	}
}

func TestSidebarSurfaceColors(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	for _, background := range []color.Color{color.Black, color.White} {
		app.Settings().SetTheme(backgroundTheme{Theme: theme.DefaultTheme(), background: background})
		surface := newSidebarSurface()
		renderer := fynetest.WidgetRenderer(surface)
		renderer.Refresh()

		for i, name := range []fyne.ThemeColorName{widgets.WindowColorSidebar, widgets.WindowColorDivider} {
			want, _ := widgets.WindowColor(surface.Theme(), name)
			rect, ok := renderer.Objects()[i].(*canvas.Rectangle)
			if !ok || rect.FillColor != want {
				t.Fatalf("%s: got %v, want %v", name, renderer.Objects()[i], want)
			}
		}
	}
}

type backgroundTheme struct {
	fyne.Theme
	background color.Color
}

func (t backgroundTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNameBackground {
		return t.background
	}

	return t.Theme.Color(name, variant)
}

func TestSidebarTooltipIdleTime(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	f := newSidebarFixture(t)
	tooltips := widgets.NewHoverTooltipManager(f.tips)
	f.layout.SetTooltips(tooltips)
	button := f.layout.nav["Node"]
	synctest.Test(t, func(t *testing.T) {
		defer tooltips.Hide(nil) // stops the timer inside the bubble
		assertShown := func(want bool) {
			t.Helper()
			synctest.Wait()
			if got := len(f.tips.Objects) != 0; got != want {
				t.Fatalf("tooltip shown: %v, want %v", got, want)
			}
		}

		button.MouseIn(nil)
		time.Sleep(tooltipIdle - time.Second)
		assertShown(true)
		time.Sleep(time.Second)
		assertShown(false)

		// The focus keeps the tooltip, also with a timer running before it.
		button.MouseMoved(nil)
		f.focus(button)
		time.Sleep(time.Hour)
		assertShown(true)
		button.MouseMoved(nil)
		time.Sleep(time.Hour)
		assertShown(true)

		// Without the focus the resting pointer has the idle time again.
		f.focus(f.outside)
		time.Sleep(tooltipIdle - time.Second)
		assertShown(true)
		time.Sleep(time.Second)
		assertShown(false)
	})
}
