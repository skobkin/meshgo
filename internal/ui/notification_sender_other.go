//go:build !((linux && !android) || freebsd || netbsd || openbsd)

package ui

import (
	"context"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/notifications"
)

func newNotificationSender(_ context.Context, fyApp fyne.App, _ string) notifications.Sender {
	return NewFyneNotificationSender(fyApp)
}
