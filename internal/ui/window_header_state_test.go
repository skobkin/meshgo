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
		ID:      "!d4c15d14",
		Node:    domain.Node{NodeID: "!d4c15d14", LongName: longName},
		Present: true,
	}
}

func TestDescribeWindowHeader(t *testing.T) {
	const target = "smp_9808"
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
	base := func(glyph resources.UIIcon, text string) windowHeaderState {
		tones := map[resources.UIIcon]string{
			resources.UIIconConnected:     string(widgets.WindowColorGood),
			resources.UIIconConnecting:    string(widgets.WindowColorWarn),
			resources.UIIconDisconnected:  string(widgets.WindowColorBad),
			resources.UIIconPaused:        string(widgets.WindowColorMuted),
			resources.UIIconNotConfigured: string(widgets.WindowColorMuted),
		}
		state := windowHeaderState{glyph: glyph, text: text, transport: "Bluetooth LE", target: target}
		state.tone = widgets.WindowColorMuted
		if tone, ok := tones[glyph]; ok {
			state.tone = fyne.ThemeColorName(tone)
		}

		return state
	}
	loading := func(stage, short string, bar progressBarKind, value float64, counts bool) windowHeaderState {
		state := base(resources.UIIconConnecting, "Connected")
		state.stage, state.shortStage, state.bar, state.value, state.counts = stage, short, bar, value, counts

		return state
	}
	with := func(state windowHeaderState, change func(*windowHeaderState)) windowHeaderState {
		change(&state)

		return state
	}
	failedState := func(glyph resources.UIIcon, text string, retry bool) windowHeaderState {
		return with(base(glyph, text), func(s *windowHeaderState) {
			s.fullError, s.retry = "no\nanswer", retry
		})
	}
	known := func(s *windowHeaderState) {
		s.nodeID, s.nodeName, s.canOpen = "!d4c15d14", "SMP", true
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
				LocalNode: headerLocalSnapshot("SMP"),
				CanRetry:  true,
			},
			want: windowHeaderState{
				glyph: resources.UIIconNotConfigured, tone: widgets.WindowColorMuted, text: "Not configured",
			},
		},
		{
			name: "reconnecting without a target",
			in: windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateReconnecting, Err: "ip host is empty",
			}},
			want: windowHeaderState{
				glyph: resources.UIIconNotConfigured, tone: widgets.WindowColorMuted, text: "Not configured",
				fullError: "ip host is empty",
			},
		},
		{
			name: "loading settings",
			in:   windowHeaderInput{Conn: connected, Download: config},
			want: loading("Loading settings…", "Settings…", progressBarAnimated, 0, false),
		},
		{
			name: "default stage",
			in:   windowHeaderInput{Conn: connected},
			want: loading("Loading settings…", "Settings…", progressBarAnimated, 0, false),
		},
		{
			name: "nodes with a total",
			in:   windowHeaderInput{Conn: connected, Download: nodes(45, 120)},
			want: loading("Loading nodes · 45 / 120", "Nodes · 45 / 120", progressBarValue, 0.375, true),
		},
		{
			name: "all nodes stay amber",
			in:   windowHeaderInput{Conn: connected, Download: nodes(120, 120)},
			want: loading("Loading nodes · 120 / 120", "Nodes · 120 / 120", progressBarValue, 1, true),
		},
		{
			name: "no total",
			in:   windowHeaderInput{Conn: connected, Download: nodes(45, 0)},
			want: loading("Loading nodes · 45", "Nodes · 45", progressBarAnimated, 0, true),
		},
		{
			name: "more than the total",
			in:   windowHeaderInput{Conn: connected, Download: nodes(121, 120)},
			want: loading("Loading nodes · 121", "Nodes · 121", progressBarAnimated, 0, true),
		},
		{
			name: "no node yet",
			in:   windowHeaderInput{Conn: connected, Download: nodes(0, 120)},
			want: loading("Loading nodes · 0", "Nodes · 0", progressBarAnimated, 0, true),
		},
		{
			name: "retry",
			in: windowHeaderInput{
				Conn: connected, Download: busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry}, CanRetry: true,
			},
			want: loading("Channels not ready · Retrying soon…", "Retrying soon…", progressBarNone, 0, false),
		},
		{
			name: "ready with identity",
			in: windowHeaderInput{
				Conn: connected, Download: ready, LocalNode: headerLocalSnapshot("SMP"), CanRetry: true,
			},
			want: with(base(resources.UIIconConnected, "Connected"), known),
		},
		{
			name: "loading with identity",
			in:   windowHeaderInput{Conn: connected, Download: config, LocalNode: headerLocalSnapshot("SMP")},
			want: with(loading("Loading settings…", "Settings…", progressBarAnimated, 0, false), known),
		},
		{
			name: "line breaks in the node name and target",
			in: windowHeaderInput{
				Conn: busmsg.ConnectionStatus{
					State: busmsg.ConnectionStateConnected, TransportName: "bluetooth", Target: "smp\n9808 ",
				},
				Download:  ready,
				LocalNode: headerLocalSnapshot("S\r\nM\tP"),
			},
			want: with(base(resources.UIIconConnected, "Connected"), func(s *windowHeaderState) {
				s.target = "smp 9808"
				s.nodeID, s.nodeName, s.canOpen = "!d4c15d14", "S M P", true
			}),
		},
		{
			name: "identity without a stored node",
			in: windowHeaderInput{
				Conn: connected, Download: ready,
				LocalNode: meshapp.LocalNodeSnapshot{ID: "!d4c15d14", Node: domain.Node{NodeID: "!d4c15d14"}},
			},
			want: with(base(resources.UIIconConnected, "Connected"), func(s *windowHeaderState) {
				s.nodeID, s.nodeName = "!d4c15d14", "!d4c15d14"
			}),
		},
		{
			name: "first attempt",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateConnecting, ""), LocalNode: headerLocalSnapshot("SMP"),
			},
			want: with(base(resources.UIIconConnecting, "Connecting"), func(s *windowHeaderState) {
				s.bar = progressBarAnimated
			}),
		},
		{
			name: "later attempt",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateConnecting, "dial:\n timed out"), FailedBefore: true,
			},
			want: with(base(resources.UIIconConnecting, "Connecting"), func(s *windowHeaderState) {
				s.errorLine, s.fullError = "dial: timed out", "dial:\n timed out"
			}),
		},
		{
			name: "reconnecting",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateReconnecting, "connection\nrefused"), Download: config,
				LocalNode: headerLocalSnapshot("SMP"),
			},
			want: with(base(resources.UIIconConnecting, "Reconnecting"), func(s *windowHeaderState) {
				s.errorLine, s.fullError = "connection refused", "connection\nrefused"
			}),
		},
		{
			name: "reconnecting with a retry to offer",
			in:   windowHeaderInput{Conn: offered(busmsg.ConnectionStateReconnecting), Download: config, CanRetry: true},
			want: with(base(resources.UIIconConnecting, "Reconnecting"), func(s *windowHeaderState) {
				s.errorLine, s.fullError, s.retry = "no answer", "no\nanswer", true
			}),
		},
		{
			name: "connecting with a retry to offer",
			in: windowHeaderInput{
				Conn: offered(busmsg.ConnectionStateConnecting), Download: config, CanRetry: true, FailedBefore: true,
			},
			want: with(base(resources.UIIconConnecting, "Connecting"), func(s *windowHeaderState) {
				s.errorLine, s.fullError, s.retry = "no answer", "no\nanswer", true
			}),
		},
		{
			name: "a retry to offer without one",
			in:   windowHeaderInput{Conn: offered(busmsg.ConnectionStateReconnecting), Download: config},
			want: with(base(resources.UIIconConnecting, "Reconnecting"), func(s *windowHeaderState) {
				s.errorLine, s.fullError = "no answer", "no\nanswer"
			}),
		},
		{
			name: "disconnected",
			in: windowHeaderInput{
				Conn: conn(busmsg.ConnectionStateDisconnected, ""), LocalNode: headerLocalSnapshot("SMP"),
				CanRetry: true,
			},
			want: base(resources.UIIconDisconnected, "Disconnected"),
		},
		{
			name: "canceled",
			in:   windowHeaderInput{Conn: paused(busmsg.ConnectionPauseCanceled), CanRetry: true},
			want: failedState(resources.UIIconPaused, "Paused", true),
		},
		{
			name: "failed",
			in:   windowHeaderInput{Conn: paused(busmsg.ConnectionPauseFailed), CanRetry: true},
			want: failedState(resources.UIIconDisconnected, "Connection failed", true),
		},
		{
			name: "failed without retry",
			in:   windowHeaderInput{Conn: paused(busmsg.ConnectionPauseFailed)},
			want: failedState(resources.UIIconDisconnected, "Connection failed", false),
		},
		{
			name: "pause wins over a connection",
			in: windowHeaderInput{
				Conn: busmsg.ConnectionStatus{
					State: busmsg.ConnectionStateConnected, Paused: busmsg.ConnectionPauseCanceled,
				},
				LocalNode: headerLocalSnapshot("SMP"),
			},
			want: windowHeaderState{glyph: resources.UIIconPaused, tone: widgets.WindowColorMuted, text: "Paused"},
		},
		{
			name: "unknown",
			in:   windowHeaderInput{LocalNode: headerLocalSnapshot("SMP"), CanRetry: true},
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
			in:   windowHeaderInput{Conn: connected, LocalNode: headerLocalSnapshot("SMP\nnode")},
			want: prefix + " — SMP node",
		},
		{name: "node not known yet", in: windowHeaderInput{Conn: connected}, want: prefix + " — Connected"},
		{
			name: "no target, error or progress",
			in: windowHeaderInput{Conn: busmsg.ConnectionStatus{
				State: busmsg.ConnectionStateReconnecting, Target: "host", Err: "boom",
			}},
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
			State: busmsg.ConnectionStateConnected, TransportName: "ip", Target: "192.0.2.44:4403",
		},
		Download:  busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 1, NodesTotal: 2},
		LocalNode: headerLocalSnapshot("SMP"),
	})
	want := "Connected\nLoading nodes · 1 / 2\nTransport: IP\nTarget: 192.0.2.44:4403\nLocal node: SMP (!d4c15d14)"
	if got := state.fullText(); got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}

	failed := describeWindowHeader(windowHeaderInput{Conn: busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateReconnecting, Target: "host", Err: "first line\nsecond line",
	}})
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
		if got := failures.update(status); got != want {
			t.Fatalf("%s: expected %v, got %v", step, want, got)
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
				got = failures.update(next)
			}
			if got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}
}
