//go:build (linux && !android) || freebsd || netbsd || openbsd

package ui

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"github.com/godbus/dbus/v5"

	"github.com/skobkin/meshgo/internal/notifications"
)

const (
	dbusNotificationsName  = "org.freedesktop.Notifications"
	dbusNotificationsPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	dbusNotificationsIcon  = "notification-icon.png"
	dbusNotificationExpiry = int32(-1) // the default of the server

	dbusNotificationTimeout   = 5 * time.Second
	dbusNotificationQueueSize = 32
)

var notificationMarkupEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

type dbusNotificationConfig struct {
	appName string
	icon    fyne.Resource
	// cacheDir holds the icon file. Without it notifications have no icon.
	cacheDir string
	// timeout limits the delivery of one notification.
	timeout time.Duration
	logger  *slog.Logger
}

// dbusNotificationSender talks to the notification server itself because Fyne
// asks it to never expire notifications.
type dbusNotificationSender struct {
	cfg   dbusNotificationConfig
	ctx   context.Context
	queue chan notifications.Payload
	done  chan struct{}

	// The fields below belong to the delivery goroutine.
	conn      *dbus.Conn
	closeConn context.CancelFunc
	iconPath  string
}

func newNotificationSender(ctx context.Context, fyApp fyne.App, cacheDir string) notifications.Sender {
	return newDBusNotificationSender(ctx, dbusNotificationConfig{
		appName:  fyApp.UniqueID(),
		icon:     fyApp.Icon(),
		cacheDir: cacheDir,
		timeout:  dbusNotificationTimeout,
		logger:   slog.With("component", "ui.notifications.dbus"),
	})
}

func newDBusNotificationSender(ctx context.Context, cfg dbusNotificationConfig) *dbusNotificationSender {
	s := &dbusNotificationSender{
		cfg:   cfg,
		ctx:   ctx,
		queue: make(chan notifications.Payload, dbusNotificationQueueSize),
		done:  make(chan struct{}),
	}
	go s.run()

	return s
}

// Send queues the notification and never blocks: the caller reads bus events.
func (s *dbusNotificationSender) Send(notification notifications.Payload) {
	notification, ok := trimNotification(notification)
	if !ok || s.ctx.Err() != nil {
		return
	}

	select {
	case s.queue <- notification:
	default:
		s.cfg.logger.Warn("dropping notification: queue is full", "title", notification.Title)
	}
}

func (s *dbusNotificationSender) run() {
	defer close(s.done)
	defer s.disconnect()

	for {
		select {
		case <-s.ctx.Done():
			return
		case notification := <-s.queue:
			// select picks at random when both are ready.
			if s.ctx.Err() != nil {
				return
			}
			if err := s.deliver(notification); err != nil && s.ctx.Err() == nil {
				s.cfg.logger.Warn("dropping notification", "title", notification.Title, "error", err)
			}
		}
	}
}

func (s *dbusNotificationSender) deliver(notification notifications.Payload) error {
	ctx, cancel := context.WithTimeout(s.ctx, s.cfg.timeout)
	defer cancel()

	err := s.notify(ctx, notification)
	// The loss of the connection may show only when it is used.
	if err != nil && s.conn != nil && !s.conn.Connected() {
		err = s.notify(ctx, notification)
	}

	return err
}

func (s *dbusNotificationSender) notify(ctx context.Context, notification notifications.Payload) error {
	conn, err := s.connection(ctx)
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	server := conn.Object(dbusNotificationsName, dbusNotificationsPath)

	// Asked every time: the server can be replaced while the app runs.
	var capabilities []string
	if err := server.CallWithContext(ctx, dbusNotificationsName+".GetCapabilities", 0).Store(&capabilities); err != nil {
		return fmt.Errorf("get notification server capabilities: %w", err)
	}
	body := notification.Content
	// Message text comes from strangers on the mesh.
	if slices.Contains(capabilities, "body-markup") {
		body = notificationMarkupEscaper.Replace(body)
	}

	err = server.CallWithContext(ctx, dbusNotificationsName+".Notify", 0,
		s.cfg.appName,
		uint32(0), // replaces no earlier notification
		s.iconFile(),
		notification.Title,
		body,
		[]string{},
		map[string]dbus.Variant{},
		dbusNotificationExpiry,
	).Err
	if err != nil {
		return fmt.Errorf("notify: %w", err)
	}

	return nil
}

// connection returns a private connection, so that neither its setup nor its
// loss affects other users of the session bus.
func (s *dbusNotificationSender) connection(ctx context.Context) (*dbus.Conn, error) {
	if s.conn != nil && s.conn.Connected() {
		return s.conn, nil
	}
	s.disconnect()

	// The connection outlives ctx, which limits only its setup.
	connCtx, closeConn := context.WithCancel(s.ctx)
	stopLimit := context.AfterFunc(ctx, closeConn)
	conn, err := dialSessionBus(connCtx)
	if !stopLimit() && err == nil {
		_ = conn.Close()
		err = ctx.Err()
	}
	if err != nil {
		closeConn()
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}

		return nil, err
	}
	s.conn, s.closeConn = conn, closeConn

	return conn, nil
}

func (s *dbusNotificationSender) disconnect() {
	if s.conn == nil {
		return
	}
	_ = s.conn.Close()
	s.closeConn()
	s.conn, s.closeConn = nil, nil
}

// dialSessionBus doesn't launch a bus if there is none, unlike dbus.SessionBus.
func dialSessionBus(ctx context.Context) (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()

		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()

		return nil, err
	}

	return conn, nil
}

// iconFile returns the path of the app icon, which the server reads from disk.
func (s *dbusNotificationSender) iconFile() string {
	if s.iconPath != "" || s.cfg.icon == nil || s.cfg.cacheDir == "" {
		return s.iconPath
	}

	path := filepath.Join(s.cfg.cacheDir, dbusNotificationsIcon)
	err := os.MkdirAll(s.cfg.cacheDir, 0o700)
	if err == nil {
		err = os.WriteFile(path, s.cfg.icon.Content(), 0o600)
	}
	if err != nil {
		s.cfg.logger.Warn("write notification icon", "path", path, "error", err)

		return ""
	}
	s.iconPath = path

	return s.iconPath
}
