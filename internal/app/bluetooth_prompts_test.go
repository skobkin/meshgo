package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/transport"
)

type answeringPrompter struct{}

func (answeringPrompter) RequestPasskey(context.Context, transport.BluetoothNode, time.Time) (uint32, error) {
	return 42, nil
}

func (answeringPrompter) ConfirmForget(context.Context, transport.BluetoothNode) error {
	return nil
}

func TestBluetoothPromptsFollowTheUI(t *testing.T) {
	prompts := &BluetoothPrompts{}
	expectNoAnswer := func() {
		t.Helper()
		if _, err := prompts.RequestPasskey(t.Context(), transport.BluetoothNode{}, time.Time{}); !errors.Is(err, transport.ErrPairingNeeded) {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := prompts.ConfirmForget(t.Context(), transport.BluetoothNode{}); !errors.Is(err, transport.ErrPairingBroken) {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	expectNoAnswer()
	prompts.SetPrompter(answeringPrompter{})
	if passkey, err := prompts.RequestPasskey(t.Context(), transport.BluetoothNode{}, time.Time{}); err != nil || passkey != 42 {
		t.Fatalf("got %d, %v", passkey, err)
	}
	if err := prompts.ConfirmForget(t.Context(), transport.BluetoothNode{}); err != nil {
		t.Fatal(err)
	}
	prompts.SetPrompter(nil)
	expectNoAnswer()
}
