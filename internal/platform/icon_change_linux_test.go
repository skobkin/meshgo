//go:build linux

package platform

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

func TestLauncherManagerSendsIconChangedSignal(t *testing.T) {
	// A private daemon stands for the session bus.
	bluezfake.StartBus(t)
	address := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)

	conn, err := dbus.Connect(address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.kde.KIconLoader")); err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 1)
	conn.Signal(signals)

	manager, ok := newLauncherManager().(linuxLauncherManager)
	if !ok || manager.iconChanged == nil {
		t.Fatal("icon changes are not announced")
	}
	if err := manager.iconChanged(); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-signals:
		if got.Path != "/KIconLoader" || got.Name != "org.kde.KIconLoader.iconChanged" ||
			!reflect.DeepEqual(got.Body, []any{int32(0)}) {
			t.Fatalf("got %s %s %#v", got.Path, got.Name, got.Body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no signal received")
	}
}
