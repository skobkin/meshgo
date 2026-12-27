package winble

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/saltosystems/winrt-go/windows/devices/bluetooth"
	"github.com/saltosystems/winrt-go/windows/foundation"
)

// These tests need Windows but no Bluetooth. await with a late completion is not
// tested here: it would need a whole fake IAsyncOperation. Its waiting part is
// tested in wait_test.go.

func TestRuntimeAndBuffers(t *testing.T) {
	if err := ensureRuntime(); err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]byte{{}, {0x94, 0xc3, 0x00, 0x01}} {
		buffer, err := newBuffer(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := bufferBytes(buffer)
		buffer.Release()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got %x %v, want %x", got, err, want)
		}
	}
}

func TestAwaitCanceledContext(t *testing.T) {
	if err := ensureRuntime(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := awaitObject(ctx, "test", bluetooth.SignatureBluetoothLEDevice, func() (*foundation.IAsyncOperation, error) {
		t.Fatal("started after the context ended")

		return nil, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
