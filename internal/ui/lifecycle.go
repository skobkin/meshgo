package ui

import (
	"context"
	"log/slog"

	"fyne.io/fyne/v2"

	meshapp "github.com/skobkin/meshgo/internal/app"
)

func startNotificationService(dep RuntimeDependencies, fyApp fyne.App, startHidden bool) func() {
	activity := dep.activity
	if activity == nil {
		activity = newWindowActivity(fyApp, startHidden)
	}
	lifecycle := fyApp.Lifecycle()

	notificationsCtx, stopNotifications := context.WithCancel(context.Background())
	lifecycle.SetOnStopped(stopNotifications)
	notificationService := meshapp.NewNotificationService(
		dep.Data.Bus,
		dep.Data.ChatStore,
		dep.Data.NodeStore,
		dep.Data.CurrentConfig,
		activity.active,
		newNotificationSender(notificationsCtx, fyApp, dep.Data.Paths.CacheDir),
		slog.With("component", "ui.notifications"),
	)
	notificationService.Start(notificationsCtx)

	return stopNotifications
}
