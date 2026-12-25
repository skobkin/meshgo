package ui

import (
	"strings"
	"sync"

	"fyne.io/fyne/v2"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

type updateIndicator struct {
	button     *widgets.IconNavButton
	mu         sync.RWMutex
	snapshot   updates.Result
	known      bool
	onOpenInfo func(updates.Result)
}

func newUpdateIndicator(
	initialVariant fyne.ThemeVariant,
	initialKnown bool,
	onOpenInfo func(updates.Result),
) *updateIndicator {
	indicator := &updateIndicator{
		snapshot:   updates.Result{},
		known:      initialKnown,
		onOpenInfo: onOpenInfo,
	}
	indicator.button = widgets.NewIconNavButton(
		resources.UIIconResource(resources.UIIconUpdateAvailable, initialVariant),
		indicator.onTap,
	)
	indicator.button.SetBadge(true)
	indicator.applySnapshotUI(indicator.snapshot, indicator.known)

	return indicator
}

func (u *updateIndicator) Button() *widgets.IconNavButton {
	return u.button
}

func (u *updateIndicator) ApplyTheme(variant fyne.ThemeVariant) {
	u.button.SetIcon(resources.UIIconResource(resources.UIIconUpdateAvailable, variant))
}

func (u *updateIndicator) ApplySnapshot(snapshot updates.Result) {
	u.mu.Lock()
	prevSnapshot := u.snapshot
	prevKnown := u.known
	u.snapshot = snapshot
	u.known = true
	u.mu.Unlock()

	if !prevKnown || updateAvailable(prevSnapshot) != updateAvailable(snapshot) || latestVersion(prevSnapshot) != latestVersion(snapshot) {
		appLogger.Info(
			"applied update snapshot",
			"current_version", strings.TrimSpace(snapshot.CurrentVersion),
			"latest_version", strings.TrimSpace(latestVersion(snapshot)),
			"update_available", updateAvailable(snapshot),
			"release_count", len(snapshot.Feed.Releases),
		)
	} else {
		appLogger.Debug(
			"refreshed unchanged update snapshot",
			"latest_version", strings.TrimSpace(latestVersion(snapshot)),
			"update_available", updateAvailable(snapshot),
		)
	}
	u.applySnapshotUI(snapshot, true)
}

func (u *updateIndicator) Snapshot() (updates.Result, bool) {
	u.mu.RLock()
	defer u.mu.RUnlock()

	return u.snapshot, u.known
}

func (u *updateIndicator) applySnapshotUI(snapshot updates.Result, known bool) {
	if known && updateAvailable(snapshot) {
		u.button.SetLabel("Update available: " + latestVersion(snapshot))
		u.button.Show()

		return
	}
	u.button.SetLabel("")
	u.button.Hide()
}

func (u *updateIndicator) onTap() {
	u.mu.RLock()
	known := u.known
	snapshot := u.snapshot
	u.mu.RUnlock()
	if !known || !updateAvailable(snapshot) {
		appLogger.Debug("update button tap ignored: no available update")

		return
	}
	appLogger.Info(
		"opening update dialog",
		"current_version", strings.TrimSpace(snapshot.CurrentVersion),
		"latest_version", strings.TrimSpace(latestVersion(snapshot)),
		"release_count", len(snapshot.Feed.Releases),
	)
	if u.onOpenInfo != nil {
		u.onOpenInfo(snapshot)
	}
}

func updateAvailable(result updates.Result) bool {
	return result.Status == updates.StatusUpdateAvailable && result.Latest != nil
}

func latestVersion(result updates.Result) string {
	if result.Latest == nil {
		return ""
	}

	return result.Latest.Version
}
