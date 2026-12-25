package ui

import (
	"strings"

	"fyne.io/fyne/v2"

	"github.com/skobkin/meshgo/internal/notifications"
)

// FyneNotificationSender bridges app notifications to native Fyne notifications.
type FyneNotificationSender struct {
	app fyne.App
}

func NewFyneNotificationSender(app fyne.App) *FyneNotificationSender {
	return &FyneNotificationSender{app: app}
}

func (s *FyneNotificationSender) Send(notification notifications.Payload) {
	if s == nil || s.app == nil {
		return
	}

	notification, ok := trimNotification(notification)
	if !ok {
		return
	}

	fyne.Do(func() {
		s.app.SendNotification(fyne.NewNotification(notification.Title, notification.Content))
	})
}

// trimNotification reports false if there is nothing to show.
func trimNotification(notification notifications.Payload) (notifications.Payload, bool) {
	notification.Title = strings.TrimSpace(notification.Title)
	notification.Content = strings.TrimSpace(notification.Content)

	return notification, notification.Title != "" || notification.Content != ""
}
