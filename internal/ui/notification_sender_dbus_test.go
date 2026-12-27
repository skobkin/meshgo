//go:build linux

package ui

import (
	"bytes"
	"context"
	"io"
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
	// noCapabilities makes it a server which has only Notify.
	noCapabilities bool
	// onGetCapabilities and onNotify run before the call returns.
	onGetCapabilities func()
	onNotify          func()
}

func (f *fakeNotificationServer) GetCapabilities() ([]string, *dbus.Error) {
	if f.onGetCapabilities != nil {
		f.onGetCapabilities()
	}

	return f.capabilities, nil
}

func (f *fakeNotificationServer) Notify(appName string, replaces uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, expire int32) (uint32, *dbus.Error) {
	f.received <- receivedNotification{appName, replaces, icon, summary, body, actions, hints, expire}
	if f.onNotify != nil {
		f.onNotify()
	}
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
	methods := map[string]any{"Notify": server.Notify}
	if !server.noCapabilities {
		methods["GetCapabilities"] = server.GetCapabilities
	}
	if err := conn.ExportMethodTable(methods, "/org/freedesktop/Notifications", "org.freedesktop.Notifications"); err != nil {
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

func staticIcon(name, content string) func() fyne.Resource {
	icon := fyne.NewStaticResource(name, []byte(content))

	return func() fyne.Resource { return icon }
}

func TestDBusNotificationSenderNotify(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{
		icon:     staticIcon("icon.png", "icon bytes"),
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

// Clearing the cache of the app removes the icon file.
func TestDBusNotificationSenderRestoresRemovedIcon(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{
		icon:     staticIcon("icon.png", "icon bytes"),
		cacheDir: cacheDir,
	})

	sender.Send(notifications.Payload{Title: "first"})
	server.next(t)
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatal(err)
	}
	sender.Send(notifications.Payload{Title: "second"})

	content, err := os.ReadFile(server.next(t).icon)
	if err != nil || string(content) != "icon bytes" {
		t.Errorf("icon file: %q, %v", content, err)
	}
}

// Some servers cache the icon by its path, so each icon has a file of its own.
func TestDBusNotificationSenderFollowsAppIcon(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	cacheDir := filepath.Join(t.TempDir(), "cache")
	holder := newAppIconHolder(nil)
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{icon: holder.Get, cacheDir: cacheDir})

	var icons []fyne.Resource
	for _, info := range config.ApplicationIcons() {
		for _, background := range []string{"dark", "light"} {
			name := "app-" + string(info.ID) + "-" + background + ".png"
			icons = append(icons, fyne.NewStaticResource(name, []byte(name)))
		}
	}
	// And back to one whose file is already there.
	icons = append(icons, icons[0])

	paths := map[string]string{}
	for _, icon := range icons {
		holder.Set(icon)
		sender.Send(notifications.Payload{Title: icon.Name()})
		got := server.next(t)

		content, err := os.ReadFile(got.icon)
		if err != nil || string(content) != icon.Name() {
			t.Errorf("%s: icon file %q: %q, %v", icon.Name(), got.icon, content, err)
		}
		if other, ok := paths[got.icon]; ok && other != icon.Name() {
			t.Errorf("%s and %s share %q", icon.Name(), other, got.icon)
		}
		paths[got.icon] = icon.Name()
	}
}

func TestCleanNotificationText(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "valid", text: "Привет 👋 <b>", want: "Привет 👋 <b>"},
		{name: "invalid byte", text: "a\xffb", want: "a\uFFFDb"},
		{name: "character cut in half", text: "caf\xc3", want: "caf\uFFFD"},
		{name: "emoji cut in half", text: "hi \xf0\x9f", want: "hi \uFFFD"},
		{name: "NUL", text: "a\x00b", want: "ab"},
		{name: "control characters", text: "a\r\x1b[1m\x7f\u0085b", want: "a[1mb"},
		{name: "line breaks and tabs", text: "a\n\tb", want: "a\n\tb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanNotificationText(tt.text); got != tt.want {
				t.Errorf("cleanNotificationText(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestDBusNotificationSenderCleansText(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{capabilities: []string{"body-markup"}}
	serveNotifications(t, server)
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{})

	sender.Send(notifications.Payload{Title: "@Bob\x00\xff", Content: "<caf\xc3\x00"})
	got := server.next(t)

	if got.summary != "@Bob\uFFFD" || got.body != "&lt;caf\uFFFD" {
		t.Errorf("unexpected notification: %q %q", got.summary, got.body)
	}
}

// Without an answer about markup, showing tags as text is the safe side.
func TestDBusNotificationSenderWithoutCapabilities(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{noCapabilities: true}
	serveNotifications(t, server)
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{})

	sender.Send(notifications.Payload{Title: "title", Content: "<b>"})

	if got := server.next(t); got.body != "&lt;b&gt;" {
		t.Errorf("body = %q", got.body)
	}
}

// cuttableBus puts a proxy in front of the session bus of the test. It returns
// the address of the proxy and a function which drops the connections made
// through it.
func cuttableBus(t *testing.T) (string, func()) {
	t.Helper()
	upstream := strings.TrimPrefix(os.Getenv("DBUS_SESSION_BUS_ADDRESS"), "unix:")
	upstream, _, _ = strings.Cut(upstream, ",")
	network := strings.Replace(strings.TrimPrefix(upstream, "path="), "abstract=", "@", 1)

	dir, err := os.MkdirTemp("", "cutbus")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "bus")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var conns []net.Conn
	cut := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		conns = nil
	}
	t.Cleanup(func() {
		_ = listener.Close()
		cut()
	})
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			// #nosec G704 -- the address is of the private daemon of the test.
			daemon, err := net.Dial("unix", network)
			if err != nil {
				_ = client.Close()

				continue
			}
			mu.Lock()
			conns = append(conns, client, daemon)
			mu.Unlock()
			go func() { _, _ = io.Copy(daemon, client) }()
			go func() { _, _ = io.Copy(client, daemon) }()
		}
	}()

	return "unix:path=" + socket, cut
}

func TestDBusNotificationSenderConnectionLostDuringCall(t *testing.T) {
	tests := []struct {
		name string
		hook func(server *fakeNotificationServer, lose func())
	}{
		{
			// Nothing has been shown yet, so it is sent again.
			name: "before the notification",
			hook: func(server *fakeNotificationServer, lose func()) { server.onGetCapabilities = lose },
		},
		{
			// The server may show it already, so it is not sent again.
			name: "during the notification",
			hook: func(server *fakeNotificationServer, lose func()) { server.onNotify = lose },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			startNotificationBus(t)
			proxy, cut := cuttableBus(t)
			var once sync.Once
			server := &fakeNotificationServer{}
			tt.hook(server, func() { once.Do(cut) })
			// The server connects directly, only the sender goes through the proxy.
			serveNotifications(t, server)
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", proxy)
			sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{})

			sender.Send(notifications.Payload{Title: "first"})
			sender.Send(notifications.Payload{Title: "second"})

			for _, want := range []string{"first", "second"} {
				if got := server.next(t); got.summary != want {
					t.Fatalf("summary = %q, want %q", got.summary, want)
				}
			}
		})
	}
}

func TestDBusNotificationSenderWithoutIcon(t *testing.T) {
	startNotificationBus(t)
	server := &fakeNotificationServer{}
	serveNotifications(t, server)
	sender, _, _ := newTestDBusSender(t, dbusNotificationConfig{
		icon: staticIcon("icon.png", "icon bytes"),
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

	logs.waitFor(t, "deadline exceeded")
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
