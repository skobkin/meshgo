package ui

import (
	"context"
	"log/slog"

	"fyne.io/fyne/v2"
	fyneapp "fyne.io/fyne/v2/app"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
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
	savedIcon := config.NormalizeApplicationIcon(dep.Data.Config.UI.ApplicationIcon)
	appIcon := appIconImage(savedIcon, initialVariant)
	fyApp.SetIcon(appIcon)
	dep.appIcon = newAppIconHolder(appIcon)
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
	// The same for the theme runtime and a saved icon. It has to be set before the
	// view takes its copy of dep.
	var theming *themeRuntime
	dep.Actions.OnApplicationIconChanged = func(icon config.ApplicationIcon) {
		theming.SetApplicationIcon(icon)
	}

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
	if view.closeMap != nil {
		defer view.closeMap()
	}

	theming = newThemeRuntime(fyApp, view.sidebar, view.updateIndicator, view.applyMapTheme, view.header)
	theming.BindAppIcon(savedIcon, dep.appIcon)
	theming.SetSettingsTheme(view.applySettingsTheme)
	theming.BindSettings()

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
	theming.SetStopping(runtime.stopping.Load)
	runtime.guard = update.guard
	runtime.cancelStartup = cancelStartup
	runtime.header = view.header
	runtime.setMapWindowVisible = view.setMapWindowVisible

	setTrayIcon := configureSystemTray(fyApp, window, savedIcon, initialVariant, runtime.Quit)
	theming.SetTrayIconSetter(setTrayIcon)
	// After the tray, which sets its own close intercept and tap.
	runtime.BindCloseIntercept()
	takeOverTrayTap(fyApp, runtime.show)
	theming.Apply(initialVariant)

	runtime.Run(dep.Launch.StartHidden)

	return runtime.restartRequested, nil
}
