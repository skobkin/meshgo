package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/resources"
)

func TestFormatConnStatus_WithTargetAndLocalNodeName(t *testing.T) {
	got := formatConnStatus(busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateConnected,
		TransportName: "serial",
		Target:        "/dev/ttyACM2",
	}, "ABCD")
	want := "Serial connected (/dev/ttyACM2, ABCD)"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestFormatConnStatus_WithoutAnAddress(t *testing.T) {
	got := formatConnStatus(busmsg.ConnectionStatus{
		State:         busmsg.ConnectionStateDisconnected,
		TransportName: "serial",
		Paused:        busmsg.ConnectionPauseNotConfigured,
		Err:           "no node address is set",
	}, "")
	if want := "Serial not configured"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestTransportDisplayName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "ip", in: "ip", want: "IP"},
		{name: "serial", in: "serial", want: "Serial"},
		{name: "bluetooth", in: "bluetooth", want: "Bluetooth LE"},
		{name: "fallback", in: "custom", want: "custom"},
		{name: "empty", in: " ", want: ""},
	}

	for _, tt := range tests {
		got := transportDisplayName(tt.in)
		if got != tt.want {
			t.Fatalf("%s: expected %q, got %q", tt.name, tt.want, got)
		}
	}
}

type titleSpyWindow struct {
	fyne.Window
	titles []string
}

func (w *titleSpyWindow) SetTitle(title string) {
	w.titles = append(w.titles, title)
	w.Window.SetTitle(title)
}

// presenterFixture is a presenter on a radio whose answers the test sets.
type presenterFixture struct {
	presenter *connectionStatusPresenter
	header    *windowHeader
	window    *titleSpyWindow
	label     *widget.Label
	nodes     *domain.NodeStore

	download busmsg.DownloadStatus
	localID  string
}

var (
	presenterReady   = busmsg.DownloadStatus{ChannelsReady: true}
	presenterConfig  = busmsg.DownloadStatus{Stage: busmsg.DownloadStageConfig}
	presenterCounted = busmsg.DownloadStatus{Stage: busmsg.DownloadStageNodes, NodesReceived: 1, NodesTotal: 4}
)

const (
	presenterNodeA = "!0000000a"
	presenterNodeB = "!0000000b"
)

func newPresenterFixture(t *testing.T) *presenterFixture {
	t.Helper()
	if fyne.CurrentApp() == nil {
		t.Fatal("no app")
	}
	f := &presenterFixture{label: widget.NewLabel(""), nodes: domain.NewNodeStore(), download: presenterReady}
	f.nodes.Upsert(domain.Node{NodeID: presenterNodeA, LongName: "Alpha"})
	f.nodes.Upsert(domain.Node{NodeID: presenterNodeB, LongName: "Bravo"})
	f.window = &titleSpyWindow{Window: fyne.CurrentApp().NewWindow("")}
	f.header = newWindowHeader(nil, nil, windowHeaderActions{})
	f.header.Resize(fyne.NewSize(998, headerHeight))
	t.Cleanup(f.header.stop)
	f.presenter = newConnectionStatusPresenter(RuntimeDependencies{Data: DataDependencies{
		NodeStore:             f.nodes,
		LocalNodeID:           func() string { return f.localID },
		CurrentDownloadStatus: func() busmsg.DownloadStatus { return f.download },
	}}, f.window, f.label, f.header)

	return f
}

func (f *presenterFixture) connect(state busmsg.ConnectionState, target string) {
	f.presenter.SetConnection(busmsg.ConnectionStatus{State: state, TransportName: "ip", Target: target})
}

// downloadChanges is what a download status event does.
func (f *presenterFixture) downloadChanges(download busmsg.DownloadStatus) {
	f.download = download
	f.presenter.Refresh()
}

// expectNode checks every surface which names the local node.
func (f *presenterFixture) expectNode(t *testing.T, step, id, name string) {
	t.Helper()
	state := f.header.State()
	if state.nodeID != id || state.nodeName != name {
		t.Fatalf("%s: expected the node %q %q in the header, got %q %q", step, id, name, state.nodeID, state.nodeName)
	}
	label := formatConnStatus(f.presenter.conn, name)
	if f.label.Text != label {
		t.Fatalf("%s: expected %q in Settings, got %q", step, label, f.label.Text)
	}
	if got := f.window.Title(); got != state.windowTitle() {
		t.Fatalf("%s: expected the title %q, got %q", step, state.windowTitle(), got)
	}
}

func TestConnectionStatusPresenterForgetsTheNodeOfAnotherDevice(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)

	f.localID = presenterNodeA
	f.connect(busmsg.ConnectionStateConnected, "a")
	f.expectNode(t, "ready", presenterNodeA, "Alpha")

	// The radio still reports the old ID until the new node has answered.
	f.download = presenterConfig
	f.connect(busmsg.ConnectionStateReconnecting, "b")
	f.expectNode(t, "reconnecting", "", "")
	f.connect(busmsg.ConnectionStateConnected, "b")
	f.expectNode(t, "connected, nothing counted", "", "")
	if title := f.window.Title(); !strings.HasSuffix(title, "— Connected") {
		t.Fatalf("expected the state in the title, got %q", title)
	}

	f.localID = presenterNodeB
	f.downloadChanges(presenterCounted)
	f.expectNode(t, "counted", presenterNodeB, "Bravo")
}

// The two events can arrive in either order.
func TestConnectionStatusPresenterLearnsTheNodeInEitherEventOrder(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)

	t.Run("connection last", func(t *testing.T) {
		f := newPresenterFixture(t)
		f.localID = presenterNodeA
		f.download = presenterConfig
		f.connect(busmsg.ConnectionStateConnecting, "a")
		f.downloadChanges(presenterCounted)
		f.expectNode(t, "download first", "", "")
		f.connect(busmsg.ConnectionStateConnected, "a")
		f.expectNode(t, "connected", presenterNodeA, "Alpha")
	})
	t.Run("download last", func(t *testing.T) {
		f := newPresenterFixture(t)
		f.localID = presenterNodeA
		f.download = presenterConfig
		f.connect(busmsg.ConnectionStateConnected, "a")
		f.expectNode(t, "connected", "", "")
		f.downloadChanges(presenterReady)
		f.expectNode(t, "ready", presenterNodeA, "Alpha")
	})
}

func TestConnectionStatusPresenterReadsTheDownloadBeforeTheID(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)

	// The new node answers between the two reads.
	f.localID = presenterNodeA
	f.presenter.dep.Data.CurrentDownloadStatus = func() busmsg.DownloadStatus {
		f.localID = presenterNodeB

		return presenterCounted
	}
	f.connect(busmsg.ConnectionStateConnected, "b")
	f.expectNode(t, "counted", presenterNodeB, "Bravo")
}

func TestConnectionStatusPresenterKeepsTheNodeWhileConnected(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)

	f.localID = presenterNodeA
	f.connect(busmsg.ConnectionStateConnected, "a")
	// A saved channel and a reboot start the download over.
	f.downloadChanges(presenterConfig)
	f.expectNode(t, "channel saved", presenterNodeA, "Alpha")
	f.connect(busmsg.ConnectionStateConnected, "a")
	f.expectNode(t, "status repeated", presenterNodeA, "Alpha")

	f.localID = presenterNodeB
	f.downloadChanges(presenterConfig)
	f.expectNode(t, "ID changed", presenterNodeB, "Bravo")

	f.nodes.Upsert(domain.Node{NodeID: presenterNodeB, LongName: "Charlie"})
	f.presenter.Refresh()
	f.expectNode(t, "renamed", presenterNodeB, "Charlie")
}

func TestConnectionStatusPresenterIgnoresALateDownloadAfterADisconnect(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)

	f.localID = presenterNodeA
	f.connect(busmsg.ConnectionStateConnected, "a")
	for _, state := range []busmsg.ConnectionState{
		busmsg.ConnectionStateDisconnected, busmsg.ConnectionStateReconnecting,
	} {
		f.connect(state, "a")
		for _, download := range []busmsg.DownloadStatus{presenterCounted, presenterReady} {
			f.downloadChanges(download)
			f.expectNode(t, string(state), "", "")
			if got := f.header.State(); got.syncing || got.bar != progressBarNone {
				t.Fatalf("%s: expected no progress, got %q", state, got.stage)
			}
		}
	}
}

func TestConnectionStatusPresenterChangesOnlyProgressWhileCounting(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)

	f.localID = presenterNodeA
	f.download = presenterCounted
	f.presenter.SetConnection(busmsg.ConnectionStatus{
		State: busmsg.ConnectionStateConnected, TransportName: "ip", Target: "10.0.0.2", Err: "old\nerror",
	})
	text, titles := f.label.Text, len(f.window.titles)
	if want := "IP connected (10.0.0.2, Alpha) (old\nerror)"; text != want {
		t.Fatalf("expected the full text %q in Settings, got %q", want, text)
	}
	// Setting the label, even to the same text, would draw it anew and replace
	// this mark.
	drawn, ok := fynetest.WidgetRenderer(f.label).Objects()[0].(*widget.RichText)
	if !ok {
		t.Fatal("the label draws no rich text")
	}
	segment, ok := drawn.Segments[0].(*widget.TextSegment)
	if !ok {
		t.Fatal("the label draws no text segment")
	}
	segment.Text = "not drawn anew"
	for received := 2; received <= 4; received++ {
		f.downloadChanges(busmsg.DownloadStatus{
			Stage: busmsg.DownloadStageNodes, NodesReceived: received, NodesTotal: 4,
		})
	}
	if f.label.Text != text || segment.Text != "not drawn anew" || len(f.window.titles) != titles {
		t.Fatalf("expected Settings and title to stay, got %q and %v", f.label.Text, f.window.titles[titles:])
	}
	if got := f.header.State().stage; got != "Syncing · 4 / 4 nodes" {
		t.Fatalf("expected the count in the header, got %q", got)
	}
}

func TestConnectionStatusPresenterRemembersFailure(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)
	expect := func(step, stage string) {
		t.Helper()
		if got := f.header.State(); got.stage != stage || got.bar != progressBarNone {
			t.Fatalf("%s: expected %q without a bar, got %q and %d", step, stage, got.stage, got.bar)
		}
	}
	connecting := func() { f.connect(busmsg.ConnectionStateConnecting, "node") }

	connecting()
	expect("first attempt", "Connecting…")
	f.connect(busmsg.ConnectionStateReconnecting, "node")
	expect("failure", "Reconnecting…")
	connecting()
	expect("second attempt", "Reconnecting…")
	f.downloadChanges(busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry})
	expect("download change during an attempt", "Reconnecting…")
	f.connect(busmsg.ConnectionStateDisconnected, "node")
	connecting()
	expect("attempt after a disconnect", "Connecting…")
	f.connect(busmsg.ConnectionStateReconnecting, "node")
	f.connect(busmsg.ConnectionStateConnected, "node")
	connecting()
	expect("attempt after a connection", "Connecting…")
}

func TestConnectionStatusPresenterForgetsFailureOfAnotherTarget(t *testing.T) {
	app := fynetest.NewApp()
	t.Cleanup(app.Quit)
	f := newPresenterFixture(t)

	f.connect(busmsg.ConnectionStateConnecting, "a")
	f.connect(busmsg.ConnectionStateReconnecting, "a")
	f.connect(busmsg.ConnectionStateConnecting, "a")
	if got := f.header.State().glyph; got != resources.UIIconNodeReconnecting {
		t.Fatalf("expected a later attempt, got %q", got)
	}
	f.connect(busmsg.ConnectionStateConnecting, "b")
	if got := f.header.State().glyph; got != resources.UIIconNodeConnecting {
		t.Fatalf("expected a first attempt, got %q", got)
	}
}

func TestConnectionStatusPresenterStopsItsAnimation(t *testing.T) {
	spy := useAnimationSpy(t)
	f := newPresenterFixture(t)
	connected := func() { f.connect(busmsg.ConnectionStateConnected, "node") }
	connected()
	if spy.started != 0 {
		t.Fatalf("expected a ready header to animate nothing, %d animations started", spy.started)
	}

	leave := []struct {
		name string
		do   func()
	}{
		{name: "ready", do: func() { f.downloadChanges(presenterReady) }},
		{name: "node count", do: func() { f.downloadChanges(presenterCounted) }},
		{name: "retry", do: func() { f.downloadChanges(busmsg.DownloadStatus{Stage: busmsg.DownloadStageRetry}) }},
		{name: "failure", do: func() { f.connect(busmsg.ConnectionStateReconnecting, "node") }},
		{name: "disconnect", do: func() { f.connect(busmsg.ConnectionStateDisconnected, "node") }},
	}
	for _, step := range leave {
		connected()
		f.downloadChanges(presenterConfig)
		if len(spy.running) != 1 {
			t.Fatalf("%s: expected one animation while loading, got %d", step.name, len(spy.running))
		}
		step.do()
		f.header.ApplyTheme()
		if len(spy.running) != 0 {
			t.Fatalf("%s: expected the animation to stop, %d still running", step.name, len(spy.running))
		}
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
