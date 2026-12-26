package ui

import (
	"maps"
	"testing"

	"fyne.io/fyne/v2"
	fynetest "fyne.io/fyne/v2/test"

	meshapp "github.com/skobkin/meshgo/internal/app"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/domain"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestResolveNodeDisplayName_Priority(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!11111111", LongName: "Long", ShortName: "Short"})
	store.Upsert(domain.Node{NodeID: "!22222222", ShortName: "ShortOnly"})
	store.Upsert(domain.Node{NodeID: "!33333333"})

	resolve := resolveNodeDisplayName(store)
	if resolve == nil {
		t.Fatalf("expected non-nil resolver")
	}

	if got := resolve("!11111111"); got != "Long" {
		t.Fatalf("expected long name, got %q", got)
	}
	if got := resolve("!22222222"); got != "ShortOnly" {
		t.Fatalf("expected short name, got %q", got)
	}
	if got := resolve("!33333333"); got != "!33333333" {
		t.Fatalf("expected node id fallback for id-only node, got %q", got)
	}
}

func TestResolveRelayNodeDisplayNameByLastByte_UniqueMatch(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!111111aa", LongName: "Relay Alpha"})
	store.Upsert(domain.Node{NodeID: "!222222bb", LongName: "Relay Beta"})

	resolve := singleRelayName(resolveRelayNodeDisplayNames(store))
	if resolve == nil {
		t.Fatalf("expected non-nil resolver")
	}

	if got := resolve(0xaa); got != "Relay Alpha" {
		t.Fatalf("expected relay display name, got %q", got)
	}
}

func TestResolveRelayNodeDisplayNameByLastByte_AmbiguousMatchReturnsEmpty(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!111111aa", LongName: "Relay Alpha"})
	store.Upsert(domain.Node{NodeID: "!222222aa", LongName: "Relay Beta"})

	resolve := singleRelayName(resolveRelayNodeDisplayNames(store))
	if resolve == nil {
		t.Fatalf("expected non-nil resolver")
	}

	if got := resolve(0xaa); got != "" {
		t.Fatalf("expected empty relay display for ambiguous byte, got %q", got)
	}
}

func TestResolveRelayNodeDisplayNames_BulkMatchesSingle(t *testing.T) {
	store := domain.NewNodeStore()
	store.Upsert(domain.Node{NodeID: "!111111aa", LongName: " Relay Alpha "})
	store.Upsert(domain.Node{NodeID: "!222222bb", LongName: "Relay Beta"})
	store.Upsert(domain.Node{NodeID: "!333333bb", LongName: "Relay Gamma"})
	store.Upsert(domain.Node{NodeID: "!444444cc"})
	store.Upsert(domain.Node{NodeID: "!55555500", LongName: "Zero"})
	store.Upsert(domain.Node{NodeID: "bogus-dd", LongName: "Not canonical"})
	bulk := resolveRelayNodeDisplayNames(store)
	single := singleRelayName(bulk)

	relayNodes := []uint32{0x1aa}
	for relayByte := range uint32(256) {
		relayNodes = append(relayNodes, relayByte)
	}
	names := bulk(relayNodes)

	for _, relayNode := range relayNodes {
		if got, want := names[relayNode], single(relayNode); got != want {
			t.Fatalf("relay %#x: bulk %q, single %q", relayNode, got, want)
		}
	}
	want := map[uint32]string{0xaa: "Relay Alpha", 0x1aa: "Relay Alpha", 0xcc: "!444444cc"}
	if !maps.Equal(names, want) {
		t.Fatalf("unexpected relay names: %v", names)
	}
}

func TestInitialConnStatusBluetooth(t *testing.T) {
	status := initialConnStatus(RuntimeDependencies{
		Data: DataDependencies{
			Config: config.AppConfig{
				Connection: config.ConnectionConfig{
					Transport:        config.TransportBluetooth,
					BluetoothAddress: "AA:BB:CC:DD:EE:FF",
				},
			},
		},
	})

	if status.TransportName != "bluetooth" {
		t.Fatalf("expected bluetooth transport, got %q", status.TransportName)
	}
	if status.State != busmsg.ConnectionStateConnecting {
		t.Fatalf("expected connecting state, got %q", status.State)
	}
}

func TestResolveInitialConnStatus_UsesCachedStatus(t *testing.T) {
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config: config.AppConfig{
				Connection: config.ConnectionConfig{
					Transport:        config.TransportSerial,
					SerialPort:       "/dev/ttyACM0",
					SerialBaud:       115200,
					Host:             "",
					BluetoothAddress: "",
				},
			},
			CurrentConnStatus: func() (busmsg.ConnectionStatus, bool) {
				return busmsg.ConnectionStatus{
					State:         busmsg.ConnectionStateConnected,
					TransportName: "serial",
					Target:        "",
				}, true
			},
		},
	}

	status := resolveInitialConnStatus(dep)
	if status.State != busmsg.ConnectionStateConnected {
		t.Fatalf("expected cached connected status, got %q", status.State)
	}
	if status.TransportName != "serial" {
		t.Fatalf("expected serial transport, got %q", status.TransportName)
	}
	if status.Target != "/dev/ttyACM0" {
		t.Fatalf("expected serial target fallback, got %q", status.Target)
	}
}

func TestRun_UsesInjectedAppFactoryAndCallsOnQuit(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)

	app := &appRunWindowSpy{App: base}
	previousFactory := newFyneApp
	newFyneApp = func() fyne.App {
		return app
	}
	t.Cleanup(func() {
		newFyneApp = previousFactory
	})

	var onQuitCalls int
	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:    config.Default(),
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),
		},
		Actions: ActionDependencies{
			OnQuit: func() {
				onQuitCalls++
			},
		},
	}

	if _, err := Run(dep); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
	if app.runCalls != 1 {
		t.Fatalf("expected app Run to be called once, got %d", app.runCalls)
	}
	if onQuitCalls != 1 {
		t.Fatalf("expected OnQuit to be called once, got %d", onQuitCalls)
	}
	if app.createdWindow == nil {
		t.Fatalf("expected UI window to be created")
	}
	if app.createdWindow.showCalls != 1 {
		t.Fatalf("expected main window to be shown once, got %d", app.createdWindow.showCalls)
	}
}

func TestRun_StartHiddenHidesWindow(t *testing.T) {
	base := fynetest.NewApp()
	t.Cleanup(base.Quit)

	app := &appRunWindowSpy{App: base}
	previousFactory := newFyneApp
	newFyneApp = func() fyne.App {
		return app
	}
	t.Cleanup(func() {
		newFyneApp = previousFactory
	})

	dep := RuntimeDependencies{
		Data: DataDependencies{
			Config:    config.Default(),
			Paths:     meshapp.Paths{MapTilesDir: t.TempDir()},
			ChatStore: domain.NewChatStore(),
			NodeStore: domain.NewNodeStore(),
		},
		Launch: LaunchOptions{StartHidden: true},
	}

	if _, err := Run(dep); err != nil {
		t.Fatalf("run returned error: %v", err)
	}
	if app.createdWindow == nil {
		t.Fatalf("expected UI window to be created")
	}
	if app.createdWindow.hideCalls < 1 {
		t.Fatalf("expected main window to be hidden for start-hidden mode")
	}
}

// singleRelayName looks up one relay at a time; it is nil when resolve is.
func singleRelayName(resolve relayNamesResolver) func(uint32) string {
	if resolve == nil {
		return nil
	}

	return func(relayNode uint32) string {
		return resolve([]uint32{relayNode})[relayNode]
	}
}
