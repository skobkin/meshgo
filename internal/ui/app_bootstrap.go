package ui

import (
	"context"
	"log/slog"

	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/resources"
)

// Default size of the main window. Every tab has to fit into it: Fyne grows the
// canvas to the minimum size of the content even if the window does not follow,
// and the part outside of the window is then cut off on all tabs.
const (
	defaultWindowWidth  float32 = 1000
	defaultWindowHeight float32 = 700
)

var newFyneApp = func() fyne.App {
	return fyneapp.NewWithID(app.Name)
}

var (
	newSelfUpdateSetup = setupSelfUpdate
	newMainView        = buildMainView
)

func runWithApp(dep RuntimeDependencies, fyApp fyne.App) (restart bool, err error) {
	initialVariant := fyApp.Settings().ThemeVariant()
	fyApp.SetIcon(resources.AppIconResource(config.DefaultApplicationIcon, initialVariant))
	appLogger.Info(
		"starting UI runtime",
		"start_hidden", dep.Launch.StartHidden,
		"initial_theme", initialVariant,
	)

	initialStatus := resolveInitialConnStatus(dep)

	window := fyApp.NewWindow("")
	window.Resize(fyne.NewSize(defaultWindowWidth, defaultWindowHeight))
	// The update dialog can only be opened once the app runs, by which time
	// runtime is set.
	var runtime *uiRuntime

	selfUpdateLogger := slog.With("component", "ui.selfupdate")
	update := newSelfUpdateSetup(dep.Launch.Executable, selfUpdateLogger)
	if update.guard != nil && dep.Launch.Executable != "" {
		update.selfUpdate.Restart = func() error { return runtime.requestRestart() }
	}

	// Before the view, which follows it too.
	dep.activity = newWindowActivity(fyApp, dep.Launch.StartHidden)

	view := newMainView(
		dep,
		window,
		initialVariant,
		initialStatus,
		update.selfUpdate,
	)

	themeRuntime := newThemeRuntime(fyApp, view.sidebar, view.updateIndicator, view.applyMapTheme, view.header)
	themeRuntime.BindSettings()

	stopNotifications := startNotificationService(dep, fyApp, dep.Launch.StartHidden)

	stopUIListeners, stopUpdateSnapshots := bindPresentationListeners(
		dep,
		view.connStatusPresenter,
		view.connectionPause,
		view.sendGate,
		view.updateIndicator,
		view.left.Refresh,
	)
	if dep.Actions.SetBluetoothPrompter != nil {
		dep.Actions.SetBluetoothPrompter(newBluetoothPairingPrompter(dep))
		defer dep.Actions.SetBluetoothPrompter(nil)
	}
	startupCtx, cancelStartup := context.WithCancel(context.Background())
	defer cancelStartup()

	// Start checks only after listeners are attached so the first snapshot is not missed.
	startChecks := func() {
		if dep.Actions.OnStartUpdateChecker != nil {
			dep.Actions.OnStartUpdateChecker()
		}
	}
	fyApp.Lifecycle().SetOnStarted(func() {
		go cleanUpThen(startupCtx, selfUpdateLogger, update.cleanup, startChecks)
	})

	view.mount(window)

	runtime = newUIRuntime(
		fyApp,
		window,
		stopNotifications,
		stopUIListeners,
		stopUpdateSnapshots,
		dep.Actions.OnQuit,
	)
	runtime.guard = update.guard
	runtime.cancelStartup = cancelStartup
	runtime.BindCloseIntercept()

	setTrayIcon := configureSystemTray(fyApp, window, initialVariant, runtime.Quit)
	themeRuntime.SetTrayIconSetter(setTrayIcon)
	themeRuntime.Apply(initialVariant)

	runtime.Run(dep.Launch.StartHidden)

	return runtime.restartRequested, nil
}
