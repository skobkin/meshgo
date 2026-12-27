package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/logging"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

// pairingNode notes what each attempt was allowed to do.
type pairingNode struct {
	*radiotest.Node

	mu      sync.Mutex
	allowed bool
	// attempts has, for each one, whether it could ask the user.
	attempts []bool
}

func (n *pairingNode) AllowPairing() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.allowed = true
}

func (n *pairingNode) Connect(context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.attempts = append(n.attempts, n.allowed)
	n.allowed = false

	return nil
}

func (n *pairingNode) expectAttempts(t *testing.T, want ...bool) {
	t.Helper()
	synctest.Wait()
	n.mu.Lock()
	defer n.mu.Unlock()
	if !slices.Equal(n.attempts, want) {
		t.Fatalf("attempts allowed to pair %v, want %v", n.attempts, want)
	}
}

func TestRuntimeDisconnectAndRetry(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		codec, err := radio.NewMeshtasticCodec()
		if err != nil {
			t.Fatalf("create codec: %v", err)
		}
		cfg := config.Default()
		cfg.Connection.Transport = config.TransportIP
		cfg.Connection.Host = "192.0.2.10"
		node := &pairingNode{Node: radiotest.NewNode("Demo")}
		connTr := &SwitchableTransport{transport: node, cfg: cfg.Connection, prompts: &BluetoothPrompts{}}
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		statuses := messageBus.Subscribe(bus.TopicConnStatus)
		logMgr := logging.NewManager()
		rt := &Runtime{
			Core: RuntimeCore{
				Paths:      Paths{ConfigFile: filepath.Join(dir, "config.json"), LogFile: filepath.Join(dir, "app.log")},
				Config:     cfg,
				LogManager: logMgr,
			},
			Domain: RuntimeDomain{ChatStore: domain.NewChatStore(), NodeStore: domain.NewNodeStore()},
			Connectivity: RuntimeConnectivity{
				ConnectionTransport: connTr,
				Radio:               radio.NewService(slog.New(slog.DiscardHandler), messageBus, connTr, codec),
			},
		}
		defer func() {
			cancel()
			synctest.Wait()
			messageBus.Close()
			_ = logMgr.Close()
		}()
		published := func() []busmsg.ConnectionStatus {
			synctest.Wait()
			var all []busmsg.ConnectionStatus
			for len(statuses) > 0 {
				status, _ := (<-statuses).(busmsg.ConnectionStatus)
				all = append(all, status)
			}

			return all
		}
		rt.Connectivity.Radio.Start(ctx)
		node.expectAttempts(t, false)
		published()

		rt.DisconnectNode()
		if got := published(); len(got) != 1 || got[0].Paused != busmsg.ConnectionPauseManual {
			t.Fatalf("statuses after disconnecting: %+v", got)
		}
		rt.RetryConnection()
		node.expectAttempts(t, false, true)

		rt.DisconnectNode()
		published()
		next := rt.CurrentConfig()
		next.Connection.Host = "192.0.2.11"
		if err := rt.SaveAndApplyConfig(next); err != nil {
			t.Fatalf("save and apply config: %v", err)
		}
		time.Sleep(time.Hour)
		got := published()
		if len(got) != 1 || got[0].State != busmsg.ConnectionStateDisconnected ||
			got[0].Paused != busmsg.ConnectionPauseManual || got[0].Target != "192.0.2.11:4403" {
			t.Fatalf("statuses after saving offline: %+v", got)
		}
		node.expectAttempts(t, false, true)
	})
}

func TestNotificationServiceKeepsQuietAboutAManualDisconnect(t *testing.T) {
	messageBus := newTestMessageBus(t)
	cfg := config.Default()
	cfg.UI.Notifications.NotifyWhenFocused = true
	sender := newCollectingNotificationSender()
	service := NewNotificationService(
		messageBus, domain.NewChatStore(), domain.NewNodeStore(),
		func() config.AppConfig { return cfg }, func() bool { return false }, sender, nil,
	)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service.Start(ctx)
	publish := func(state busmsg.ConnectionState, paused busmsg.ConnectionPause) {
		messageBus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{
			State: state, Paused: paused, TransportName: "ip", Target: "192.0.2.10:4403",
		})
	}

	publish(busmsg.ConnectionStateConnected, busmsg.ConnectionPauseNone)
	sender.waitForCount(t, 1)
	publish(busmsg.ConnectionStateDisconnected, busmsg.ConnectionPauseManual)
	publish(busmsg.ConnectionStateConnecting, busmsg.ConnectionPauseNone)
	publish(busmsg.ConnectionStateConnected, busmsg.ConnectionPauseNone)
	publish(busmsg.ConnectionStateReconnecting, busmsg.ConnectionPauseNone)
	publish(busmsg.ConnectionStateDisconnected, busmsg.ConnectionPauseFailed)

	got := sender.waitForCount(t, 3)
	var titles []string
	for _, notification := range got {
		titles = append(titles, notification.Title)
	}
	want := []string{"IP - connected", "IP - connected", "IP - disconnected"}
	if !slices.Equal(titles, want) {
		t.Fatalf("notifications %q, want %q", titles, want)
	}
}
