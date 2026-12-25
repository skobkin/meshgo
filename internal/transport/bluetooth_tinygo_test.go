package transport

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/godbus/dbus/v5"
	"github.com/skobkin/meshgo/internal/bluetoothutil"
	"tinygo.org/x/bluetooth"
)

func TestResolveBluetoothAdapter(t *testing.T) {
	if got := bluetoothutil.ResolveAdapter(""); got == nil {
		t.Fatalf("expected default adapter, got nil")
	}
	if got := bluetoothutil.ResolveAdapter("   "); got == nil {
		t.Fatalf("expected default adapter for empty input, got nil")
	}
	if got := bluetoothutil.ResolveAdapter("hci1"); got == nil {
		t.Fatalf("expected adapter for explicit id, got nil")
	}
}

func TestShouldRetryBluetoothConnectWithDiscovery(t *testing.T) {
	err := dbus.NewError("org.freedesktop.DBus.Error.UnknownMethod", []interface{}{
		`Method "Get" with signature "ss" on interface "org.freedesktop.DBus.Properties" doesn't exist`,
	})
	got := shouldRetryBluetoothConnectWithDiscovery(fmt.Errorf("wrapped: %w", err))
	want := runtime.GOOS == "linux"
	if got != want {
		t.Fatalf("unexpected retry decision: got=%v want=%v", got, want)
	}
}

func TestResolveMeshtasticCharacteristicIndices(t *testing.T) {
	toRadio := bluetoothutil.MeshtasticToRadioUUID()
	fromRadio := bluetoothutil.MeshtasticFromRadioUUID()
	fromNum := bluetoothutil.MeshtasticFromNumUUID()

	t.Run("out of order", func(t *testing.T) {
		toIdx, fromIdx, fromNumIdx, err := resolveMeshtasticCharacteristicIndices([]bluetooth.UUID{
			fromNum,
			toRadio,
			fromRadio,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if toIdx != 1 || fromIdx != 2 || fromNumIdx != 0 {
			t.Fatalf("unexpected indices: to=%d from=%d fromNum=%d", toIdx, fromIdx, fromNumIdx)
		}
	})

	t.Run("missing characteristic", func(t *testing.T) {
		_, _, _, err := resolveMeshtasticCharacteristicIndices([]bluetooth.UUID{
			toRadio,
			fromNum,
		})
		if err == nil {
			t.Fatalf("expected error")
		}
	})

	t.Run("duplicate characteristic", func(t *testing.T) {
		_, _, _, err := resolveMeshtasticCharacteristicIndices([]bluetooth.UUID{
			toRadio,
			fromRadio,
			fromNum,
			fromNum,
		})
		if err == nil {
			t.Fatalf("expected error")
		}
	})
}
