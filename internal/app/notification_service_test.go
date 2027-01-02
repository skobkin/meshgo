package app

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	updates "github.com/skobkin/go4updates"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/notifications"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestNotificationServiceIncomingDMMessage(t *testing.T) {
	messageBus := newTestMessageBus(t)
	chatStore := domain.NewChatStore()
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{
		NodeID:    "!12345678",
		LongName:  "Alice",
		ShortName: "ALC",
	})
	cfg := config.Default()
	foreground := false
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		chatStore,
		nodeStore,
		func() config.AppConfig { return cfg },
		func() bool { return foreground },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicTextMessage, domain.ChatMessage{
		ChatKey:         domain.ChatKeyForDM("!12345678"),
		Direction:       domain.MessageDirectionIn,
		Body:            "Hello there",
		MetaJSON:        `{"from":"!12345678"}`,
		DeviceMessageID: "1",
	})

	gotNotifications := sender.waitForCount(t, 1)
	if got := gotNotifications[0].Title; got != "@Alice" {
		t.Fatalf("expected title @Alice, got %q", got)
	}
	if got := gotNotifications[0].Content; got != "Alice: Hello there" {
		t.Fatalf("expected content %q, got %q", "Alice: Hello there", got)
	}
}

func TestNotificationServiceIncomingChannelMessage(t *testing.T) {
	messageBus := newTestMessageBus(t)
	chatStore := domain.NewChatStore()
	chatStore.UpsertChat(domain.Chat{
		Key:       domain.ChatKeyForChannel(0),
		Title:     "General",
		Type:      domain.ChatTypeChannel,
		UpdatedAt: time.Now(),
	})
	nodeStore := domain.NewNodeStore()
	nodeStore.Upsert(domain.Node{
		NodeID:    "!87654321",
		ShortName: "B0B",
	})
	cfg := config.Default()
	foreground := false
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		chatStore,
		nodeStore,
		func() config.AppConfig { return cfg },
		func() bool { return foreground },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicTextMessage, domain.ChatMessage{
		ChatKey:   domain.ChatKeyForChannel(0),
		Direction: domain.MessageDirectionIn,
		Body:      "Hi channel",
		MetaJSON:  `{"from":"!87654321"}`,
	})

	gotNotifications := sender.waitForCount(t, 1)
	if got := gotNotifications[0].Title; got != "#General" {
		t.Fatalf("expected title #General, got %q", got)
	}
	if got := gotNotifications[0].Content; got != "B0B: Hi channel" {
		t.Fatalf("expected content %q, got %q", "B0B: Hi channel", got)
	}
}

func TestNotificationServiceSkipsOutgoingMessages(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig { return cfg },
		func() bool { return false },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicTextMessage, domain.ChatMessage{
		ChatKey:   domain.ChatKeyForChannel(0),
		Direction: domain.MessageDirectionOut,
		Body:      "outgoing",
	})

	sender.assertCount(t, 0)
}

func TestNotificationServiceNodeDiscoveredFormatting(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig { return cfg },
		func() bool { return false },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicNodeDiscovered, domain.NodeDiscovered{
		NodeID: "!00000001",
		Node: domain.Node{
			NodeID:    "!00000001",
			ShortName: "ABCD",
			LongName:  "Alpha Node",
		},
	})
	messageBus.Publish(bus.TopicNodeDiscovered, domain.NodeDiscovered{
		NodeID: "!00000002",
		Node: domain.Node{
			NodeID: "!00000002",
		},
	})

	gotNotifications := sender.waitForCount(t, 2)
	if got := gotNotifications[0].Title; got != notificationTitleNodeDiscovered {
		t.Fatalf("expected title %q, got %q", notificationTitleNodeDiscovered, got)
	}
	if got := gotNotifications[0].Content; got != "[ABCD] Alpha Node" {
		t.Fatalf("expected content %q, got %q", "[ABCD] Alpha Node", got)
	}
	if got := gotNotifications[1].Content; got != "!00000002" {
		t.Fatalf("expected node id fallback, got %q", got)
	}
}

func TestNodeDiscoveredContent(t *testing.T) {
	yes := true
	tests := []struct {
		name string
		node domain.Node
		want string
	}{
		{name: "short and long", node: domain.Node{ShortName: "ABCD", LongName: "Alpha Node"}, want: "[ABCD] Alpha Node"},
		{name: "long only", node: domain.Node{LongName: "Alpha Node"}, want: "Alpha Node"},
		{name: "short only", node: domain.Node{ShortName: "ABCD"}, want: "[ABCD]"},
		{name: "unnamed", want: "!00000001"},
		{name: "unnamed unmessageable", node: domain.Node{IsUnmessageable: &yes}, want: "!00000001"},
	}

	for _, tc := range tests {
		got := nodeDiscoveredContent(domain.NodeDiscovered{NodeID: "!00000001", Node: tc.node})
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
	if got := nodeDiscoveredContent(domain.NodeDiscovered{}); got != "unknown" {
		t.Errorf("no ID: got %q", got)
	}
}

func TestNotificationServiceConnectionStatusFilteringAndFormatting(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig { return cfg },
		func() bool { return false },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "ip",
		Target:        "192.168.0.156:4403",
	})
	gotNotifications := sender.waitForCount(t, 1)
	if got := gotNotifications[0].Title; got != "IP - connected" {
		t.Fatalf("expected connected title, got %q", got)
	}

	// Duplicate consecutive state must be ignored.
	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "ip",
		Target:        "192.168.0.156:4403",
	})
	sender.assertCount(t, 1)

	// A short drop is not told about, neither way.
	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateReconnecting,
		TransportName: "ip",
		Target:        "192.168.0.156:4403",
	})
	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "ip",
		Target:        "192.168.0.156:4403",
	})
	sender.assertCount(t, 1)

	messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateDisconnected,
		TransportName: "serial",
		Target:        "/dev/ttyACM0",
		Err:           "read timeout",
	})
	gotNotifications = sender.waitForCount(t, 2)
	if got := gotNotifications[1].Title; got != "Serial - disconnected" {
		t.Fatalf("expected disconnected title, got %q", got)
	}
	if got := gotNotifications[1].Content; got != "/dev/ttyACM0 (error: read timeout)" {
		t.Fatalf("expected disconnected content with error, got %q", got)
	}
}

func TestNotificationServiceConnectionOutages(t *testing.T) {
	status := func(state busmsg.ConnectionState, target, errText string) busmsg.ConnectionStatus {
		return busmsg.ConnectionStatus{State: state, TransportName: "ip", Target: target, Err: errText}
	}
	connected := status(busmsg.ConnectionStateConnected, "node", "")
	connecting := status(busmsg.ConnectionStateConnecting, "node", "")
	reconnecting := status(busmsg.ConnectionStateReconnecting, "node", "timeout")
	refused := status(busmsg.ConnectionStateReconnecting, "node", "refused")
	paused := status(busmsg.ConnectionStateDisconnected, "node", "pairing needed")
	paused.Paused = busmsg.ConnectionPauseFailed
	manual := status(busmsg.ConnectionStateDisconnected, "node", "")
	manual.Paused = busmsg.ConnectionPauseManual
	other := status(busmsg.ConnectionStateConnected, "other", "")
	serial := connected
	serial.TransportName = "serial"

	// timeout stands for the node being away for too long. It does nothing if
	// no time is being measured.
	var timeout busmsg.ConnectionStatus
	const (
		up      = "IP - connected: node"
		lost    = "IP - connection lost: node (error: timeout)"
		refusal = "IP - connection lost: node (error: refused)"
		stopped = "IP - disconnected: node (error: pairing needed)"
	)
	tests := []struct {
		name  string
		steps []busmsg.ConnectionStatus
		want  []string
		// timers is how many times measuring has started.
		timers int
	}{
		{name: "first connection", steps: []busmsg.ConnectionStatus{connecting, connected, connected}, want: []string{up}},
		{
			name:  "short drop",
			steps: []busmsg.ConnectionStatus{connected, reconnecting, connecting, reconnecting, connecting, connected, timeout},
			want:  []string{up}, timers: 1,
		},
		{
			name: "long outage with the latest error",
			steps: []busmsg.ConnectionStatus{
				connected, reconnecting, connecting, refused, connecting, timeout, reconnecting, connecting, connected,
				connected,
			},
			want: []string{up, refusal, up}, timers: 1,
		},
		{
			name: "every outage is measured",
			steps: []busmsg.ConnectionStatus{
				connected, reconnecting, connected, reconnecting, timeout, connected, reconnecting, connected,
			},
			want: []string{up, lost, up}, timers: 3,
		},
		{
			name: "pairing pause during an outage",
			steps: []busmsg.ConnectionStatus{
				connected, reconnecting, connecting, paused, timeout, connecting, reconnecting, timeout, connected,
			},
			want: []string{up, stopped, up}, timers: 1,
		},
		{
			name:  "pairing pause after the loss was told",
			steps: []busmsg.ConnectionStatus{connected, reconnecting, timeout, connecting, paused, connecting, connected},
			want:  []string{up, lost, stopped, up}, timers: 1,
		},
		{
			name: "manual disconnect during an outage",
			steps: []busmsg.ConnectionStatus{
				connected, reconnecting, manual, timeout, connecting, reconnecting, timeout, connected,
			},
			want: []string{up, up}, timers: 1,
		},
		{
			name: "another target",
			steps: []busmsg.ConnectionStatus{
				connected, status(busmsg.ConnectionStateReconnecting, "other", "closed"), timeout,
				status(busmsg.ConnectionStateConnecting, "other", ""), other,
			},
			want: []string{up, "IP - connected: other"},
		},
		{
			name: "another target during an outage and back",
			steps: []busmsg.ConnectionStatus{
				connected, reconnecting, status(busmsg.ConnectionStateConnecting, "other", ""), timeout, connecting, connected,
			},
			want: []string{up, up}, timers: 1,
		},
		{
			name:  "another transport",
			steps: []busmsg.ConnectionStatus{connected, serial},
			want:  []string{up, "Serial - connected: node"},
		},
		{
			name:  "unreachable from the start",
			steps: []busmsg.ConnectionStatus{connecting, reconnecting, connecting, reconnecting, timeout, connected},
			want:  []string{up},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sender := newCollectingNotificationSender()
			service := NewNotificationService(
				nil, nil, nil, config.Default, func() bool { return false }, sender, nil,
			)
			timers := 0
			service.after = func(limit time.Duration) <-chan time.Time {
				if limit != time.Minute {
					t.Errorf("measuring %s", limit)
				}
				timers++

				return make(chan time.Time)
			}

			for _, step := range test.steps {
				switch {
				case step != timeout:
					service.handleConnectionStatus(step)
				case service.outage != nil:
					service.handleOutage()
				}
			}

			var got []string
			for _, notification := range sender.snapshot() {
				got = append(got, notification.Title+": "+notification.Content)
			}
			if !slices.Equal(got, test.want) || timers != test.timers {
				t.Fatalf("got %q with %d timers, want %q with %d", got, timers, test.want, test.timers)
			}
		})
	}
}

// The settings and the foreground are those of the moment when a notification is
// due.
func TestNotificationServiceOutageTiming(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		cfg := config.Default()
		cfg.UI.Notifications.Events.ConnectionStatus = false
		foreground := false
		messageBus := newTestMessageBus(t)
		sender := newCollectingNotificationSender()
		service := NewNotificationService(
			messageBus, nil, nil,
			func() config.AppConfig {
				mu.Lock()
				defer mu.Unlock()

				return cfg
			},
			func() bool {
				mu.Lock()
				defer mu.Unlock()

				return foreground
			},
			sender, nil,
		)
		ctx, cancel := context.WithCancel(t.Context())
		// The service leaves the bus before it is closed.
		defer synctest.Wait()
		defer cancel()
		service.Start(ctx)
		publish := func(state busmsg.ConnectionState) {
			messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
				State: state, TransportName: "ip", Target: "node",
			})
			synctest.Wait()
		}
		set := func(enabled, focused bool) {
			mu.Lock()
			defer mu.Unlock()
			cfg.UI.Notifications.Events.ConnectionStatus = enabled
			foreground = focused
		}
		expect := func(titles ...string) {
			t.Helper()
			synctest.Wait()
			var got []string
			for _, notification := range sender.snapshot() {
				got = append(got, notification.Title)
			}
			if !slices.Equal(got, titles) {
				t.Fatalf("got %q, want %q", got, titles)
			}
		}

		publish(busmsg.ConnectionStateConnected)
		publish(busmsg.ConnectionStateReconnecting)
		set(true, false)
		time.Sleep(outageLimit - time.Second)
		publish(busmsg.ConnectionStateConnecting)
		expect()
		time.Sleep(time.Second)
		expect("IP - connection lost")
		publish(busmsg.ConnectionStateConnected)
		expect("IP - connection lost", "IP - connected")

		// The loss is not shown to a user who is looking, but the return counts
		// as one from a long outage.
		publish(busmsg.ConnectionStateReconnecting)
		set(true, true)
		time.Sleep(outageLimit)
		synctest.Wait()
		set(true, false)
		publish(busmsg.ConnectionStateConnected)
		expect("IP - connection lost", "IP - connected", "IP - connected")

		// Stopped measuring.
		publish(busmsg.ConnectionStateReconnecting)
		publish(busmsg.ConnectionStateConnected)
		time.Sleep(2 * outageLimit)
		expect("IP - connection lost", "IP - connected", "IP - connected")
	})
}

func TestNotificationServiceForegroundAndPerTypeSettings(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	var cfgMu sync.RWMutex
	foreground := true
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig {
			cfgMu.RLock()
			defer cfgMu.RUnlock()

			return cfg
		},
		func() bool { return foreground },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	message := domain.ChatMessage{
		ChatKey:   domain.ChatKeyForDM("!12345678"),
		Direction: domain.MessageDirectionIn,
		Body:      "hello",
		MetaJSON:  `{"from":"!12345678"}`,
	}

	// Focused app + notify_when_focused=false -> suppressed.
	messageBus.Publish(bus.TopicTextMessage, message)
	sender.assertCount(t, 0)

	cfgMu.Lock()
	cfg.UI.Notifications.NotifyWhenFocused = true
	cfgMu.Unlock()
	messageBus.Publish(bus.TopicTextMessage, message)
	sender.waitForCount(t, 1)

	cfgMu.Lock()
	cfg.UI.Notifications.Events.IncomingMessage = false
	cfgMu.Unlock()
	messageBus.Publish(bus.TopicTextMessage, message)
	sender.assertCount(t, 1)
}

func TestNotificationServiceUpdateAvailableOnLaterSnapshot(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig { return cfg },
		func() bool { return false },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpToDate,
		Latest:         &updates.Release{Version: "1.1.0"},
	})
	sender.assertCount(t, 0)

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.1.0"},
	})
	gotNotifications := sender.waitForCount(t, 1)
	if got := gotNotifications[0].Title; got != "Update available: 1.1.0" {
		t.Fatalf("expected update title, got %q", got)
	}
}

func TestNotificationServiceUpdateAvailableDedupesAndNotifiesNewer(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig { return cfg },
		func() bool { return false },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.1.0"},
	})
	sender.waitForCount(t, 1)

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.1.0"},
	})
	sender.assertCount(t, 1)

	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.2.0"},
	})
	gotNotifications := sender.waitForCount(t, 2)
	if got := gotNotifications[1].Title; got != "Update available: 1.2.0" {
		t.Fatalf("expected newer update notification, got %q", got)
	}
}

func TestNotificationServiceUpdateAvailableRespectsSettingsAndForeground(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	var cfgMu sync.RWMutex
	foreground := true
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		domain.NewChatStore(),
		domain.NewNodeStore(),
		func() config.AppConfig {
			cfgMu.RLock()
			defer cfgMu.RUnlock()

			return cfg
		},
		func() bool { return foreground },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	snapshot := updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.1.0"},
	}
	messageBus.Publish(bus.TopicUpdateSnapshot, snapshot)
	sender.assertCount(t, 0)

	cfgMu.Lock()
	cfg.UI.Notifications.NotifyWhenFocused = true
	cfg.UI.Notifications.Events.UpdateAvailable = false
	cfgMu.Unlock()
	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.2.0"},
	})
	sender.assertCount(t, 0)

	cfgMu.Lock()
	cfg.UI.Notifications.Events.UpdateAvailable = true
	cfgMu.Unlock()
	messageBus.Publish(bus.TopicUpdateSnapshot, updates.Result{
		CurrentVersion: "1.0.0",
		Status:         updates.StatusUpdateAvailable,
		Latest:         &updates.Release{Version: "1.3.0"},
	})
	gotNotifications := sender.waitForCount(t, 1)
	if got := gotNotifications[0].Title; got != "Update available: 1.3.0" {
		t.Fatalf("expected update title after enabling, got %q", got)
	}
}

func TestNotificationServiceNamesTheChannelOfALateMessage(t *testing.T) {
	messageBus := newTestMessageBus(t)
	chatStore := domain.NewChatStore()
	known := []domain.ChannelSlot{{Index: 0, Title: "A", Token: "a"}, {Index: 1, Title: "B", Token: "b"}}
	swapped := domain.ChannelSet{Slots: []domain.ChannelSlot{
		{Index: 0, Title: "B", Token: "b"}, {Index: 1, Title: "A", Token: "a"},
	}}
	chatStore.ApplyChannelPlan(domain.PlanChannelMoves(nil, domain.ChannelSet{Slots: known}, nil))
	chatStore.ApplyChannelPlan(domain.PlanChannelMoves(known, swapped, chatStore.ChatListSorted()))

	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus,
		chatStore,
		domain.NewNodeStore(),
		config.Default,
		func() bool { return false },
		sender,
		nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)

	// Received on slot 1 before the swap, delivered after it.
	messageBus.Publish(bus.TopicTextMessage, domain.ChatMessage{
		ChatKey:   domain.ChatKeyForChannel(1),
		Direction: domain.MessageDirectionIn,
		Body:      "hi",
	})

	if got := sender.waitForCount(t, 1)[0].Title; got != "#B" {
		t.Fatalf("expected title #B, got %q", got)
	}
}

func newTestMessageBus(t *testing.T) *bus.PubSubBus {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	t.Cleanup(func() {
		messageBus.Close()
	})

	return messageBus
}

type collectingNotificationSender struct {
	mu            sync.Mutex
	notifications []notifications.Payload
	changes       chan struct{}
}

func newCollectingNotificationSender() *collectingNotificationSender {
	return &collectingNotificationSender{
		changes: make(chan struct{}, 1),
	}
}

func (s *collectingNotificationSender) Send(notification notifications.Payload) {
	s.mu.Lock()
	s.notifications = append(s.notifications, notification)
	s.mu.Unlock()

	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func (s *collectingNotificationSender) snapshot() []notifications.Payload {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]notifications.Payload, len(s.notifications))
	copy(out, s.notifications)

	return out
}

func (s *collectingNotificationSender) waitForCount(t *testing.T, expected int) []notifications.Payload {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		current := s.snapshot()
		if len(current) >= expected {
			return current
		}
		select {
		case <-s.changes:
		case <-time.After(10 * time.Millisecond):
		}
	}

	t.Fatalf("timed out waiting for %d notifications", expected)

	return nil
}

func (s *collectingNotificationSender) assertCount(t *testing.T, expected int) {
	t.Helper()

	time.Sleep(100 * time.Millisecond)
	current := s.snapshot()
	if len(current) != expected {
		t.Fatalf("expected %d notifications, got %d", expected, len(current))
	}
}

func TestNotificationServiceKeepsQuietWithoutAnAddress(t *testing.T) {
	cfg := config.Default()
	cfg.UI.Notifications.NotifyWhenFocused = true
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		newTestMessageBus(t), domain.NewChatStore(), domain.NewNodeStore(),
		func() config.AppConfig { return cfg }, func() bool { return false }, sender, slog.New(slog.DiscardHandler),
	)

	service.handleConnectionStatus(busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateConnecting, TransportName: "ip",
	})
	service.handleConnectionStatus(busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateDisconnected, TransportName: "ip",
		Paused: busmsg.ConnectionPauseNotConfigured, Err: "no node address is set",
	})

	sender.assertCount(t, 0)
}

func TestNotificationServiceWaypoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		cfg := config.Default()
		sender := newCollectingNotificationSender()
		service := NewNotificationService(
			messageBus, domain.NewChatStore(), domain.NewNodeStore(),
			func() config.AppConfig { return cfg }, func() bool { return false }, sender, nil,
		)
		ctx, cancel := context.WithCancel(t.Context())
		defer func() {
			cancel()
			synctest.Wait()
			messageBus.Close()
		}()
		service.Start(ctx)
		message := domain.ChatMessage{
			ChatKey: domain.ChatKeyForDM("!12345678"), Direction: domain.MessageDirectionIn, Body: "📍 Camp",
			MetaJSON: `{"from":"!12345678","waypoint_id":7}`,
		}

		// The chat line alone tells nothing, whatever the switch for messages says.
		messageBus.Publish(bus.TopicTextMessage, message)
		synctest.Wait()
		sender.assertCount(t, 0)

		messageBus.Publish(bus.TopicWaypointAdded, domain.WaypointAdded{Message: message})
		synctest.Wait()
		got := sender.snapshot()
		if len(got) != 1 || got[0].Title != "@!12345678" || got[0].Content != "!12345678: 📍 Camp" {
			t.Fatalf("unexpected notifications: %+v", got)
		}

		cfg.UI.Notifications.Events.Waypoints = false
		messageBus.Publish(bus.TopicWaypointAdded, domain.WaypointAdded{Message: message})
		synctest.Wait()
		sender.assertCount(t, 1)
	})
}
