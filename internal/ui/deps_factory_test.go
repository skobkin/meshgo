package ui

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

func TestBuildRuntimeDependencies_MapsRuntimeAndLaunch(t *testing.T) {
	cfg := config.Default()
	cfg.UI.LastSelectedChat = "chat-1"

	rt := &meshapp.Runtime{
		Core: meshapp.RuntimeCore{
			Config: cfg,
			Paths: meshapp.Paths{
				RootDir:     "/tmp/meshgo",
				ConfigFile:  "/tmp/meshgo/config.json",
				DBFile:      "/tmp/meshgo/app.db",
				LogFile:     "/tmp/meshgo/app.log",
				CacheDir:    "/tmp/meshgo-cache",
				MapTilesDir: "/tmp/meshgo-cache/tiles",
			},
		},
		Domain: meshapp.RuntimeDomain{
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),

			Capabilities: meshapp.NewNodeCapabilitiesTracker(),
		},
		Connectivity: meshapp.RuntimeConnectivity{
			Radio:      &radio.Service{},
			Traceroute: &meshapp.TracerouteService{},
		},
	}

	quitCalled := false
	dep := BuildRuntimeDependencies(rt, LaunchOptions{StartHidden: true}, func() {
		quitCalled = true
	})

	if dep.Data.Config.UI.LastSelectedChat != "chat-1" {
		t.Fatalf("expected last selected chat to be mapped")
	}
	if dep.Data.ChatStore != rt.Domain.ChatStore {
		t.Fatalf("expected chat store to be mapped")
	}
	if dep.Data.Paths.MapTilesDir != "/tmp/meshgo-cache/tiles" {
		t.Fatalf("expected paths to be mapped")
	}
	if dep.Data.NodeStore != rt.Domain.NodeStore {
		t.Fatalf("expected node store to be mapped")
	}
	if key, _ := dep.Data.LastSelectedChat(); key != "chat-1" {
		t.Fatalf("expected data last selected chat to be mapped")
	}
	if dep.Data.CurrentConnStatus == nil {
		t.Fatalf("expected current conn status provider to be mapped")
	}
	if dep.Data.CurrentConfig == nil {
		t.Fatalf("expected current config provider to be mapped")
	}
	if dep.Data.LocalNodeID == nil {
		t.Fatalf("expected local node id provider to be mapped")
	}
	if got := dep.Data.LocalNodeID(); got != "" {
		t.Fatalf("expected empty local node id for zero radio service, got %q", got)
	}
	if dep.Data.LocalNodeSnapshot == nil {
		t.Fatalf("expected local node snapshot provider to be mapped")
	}
	snapshot := dep.Data.LocalNodeSnapshot()
	if snapshot.ID != "" || snapshot.Present {
		t.Fatalf("expected empty local node snapshot, got %+v", snapshot)
	}
	if dep.Data.CurrentNodeCapabilities == nil {
		t.Fatalf("expected current node capabilities provider to be mapped")
	}
	if got := dep.Data.CurrentNodeCapabilities().FirmwareVersion(); got != 0 {
		t.Fatalf("expected unknown capabilities, got %v", got)
	}
	if dep.Actions.Sender == nil {
		t.Fatalf("expected sender to be mapped")
	}
	if dep.Actions.Traceroute == nil {
		t.Fatalf("expected traceroute action to be mapped")
	}
	if dep.Actions.OnSave == nil {
		t.Fatalf("expected save action to be mapped")
	}
	if dep.Actions.OnChatSelected == nil {
		t.Fatalf("expected chat selected action to be mapped")
	}
	if dep.Actions.OnDeleteChat == nil {
		t.Fatalf("expected delete dm chat action to be mapped")
	}
	if dep.Actions.OnMapLayersChanged == nil {
		t.Fatalf("expected map layers action to be mapped")
	}
	if dep.Actions.OnMapViewportChanged == nil {
		t.Fatalf("expected map viewport action to be mapped")
	}
	if dep.Actions.OnClearDB == nil {
		t.Fatalf("expected clear db action to be mapped")
	}
	if dep.Actions.OnClearCache == nil {
		t.Fatalf("expected clear cache action to be mapped")
	}
	if dep.Actions.OnStartUpdateChecker == nil {
		t.Fatalf("expected update checker start action to be mapped")
	}
	if dep.Platform.BluetoothScanner == nil {
		t.Fatalf("expected bluetooth scanner to be initialized")
	}
	if dep.Platform.OpenBluetoothSettings == nil {
		t.Fatalf("expected bluetooth settings opener to be initialized")
	}
	if dep.Platform.ScanLAN == nil {
		t.Fatalf("expected network search to be initialized")
	}
	if !dep.Launch.StartHidden {
		t.Fatalf("expected launch options to be mapped")
	}
	if dep.Actions.OnQuit == nil {
		t.Fatalf("expected quit action to be mapped")
	}

	dep.Actions.OnQuit()
	if !quitCalled {
		t.Fatalf("expected quit callback to be invoked")
	}
}

// Without the tracker every profile export would say that the coordinates of a
// fixed position aren't known.
func TestBuildRuntimeDependencies_ConnectsPositionTracker(t *testing.T) {
	rt := &meshapp.Runtime{
		Domain: meshapp.RuntimeDomain{
			NodeStore:     domain.NewNodeStore(),
			LocalPosition: meshapp.NewLocalPositionTracker(),
		},
		Connectivity: meshapp.RuntimeConnectivity{Radio: &radio.Service{}},
	}

	dep := BuildRuntimeDependencies(rt, LaunchOptions{}, func() {})

	// The service shows the tracker only by what it exports from a node.
	tracker := reflect.ValueOf(dep.Actions.NodeSettings).Elem().FieldByName("position")
	if tracker.Pointer() != reflect.ValueOf(rt.Domain.LocalPosition).Pointer() {
		t.Fatal("the node settings service doesn't follow the position tracker")
	}
}

// The settings pages need the identity also without the capabilities tracker.
func TestBuildRuntimeDependencies_ConnectsNodeIdentity(t *testing.T) {
	dep := BuildRuntimeDependencies(&meshapp.Runtime{
		Domain:       meshapp.RuntimeDomain{NodeStore: domain.NewNodeStore()},
		Connectivity: meshapp.RuntimeConnectivity{Radio: &radio.Service{}},
	}, LaunchOptions{}, func() {})

	if dep.Data.CurrentNodeIdentity == nil {
		t.Fatal("expected the node identity provider to be mapped")
	}
	if got := dep.Data.CurrentNodeIdentity(); got != 0 {
		t.Fatalf("expected no node yet, got identity %d", got)
	}
}

// Disconnect of the dialog reaches the radio service, which then stays offline.
func TestBuildRuntimeDependencies_ConnectsDisconnect(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	messageBus := bus.New(logger)
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	service := radio.NewService(logger, messageBus, radiotest.NewNode("Alpha"), codec)
	statuses := messageBus.Subscribe(bus.TopicConnStatus)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		messageBus.Close()
	})
	dep := BuildRuntimeDependencies(&meshapp.Runtime{
		Domain:       meshapp.RuntimeDomain{NodeStore: domain.NewNodeStore()},
		Connectivity: meshapp.RuntimeConnectivity{Radio: service},
	}, LaunchOptions{}, func() {})
	if dep.Actions.OnDisconnect == nil {
		t.Fatal("expected a disconnect action")
	}

	// Before the start, so that no connection is made at all.
	dep.Actions.OnDisconnect()
	service.Start(ctx)

	select {
	case raw := <-statuses:
		if status, ok := raw.(busmsg.ConnectionStatus); !ok || status.Paused != busmsg.ConnectionPauseManual {
			t.Fatalf("expected a manual disconnect, got %+v", raw)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no status")
	}
}

func TestBuildRuntimeDependencies_NilRuntimeStillMapsLaunchAndQuit(t *testing.T) {
	quitCalled := false
	dep := BuildRuntimeDependencies(nil, LaunchOptions{StartHidden: true}, func() {
		quitCalled = true
	})

	if !dep.Launch.StartHidden {
		t.Fatalf("expected launch options to be preserved")
	}
	if dep.Actions.OnQuit == nil {
		t.Fatalf("expected quit callback to be preserved")
	}
	if dep.Actions.Sender != nil {
		t.Fatalf("expected sender to stay nil for nil runtime")
	}
	if dep.Actions.Traceroute != nil {
		t.Fatalf("expected traceroute action to stay nil for nil runtime")
	}
	if dep.Actions.OnDeleteChat != nil {
		t.Fatalf("expected delete dm chat action to stay nil for nil runtime")
	}
	if dep.Actions.OnMapViewportChanged != nil {
		t.Fatalf("expected map viewport action to stay nil for nil runtime")
	}
	if dep.Actions.OnClearCache != nil {
		t.Fatalf("expected clear cache action to stay nil for nil runtime")
	}
	if dep.Actions.OnStartUpdateChecker != nil {
		t.Fatalf("expected update checker start action to stay nil for nil runtime")
	}
	if dep.Data.CurrentConnStatus != nil {
		t.Fatalf("expected status provider to stay nil for nil runtime")
	}
	if dep.Data.CurrentConfig != nil {
		t.Fatalf("expected current config provider to stay nil for nil runtime")
	}
	if dep.Platform.BluetoothScanner != nil {
		t.Fatalf("expected scanner to stay nil for nil runtime")
	}
	if dep.Platform.OpenBluetoothSettings == nil {
		t.Fatalf("expected bluetooth settings opener to be initialized for nil runtime")
	}

	dep.Actions.OnQuit()
	if !quitCalled {
		t.Fatalf("expected quit callback invocation")
	}
}
