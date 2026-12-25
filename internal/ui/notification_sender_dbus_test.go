//go:build linux

package ui

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"github.com/godbus/dbus/v5"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/notifications"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// No test of this package may show a notification on the developer's desktop.
func TestMain(m *testing.M) {
	if err := os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/meshgo-test-bus"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

const notificationWait = 10 * time.Second

type receivedNotification struct {
	appName  string
	replaces uint32
	icon     string
	summary  string
	body     string
	actions  []string
	hints    map[string]dbus.Variant
	expire   int32
}

type fakeNotificationServer struct {
	capabilities []string
	received     chan receivedNotification
	// hang, while open, keeps Notify calls from returning.
	hang chan struct{}
}

func (f *fakeNotificationServer) GetCapabilities() ([]string, *dbus.Error) {
	return f.capabilities, nil
}

func (f *fakeNotificationServer) Notify(appName string, replaces uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, expire int32) (uint32, *dbus.Error) {
	f.received <- receivedNotification{appName, replaces, icon, summary, body, actions, hints, expire}
	if f.hang != nil {
		<-f.hang
	}

	return 1, nil
}

func (f *fakeNotificationServer) next(t *testing.T) receivedNotification {
	t.Helper()
	select {
	case n := <-f.received:
		return n
	case <-time.After(notificationWait):
		t.Fatal("no notification received")

		return receivedNotification{}
	}
}

// startNotificationBus makes a private daemon the session bus of the test.
func startNotificationBus(t *testing.T) {
	t.Helper()
	bluezfake.StartBus(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", os.Getenv("DBUS_SYSTEM_BUS_ADDRESS"))
}

func serveNotifications(t *testing.T, server *fakeNotificationServer) {
	t.Helper()
	server.received = make(chan receivedNotification, 256)
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if server.hang != nil {
			select {
			case <-server.hang:
			default:
				close(server.hang)
			}
		}
		_ = conn.Close()
	})
	if err := conn.Export(server, "/org/freedesktop/Notifications", "org.freedesktop.Notifications"); err != nil {
		t.Fatal(err)
	}
	reply, err := conn.RequestName("org.freedesktop.Notifications", dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("claim the name: %v %v", reply, err)
	}
}

type logBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	written chan struct{}
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.buf.Write(p)
	select {
	case b.written <- struct{}{}:
	default:
	}

	return n, err
}

func (b *logBuffer) waitFor(t *testing.T, substring string) {
	t.Helper()
	deadline := time.After(notificationWait)
	for {
		b.mu.Lock()
		text := b.buf.String()
		b.mu.Unlock()
		if strings.Contains(text, substring) {
			return
		}
		select {
		case <-b.written:
		case <-deadline:
			t.Fatalf("log has no %q: %s", substring, text)
		}
	}
}

func newTestDBusSender(t *testing.T, cfg dbusNotificationConfig) (*dbusNotificationSender, context.CancelFunc, *logBuffer) {
	t.Helper()
	logs := &logBuffer{written: make(chan struct{}, 1)}
	if cfg.appName == "" {
		cfg.appName = "meshgo"
	}
	if cfg.timeout == 0 {
		cfg.timeout = notificationWait
	}
	cfg.logger = slog.New(slog.NewTextHandler(logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	sender := newDBusNotificationSender(ctx, cfg)
	t.Cleanup(func() {
		cancel()
		awaitSenderStop(t, sender)
	})

	return sender, cancel, logs
}

func awaitSenderStop(t *testing.T, sender *dbusNotificationSender) {
	t.Helper()
	select {
	case <-sender.done:
	case <-time.After(notificationWait):
		t.Error("sender did not stop")
	}
}

func TestDBusNotificationSenderNotify(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{
		icon:     fyne.NewStaticResource("icon.png", []byte("icon bytes")),
		cacheDir: cacheDir,
	})

	sender.Send(notifications.Payload{Title: " #general ", Content: " Bob: hi "})
	got := server.next(t)

	if got.appName != "meshgo" || got.replaces != 0 || got.summary != "#general" || got.body != "Bob: hi" {
		t.Errorf("unexpected notification: %+v", got)
	}
	if got.expire != -1 {
		t.Errorf("expire_timeout = %d, want -1", got.expire)
	}
	if len(got.actions) != 0 || len(got.hints) != 0 {
		t.Errorf("unexpected actions or hints: %+v", got)
	}
	if filepath.Dir(got.icon) != cacheDir {
		t.Fatalf("icon path = %q, want a file in %q", got.icon, cacheDir)
	}
	content, err := os.ReadFile(got.icon)
	if err != nil || string(content) != "icon bytes" {
		t.Errorf("icon file: %q, %v", content, err)
	}
}

func TestDBusNotificationSenderWithoutIcon(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{
		icon: fyne.NewStaticResource("icon.png", []byte("icon bytes")),
	})

	sender.Send(notifications.Payload{Title: "title"})

	if got := server.next(t); got.icon != "" {
		t.Errorf("icon = %q without a cache directory", got.icon)
	}
}

func TestDBusNotificationSenderEscapesMarkup(t *testing.T) {
	const content = `<b>x</b> & <a href="http://example.org">y</a>`
	tests := []struct {
		name         string
		capabilities []string
		want         string
	}{
		{
			name:         "body markup",
			capabilities: []string{"body", "body-markup"},
			want:         `&lt;b&gt;x&lt;/b&gt; &amp; &lt;a href="http://example.org"&gt;y&lt;/a&gt;`,
		},
		{name: "plain text", capabilities: []string{"body"}, want: content},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			startNotificationBus(t)
			server := &fakeNotificationServer{capabilities: tt.capabilities}
			serveNotifications(t, server)
			sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{})

			sender.Send(notifications.Payload{Title: "a <b> & c", Content: content})
			got := server.next(t)

			if got.body != tt.want {
				t.Errorf("body = %q, want %q", got.body, tt.want)
			}
			// The summary is never markup.
			if got.summary != "a <b> & c" {
				t.Errorf("summary = %q", got.summary)
			}
		})
	}
}

func TestDBusNotificationSenderDropsEmpty(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{})

	sender.Send(notifications.Payload{Title: " ", Content: "\n"})
	sender.Send(notifications.Payload{Title: "second"})

	if got := server.next(t); got.summary != "second" {
		t.Errorf("summary = %q, want %q", got.summary, "second")
	}
}

func TestDBusNotificationSenderDoesNotBlockAndBoundsQueue(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{hang: make(chan struct{})}
	serveNotifications(t, server)
	sender, _, logs := newTestDBusSender(t, dbusNotificationConfig{})

	sender.Send(notifications.Payload{Title: "0"})
	server.next(t) // the server now hangs on it
	for i := 1; i <= dbusNotificationQueueSize+5; i++ {
		sender.Send(notifications.Payload{Title: strconv.Itoa(i)})
	}
	logs.waitFor(t, "queue is full")
	close(server.hang)

	for i := 1; i <= dbusNotificationQueueSize; i++ {
		if got := server.next(t); got.summary != strconv.Itoa(i) {
			t.Fatalf("notification %d has summary %q", i, got.summary)
		}
	}
	sender.Send(notifications.Payload{Title: "after"})
	if got := server.next(t); got.summary != "after" {
		t.Errorf("the queue kept more than its size, got %q", got.summary)
	}
}

func TestDBusNotificationSenderGivesUpOnHungServer(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{hang: make(chan struct{})}
	serveNotifications(t, server)
	sender, _, logs := newTestDBusSender(t, dbusNotificationConfig{timeout: 500 * time.Millisecond})

	sender.Send(notifications.Payload{Title: "first"})
	sender.Send(notifications.Payload{Title: "second"})

	server.next(t)
	if got := server.next(t); got.summary != "second" {
		t.Errorf("summary = %q, want %q", got.summary, "second")
	}
	logs.waitFor(t, "deadline exceeded")
}

// A bus that accepts connections but never answers must not stall the sender.
func TestDBusNotificationSenderGivesUpOnHungBus(t *testing.T) {
	dir, err := os.MkdirTemp("", "hungbus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "bus")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+socket)
	sender, _, logs := newTestDBusSender(t, dbusNotificationConfig{timeout: 100 * time.Millisecond})

	sender.Send(notifications.Payload{Title: "title"})

	logs.waitFor(t, "level=WARN")
}

func TestDBusNotificationSenderStops(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{hang: make(chan struct{})}
	serveNotifications(t, server)
	sender, cancel, _ := newTestDBusSender(t, dbusNotificationConfig{timeout: time.Hour})

	sender.Send(notifications.Payload{Title: "first"})
	server.next(t)
	sender.Send(notifications.Payload{Title: "queued"})
	cancel()
	awaitSenderStop(t, sender)
	sender.Send(notifications.Payload{Title: "late"})

	if len(server.received) != 0 {
		t.Errorf("notification sent after stop: %+v", <-server.received)
	}
}

func TestDBusNotificationSenderWithoutSessionBus(t *testing.T) {
	sender, _, logs := newTestDBusSender(t, dbusNotificationConfig{})

	sender.Send(notifications.Payload{Title: "title"})

	logs.waitFor(t, "level=WARN")
}

func TestDBusNotificationSenderReconnects(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	sender := newDBusNotificationSender(ctx, dbusNotificationConfig{
		appName: "meshgo",
		timeout: notificationWait,
		logger:  slog.New(slog.DiscardHandler),
	})
	t.Cleanup(func() {
		cancel()
		awaitSenderStop(t, sender)
	})

	for _, title := range []string{"first bus", "second bus"} {
		// The daemon is killed when its subtest ends.
		t.Run(title, func(t *testing.T) {
			startNotificationBus(t)
			server := &fakeNotificationServer{}
			serveNotifications(t, server)

			sender.Send(notifications.Payload{Title: title})

			if got := server.next(t); got.summary != title {
				t.Errorf("summary = %q, want %q", got.summary, title)
			}
		})
	}
}

func TestStartNotificationServiceUsesSessionBus(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	t.Cleanup(messageBus.Close)

	stop := startNotificationService(RuntimeDependencies{
		Data: DataDependencies{
			Bus:           messageBus,
			ChatStore:     domain.NewChatStore(),
			NodeStore:     domain.NewNodeStore(),
			CurrentConfig: config.Default,
		},
	}, &lifecycleAppSpy{App: base, lifecycle: &lifecycleSpy{}}, true)
	t.Cleanup(stop)

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:  busmsg.ConnectionStateConnected,
		Target: "node.example",
	})

	if got := server.next(t); got.body != "node.example" || got.expire != -1 {
		t.Errorf("unexpected notification: %+v", got)
	}
}
