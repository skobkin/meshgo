//go:build linux

package bluez

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

var errUserCanceled = errors.New("user canceled")

func answer(passkey uint32) PasskeyFunc {
	return func(context.Context) (uint32, error) { return passkey, nil }
}

func waitForEnd(ctx context.Context) (uint32, error) {
	<-ctx.Done()

	return 0, ctx.Err()
}

func TestPair(t *testing.T) {
	unavailable := new(PairingUnavailableError)
	tests := []struct {
		name      string
		pairing   bluezfake.NodePairing
		ask       PasskeyFunc
		limit     time.Duration
		want      error // checked with errors.Is
		wantNoPIN bool  // expects a PairingUnavailableError
		wantAsked bool
	}{
		{name: "right PIN", pairing: bluezfake.NodePairing{PIN: "001234"}, ask: answer(1234), wantAsked: true},
		{name: "wrong PIN", pairing: bluezfake.NodePairing{PIN: "001234"}, ask: answer(4321), want: ErrPairingRejected, wantAsked: true},
		{
			name: "canceled by the user", pairing: bluezfake.NodePairing{PIN: "001234"}, want: errUserCanceled, wantAsked: true,
			ask: func(context.Context) (uint32, error) { return 0, errUserCanceled },
		},
		{
			name:    "BlueZ stops waiting for the PIN",
			pairing: bluezfake.NodePairing{PIN: "001234", PasskeyTimeout: 50 * time.Millisecond},
			ask:     waitForEnd, want: ErrPairingTimeout, wantAsked: true,
		},
		{
			name: "time limit while waiting for the PIN", pairing: bluezfake.NodePairing{PIN: "001234"},
			ask: waitForEnd, limit: 100 * time.Millisecond, want: ErrPairingTimeout, wantAsked: true,
		},
		{name: "no PIN"},
		{name: "no PIN and no pairing", pairing: bluezfake.NodePairing{RejectsPairing: true}, wantNoPIN: true},
		{name: "already paired", pairing: bluezfake.NodePairing{PIN: "001234", PairedWithPIN: true}},
		{
			name:    "BlueZ never replies",
			pairing: bluezfake.NodePairing{PIN: "001234", PairNeverReplies: true}, ask: answer(1234), wantAsked: true,
		},
		{
			name:    "request for another device",
			pairing: bluezfake.NodePairing{PIN: "001234", AsksForOtherDevice: true}, ask: answer(1234), wantAsked: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newNode()
			node.NodePairing = tc.pairing
			service.AddNode(node)
			device := findNode(t, openClient(t), node)
			limit := tc.limit
			if limit == 0 {
				limit = testTimeout
			}

			asked := 0
			err := device.Pair(testContext(t, limit), func(ctx context.Context) (uint32, error) {
				asked++
				if tc.ask == nil {
					t.Error("unexpected PIN request")

					return 0, errUserCanceled
				}

				return tc.ask(ctx)
			})
			switch {
			case tc.wantNoPIN:
				if !errors.As(err, &unavailable) {
					t.Fatalf("unexpected error: %v", err)
				}
			case !errors.Is(err, tc.want):
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			if (asked == 1) != tc.wantAsked || asked > 1 {
				t.Fatalf("PIN requested %d times", asked)
			}
			if service.Calls("Answered for other device") != 0 {
				t.Fatal("the agent answered for another device")
			}
			if service.Agents() != 0 {
				t.Fatal("the agent is still registered")
			}
		})
	}
}

func TestPairIsAbortedWithContext(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	node.PIN = "123456"
	service.AddNode(node)
	device := findNode(t, openClient(t), node)

	ctx, cancel := context.WithCancel(t.Context())
	err := device.Pair(ctx, func(ctx context.Context) (uint32, error) {
		cancel()

		return waitForEnd(ctx)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
	if service.Calls("CancelPairing") != 1 {
		t.Fatal("pairing was not canceled in BlueZ")
	}
}

// Such an error must not be blamed on the PIN.
func TestPairErrorWhenBlueZStops(t *testing.T) {
	for _, stopped := range []error{ErrNotRunning, dbus.Error{Name: errorNoReply}, dbus.Error{Name: errorServiceUnknown}} {
		err := pairError(t.Context(), stopped, &agent{requested: true, given: true})
		if !errors.Is(err, ErrNotRunning) || errors.Is(err, ErrPairingRejected) {
			t.Errorf("%v: unexpected error: %v", stopped, err)
		}
	}
}

func TestForget(t *testing.T) {
	for _, stuck := range []bool{false, true} {
		service := bluezfake.Start(t)
		node := newNode()
		node.PairedWithoutPIN = true
		node.CannotBeForgotten = stuck
		service.AddNode(node)
		device := findNode(t, openClient(t), node)

		err := device.Forget(testContext(t, 300*time.Millisecond))
		if (err != nil) != stuck {
			t.Fatalf("stuck pairing %t: unexpected error %v", stuck, err)
		}
		if service.Known(node) != stuck {
			t.Fatalf("stuck pairing %t: node known: %t", stuck, service.Known(node))
		}
	}
}
