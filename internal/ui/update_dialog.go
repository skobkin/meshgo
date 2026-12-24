package ui

import (
	"log/slog"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"

	updates "github.com/skobkin/go4updates"
	"github.com/skobkin/go4updates/releasefmt"
	fyneupdate "github.com/skobkin/go4updates/ui/fyne/update"
)

const updateDialogWidth = 760

var updateDialogLogger = slog.With("component", "ui.update_dialog")

func showUpdateDialog(window fyne.Window, result updates.Result, selfUpdate fyneupdate.SelfUpdate) {
	if window == nil {
		updateDialogLogger.Warn("skipping update dialog: window is nil")

		return
	}

	updateDialog := fyneupdate.NewDialog(window, result, fyneupdate.Options{
		Format: releasefmt.Options{
			Linker:         releasefmt.ForgejoLinker(result.Feed.RepositoryURL),
			ShortCommitSHA: true,
		},
		OpenURL: func(rawURL string) error {
			if err := openExternalURL(rawURL); err != nil {
				updateDialogLogger.Warn("open release action failed", "url", rawURL, "error", err)
				dialog.ShowError(err, window)

				return err
			}
			updateDialogLogger.Info("release URL opened", "url", rawURL)

			return nil
		},
		SelfUpdate: selfUpdate,
	})
	updateDialog.Resize(fyne.NewSize(updateDialogWidth, updateDialog.MinSize().Height))
	updateDialogLogger.Info(
		"showing update dialog",
		"current_version", result.CurrentVersion,
		"latest_version", latestVersion(result),
		"release_count", len(result.Feed.Releases),
	)
	updateDialog.Show()
}
