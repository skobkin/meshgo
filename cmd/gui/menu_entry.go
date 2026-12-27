package main

import (
	"log/slog"

	"github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/platform"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui"
)

// keepMenuEntry brings the application menu entry of a manual installation up
// to date, now and after every save. It only logs how that went.
func keepMenuEntry(
	dep *ui.RuntimeDependencies,
	manager platform.LauncherManager,
	executable, version string,
	managed bool,
) {
	known := make([][]byte, 0, len(config.ApplicationIcons()))
	for _, icon := range config.ApplicationIcons() {
		known = append(known, resources.LauncherIconSVG(icon.ID))
	}
	sync := func(icon config.ApplicationIcon, trigger string) {
		logger := slog.With("component", "gui.menu_entry", "trigger", trigger, "executable", executable)
		result, err := manager.Sync(platform.LauncherRequest{
			Executable: executable,
			Release:    app.IsReleaseVersion(version),
			Managed:    managed,
			Icon:       resources.LauncherIconSVG(icon),
			KnownIcons: known,
		})
		switch {
		case err != nil:
			logger.Warn("sync menu entry", "error", err)
		case result.Skipped != "":
			logger.Debug("menu entry left alone", "reason", result.Skipped)
		case result.IconWritten || result.EntryWritten:
			logger.Info("menu entry written", "icon_written", result.IconWritten, "entry_written", result.EntryWritten)
		}
	}

	sync(dep.Data.Config.UI.ApplicationIcon, "startup")

	save, current := dep.Actions.OnSave, dep.Data.CurrentConfig
	if save == nil || current == nil {
		return
	}
	dep.Actions.OnSave = func(cfg config.AppConfig) error {
		err := save(cfg)
		// A failed save may have written the config all the same.
		sync(current().UI.ApplicationIcon, "settings_save")

		return err
	}
}
