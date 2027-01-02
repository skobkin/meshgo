package ui

import (
	"context"
	"slices"
	"testing"

	fynetest "fyne.io/fyne/v2/test"

	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
)

// runningUpdate starts an update that has reached stage and stays there until
// the returned function is called or the guard cancels it.
func runningUpdate(t *testing.T, stage fyneupdate.Stage, returned func()) (*installGuard, func()) {
	t.Helper()

	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	guard := testInstallGuard(func(ctx context.Context, onProgress func(fyneupdate.Progress)) (fyneupdate.Applied, error) {
		onProgress(fyneupdate.Progress{Stage: stage})
		close(entered)

		select {
		case <-release:
		case <-ctx.Done():
		}

		if returned != nil {
			returned()
		}

		return fyneupdate.Applied{}, ctx.Err()
	})

	go func() {
		defer close(done)

		_, _ = applyGuard(guard)
	}()

	<-entered

	return guard, func() {
		close(release)
		<-done
	}
}

func TestUIRuntimeQuitStopsOnceAndQuitsApp(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	app := &appRunQuitSpy{App: base}

	var stopNotificationsCalls int
	var stopUIListenersCalls int
	var stopUpdateCalls int
	var onQuitCalls int

	runtime := newUIRuntime(
		app,
		nil,
		func() { stopNotificationsCalls++ },
		func() { stopUIListenersCalls++ },
		func() { stopUpdateCalls++ },
		func() { onQuitCalls++ },
	)

	runtime.Quit()
	runtime.Quit()

	if app.quitCalls != 1 {
		t.Fatalf("expected app quit once, got %d", app.quitCalls)
	}
	if stopNotificationsCalls != 1 || stopUIListenersCalls != 1 || stopUpdateCalls != 1 || onQuitCalls != 1 {
		t.Fatalf(
			"expected stop callbacks once: notifications=%d listeners=%d updates=%d onQuit=%d",
			stopNotificationsCalls,
			stopUIListenersCalls,
			stopUpdateCalls,
			onQuitCalls,
		)
	}
}

func TestUIRuntimeBindCloseInterceptHidesWindow(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)

	window := &windowSpy{Window: base.NewWindow("runtime")}
	runtime := newUIRuntime(base, window, nil, nil, nil, nil)

	runtime.BindCloseIntercept()
	if window.closeIntercept == nil {
		t.Fatalf("expected close intercept to be set")
	}

	window.closeIntercept()
	if window.hideCalls != 1 {
		t.Fatalf("expected intercept to hide window once, got %d", window.hideCalls)
	}
}

func TestUIRuntimeTellsTheMapOfTheWindow(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	window := &windowSpy{Window: base.NewWindow("runtime")}
	runtime := newUIRuntime(base, window, nil, nil, nil, nil)
	var told []bool
	runtime.setMapWindowVisible = func(visible bool) { told = append(told, visible) }

	runtime.show()
	runtime.hide()

	if !slices.Equal(told, []bool{true, false}) {
		t.Fatalf("told %v", told)
	}
}

func TestUIRuntimeRunShowsWindowAndStopsAfterRunReturns(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	app := &appRunQuitSpy{App: base}
	window := &windowSpy{Window: base.NewWindow("runtime")}

	var stopCalls int
	runtime := newUIRuntime(
		app,
		window,
		func() { stopCalls++ },
		nil,
		nil,
		nil,
	)

	runtime.Run(true)

	if app.runCalls != 1 {
		t.Fatalf("expected app run once, got %d", app.runCalls)
	}
	if window.showCalls != 1 {
		t.Fatalf("expected window show once, got %d", window.showCalls)
	}
	if window.hideCalls != 1 {
		t.Fatalf("expected window hide once for start hidden, got %d", window.hideCalls)
	}
	if stopCalls != 1 {
		t.Fatalf("expected stop callback once, got %d", stopCalls)
	}
}

func TestUIRuntimeQuitRefusedWhileInstalling(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("Fyne GUI interaction tests are not stable under the race detector")
	}

	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	app := &appRunQuitSpy{App: base}
	window := &windowSpy{Window: fynetest.NewTempWindow(t, nil)}

	var onQuitCalls int

	runtime := newUIRuntime(app, window, nil, nil, nil, func() { onQuitCalls++ })
	guard, finish := runningUpdate(t, fyneupdate.StageInstalling, nil)
	runtime.guard = guard

	runtime.Quit()

	if app.quitCalls != 0 || onQuitCalls != 0 {
		t.Fatalf("quit while installing: app quits=%d onQuit=%d", app.quitCalls, onQuitCalls)
	}

	if window.showCalls != 1 || window.Canvas().Overlays().Top() == nil {
		t.Fatalf("expected the window shown with a message, shows=%d", window.showCalls)
	}

	finish()
	runtime.Quit()

	if app.quitCalls != 1 || onQuitCalls != 1 {
		t.Fatalf("quit after installing: app quits=%d onQuit=%d", app.quitCalls, onQuitCalls)
	}
}

func TestUIRuntimeStopEndsStartupAndUpdateFirst(t *testing.T) {
	var events []string

	record := func(event string) func() {
		return func() { events = append(events, event) }
	}

	runtime := newUIRuntime(nil, nil, record("notifications"), record("listeners"), record("updates"), record("onQuit"))
	guard, finish := runningUpdate(t, fyneupdate.StageDownloading, record("update returned"))
	runtime.guard = guard
	runtime.cancelStartup = record("startup canceled")

	runtime.Quit()
	finish()

	want := []string{"startup canceled", "update returned", "notifications", "listeners", "updates", "onQuit"}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

func TestUIRuntimeRestartRefusedWhileInstalling(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	app := &appRunQuitSpy{App: base}

	runtime := newUIRuntime(app, nil, nil, nil, nil, nil)
	guard, finish := runningUpdate(t, fyneupdate.StageInstalling, nil)
	runtime.guard = guard

	if err := runtime.requestRestart(); err == nil {
		t.Fatal("expected restart to be refused while installing")
	}

	finish()
	runtime.Quit()

	if runtime.restartRequested {
		t.Fatal("a refused restart must not be remembered")
	}

	if app.quitCalls != 1 {
		t.Fatalf("expected app quit once, got %d", app.quitCalls)
	}
}
