package ui

import (
	"testing"

	"fyne.io/fyne/v2"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
	"github.com/skobkin/meshgo/internal/ui/widgets"
)

func headerLocalSnapshot(longName string) meshapp.LocalNodeSnapshot {
	return meshapp.LocalNodeSnapshot{
		ID:      "!abcd0001",
		Node:    domain.Node{NodeID: "!abcd0001", LongName: longName},
		Present: true,
	}
}

func TestDescribeWindowHeader(t *testing.T) {
	const target = "demo_0001"
	ready := busmsg.DownloadStatus{ChannelsReady: true}
	config := busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	nodes := func(received, total int) busmsg.DownloadStatus {
		return busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: received, NodesTotal: total}
	}
	conn := func(state busmsg.ConnectionState, err string) busmsg.ConnectionStatus {
		return busmsg.ConnectionStatus{State: state, TransportName: "bluetooth", Target: target, Err: err}
	}
	paused := func(pause busmsg.ConnectionPause) busmsg.ConnectionStatus {
		status := conn(busmsg.ConnectionStateDisconnected, "no\nanswer")
		status.Paused = pause

		return status
	}
	offered := func(state busmsg.ConnectionState) busmsg.ConnectionStatus {
		status := conn(state, "no\nanswer")
		status.OfferRetry = true

		return status
	}
	connected := conn(busmsg.ConnectionStateConnected, "")
	proxyConnected := busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Broker: "broker.example.invalid:1883"}
	base := func(glyph resources.UIIcon, tone fyne.ThemeColorName, text string) windowHeaderState {
		return windowHeaderState{
			glyph: glyph, tone: tone, text: text,
			transport: "BLE", transportName: "Bluetooth LE", target: target,
		}
	}
	with := func(state windowHeaderState, change func(*windowHeaderState)) windowHeaderState {
		change(&state)

		return state
	}
	centered := func(state windowHeaderState, stage, shortest string) windowHeaderState {
		state.stage, state.shortStage, state.shortestStage = stage, stage, shortest

		return state
	}
	readyState := with(base(resources.UIIconConnected, widgets.WindowColorGood, "Connected"),
		func(s *windowHeaderState) { s.connected, s.disconnect = true, true })
	loading := func(stage, short, shortest string, bar progressBarKind, value float64, counts bool) windowHeaderState {
		state := base(resources.UIIconConnecting, widgets.WindowColorWarn, "Connected")
		state.connected, state.syncing, state.disconnect = true, true, true
		state.stage, state.shortStage, state.shortestStage = stage, short, shortest
		state.bar, state.value, state.counts = bar, value, counts

		return state
	}
	settings := loading("Syncing · Loading settings…", "Syncing · Settings…", "Syncing…", progressBarAnimated, 0, false)
	counted := func(count string, bar progressBarKind, value float64) windowHeaderState {
		return loading("Syncing · "+count+" nodes", "Syncing · "+count, count, bar, value, true)
	}
	failed := func(retry bool) windowHeaderState {
		state := centered(base(resources.UIIconDisconnected, widgets.WindowColorBad, "Connection failed"),
			"Connection failed", "Failed")
		state.fullError, state.errorLine, state.retry = "no\nanswer", "no answer", retry

		return state
	}
	connecting := centered(base(resources.UIIconNodeConnecting, widgets.WindowColorAccent, "Connecting"),
		"Connecting…", "Connecting…")
	connecting.disconnect = true
	reconnecting := func(line, full string) windowHeaderState {
		state := centered(base(resources.UIIconNodeReconnecting, widgets.WindowColorWarn, "Reconnecting"),
			"Reconnecting…", "Retrying…")
		state.errorLine, state.fullError, state.disconnect = line, full, true

		return state
	}
	known := func(s *windowHeaderState) {
		s.nodeID, s.nodeName, s.canOpen = "!abcd0001", "Demo Node", true
	}

	tests := []struct {
		name string
		in   windowHeaderInput
		want windowHeaderState
	}{
		{
			name: "not configured",
			in: windowHeaderInput{
				Conn:      busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnecting, Target: " "},
				Download:  config,
				LocalNode: headerLocalSnapshot("Demo Node"),
				CanRetry:  true,
				Proxy:     proxyConnected,
			},
			want: centered(windowHeaderState{
				glyph: resources.UIIconNotConfigured, tone: widgets.WindowColorMuted, text: "Not configured",
			}, "Not configured", "Not set up"),
		},
		{
			name: "paused without an address",
			in: windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateDisconnected, Paused: busmsg.ConnectionPauseNotConfigured,
				Err: "no node address is set",
			}, CanRetry: true},
			want: centered(windowHeaderState{
				glyph: resources.UIIconNotConfigured, tone: widgets.WindowColorMuted, text: "Not configured",
			}, "Not configured", "Not set up"),
		},
		{
			name: "reconnecting without a target",
			in: windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateReconnecting, Err: "ip host is empty",
			}},
			want: centered(windowHeaderState{
				glyph: resources.UIIconNotConfigured, tone: widgets.WindowColorMuted, text: "Not configured",
				fullError: "ip host is empty",
			}, "Not configured", "Not set up"),
		},
		{name: "loading settings", in: windowHeaderInput{Conn: connected, Download: config}, want: settings},
		{name: "default stage", in: windowHeaderInput{Conn: connected}, want: settings},
		{
			name: "nodes with a total",
			in:   windowHeaderInput{Conn: connected, Download: nodes(45, 120)},
			want: counted("45 / 120", progressBarValue, 0.375),
		},
		{
			name: "all nodes stay amber",
			in:   windowHeaderInput{Conn: connected, Download: nodes(120, 120)},
			want: counted("120 / 120", progressBarValue, 1),
		},
		{
			name: "no total",
			in:   windowHeaderInput{Conn: connected, Download: nodes(45, 0)},
			want: counted("45", progressBarAnimated, 0),
		},
		{
			name: "more than the total",
			in:   windowHeaderInput{Conn: connected, Download: nodes(121, 120)},
			want: counted("121", progressBarAnimated, 0),
		},
		{
			name: "no node yet",
			in:   windowHeaderInput{Conn: connected, Download: nodes(0, 120)},
			want: counted("0", progressBarAnimated, 0),
		},
		{
			name: "retry",
			in: windowHeaderInput{
				Conn: connected, Download: busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry}, CanRetry: true,
			},
			want: loading("Syncing · Retrying soon…", "Retrying soon…", "Retrying…", progressBarNone, 0, false),
		},
		{
			name: "ready with identity",
			in: windowHeaderInput{
				Conn: connected, Download: ready, LocalNode: headerLocalSnapshot("Demo Node"), CanRetry: true,
			},
			want: with(readyState, known),
		},
		{
			name: "loading with identity",
			in:   windowHeaderInput{Conn: connected, Download: config, LocalNode: headerLocalSnapshot("Demo Node")},
			want: with(settings, known),
		},
		{
			name: "line breaks in the node name and target",
			in: windowHeaderInput{
				Conn: busmsg.ConnectionStatus{
					State: busmsg.ConnectionStateConnected, TransportName: "bluetooth", Target: "demo\n0001 ",
				},
				Download:  ready,
				LocalNode: headerLocalSnapshot("D\r\nN\tX"),
			},
			want: with(readyState, func(s *windowHeaderState) {
				s.target = "demo 0001"
				s.nodeID, s.nodeName, s.canOpen = "!abcd0001", "D N X", true
			}),
		},
		{
			name: "identity without a stored node",
			in: windowHeaderInput{
				Conn: connected, Download: ready,
				LocalNode: meshapp.LocalNodeSnapshot{ID: "!abcd0001", Node: domain.Node{NodeID: "!abcd0001"}},
			},
			want: with(readyState, func(s *windowHeaderState) {
				s.nodeID, s.nodeName = "!abcd0001", "!abcd0001"
			}),
		},
		{
			name: "other transports",
			in: windowHeaderInput{
				Conn: busmsg.ConnectionStatus{
					State: busmsg.ConnectionStateConnected, TransportName: "carrier\npigeon", Target: target,
				},
				Download: ready,
			},
			want: with(readyState, func(s *windowHeaderState) {
				s.transport, s.transportName = "carrier pigeon", "carrier pigeon"
			}),
		},
		{
			name: "first attempt",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateConnecting, ""), LocalNode: headerLocalSnapshot("Demo Node"),
				Proxy: proxyConnected,
			},
			want: connecting,
		},
		{
			name: "first attempt at another target",
			in:   windowHeaderInput{Conn: conn(busmsg.ConnectionStateReconnecting, "closed")},
			want: with(connecting, func(s *windowHeaderState) { s.fullError = "closed" }),
		},
		{
			name: "later attempt",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateConnecting, "dial:\n timed out"), FailedBefore: true,
			},
			want: reconnecting("dial: timed out", "dial:\n timed out"),
		},
		{
			name: "reconnecting",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateReconnecting, "connection\nrefused"), Download: config,
				FailedBefore: true, LocalNode: headerLocalSnapshot("Demo Node"), Proxy: proxyConnected,
			},
			want: reconnecting("connection refused", "connection\nrefused"),
		},
		{
			name: "reconnecting with a retry to offer",
			in: windowHeaderInput{
				Conn: offered(busmsg.ConnectionStateReconnecting), Download: config, CanRetry: true, FailedBefore: true,
			},
			want: with(reconnecting("no answer", "no\nanswer"), func(s *windowHeaderState) { s.retry = true }),
		},
		{
			name: "connecting with a retry to offer",
			in: windowHeaderInput{
				Conn: offered(busmsg.ConnectionStateConnecting), Download: config, CanRetry: true, FailedBefore: true,
			},
			want: with(reconnecting("no answer", "no\nanswer"), func(s *windowHeaderState) { s.retry = true }),
		},
		{
			name: "a retry to offer without one",
			in: windowHeaderInput{
				Conn: offered(busmsg.ConnectionStateReconnecting), Download: config, FailedBefore: true,
			},
			want: reconnecting("no answer", "no\nanswer"),
		},
		{
			name: "disconnected",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateDisconnected, ""), LocalNode: headerLocalSnapshot("Demo Node"),
				CanRetry: true, Proxy: proxyConnected,
			},
			want: centered(base(resources.UIIconDisconnected, widgets.WindowColorBad, "Disconnected"),
				"Disconnected", "Offline"),
		},
		{
			name: "disconnected by the user",
			in: windowHeaderInput{
				Conn: busmsg.ConnectionStatus{
					State: busmsg.ConnectionStateDisconnected, TransportName: "bluetooth", Target: target,
					Paused: busmsg.ConnectionPauseManual,
				},
				LocalNode: headerLocalSnapshot("Demo Node"), CanRetry: true, Proxy: proxyConnected,
			},
			want: with(centered(base(resources.UIIconDisconnected, widgets.WindowColorBad, "Disconnected"),
				"Disconnected", "Offline"), func(s *windowHeaderState) { s.retry = true }),
		},
		{
			name: "canceled",
			in:   windowHeaderInput{Conn: paused(busmsg.ConnectionPauseCanceled), CanRetry: true},
			want: with(centered(base(resources.UIIconPaused, widgets.WindowColorMuted, "Paused"), "Paused", "Paused"),
				func(s *windowHeaderState) { s.fullError, s.retry = "no\nanswer", true }),
		},
		{
			name: "failed",
			in:   windowHeaderInput{Conn: paused(busmsg.ConnectionPauseFailed), CanRetry: true},
			want: failed(true),
		},
		{
			name: "failed without retry",
			in:   windowHeaderInput{Conn: paused(busmsg.ConnectionPauseFailed)},
			want: failed(false),
		},
		{
			name: "pause wins over a connection",
			in: windowHeaderInput{
				Conn: busmsg.ConnectionStatus{
					State: busmsg.ConnectionStateConnected, Paused: busmsg.ConnectionPauseCanceled,
				},
				LocalNode: headerLocalSnapshot("Demo Node"),
				Proxy:     proxyConnected,
			},
			want: centered(windowHeaderState{
				glyph: resources.UIIconPaused, tone: widgets.WindowColorMuted, text: "Paused",
			}, "Paused", "Paused"),
		},
		{
			name: "unknown",
			in:   windowHeaderInput{LocalNode: headerLocalSnapshot("Demo Node"), CanRetry: true},
			want: windowHeaderState{tone: widgets.WindowColorMuted},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeWindowHeader(tt.in); got != tt.want {
				t.Fatalf("expected %+v\ngot %+v", tt.want, got)
			}
		})
	}
}

// Every row of the proxy's table, and that the cloud needs a connected node.
func TestDescribeWindowHeaderProxy(t *testing.T) {
	status := func(state busmsg.MQTTProxyState, refused, skipped int) busmsg.MQTTProxyStatus {
		return busmsg.MQTTProxyStatus{State: state, Refused: refused, Skipped: skipped}
	}
	for _, tt := range []struct {
		name  string
		proxy busmsg.MQTTProxyStatus
		want  resources.UIIcon
	}{
		{name: "no proxy"},
		{name: "unknown", proxy: status("something", 0, 0)},
		{name: "disallowed", proxy: status(busmsg.MQTTProxyDisallowed, 0, 0)},
		{name: "no node", proxy: status(busmsg.MQTTProxyNoNode, 0, 0)},
		{name: "loading", proxy: status(busmsg.MQTTProxyLoading, 0, 0)},
		{name: "not requested", proxy: status(busmsg.MQTTProxyNotRequested, 0, 0)},
		{name: "connecting", proxy: status(busmsg.MQTTProxyConnecting, 0, 1), want: resources.UIIconMQTTProxyConnecting},
		{name: "connected", proxy: status(busmsg.MQTTProxyConnected, 0, 0), want: resources.UIIconMQTTProxyConnected},
		{name: "partly refused", proxy: busmsg.MQTTProxyStatus{
			State: busmsg.MQTTProxyConnected, Subscriptions: 2, Refused: 1,
		}, want: resources.UIIconMQTTProxyLimited},
		{name: "all refused", proxy: status(busmsg.MQTTProxyConnected, 3, 0), want: resources.UIIconMQTTProxyLimited},
		{name: "skipped", proxy: status(busmsg.MQTTProxyConnected, 0, 1), want: resources.UIIconMQTTProxyLimited},
		{name: "retrying", proxy: status(busmsg.MQTTProxyRetrying, 0, 0), want: resources.UIIconMQTTProxyRetrying},
		{name: "failed", proxy: status(busmsg.MQTTProxyFailed, 0, 0), want: resources.UIIconMQTTProxyFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			describe := func(conn busmsg.ConnectionStatus) windowHeaderState {
				return describeWindowHeader(windowHeaderInput{Conn: conn, Proxy: tt.proxy})
			}
			connected := headerConn(busmsg.ConnectionStateConnected, "demo_0001")
			got := describe(connected)
			wantProxy := busmsg.MQTTProxyStatus{}
			if tt.want != "" {
				wantProxy = tt.proxy
			}
			if got.cloud != tt.want || got.proxy != wantProxy {
				t.Fatalf("expected %q, got %q with %+v", tt.want, got.cloud, got.proxy)
			}
			paused := connected
			paused.Paused = busmsg.ConnectionPauseFailed
			for _, conn := range []busmsg.ConnectionStatus{
				paused,
				headerConn(busmsg.ConnectionStateConnecting, "demo_0001"),
				headerConn(busmsg.ConnectionStateReconnecting, "demo_0001"),
				headerConn(busmsg.ConnectionStateDisconnected, "demo_0001"),
			} {
				if got := describe(conn); got.cloud != "" || got.proxy != (busmsg.MQTTProxyStatus{}) {
					t.Fatalf("%s: expected no cloud, got %q", conn.State, got.cloud)
				}
			}
		})
	}
}

func TestWindowHeaderStateTitle(t *testing.T) {
	prefix := "MeshGo " + meshapp.BuildVersion()
	connected := busmsg.ConnectionStatus{State: busmsg.ConnectionStateConnected, Target: "host", Err: "boom"}
	tests := []struct {
		name string
		in   windowHeaderInput
		want string
	}{
		{
			name: "known node",
			in:   windowHeaderInput{Conn: connected, LocalNode: headerLocalSnapshot("Demo\nNode")},
			want: prefix + " — Demo Node",
		},
		{name: "node not known yet", in: windowHeaderInput{Conn: connected}, want: prefix + " — Connected"},
		{
			name: "no target, error or progress",
			in: windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateReconnecting, Target: "host", Err: "boom",
			}, FailedBefore: true},
			want: prefix + " — Reconnecting",
		},
		{name: "unknown", want: prefix},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeWindowHeader(tt.in).windowTitle(); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestWindowHeaderStateFullText(t *testing.T) {
	state := describeWindowHeader(windowHeaderInput{
		Conn: busmsg.ConnectionStatus{
			State: busmsg.ConnectionStateConnected, TransportName: "ip", Target: "192.0.2.10:4403",
		},
		Download:  busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 1, NodesTotal: 2},
		LocalNode: headerLocalSnapshot("Demo Node"),
	})
	want := "Connected\nSyncing · 1 / 2 nodes\nTransport: IP\nTarget: 192.0.2.10:4403\nLocal node: Demo Node (!abcd0001)"
	if got := state.fullText(); got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}

	failed := describeWindowHeader(windowHeaderInput{Conn: busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateReconnecting, Target: "host", Err: "first line\nsecond line",
	}, FailedBefore: true})
	want = "Reconnecting\nTarget: host\nError: first line\nsecond line"
	if got := failed.fullText(); got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func connStatusOf(state busmsg.ConnectionState, err string) busmsg.ConnectionStatus {
	return busmsg.ConnectionStatus{State: state, Target: "node", Err: err}
}

func TestConnectionFailuresRememberFailure(t *testing.T) {
	var failures connectionFailures
	connecting := connStatusOf(busmsg.ConnectionStateConnecting, "")
	reconnecting := connStatusOf(busmsg.ConnectionStateReconnecting, "refused")
	expect := func(step string, status busmsg.ConnectionStatus, want bool) {
		t.Helper()
		wantError := ""
		if want {
			wantError = "refused"
		}
		// The error stays as long as the failure does.
		if got, lastError := failures.update(status); got != want || lastError != wantError {
			t.Fatalf("%s: expected %v, got %v with %q", step, want, got, lastError)
		}
	}

	expect("first attempt", connecting, false)
	expect("failure", reconnecting, true)
	expect("second attempt", connecting, true)
	expect("disconnect", connStatusOf(busmsg.ConnectionStateDisconnected, ""), false)
	expect("attempt after a disconnect", connecting, false)
	expect("failure", reconnecting, true)
	expect("connection", connStatusOf(busmsg.ConnectionStateConnected, ""), false)
	expect("attempt after a connection", connecting, false)
}

func TestConnectionFailuresForgetAnotherTarget(t *testing.T) {
	status := func(state busmsg.ConnectionState, transport, target string) busmsg.ConnectionStatus {
		return busmsg.ConnectionStatus{State: state, TransportName: transport, Target: target}
	}
	connectingA := status(busmsg.ConnectionStateConnecting, "ip", "a")
	failedA := status(busmsg.ConnectionStateReconnecting, "ip", "a")
	connectedA := status(busmsg.ConnectionStateConnected, "ip", "a")
	connectingB := status(busmsg.ConnectionStateConnecting, "ip", "b")
	failedB := status(busmsg.ConnectionStateReconnecting, "ip", "b")

	tests := []struct {
		name     string
		statuses []busmsg.ConnectionStatus
		want     bool
	}{
		{
			name:     "another target saved while failing",
			statuses: []busmsg.ConnectionStatus{connectingA, failedA, connectingA, failedA, connectingB},
		},
		{
			// The closed connection to the old target is reported under the new one.
			name:     "another target saved while connected",
			statuses: []busmsg.ConnectionStatus{connectingA, connectedA, failedB, connectingB},
		},
		{
			name: "another transport with the same target",
			statuses: []busmsg.ConnectionStatus{
				connectingA, failedA, status(busmsg.ConnectionStateConnecting, "serial", "a"),
			},
		},
		{
			name:     "the new target fails too",
			statuses: []busmsg.ConnectionStatus{connectingA, failedA, connectingB, failedB, connectingB},
			want:     true,
		},
		{
			name: "the same target keeps failing",
			statuses: []busmsg.ConnectionStatus{
				connectingA, failedA, connectingA, failedA, connectingA, failedA, connectingA,
			},
			want: true,
		},
		{
			name:     "the same target drops",
			statuses: []busmsg.ConnectionStatus{connectingA, connectedA, failedA, connectingA, failedA, connectingA},
			want:     true,
		},
		{name: "a failure is the first status", statuses: []busmsg.ConnectionStatus{failedA, connectingA}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var failures connectionFailures
			var got bool
			for _, next := range tt.statuses {
				got, _ = failures.update(next)
			}
			if got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

func TestConnectionFailuresForgetTheError(t *testing.T) {
	conn := func(state busmsg.ConnectionState, target, err string) busmsg.ConnectionStatus {
		return busmsg.ConnectionStatus{State: state, TransportName: "ip", Target: target, Err: err}
	}
	failed := conn(busmsg.ConnectionStateReconnecting, "a", "refused")
	stopped := conn(busmsg.ConnectionStateDisconnected, "a", "")
	stopped.Paused = busmsg.ConnectionPauseCanceled
	for name, next := range map[string]busmsg.ConnectionStatus{
		"connected":      conn(busmsg.ConnectionStateConnected, "a", ""),
		"manual stop":    stopped,
		"another target": conn(busmsg.ConnectionStateConnecting, "b", ""),
		// It tells how the connection to the old target was closed.
		"reconnect to another target": conn(busmsg.ConnectionStateReconnecting, "b", "closed"),
	} {
		var failures connectionFailures
		failures.update(failed)
		if _, got := failures.update(next); got != "" {
			t.Errorf("%s: expected no error, got %q", name, got)
		}
	}
}

// The advice to connect again must not outlast the button for it.
func TestConnectionFailuresForgetTheAdviceWithTheOffer(t *testing.T) {
	offered := connStatusOf(busmsg.ConnectionStateReconnecting, "connect again")
	offered.OfferRetry = true
	offeredAgain := offered
	offeredAgain.State = busmsg.ConnectionStateConnecting

	var unseen connectionFailures
	if failed, got := unseen.update(offeredAgain); !failed || got != "connect again" {
		t.Fatalf("as the first status: %v, %q", failed, got)
	}

	var failures connectionFailures
	failures.update(offered)
	if failed, got := failures.update(offeredAgain); !failed || got != "connect again" {
		t.Fatalf("during the attempt: %v, %q", failed, got)
	}
	if failed, got := failures.update(connStatusOf(busmsg.ConnectionStateConnecting, "")); !failed || got != "" {
		t.Fatalf("after the attempt: %v, %q", failed, got)
	}
}
