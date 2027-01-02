package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func TestExperimentalFeatureAppliesTo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		systems []string
		want    bool
	}{
		{name: "everywhere", want: true},
		{name: "this system", systems: []string{"windows", "linux"}, want: true},
		{name: "another system", systems: []string{"windows"}},
	} {
		if got := (experimentalFeature{systems: tc.systems}).appliesTo("linux"); got != tc.want {
			t.Errorf("%s: got %t", tc.name, got)
		}
	}
}

func TestExperimentalFeaturesCanBeShown(t *testing.T) {
	for _, feature := range []experimentalFeature{
		experimentalWindowsBluetooth,
		experimentalMQTTProxy,
		experimentalLANSearch,
		experimentalProfiles,
		experimentalPacketAuthenticity,
		experimentalConnections,
	} {
		if feature.status == "" {
			t.Errorf("a feature of %v has no text", feature.systems)
		}
	}
	if chatEmojiResource(experimentalMarkEmoji) == nil {
		t.Fatal("expected the emoji font to have the picture")
	}
}

// marksIn lists the marks below root.
func marksIn(root fyne.CanvasObject) []*experimentalMark {
	var marks []*experimentalMark
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		if mark, ok := object.(*experimentalMark); ok {
			marks = append(marks, mark)
		}

		return false
	})

	return marks
}

// mustFindMarkBeside gives the mark which follows the control in its container.
func mustFindMarkBeside(t *testing.T, root, control fyne.CanvasObject) *experimentalMark {
	t.Helper()
	var found *experimentalMark
	walkCanvasObjects(root, func(object fyne.CanvasObject) bool {
		row, ok := object.(*fyne.Container)
		if !ok {
			return false
		}
		at := slices.Index(row.Objects, control)
		if at < 0 {
			return false
		}
		for _, next := range row.Objects[at+1:] {
			if mark, ok := next.(*experimentalMark); ok {
				found = mark
			}
		}

		return found != nil
	})
	if found == nil {
		t.Fatal("no mark beside the control")
	}

	return found
}

func experimentalSettingsTab(t *testing.T, goos string) *settingsTabWidget {
	t.Helper()
	fynetest.NewTempApp(t)
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportBluetooth
	// Behind the testing flag the row also has the button for the system settings.
	cfg.Connection.BluetoothTestingEnabled = true

	return newSettingsTab(RuntimeDependencies{
		Data:     DataDependencies{Config: cfg},
		Platform: PlatformDependencies{OS: goos},
	}, widget.NewLabel(""))
}

func TestExperimentalBluetoothMarkDependsOnTheSystem(t *testing.T) {
	for goos, want := range map[string]bool{"windows": true, "linux": false} {
		tab := experimentalSettingsTab(t, goos)
		// The mark comes after both buttons.
		mark := mustFindMarkBeside(t, tab, mustFindButtonByText(t, tab, openBluetoothSettingsText))
		if mark.Visible() != want {
			t.Errorf("%s: visible %t, want %t", goos, mark.Visible(), want)
		}
	}
}

func TestExperimentalMarksAreBesideTheirControls(t *testing.T) {
	nodePage := func(build func(RuntimeDependencies, *nodeSettingsSaveGate) (fyne.CanvasObject, func())) fyne.CanvasObject {
		page, _ := build(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}), nil)

		return page
	}
	for _, tc := range []struct {
		name   string
		status string
		find   func(t *testing.T) *experimentalMark
	}{
		{
			name:   "Bluetooth",
			status: "Bluetooth on Windows hasn't been tested with real hardware yet.",
			find: func(t *testing.T) *experimentalMark {
				tab := experimentalSettingsTab(t, "windows")

				return mustFindMarkBeside(t, tab, mustFindButtonByText(t, tab, "Choose node..."))
			},
		},
		{
			name:   "MQTT proxy in the app settings",
			status: "MeshGo's MQTT proxy is an experimental implementation.",
			find: func(t *testing.T) *experimentalMark {
				tab := experimentalSettingsTab(t, "linux")

				return mustFindMarkBeside(t, tab, mustFindCheckByText(t, tab, "Allow proxying MQTT for the node"))
			},
		},
		{
			name:   "MQTT proxy in the node settings",
			status: "MeshGo's MQTT proxy is an experimental implementation.",
			find: func(t *testing.T) *experimentalMark {
				fynetest.NewTempApp(t)
				page := nodePage(newNodeMQTTSettingsPage)

				row, ok := mustFindFormItem(t, page, "Proxy to client enabled").Widget.(*fyne.Container)
				if !ok {
					t.Fatal("expected the checkbox and its mark")
				}

				return mustFindMarkBeside(t, page, row.Objects[0])
			},
		},
		{
			name:   "LAN search",
			status: "The network search is an experimental implementation.",
			find: func(t *testing.T) *experimentalMark {
				tab := experimentalSettingsTab(t, "linux")

				return mustFindMarkBeside(t, tab, mustFindButtonByText(t, tab, findLANNodeText))
			},
		},
		{
			name:   "profiles",
			status: "Profile import and export is an experimental implementation.",
			find: func(t *testing.T) *experimentalMark {
				fynetest.NewTempApp(t)
				page := newNodeImportExportPage(newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{}))

				return mustFindMarkBeside(t, page, mustFindLabelByPrefix(t, page, "Node settings profile"))
			},
		},
		{
			name:   "packet authenticity",
			status: "Packet authenticity is an experimental implementation.",
			find: func(t *testing.T) *experimentalMark {
				fynetest.NewTempApp(t)
				page := nodePage(newNodeSecuritySettingsPage)
				item, ok := mustFindFormItem(t, page, "Packet authenticity").Widget.(*fyne.Container)
				if !ok || len(item.Objects) != 2 {
					t.Fatal("expected the field and its mark")
				}
				side, ok := item.Objects[1].(*fyne.Container)
				if !ok || len(marksIn(side)) != 1 {
					t.Fatal("expected the mark right of the field")
				}

				return marksIn(side)[0]
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mark := tc.find(t)
			if !mark.Visible() {
				t.Error("expected a visible mark")
			}
			if label := mark.AccessibilityLabel(); !strings.Contains(label, tc.status) {
				t.Errorf("unexpected label %q", label)
			}
		})
	}
}

type experimentalTimer struct {
	wait    time.Duration
	done    func()
	stopped bool
}

// useExperimentalTimers records the idle timers instead of starting them.
func useExperimentalTimers(t *testing.T) *[]*experimentalTimer {
	t.Helper()
	previous := widgets.StartIdleTimer
	t.Cleanup(func() { widgets.StartIdleTimer = previous })
	timers := &[]*experimentalTimer{}
	widgets.StartIdleTimer = func(wait time.Duration, done func()) func() {
		timer := &experimentalTimer{wait: wait, done: done}
		*timers = append(*timers, timer)

		return func() { timer.stopped = true }
	}

	return timers
}

type experimentalMarkFixture struct {
	mark   *experimentalMark
	check  *widget.Check
	window fyne.Window
	layer  *fyne.Container
	timers *[]*experimentalTimer
}

func newExperimentalMarkFixture(t *testing.T) *experimentalMarkFixture {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	refreshFyneCacheClock()

	f := &experimentalMarkFixture{
		check:  widget.NewCheck("Turn on", nil),
		layer:  container.NewWithoutLayout(),
		timers: useExperimentalTimers(t),
	}
	f.mark = newExperimentalMark(
		RuntimeDependencies{tooltips: widgets.NewHoverTooltipManager(f.layer)}, experimentalMQTTProxy,
	)
	f.window = fynetest.NewTempWindow(t, container.NewStack(
		container.NewVBox(container.NewHBox(f.check, f.mark)), f.layer,
	))
	f.window.Resize(fyne.NewSize(600, 400))

	return f
}

// open tells whether the tooltip is shown with its timer running.
func (f *experimentalMarkFixture) open(t *testing.T, want bool) {
	t.Helper()
	if got := len(f.layer.Objects) == 1; got != want {
		t.Fatalf("tooltip open: %t, want %t", got, want)
	}
	if !want {
		return
	}
	if len(*f.timers) == 0 {
		t.Fatal("expected a timer for the tooltip")
	}
	last := (*f.timers)[len(*f.timers)-1]
	if last.stopped || last.wait != 15*time.Second {
		t.Fatalf("expected a running timer of 15 s, got %v, stopped %t", last.wait, last.stopped)
	}
}

func (f *experimentalMarkFixture) expire() { (*f.timers)[len(*f.timers)-1].done() }

func TestExperimentalMarkTooltipOnHover(t *testing.T) {
	f := newExperimentalMarkFixture(t)
	event := &desktop.MouseEvent{}

	f.mark.MouseIn(event)
	f.open(t, true)
	shown := strings.Join(renderedTexts(f.layer), " ")
	for _, want := range []string{
		"Experimental", experimentalMQTTProxy.status, "It may not work as expected.", `turn on "Log to file"`,
		"press Save.", "open the Source link in App > About.",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("no %q in %q", want, shown)
		}
	}
	// A changed log level applies at once.
	if strings.Contains(shown, "restart") {
		t.Errorf("a restart is still advised: %q", shown)
	}
	f.mark.MouseMoved(event)
	f.open(t, true)

	f.expire()
	f.open(t, false)
	f.mark.MouseMoved(event)
	f.open(t, true)

	f.mark.MouseOut()
	f.open(t, false)
}

func TestExperimentalMarkTooltipOnFocus(t *testing.T) {
	f := newExperimentalMarkFixture(t)
	ring := func() float32 {
		return fynetest.WidgetRenderer(f.mark).(*experimentalMarkRenderer).ring.StrokeWidth
	}
	if got := ring(); got != 0 {
		t.Fatalf("a focus ring without the focus: %v", got)
	}

	f.window.Canvas().Focus(f.mark)
	f.open(t, true)
	if got := ring(); got != 2 {
		t.Fatalf("focus ring of width %v, want 2", got)
	}
	f.expire()
	f.open(t, false)

	f.window.Canvas().Unfocus()
	f.window.Canvas().Focus(f.mark)
	f.mark.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	f.open(t, false)

	f.window.Canvas().Unfocus()
	f.window.Canvas().Focus(f.mark)
	// The pointer comes and goes while the focus stays.
	f.mark.MouseIn(&desktop.MouseEvent{})
	f.mark.MouseOut()
	f.open(t, true)
	f.mark.MouseIn(&desktop.MouseEvent{})
	f.window.Canvas().Unfocus()
	if got := ring(); got != 0 {
		t.Fatalf("the focus ring stayed: %v", got)
	}
	f.open(t, true)
	f.mark.MouseOut()
	f.open(t, false)
}

func TestExperimentalMarkBesideADisabledControl(t *testing.T) {
	f := newExperimentalMarkFixture(t)
	f.check.Disable()
	position := fyne.CurrentApp().Driver().AbsolutePositionForObject(f.mark)

	fynetest.MoveMouse(f.window.Canvas(), position.AddXY(f.mark.Size().Width/2, f.mark.Size().Height/2))

	f.open(t, true)
}

func TestExperimentalMarkHideClosesTheTooltip(t *testing.T) {
	f := newExperimentalMarkFixture(t)
	f.window.Canvas().Focus(f.mark)

	f.mark.Hide()

	f.open(t, false)
	if f.window.Canvas().Focused() != nil {
		t.Fatal("expected the hidden mark to give up the focus")
	}
}

// The tooltip lies in a layer of the window, so it doesn't scroll with its mark.
func TestScrollingASettingsPageClosesTheTooltipOfItsMark(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	for name, build := range map[string]func(RuntimeDependencies) fyne.CanvasObject{
		"app settings": func(dep RuntimeDependencies) fyne.CanvasObject {
			return newSettingsSubTabPage(dep.tooltips, newMQTTProxySettings(dep, true, scheduleOnUI).content)
		},
		"node settings": func(dep RuntimeDependencies) fyne.CanvasObject {
			page, _ := newNodeSecuritySettingsPage(dep, nil)

			return page
		},
	} {
		t.Run(name, func(t *testing.T) {
			fynetest.NewTempApp(t)
			useExperimentalTimers(t)
			layer := container.NewWithoutLayout()
			dep := newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{})
			dep.tooltips = widgets.NewHoverTooltipManager(layer)
			page := build(dep)
			window := fynetest.NewTempWindow(t, container.NewStack(page, layer))
			window.Resize(fyne.NewSize(600, 200))
			var scroll *container.Scroll
			walkRenderedObjects(page, func(object fyne.CanvasObject) {
				if found, ok := object.(*container.Scroll); ok && scroll == nil {
					scroll = found
				}
			})
			if scroll == nil {
				t.Fatal("the page doesn't scroll")
			}
			mark := marksIn(scroll.Content)[0]
			mark.MouseIn(&desktop.MouseEvent{})
			if len(layer.Objects) != 1 {
				t.Fatal("expected the tooltip")
			}

			scroll.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, -20)})

			if scroll.Offset.Y == 0 {
				t.Fatal("expected the page to scroll")
			}
			if len(layer.Objects) != 0 {
				t.Fatal("the tooltip stayed where the mark was")
			}
			mark.MouseMoved(&desktop.MouseEvent{})
			if len(layer.Objects) != 1 {
				t.Fatal("expected the tooltip again once the pointer moves on the mark")
			}
		})
	}
}

func TestExperimentalMarkSize(t *testing.T) {
	f := newExperimentalMarkFixture(t)

	if got, want := f.mark.MinSize().Height, widget.NewButton("A", nil).MinSize().Height; got != want {
		t.Errorf("height %v, want that of a button, %v", got, want)
	}
	if got := f.mark.MinSize().Width; got < 18 || got > 18+4*theme.Padding() {
		t.Errorf("unexpected width %v", got)
	}
}

func TestExperimentalMarkWithoutTooltips(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	fynetest.NewTempApp(t)
	mark := newExperimentalMark(RuntimeDependencies{}, experimentalMQTTProxy)
	_ = fynetest.NewTempWindow(t, mark)

	mark.MouseIn(&desktop.MouseEvent{})
	mark.MouseMoved(&desktop.MouseEvent{})
	mark.FocusGained()
	mark.TypedKey(&fyne.KeyEvent{Name: fyne.KeyEscape})
	mark.FocusLost()
	mark.MouseOut()
	mark.Hide()
}

func TestMainViewShowsTheTooltipOfAnExperimentalMark(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	stopIdleTimersAtEnd(t)
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	window := app.NewWindow("main")
	view := buildMainView(
		bootstrapDeps(t), window, theme.VariantDark, busmsg.ConnectionStatus{}, fyneupdate.SelfUpdate{Disabled: true},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("App")
	var settings *settingsTabWidget
	walkCanvasObjects(view.rightStack, func(object fyne.CanvasObject) bool {
		settings, _ = object.(*settingsTabWidget)

		return settings != nil
	})
	if settings == nil {
		t.Fatal("no app settings")
	}
	mustSelectAppTabByText(t, settings, "MQTT")
	mark := mustFindMarkBeside(t, settings, mustFindCheckByText(t, settings, "Allow proxying MQTT for the node"))
	position := app.Driver().AbsolutePositionForObject(mark)

	fynetest.MoveMouse(window.Canvas(), position.AddXY(mark.Size().Width/2, mark.Size().Height/2))

	layers := view.root.(*fyne.Container).Objects
	tooltips := layers[len(layers)-1].(*fyne.Container)
	if len(tooltips.Objects) != 1 || !strings.Contains(strings.Join(renderedTexts(tooltips), " "), "Experimental") {
		t.Fatal("expected the tooltip in the window's layer")
	}
}

// The page's vertical scroll bar lies over its right edge and takes the hover.
func TestMainViewKeepsTheAuthenticityMarkClearOfTheScrollBar(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	ui := useQueuedUI(t)
	app := fyne.CurrentApp()
	window := app.NewWindow("main")
	dep := newNodeSettingsRuntimeDeps(&nodeSettingsActionSpy{})
	data := bootstrapDeps(t).Data
	dep.Data.Config, dep.Data.Paths = data.Config, data.Paths
	dep.Data.ChatStore, dep.Data.NodeStore = data.ChatStore, data.NodeStore
	view := buildMainView(
		dep, window, theme.VariantDark, busmsg.ConnectionStatus{}, fyneupdate.SelfUpdate{Disabled: true},
	)
	view.mount(window)
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	view.sidebar.SwitchTab("Node")
	var node fyne.CanvasObject
	for _, tab := range view.rightStack.Objects {
		if tab.Visible() {
			node = tab
		}
	}
	mustSelectAppTabByText(t, node, "Radio configuration")
	mustSelectAppTabByText(t, node, "Security")
	ui.waitFor(t, func() bool { return hasLabelText(node, "Reloaded security settings from device.") })
	var mark *experimentalMark
	for _, candidate := range marksIn(node) {
		if candidate.feature.status == experimentalPacketAuthenticity.status {
			mark = candidate
		}
	}
	if mark == nil {
		t.Fatal("no mark on the page")
	}
	position := app.Driver().AbsolutePositionForObject(mark)

	fynetest.MoveMouse(window.Canvas(), position.AddXY(mark.Size().Width*3/4, mark.Size().Height/2))

	layers := view.root.(*fyne.Container).Objects
	if tooltips := layers[len(layers)-1].(*fyne.Container); len(tooltips.Objects) != 1 {
		t.Fatalf("no tooltip at the right part of the mark, which is at %v", position)
	}
}
