package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"

	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// trayRun is the running UI of an app with a tray icon.
type trayRun struct {
	t      *testing.T
	tray   *trayAppSpy
	window *windowSpy
	header *windowHeader
	clock  *pulseTestClock
}

func (r trayRun) close() { r.window.closeIntercept() }

func (r trayRun) tapTray() { r.tray.trayTapped() }

// send handles node data of that time and tells whether a pulse runs.
func (r trayRun) send(at time.Time) bool {
	r.header.Pulse(busmsg.PacketActivity{Kind: busmsg.ActivityNodeData, At: at})

	return r.header.pulses[headerPulseNode].animation != nil
}

// assertPulses lets the spacing of the pulses pass and expects a new event to
// start one, or not to.
func (r trayRun) assertPulses(want bool) {
	r.t.Helper()
	r.header.endPulses()
	r.clock.pass(time.Second)
	if got := r.send(r.clock.at); got != want {
		r.t.Fatalf("expected pulsing %t, got %t", want, got)
	}
}

type trayRunApp struct {
	*trayAppSpy
	run func()
}

func (a trayRunApp) Run() { a.run() }

// runWithTray runs the app as it is wired, with script instead of its loop.
func runWithTray(t *testing.T, startHidden bool, setup selfUpdateSetup, script func(r trayRun)) {
	t.Helper()
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}
	stubSelfUpdate(t, setup)

	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	windows := &appRunWindowSpy{App: base}
	tray := &trayAppSpy{App: windows}

	previousTapped := setTrayTapped
	setTrayTapped = func(tapped func()) { tray.trayTapped = tapped }
	t.Cleanup(func() { setTrayTapped = previousTapped })

	previousCurrent := fyne.CurrentApp()
	animations := &animationSpy{Driver: base.Driver(), running: map[*fyne.Animation]bool{}}
	fyne.SetCurrentApp(animationSpyApp{App: base, driver: animations})
	t.Cleanup(func() { fyne.SetCurrentApp(previousCurrent) })

	r := trayRun{t: t, tray: tray, clock: &pulseTestClock{at: time.Now()}}
	previousView := newMainView
	newMainView = func(
		dep RuntimeDependencies,
		window fyne.Window,
		variant fyne.ThemeVariant,
		status busmsg.ConnectionStatus,
		selfUpdate fyneupdate.SelfUpdate,
	) mainView {
		view := previousView(dep, window, variant, status, selfUpdate)
		r.header = view.header
		for i := range r.header.pulses {
			r.header.pulses[i].clock.now = r.clock.now
		}

		return view
	}
	t.Cleanup(func() { newMainView = previousView })

	ran := false
	dep := bootstrapDeps(t)
	dep.Data.Config.UI.ActivityBlink = config.ActivityBlinkConfig{Connection: true, MQTT: true}
	dep.Launch.StartHidden = startHidden
	app := trayRunApp{trayAppSpy: tray, run: func() {
		ran = true
		r.window = windows.createdWindow
		r.header.SetState(headerReadyState("Demo Node"))
		script(r)
		r.header.stop()
	}}

	if _, err := runWithApp(dep, app); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
	if !ran {
		t.Fatal("expected the app to run")
	}
}

func TestRunClosedToTrayStopsPulses(t *testing.T) {
	runWithTray(t, false, updatableSetup(noCleanup), func(r trayRun) {
		r.assertPulses(true)

		r.close()
		r.close()

		if r.window.hideCalls == 0 {
			t.Fatal("expected the window hidden")
		}
		if r.header.pulses[headerPulseNode].animation != nil {
			t.Fatal("expected the running pulse ended")
		}
		idle := headerPulseIcons[r.header.state.glyph].idle
		if !restsOn(r.header.glyph, idle, fyne.CurrentApp().Settings().ThemeVariant()) {
			t.Fatalf("expected the icon at rest, got %v", r.header.glyph.Resource)
		}
		r.assertPulses(false)
	})
}

func TestRunTrayClickShowsWindowWithoutOldActivity(t *testing.T) {
	runWithTray(t, false, updatableSetup(noCleanup), func(r trayRun) {
		r.close()
		r.clock.pass(time.Second)
		old := r.clock.at
		r.clock.pass(10 * time.Millisecond)
		shown := r.window.showCalls

		r.tapTray()

		if r.window.showCalls != shown+1 {
			t.Fatal("expected the window shown")
		}
		if r.send(old) {
			t.Fatal("expected no replay of activity from before the showing")
		}
		r.assertPulses(true)

		// Another click keeps what runs and what comes.
		r.tapTray()
		if r.header.pulses[headerPulseNode].animation == nil {
			t.Fatal("expected the pulse to go on")
		}
		r.assertPulses(true)
	})
}

func TestRunStartedHiddenPulsesOnlyOnceShown(t *testing.T) {
	runWithTray(t, true, updatableSetup(noCleanup), func(r trayRun) {
		r.assertPulses(false)

		r.tapTray()

		r.assertPulses(true)
	})
}

func TestRunRefusedQuitShowsWindow(t *testing.T) {
	guard, finish := runningUpdate(t, fyneupdate.StageInstalling, nil)
	setup := selfUpdateSetup{selfUpdate: fyneupdate.SelfUpdate{Updater: guard}, guard: guard, cleanup: noCleanup}

	runWithTray(t, true, setup, func(r trayRun) {
		defer finish()
		items := r.tray.trayMenu.Items

		items[len(items)-1].Action()

		if r.window.focusCalls != 1 {
			t.Fatal("expected the refusal to bring up the window")
		}
		r.assertPulses(true)
	})
}

// A test double for the view may have no header.
func TestUIRuntimeShowsAndHidesWithoutHeader(t *testing.T) {
	window := &windowSpy{}
	runtime := newUIRuntime(nil, window, nil, nil, nil, nil)

	runtime.hide()
	runtime.show()

	if window.hideCalls != 1 || window.showCalls != 1 {
		t.Fatalf("expected one hide and one show, got %d, %d", window.hideCalls, window.showCalls)
	}
}
