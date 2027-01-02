package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/logging"
	"github.com/skobkin/meshgo/internal/mqttproxy"
	"github.com/skobkin/meshgo/internal/persistence"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/transport"
)

func TestRuntimeSaveAndApplyConfig_TransportSwitchResetsInMemoryStores(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)

	next := rt.Core.Config
	next.Connection.Transport = config.TransportSerial
	next.Connection.SerialPort = "/dev/ttyUSB0"
	next.Connection.SerialBaud = config.DefaultSerialBaud

	if err := rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}

	if got := len(rt.Domain.ChatStore.ChatListSorted()); got != 0 {
		t.Fatalf("expected chat store to be reset after transport switch, got %d chats", got)
	}
	if got := len(rt.Domain.NodeStore.SnapshotSorted()); got != 0 {
		t.Fatalf("expected node store to be reset after transport switch, got %d nodes", got)
	}
}

func TestRuntimeSaveAndApplyConfig_SameTransportKeepsInMemoryStores(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)

	next := rt.Core.Config
	next.Connection.Host = "192.168.1.20"

	if err := rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}

	if got := len(rt.Domain.ChatStore.ChatListSorted()); got == 0 {
		t.Fatalf("expected chat store to keep data when transport is unchanged")
	}
	if got := len(rt.Domain.NodeStore.SnapshotSorted()); got == 0 {
		t.Fatalf("expected node store to keep data when transport is unchanged")
	}
}

func TestRuntimeSaveAndApplyConfig_UnchangedConnectionSkipsTransportReapply(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	before := rt.Connectivity.ConnectionTransport.current()

	next := rt.Core.Config
	next.Logging.Level = "debug"

	if err := rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}

	after := rt.Connectivity.ConnectionTransport.current()
	if before != after {
		t.Fatalf("expected transport instance to stay the same when connection config is unchanged")
	}
}

func TestRuntimeSaveAndApplyConfig_ChangedConnectionReappliesTransport(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	before := rt.Connectivity.ConnectionTransport.current()

	next := rt.Core.Config
	next.Connection.Host = "192.168.1.20"

	if err := rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}

	after := rt.Connectivity.ConnectionTransport.current()
	if before == after {
		t.Fatalf("expected transport instance to change when connection config changes")
	}
}

func TestRuntimeClearDatabase_ClearsAllTables(t *testing.T) {
	ctx := context.Background()
	db, err := persistence.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	now := time.Now()
	nowUnix := now.Unix()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO chats(chat_key, type, title, last_sent_by_me_at, updated_at)
		VALUES(?, ?, ?, ?, ?)
	`, domain.ChatKeyForChannel(0), int(domain.ChatTypeChannel), "General", nowUnix, nowUnix); err != nil {
		t.Fatalf("seed chats: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO messages(chat_key, direction, body, status, at)
		VALUES(?, ?, ?, ?, ?)
	`, domain.ChatKeyForChannel(0), int(domain.MessageDirectionIn), "hello", int(domain.MessageStatusSent), nowUnix); err != nil {
		t.Fatalf("seed messages: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO nodes(node_id, last_heard_at, updated_at)
		VALUES(?, ?, ?)
	`, "!00000001", nowUnix, nowUnix); err != nil {
		t.Fatalf("seed nodes: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO traceroutes(request_id, target_node_id, started_at, updated_at, status)
		VALUES(?, ?, ?, ?, ?)
	`, "request-1", "!00000001", nowUnix, nowUnix, "in_progress"); err != nil {
		t.Fatalf("seed traceroutes: %v", err)
	}

	chatStore := domain.NewChatStore()
	chatStore.UpsertChat(domain.Chat{
		Key:       domain.ChatKeyForChannel(0),
		Type:      domain.ChatTypeChannel,
		Title:     "General",
		UpdatedAt: now,
	})
	chatStore.AppendMessage(domain.ChatMessage{
		ChatKey:   domain.ChatKeyForChannel(0),
		Direction: domain.MessageDirectionIn,
		Body:      "hello",
		Status:    domain.MessageStatusSent,
		At:        now,
	})

	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{
		NodeID:      "!00000001",
		ShortName:   "N1",
		LastHeardAt: now,
		UpdatedAt:   now,
	})

	rt := &Runtime{
		Persistence: RuntimePersistence{
			DB: db,
		},
		Domain: RuntimeDomain{
			ChatStore: chatStore,
			NodeStore: nodeStore,
		},
	}

	if err := rt.ClearDatabase(); err != nil {
		t.Fatalf("clear database: %v", err)
	}

	tableChecks := []struct {
		name  string
		query string
	}{
		{name: "messages", query: "SELECT COUNT(*) FROM messages;"},
		{name: "chats", query: "SELECT COUNT(*) FROM chats;"},
		{name: "nodes", query: "SELECT COUNT(*) FROM nodes;"},
		{name: "traceroutes", query: "SELECT COUNT(*) FROM traceroutes;"},
	}
	for _, table := range tableChecks {
		var count int
		if err := db.QueryRowContext(ctx, table.query).Scan(&count); err != nil {
			t.Fatalf("count rows in %s: %v", table.name, err)
		}
		if count != 0 {
			t.Fatalf("expected %s to be empty after clear, got %d rows", table.name, count)
		}
	}

	if got := len(chatStore.ChatListSorted()); got != 0 {
		t.Fatalf("expected chat store to be reset after clear, got %d chats", got)
	}
	if got := len(nodeStore.SnapshotSorted()); got != 0 {
		t.Fatalf("expected node store to be reset after clear, got %d nodes", got)
	}
}

func TestRuntimeCurrentConfigReturnsCopy(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)

	cfg := rt.CurrentConfig()
	cfg.Connection.Host = "10.0.0.1"

	current := rt.CurrentConfig()
	if current.Connection.Host != rt.Core.Config.Connection.Host {
		t.Fatalf("expected runtime config to be immutable copy, got host %q", current.Connection.Host)
	}
}

func TestRuntimeDeleteChat_RemovesPersistenceAndState(t *testing.T) {
	ctx := context.Background()
	db, err := persistence.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	now := time.Now()
	nowUnixMillis := now.UnixMilli()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO chats(chat_key, type, title, last_sent_by_me_at, updated_at)
		VALUES(?, ?, ?, ?, ?), (?, ?, ?, ?, ?)
	`,
		domain.ChatKeyForDM("!12345678"), int(domain.ChatTypeDM), "Alice", nowUnixMillis, nowUnixMillis,
		domain.ChatKeyForChannel(0), int(domain.ChatTypeChannel), "General", nowUnixMillis, nowUnixMillis,
	); err != nil {
		t.Fatalf("seed chats: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO messages(chat_key, device_message_id, reply_to_device_message_id, emoji, direction, body, status, at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?, ?)
	`,
		domain.ChatKeyForDM("!12345678"), "100", "99", 1, int(domain.MessageDirectionIn), "hello", int(domain.MessageStatusSent), nowUnixMillis,
		domain.ChatKeyForChannel(0), "101", nil, 0, int(domain.MessageDirectionIn), "world", int(domain.MessageStatusSent), nowUnixMillis,
	); err != nil {
		t.Fatalf("seed messages: %v", err)
	}

	configPath := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Default()
	cfg.Connection.Transport = config.TransportIP
	cfg.Connection.Host = "192.168.1.10"
	cfg.UI.LastSelectedChat = domain.ChatKeyForDM("!12345678")
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	chatStore := domain.NewChatStore()
	chatStore.Load(
		[]domain.Chat{
			{Key: domain.ChatKeyForDM("!12345678"), Title: "Alice", Type: domain.ChatTypeDM, UpdatedAt: now},
			{Key: domain.ChatKeyForChannel(0), Title: "General", Type: domain.ChatTypeChannel, UpdatedAt: now},
		},
		map[string][]domain.ChatMessage{
			domain.ChatKeyForDM("!12345678"): {
				{ChatKey: domain.ChatKeyForDM("!12345678"), DeviceMessageID: "100", Body: "hello", Direction: domain.MessageDirectionIn, Status: domain.MessageStatusSent, At: now},
			},
			domain.ChatKeyForChannel(0): {
				{ChatKey: domain.ChatKeyForChannel(0), DeviceMessageID: "101", Body: "world", Direction: domain.MessageDirectionIn, Status: domain.MessageStatusSent, At: now},
			},
		},
	)

	rt := &Runtime{
		Core: RuntimeCore{
			Config: cfg,
			Paths: Paths{
				ConfigFile: configPath,
			},
		},
		Persistence: RuntimePersistence{
			DB: db,
		},
		Domain: RuntimeDomain{
			ChatStore: chatStore,
		},
	}

	if err := rt.DeleteChat(domain.ChatKeyForDM("!12345678")); err != nil {
		t.Fatalf("delete dm chat: %v", err)
	}

	var chatCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chats WHERE chat_key = ?`, domain.ChatKeyForDM("!12345678")).Scan(&chatCount); err != nil {
		t.Fatalf("count dm chats: %v", err)
	}
	if chatCount != 0 {
		t.Fatalf("expected dm chat row to be removed, got %d", chatCount)
	}
	var messageCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE chat_key = ?`, domain.ChatKeyForDM("!12345678")).Scan(&messageCount); err != nil {
		t.Fatalf("count dm messages: %v", err)
	}
	if messageCount != 0 {
		t.Fatalf("expected dm messages to be removed, got %d", messageCount)
	}
	if _, ok := chatStore.ChatByKey(domain.ChatKeyForDM("!12345678")); ok {
		t.Fatalf("expected dm chat to be removed from store")
	}
	if got := len(chatStore.Messages(domain.ChatKeyForDM("!12345678"))); got != 0 {
		t.Fatalf("expected dm chat messages to be removed from store, got %d", got)
	}
	if rt.Core.Config.UI.LastSelectedChat != "" {
		t.Fatalf("expected last selected chat to be cleared, got %q", rt.Core.Config.UI.LastSelectedChat)
	}
	loadedCfg, err := config.Load(configPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if loadedCfg.UI.LastSelectedChat != "" {
		t.Fatalf("expected persisted last selected chat to be cleared, got %q", loadedCfg.UI.LastSelectedChat)
	}
}

func TestRuntimeDeleteChat_RejectsNonDMChat(t *testing.T) {
	rt := &Runtime{}

	err := rt.DeleteChat(domain.ChatKeyForChannel(0))
	if err == nil || !strings.Contains(err.Error(), "cannot be deleted") {
		t.Fatalf("expected a current channel to be refused, got %v", err)
	}
}

func TestRuntimeDeleteChat_RemovedChannel(t *testing.T) {
	ctx := context.Background()
	db, err := persistence.Open(ctx, filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	key := domain.ChatKeyForRetired("0123")
	msg := domain.ChatMessage{ChatKey: key, Body: "old", At: time.Now()}
	if _, err := persistence.NewMessageRepo(db).Insert(ctx, msg); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	if err := persistence.NewChatRepo(db).Upsert(ctx, domain.Chat{Key: key, Title: "Old", Type: domain.ChatTypeChannel}); err != nil {
		t.Fatalf("seed chat: %v", err)
	}
	store := domain.NewChatStore()
	store.AppendMessage(msg)
	rt := &Runtime{
		Persistence: RuntimePersistence{DB: db},
		Domain:      RuntimeDomain{ChatStore: store},
	}

	if err := rt.DeleteChat(key); err != nil {
		t.Fatalf("delete removed channel: %v", err)
	}

	var rows int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM chats) + (SELECT COUNT(*) FROM messages)`).Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 0 {
		t.Fatalf("expected no rows, got %d", rows)
	}
	if _, ok := store.ChatByKey(key); ok {
		t.Fatalf("expected the chat to leave the store")
	}
}

func TestRuntimeSaveAndApplyConfig_ActivityBlinkRestartsNothing(t *testing.T) {
	// A broker which never answers, so that a new session would connect again.
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan struct{}, 8)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
			accepted <- struct{}{}
		}
	}()

	rt := newRuntimeForSaveConfigTests(t)
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	t.Cleanup(messageBus.Close)
	rt.Connectivity.MQTTProxy = mqttproxy.NewService(slog.New(slog.DiscardHandler), nil, true)
	rt.Connectivity.MQTTProxy.Start(t.Context(), messageBus)
	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected})
	messageBus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{MQTTProxySetup: &radio.MQTTProxySetup{
		NodeNum: 1,
		Config: &generated.ModuleConfig_MQTTConfig{
			Enabled: true, ProxyToClientEnabled: true, Address: listener.Addr().String(),
		},
	}})
	select {
	case <-accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy did not connect")
	}
	before := rt.Connectivity.ConnectionTransport.current()

	for _, blink := range []config.ActivityBlinkConfig{
		{},
		{Connection: true},
		{MQTT: true},
		{Connection: true, MQTT: true},
	} {
		next := rt.CurrentConfig()
		next.UI.ActivityBlink = blink
		if err := rt.SaveAndApplyConfig(next); err != nil {
			t.Fatalf("save and apply config: %v", err)
		}
		if got := rt.CurrentConfig(); got.UI.ActivityBlink != blink || !got.MQTT.AllowProxy {
			t.Fatalf("applied %+v, proxy allowed %t", got.UI.ActivityBlink, got.MQTT.AllowProxy)
		}
		if rt.Connectivity.ConnectionTransport.current() != before {
			t.Fatal("the transport was replaced")
		}
		if got := rt.Connectivity.MQTTProxy.Status().State; got != busmsg.MQTTProxyConnecting {
			t.Fatalf("proxy state %q", got)
		}
	}
	select {
	case <-accepted:
		t.Fatal("the proxy connected to the broker again")
	case <-time.After(200 * time.Millisecond):
	}
}

func newRuntimeForSaveConfigTests(t *testing.T) *Runtime {
	t.Helper()

	initial := config.Default()
	initial.Connection.Transport = config.TransportIP
	initial.Connection.Host = "192.168.1.10"

	chatStore := domain.NewChatStore()
	nodeStore := domain.NewNodeStore()
	now := time.Now()
	chatStore.UpsertChat(domain.Chat{
		Key:       domain.ChatKeyForChannel(0),
		Title:     "General",
		Type:      domain.ChatTypeChannel,
		UpdatedAt: now,
	})
	chatStore.AppendMessage(domain.ChatMessage{
		ChatKey:      domain.ChatKeyForChannel(0),
		Direction:    domain.MessageDirectionIn,
		Body:         "hello",
		Status:       domain.MessageStatusSent,
		At:           now,
		MetaJSON:     "",
		StatusReason: "",
	})
	nodeStore.Upsert(domain.Node{
		NodeID:      "!00000001",
		ShortName:   "N1",
		LastHeardAt: now,
		UpdatedAt:   now,
	})

	connTr, err := NewConnectionTransport(initial.Connection)
	if err != nil {
		t.Fatalf("new connection transport: %v", err)
	}

	logMgr := logging.NewManager()
	t.Cleanup(func() {
		_ = logMgr.Close()
	})

	db, err := persistence.Open(t.Context(), filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	rt := &Runtime{
		Persistence: RuntimePersistence{DB: db},
		Core: RuntimeCore{
			Paths: Paths{
				ConfigFile: filepath.Join(t.TempDir(), "config.json"),
				LogFile:    filepath.Join(t.TempDir(), "app.log"),
			},
			Config:     initial,
			LogManager: logMgr,
		},
		Domain: RuntimeDomain{
			ChatStore: chatStore,
			NodeStore: nodeStore,
		},
		Connectivity: RuntimeConnectivity{
			ConnectionTransport: connTr,
		},
	}

	return rt
}

func TestRuntimeSaveAndApplyConfig_AppliesTheMQTTProxySetting(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	rt.Connectivity.MQTTProxy = mqttproxy.NewService(slog.New(slog.DiscardHandler), nil, true)

	next := rt.Core.Config
	next.MQTT.AllowProxy = false
	// A step which comes after it fails.
	next.Logging.LogToFile = true
	rt.Core.Paths.LogFile = t.TempDir()
	if err := rt.SaveAndApplyConfig(next); err == nil {
		t.Fatal("a directory was taken for a log file")
	}
	if got := rt.Connectivity.MQTTProxy.Status().State; got != busmsg.MQTTProxyDisallowed {
		t.Fatalf("the proxy is still allowed: %s", got)
	}

	next.Logging.LogToFile = false
	next.MQTT.AllowProxy = true
	if err := rt.SaveAndApplyConfig(next); err != nil {
		t.Fatalf("save and apply config: %v", err)
	}
	if got := rt.Connectivity.MQTTProxy.Status().State; got != busmsg.MQTTProxyNoNode {
		t.Fatalf("the proxy is still turned off: %s", got)
	}
}

func TestRuntimeSaveAndApplyConfig_UnusableLogFileStillAppliesTheConnection(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	rt.Core.Paths.LogFile = t.TempDir()
	before := rt.Connectivity.ConnectionTransport.current()

	next := rt.Core.Config
	next.Connection.Host = "192.168.1.20"
	next.Logging.LogToFile = true
	err := rt.SaveAndApplyConfig(next)

	var warning *LoggingWarning
	if !errors.As(err, &warning) {
		t.Fatalf("expected a logging warning, got %v", err)
	}
	if rt.Connectivity.ConnectionTransport.current() == before {
		t.Fatal("the connection was not applied")
	}
}

func seedChatRow(t *testing.T, rt *Runtime) {
	t.Helper()
	chat := domain.Chat{Key: domain.ChatKeyForChannel(0), Title: "General", Type: domain.ChatTypeChannel}
	if err := persistence.NewChatRepo(rt.Persistence.DB).Upsert(t.Context(), chat); err != nil {
		t.Fatalf("seed chat: %v", err)
	}
}

func chatRows(t *testing.T, rt *Runtime) int {
	t.Helper()
	var count int
	if err := rt.Persistence.DB.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM chats`).Scan(&count); err != nil {
		t.Fatalf("count chats: %v", err)
	}

	return count
}

func freshRuntime(t *testing.T) *Runtime {
	t.Helper()
	rt := newRuntimeForSaveConfigTests(t)
	rt.Core.Config = config.Default()
	connTr, err := NewConnectionTransport(rt.Core.Config.Connection)
	if err != nil {
		t.Fatalf("new connection transport: %v", err)
	}
	rt.Connectivity.ConnectionTransport = connTr

	return rt
}

// Settings of the app itself must not wait for a node to be chosen.
func TestRuntimeSaveAndApplyConfig_FreshInstallSavesWithoutAnAddress(t *testing.T) {
	for _, transportType := range []config.TransportType{
		config.TransportIP, config.TransportSerial, config.TransportBluetooth,
	} {
		rt := freshRuntime(t)
		next := rt.CurrentConfig()
		next.Connection.Transport = transportType
		next.UI.Notifications.NotifyWhenFocused = true
		if err := rt.SaveAndApplyConfig(next); err != nil {
			t.Fatalf("%s: save and apply config: %v", transportType, err)
		}
		saved, err := config.Load(rt.Core.Paths.ConfigFile)
		if err != nil {
			t.Fatalf("%s: load config: %v", transportType, err)
		}
		if saved.Connection.Transport != transportType || !saved.UI.Notifications.NotifyWhenFocused {
			t.Fatalf("%s: saved %+v", transportType, saved)
		}
		var userAction *transport.UserActionError
		err = rt.Connectivity.ConnectionTransport.Connect(t.Context())
		if !errors.As(err, &userAction) || !errors.Is(err, transport.ErrNotConfigured) {
			t.Fatalf("%s: connect: %v", transportType, err)
		}
		if got := rt.Connectivity.ConnectionTransport.Name(); got != string(transportType) {
			t.Fatalf("%s: transport name %q", transportType, got)
		}
	}
}

// What is remembered meanwhile is saved without an address too.
func TestRuntimeRememberMapViewport_WithoutAnAddress(t *testing.T) {
	rt := freshRuntime(t)
	rt.RememberMapViewport(5, 1, 2)

	saved, err := config.Load(rt.Core.Paths.ConfigFile)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if !saved.UI.MapViewport.Set {
		t.Fatal("the viewport was not saved")
	}
}

func TestRuntimeSaveAndApplyConfig_RefusesToLoseTheAddress(t *testing.T) {
	tests := map[string]func(*config.ConnectionConfig){
		"cleared host":     func(c *config.ConnectionConfig) { c.Host = " " },
		"serial, no port":  func(c *config.ConnectionConfig) { c.Transport = config.TransportSerial },
		"bluetooth, empty": func(c *config.ConnectionConfig) { c.Transport = config.TransportBluetooth },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			rt := newRuntimeForSaveConfigTests(t)
			seedChatRow(t, rt)
			before := rt.Connectivity.ConnectionTransport.current()
			next := rt.CurrentConfig()
			change(&next.Connection)

			if err := rt.SaveAndApplyConfig(next); err == nil {
				t.Fatal("a connection without an address was saved")
			}
			if chatRows(t, rt) != 1 || len(rt.Domain.ChatStore.ChatListSorted()) != 1 {
				t.Fatal("the history was cleared")
			}
			if rt.CurrentConfig().Connection.Host != "192.168.1.10" ||
				rt.Connectivity.ConnectionTransport.current() != before {
				t.Fatal("the connection has changed")
			}
		})
	}
}

func TestRuntimeSaveAndApplyConfig_TransportSwitchClearsTheDatabase(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	queue := persistence.NewWriterQueue(slog.New(slog.DiscardHandler), 8)
	queue.Start(t.Context())
	rt.Persistence.WriterQueue = queue
	rt.Core.Config.UI.LastSelectedChat = domain.ChatKeyForChannel(0)
	// A write which is still waiting must not land after the clearing. It takes
	// the config lock, as a channel sync does, and what it remembers is kept.
	release := make(chan struct{})
	queue.Enqueue("earlier_write", func(context.Context) error {
		<-release
		rt.RememberMapViewport(5, 1, 2)
		seedChatRow(t, rt)

		return nil
	})
	next := rt.CurrentConfig()
	next.Connection.Transport = config.TransportSerial
	next.Connection.SerialPort = "/dev/ttyUSB0"
	done := make(chan error, 1)
	go func() { done <- rt.SaveAndApplyConfig(next) }()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the queued write: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("save and apply config: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the save and the queued write wait for each other")
	}

	if got := chatRows(t, rt); got != 0 {
		t.Fatalf("got %d chats in the database", got)
	}
	got := rt.CurrentConfig().UI
	if !got.MapViewport.Set || got.LastSelectedChat != domain.ChatKeyForChannel(0) {
		t.Fatalf("remembered values were lost: %+v", got)
	}
}

func TestRuntimeSaveAndApplyConfig_FailedClearChangesNothing(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	if err := rt.Persistence.DB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	before := rt.Connectivity.ConnectionTransport.current()
	next := rt.CurrentConfig()
	next.Connection.Transport = config.TransportSerial
	next.Connection.SerialPort = "/dev/ttyUSB0"

	if err := rt.SaveAndApplyConfig(next); err == nil {
		t.Fatal("expected the clearing to fail")
	}
	if rt.CurrentConfig().Connection.Transport != config.TransportIP ||
		rt.Connectivity.ConnectionTransport.current() != before ||
		len(rt.Domain.ChatStore.ChatListSorted()) != 1 {
		t.Fatal("something has changed")
	}
	if _, err := os.Stat(rt.Core.Paths.ConfigFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the config was written: %v", err)
	}
}

// A write which was queued before the clearing must not bring data back.
func TestRuntimeClearDatabase_WaitsForQueuedWrites(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	queue := persistence.NewWriterQueue(slog.New(slog.DiscardHandler), 8)
	queue.Start(t.Context())
	rt.Persistence.WriterQueue = queue
	release := make(chan struct{})
	queue.Enqueue("earlier_write", func(context.Context) error {
		<-release
		seedChatRow(t, rt)

		return nil
	})

	done := make(chan error, 1)
	go func() { done <- rt.ClearDatabase() }()
	select {
	case err := <-done:
		t.Fatalf("did not wait for the queued write: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("clear database: %v", err)
	}

	if got := chatRows(t, rt); got != 0 {
		t.Fatalf("got %d chats in the database", got)
	}
}

func TestRuntimeSaveAndApplyConfig_FailedWriteAfterClearTellsOfTheLoss(t *testing.T) {
	rt := newRuntimeForSaveConfigTests(t)
	seedChatRow(t, rt)
	// The config can't replace a directory.
	rt.Core.Paths.ConfigFile = t.TempDir()
	before := rt.Connectivity.ConnectionTransport.current()
	next := rt.CurrentConfig()
	next.Connection.Transport = config.TransportSerial
	next.Connection.SerialPort = "/dev/ttyUSB0"

	err := rt.SaveAndApplyConfig(next)

	if err == nil || !strings.Contains(err.Error(), "local history was cleared") {
		t.Fatalf("got %v", err)
	}
	if chatRows(t, rt) != 0 || len(rt.Domain.ChatStore.ChatListSorted()) != 0 {
		t.Fatal("the stores don't match the cleared database")
	}
	if rt.CurrentConfig().Connection.Transport != config.TransportIP ||
		rt.Connectivity.ConnectionTransport.current() != before {
		t.Fatal("the connection has changed")
	}
}
