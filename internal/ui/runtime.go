package ui

import (
	"errors"
	"sync"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
)

type uiRuntime struct {
	fyApp  fyne.App
	window fyne.Window
	// header is told when the window is hidden, or is nil.
	header *windowHeader
	// setMapWindowVisible is the same for the map, or is nil.
	setMapWindowVisible func(bool)

	stopNotifications   func()
	stopUIListeners     func()
	stopUpdateSnapshots func()
	onQuit              func()

	// guard is nil when nothing can be updated.
	guard         *installGuard
	cancelStartup func()

	restartRequested bool
	// stopping is set once the UI quits. It is read by callbacks which Fyne still
	// runs then, and even after its loop.
	stopping atomic.Bool

	shutdownOnce sync.Once
}

func newUIRuntime(
	fyApp fyne.App,
	window fyne.Window,
	stopNotifications func(),
	stopUIListeners func(),
	stopUpdateSnapshots func(),
	onQuit func(),
) *uiRuntime {
	return &uiRuntime{
		fyApp:               fyApp,
		window:              window,
		stopNotifications:   stopNotifications,
		stopUIListeners:     stopUIListeners,
		stopUpdateSnapshots: stopUpdateSnapshots,
		onQuit:              onQuit,
	}
}

func (r *uiRuntime) BindCloseIntercept() {
	if r.window == nil {
		return
	}
	r.window.SetCloseIntercept(func() {
		appLogger.Debug("main window close intercepted: hiding to tray")
		r.hide()
	})
}

// show and hide are the only ways the main window is shown and hidden, so that
// the header knows of it.
func (r *uiRuntime) show() {
	if r.window == nil {
		return
	}
	r.window.Show()
	r.tellVisibility(true)
}

func (r *uiRuntime) hide() {
	if r.window == nil {
		return
	}
	r.tellVisibility(false)
	r.window.Hide()
}

func (r *uiRuntime) tellVisibility(visible bool) {
	if r.header != nil {
		r.header.SetWindowVisible(visible)
	}
	if r.setMapWindowVisible != nil {
		r.setMapWindowVisible(visible)
	}
}

func (r *uiRuntime) Quit() {
	// Checked outside of shutdownOnce, so that quitting later still works.
	if r.guard.installing() {
		r.refuseQuit()

		return
	}

	r.shutdownOnce.Do(func() {
		appLogger.Info("quitting UI runtime")
		r.stopping.Store(true)
		r.stop()
		if r.fyApp != nil {
			r.fyApp.Quit()
		}
	})
}

// refuseQuit tells the user why the application stays open.
func (r *uiRuntime) refuseQuit() {
	appLogger.Info("not quitting: an update is being installed")
	if r.window == nil {
		return
	}
	r.show()
	r.window.RequestFocus()
	dialog.ShowInformation("Update in progress",
		"An update is being installed. Quit once it has finished.", r.window)
}

// requestRestart quits and has the caller of Run start the new version.
// Starting it here would only find this instance still running.
func (r *uiRuntime) requestRestart() error {
	if r.guard.installing() {
		return errors.New("an update is still being installed")
	}

	r.restartRequested = true
	r.Quit()

	return nil
}

func (r *uiRuntime) Run(startHidden bool) {
	r.show()
	if startHidden && r.window != nil {
		appLogger.Info("launch option start_hidden is enabled: hiding main window")
		r.hide()
	}
	if r.fyApp != nil {
		r.fyApp.Run()
	}
	// Termination signals end the loop without Quit.
	r.stopping.Store(true)
	appLogger.Info("UI runtime stopped")
	r.shutdownOnce.Do(func() {
		r.stop()
	})
}

// stop releases everything the UI holds. Not every exit goes through Quit
// (termination signals do not), so Run calls it too.
func (r *uiRuntime) stop() {
	if r.cancelStartup != nil {
		r.cancelStartup()
	}
	// Waits for a running update. It has to come before onQuit, which closes
	// the bus, the database and the log.
	r.guard.shutdown()
	if r.stopNotifications != nil {
		r.stopNotifications()
	}
	if r.stopUIListeners != nil {
		r.stopUIListeners()
	}
	if r.stopUpdateSnapshots != nil {
		r.stopUpdateSnapshots()
	}
	if r.onQuit != nil {
		r.onQuit()
	}
}
