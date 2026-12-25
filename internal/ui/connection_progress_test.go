package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func connStatusOf(state busmsg.ConnectionState, target, err string) busmsg.ConnectionStatus {
	return busmsg.ConnectionStatus{State: state, Target: target, Err: err}
}

func TestDescribeConnectionProgress(t *testing.T) {
	const target = "10.0.0.2"
	ready := busmsg.DownloadStatus{ChannelsReady: true}
	config := busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	nodes := func(received, total int) busmsg.DownloadStatus {
		return busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: received, NodesTotal: total}
	}
	connected := connStatusOf(busmsg.ConnectionStateConnected, target, "")

	tests := []struct {
		name         string
		conn         busmsg.ConnectionStatus
		download     busmsg.DownloadStatus
		failedBefore bool
		want         connectionProgress
	}{
		{
			name:     "first attempt",
			conn:     connStatusOf(busmsg.ConnectionStateConnecting, target, ""),
			download: config,
			want:     connectionProgress{visible: true, text: "Connecting to 10.0.0.2…", bar: progressBarAnimated},
		},
		{
			name:     "connecting with no connection configured",
			conn:     connStatusOf(busmsg.ConnectionStateConnecting, " ", ""),
			download: config,
		},
		{
			name:         "later attempt",
			conn:         connStatusOf(busmsg.ConnectionStateConnecting, target, ""),
			download:     config,
			failedBefore: true,
			want:         connectionProgress{visible: true, text: "Connecting to 10.0.0.2…"},
		},
		{
			name:         "later attempt which keeps an error",
			conn:         connStatusOf(busmsg.ConnectionStateConnecting, target, "node is not responding"),
			download:     config,
			failedBefore: true,
			want:         connectionProgress{visible: true, text: "Connecting to 10.0.0.2: node is not responding"},
		},
		{
			name:         "reconnecting",
			conn:         connStatusOf(busmsg.ConnectionStateReconnecting, target, "connection\nrefused"),
			download:     config,
			failedBefore: true,
			want:         connectionProgress{visible: true, text: "Reconnecting to 10.0.0.2: connection refused"},
		},
		{
			name:         "reconnecting without an error",
			conn:         connStatusOf(busmsg.ConnectionStateReconnecting, target, ""),
			download:     config,
			failedBefore: true,
			want:         connectionProgress{visible: true, text: "Reconnecting to 10.0.0.2…"},
		},
		{
			name:         "reconnecting with no connection configured",
			conn:         connStatusOf(busmsg.ConnectionStateReconnecting, "", "ip host is empty"),
			download:     config,
			failedBefore: true,
		},
		{
			name:     "settings",
			conn:     connected,
			download: config,
			want:     connectionProgress{visible: true, text: "Loading settings…", bar: progressBarAnimated},
		},
		{
			name:     "nodes with a total",
			conn:     connected,
			download: nodes(45, 120),
			want:     connectionProgress{visible: true, text: "Loading nodes: 45 of 120", bar: progressBarValue, value: 0.375},
		},
		{
			name:     "all nodes",
			conn:     connected,
			download: nodes(120, 120),
			want:     connectionProgress{visible: true, text: "Loading nodes: 120 of 120", bar: progressBarValue, value: 1},
		},
		{
			name:     "nodes without a total",
			conn:     connected,
			download: nodes(45, 0),
			want:     connectionProgress{visible: true, text: "Loading nodes: 45", bar: progressBarAnimated},
		},
		{
			name:     "more nodes than announced",
			conn:     connected,
			download: nodes(121, 120),
			want:     connectionProgress{visible: true, text: "Loading nodes: 121", bar: progressBarAnimated},
		},
		{
			name:     "no node counted yet",
			conn:     connected,
			download: nodes(0, 120),
			want:     connectionProgress{visible: true, text: "Loading nodes: 0", bar: progressBarAnimated},
		},
		{
			name:     "to be repeated",
			conn:     connected,
			download: busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry},
			want:     connectionProgress{visible: true, text: "Channels are not loaded yet, trying again soon…"},
		},
		{name: "ready", conn: connected, download: ready},
		{
			name:     "disconnected",
			conn:     connStatusOf(busmsg.ConnectionStateDisconnected, target, "gone"),
			download: config,
		},
		{
			name: "paused",
			conn: busmsg.ConnectionStatus{
				State:  busmsg.ConnectionStateDisconnected,
				Paused: busmsg.ConnectionPauseFailed,
			},
			download: config,
		},
		{name: "unknown status", download: config},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := describeConnectionProgress(tt.conn, tt.download, tt.failedBefore)
			if got != tt.want {
				t.Fatalf("expected %+v, got %+v", tt.want, got)
			}
		})
	}
}

func TestCurrentDownloadStatusWithoutRadioIsReady(t *testing.T) {
	if !currentDownloadStatus(RuntimeDependencies{}).ChannelsReady {
		t.Fatalf("expected ready without a radio service")
	}

	dep := RuntimeDependencies{Data: DataDependencies{
		CurrentDownloadStatus: func() busmsg.DownloadStatus {
			return busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes}
		},
	}}
	if got := currentDownloadStatus(dep); got.ChannelsReady || got.Stage != busmsg.DownloadStageNodes {
		t.Fatalf("expected the service's status, got %+v", got)
	}
}

func TestConnectionProgressStripRemembersFailure(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	strip := newConnectionProgressStrip()
	if strip.object.Visible() {
		t.Fatalf("expected a new strip to be hidden")
	}
	connecting := connStatusOf(busmsg.ConnectionStateConnecting, "node", "")
	expectBar := func(step string, want progressBarKind) {
		t.Helper()
		if got := shownProgressBar(strip); got != want {
			t.Fatalf("%s: expected bar %d, got %d", step, want, got)
		}
	}

	strip.SetConnection(connecting)
	expectBar("first attempt", progressBarAnimated)
	strip.SetConnection(connStatusOf(busmsg.ConnectionStateReconnecting, "node", "refused"))
	expectBar("failure", progressBarNone)
	strip.SetConnection(connecting)
	expectBar("second attempt", progressBarNone)
	strip.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry})
	expectBar("download change during an attempt", progressBarNone)
	strip.SetConnection(connStatusOf(busmsg.ConnectionStateDisconnected, "node", ""))
	strip.SetConnection(connecting)
	expectBar("attempt after a disconnect", progressBarAnimated)
	strip.SetConnection(connStatusOf(busmsg.ConnectionStateReconnecting, "node", "refused"))
	strip.SetConnection(connStatusOf(busmsg.ConnectionStateConnected, "node", ""))
	strip.SetConnection(connecting)
	expectBar("attempt after a connection", progressBarAnimated)
}

func TestConnectionProgressStripForgetsFailureOfAnotherTarget(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	status := func(state busmsg.ConnectionState, transport, target string) busmsg.ConnectionStatus {
		return busmsg.ConnectionStatus{State: state, TransportName: transport, Target: target}
	}
	connectingA := status(busmsg.ConnectionStateConnecting, "ip", "a")
	failedA := status(busmsg.ConnectionStateReconnecting, "ip", "a")
	connectingB := status(busmsg.ConnectionStateConnecting, "ip", "b")
	failedB := status(busmsg.ConnectionStateReconnecting, "ip", "b")

	tests := []struct {
		name     string
		statuses []busmsg.ConnectionStatus
		want     progressBarKind
	}{
		{
			name:     "another target saved while failing",
			statuses: []busmsg.ConnectionStatus{connectingA, failedA, connectingA, failedA, connectingB},
			want:     progressBarAnimated,
		},
		{
			// The closed connection to the old target is reported under the new one.
			name: "another target saved while connected",
			statuses: []busmsg.ConnectionStatus{
				connectingA, status(busmsg.ConnectionStateConnected, "ip", "a"), failedB, connectingB,
			},
			want: progressBarAnimated,
		},
		{
			name: "another transport with the same target",
			statuses: []busmsg.ConnectionStatus{
				connectingA, failedA, status(busmsg.ConnectionStateConnecting, "serial", "a"),
			},
			want: progressBarAnimated,
		},
		{
			name:     "the new target fails too",
			statuses: []busmsg.ConnectionStatus{connectingA, failedA, connectingB, failedB, connectingB},
			want:     progressBarNone,
		},
		{
			name: "the same target keeps failing",
			statuses: []busmsg.ConnectionStatus{
				connectingA, failedA, connectingA, failedA, connectingA, failedA, connectingA,
			},
			want: progressBarNone,
		},
		{
			name: "the same target drops",
			statuses: []busmsg.ConnectionStatus{
				connectingA, status(busmsg.ConnectionStateConnected, "ip", "a"), failedA, connectingA,
				failedA, connectingA,
			},
			want: progressBarNone,
		},
		{
			name:     "a failure is the first status",
			statuses: []busmsg.ConnectionStatus{failedA, connectingA},
			want:     progressBarNone,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			strip := newConnectionProgressStrip()
			for _, next := range tt.statuses {
				strip.SetConnection(next)
			}
			if got := shownProgressBar(strip); got != tt.want {
				t.Fatalf("expected bar %d, got %d", tt.want, got)
			}
		})
	}
}

func TestConnectionProgressStripShowsDownload(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	strip := newConnectionProgressStrip()
	var changes []bool
	strip.onVisibilityChange = func() { changes = append(changes, strip.object.Visible()) }

	strip.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig})
	strip.SetConnection(connStatusOf(busmsg.ConnectionStateConnected, "node", ""))
	strip.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 1, NodesTotal: 4})
	strip.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 2, NodesTotal: 4})

	if strip.label.Text != "Loading nodes: 2 of 4" {
		t.Fatalf("unexpected text %q", strip.label.Text)
	}
	if got := shownProgressBar(strip); got != progressBarValue || strip.progress.Value != 0.5 {
		t.Fatalf("expected a half full bar, got kind %d with %v", got, strip.progress.Value)
	}

	strip.SetDownload(busmsg.DownloadStatus{ChannelsReady: true})
	if strip.object.Visible() {
		t.Fatalf("expected the strip to be hidden when ready")
	}
	if len(changes) != 2 || !changes[0] || changes[1] {
		t.Fatalf("expected to be told about showing and hiding only, got %v", changes)
	}
}

func TestConnectionProgressStripGivesTextTheRoomOfAHiddenBar(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	strip := newConnectionProgressStrip()
	strip.SetConnection(connStatusOf(busmsg.ConnectionStateConnecting, "node", ""))
	strip.object.Resize(fyne.NewSize(800, strip.object.MinSize().Height))
	withBar := strip.label.Size().Width

	strip.SetConnection(connStatusOf(busmsg.ConnectionStateReconnecting, "node", "refused"))
	if got := strip.label.Size().Width; got != 800 || withBar >= got {
		t.Fatalf("expected the text to widen from %v to the whole strip, got %v", withBar, got)
	}
}

// Fyne's ProgressBarInfinite reports that it is not running even when its
// animation goes on, so the driver has to be watched.
func TestConnectionProgressStripStopsItsAnimation(t *testing.T) {
	spy := useAnimationSpy(t)

	strip := newConnectionProgressStrip()
	strip.object.MinSize()
	strip.object.Refresh()
	if spy.started != 0 {
		t.Fatalf("expected a hidden strip to animate nothing, %d animations started", spy.started)
	}

	connected := connStatusOf(busmsg.ConnectionStateConnected, "node", "")
	ready := busmsg.DownloadStatus{ChannelsReady: true}
	loading := busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	leave := []struct {
		name string
		do   func()
	}{
		{name: "ready", do: func() { strip.SetDownload(ready) }},
		{name: "node count", do: func() {
			strip.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 1, NodesTotal: 2})
		}},
		{name: "retry", do: func() { strip.SetDownload(busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry}) }},
		{name: "failure", do: func() {
			strip.SetConnection(connStatusOf(busmsg.ConnectionStateReconnecting, "node", "lost"))
		}},
		{name: "disconnect", do: func() {
			strip.SetConnection(connStatusOf(busmsg.ConnectionStateDisconnected, "node", ""))
		}},
	}

	for _, step := range leave {
		strip.SetConnection(connected)
		strip.SetDownload(loading)
		if len(spy.running) != 1 {
			t.Fatalf("%s: expected one animation while loading, got %d", step.name, len(spy.running))
		}
		stopsBefore := spy.stopped
		step.do()
		if spy.stopped == stopsBefore || len(spy.running) != 0 {
			t.Fatalf("%s: expected the animation to stop, %d still running", step.name, len(spy.running))
		}
		// A theme change refreshes hidden widgets too and must not start it again.
		walkCanvasObjects(strip.object, func(object fyne.CanvasObject) bool {
			object.Refresh()

			return false
		})
		if len(spy.running) != 0 {
			t.Fatalf("%s: expected no animation after a refresh", step.name)
		}
	}
}

func shownProgressBar(strip *connectionProgressStrip) progressBarKind {
	if !strip.barSlot.Visible() {
		return progressBarNone
	}
	if strip.progress.Visible() {
		return progressBarValue
	}
	if walkCanvasObjects(strip.barSlot, func(object fyne.CanvasObject) bool {
		bar, ok := object.(*widget.ProgressBarInfinite)

		return ok && bar.Visible() && bar.Running()
	}) {
		return progressBarAnimated
	}

	return progressBarNone
}

type animationSpy struct {
	fyne.Driver
	running map[*fyne.Animation]bool
	started int
	stopped int
}

func (s *animationSpy) StartAnimation(animation *fyne.Animation) {
	s.started++
	s.running[animation] = true
}

func (s *animationSpy) StopAnimation(animation *fyne.Animation) {
	s.stopped++
	delete(s.running, animation)
}

type animationSpyApp struct {
	fyne.App
	driver *animationSpy
}

func (a animationSpyApp) Driver() fyne.Driver {
	return a.driver
}

func useAnimationSpy(t *testing.T) *animationSpy {
	t.Helper()
	previous := fyne.CurrentApp()
	base := fynetest.NewApp()
	spy := &animationSpy{Driver: base.Driver(), running: map[*fyne.Animation]bool{}}
	fyne.SetCurrentApp(animationSpyApp{App: base, driver: spy})
	t.Cleanup(func() { fyne.SetCurrentApp(previous) })

	return spy
}
