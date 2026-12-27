//go:build !linux && !windows

package transport

import (
	"testing"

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
