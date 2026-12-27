//go:build !((linux && !android) || freebsd || netbsd || openbsd)

package ui

import (
	"context"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/notifications"
)

// Fyne writes the app icon to a file once per process on Windows, so there a
// changed icon shows in notifications only after a restart.
func newNotificationSender(_ context.Context, fyApp fyne.App, _ func() fyne.Resource, _ string) notifications.Sender {
	return NewFyneNotificationSender(fyApp)
}
