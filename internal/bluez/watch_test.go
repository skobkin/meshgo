//go:build linux

package bluez

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

const testWatchInterval = 20 * time.Millisecond

// watchNode watches a connected node and checks its state often.
func watchNode(t *testing.T, limit time.Duration) (*bluezfake.Service, *bluezfake.Node, context.Context, func()) {
	t.Helper()
	service := bluezfake.Start(t)
	node := newNode()
	service.AddNode(node)
	client := openClient(t)
	client.watchInterval, client.watchLimit = testWatchInterval, limit
	connection, stop := connectNode(t, client, node).Watch()
	t.Cleanup(stop)

	return service, node, connection, stop
}

func waitForLoss(t *testing.T, connection context.Context) error {
	t.Helper()
	select {
	case <-connection.Done():
		return context.Cause(connection)
	case <-time.After(testTimeout):
		t.Fatal("the loss was not noticed")

		return nil
	}
}

func expectAlive(t *testing.T, connection context.Context) {
	t.Helper()
	select {
	case <-connection.Done():
		t.Fatalf("the connection ended: %v", context.Cause(connection))
	case <-time.After(20 * testWatchInterval):
	}
}

// expectNoCheck waits until the goroutine which checks the state has returned.
func expectNoCheck(t *testing.T) {
	t.Helper()
	stacks := make([]byte, 1<<20)
	deadline := time.Now().Add(2 * time.Second)
	for strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "bluez.(*Device).check(") {
		if time.Now().After(deadline) {
			t.Fatal("the check is still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A signal can't be relied on as the only sign of a lost connection.
func TestWatchNoticesLossWithoutSignal(t *testing.T) {
	tests := map[string]func(*bluezfake.Service, *bluezfake.Node){
		"removed": func(s *bluezfake.Service, n *bluezfake.Node) { s.RemoveSilently(n) },
		"disconnected": func(s *bluezfake.Service, n *bluezfake.Node) {
			s.SetSilently(n, "Connected", false)
		},
	}
	for name, lose := range tests {
		t.Run(name, func(t *testing.T) {
			service, node, connection, _ := watchNode(t, testTimeout)
			expectAlive(t, connection)

			lose(service, node)

			if err := waitForLoss(t, connection); !errors.Is(err, ErrDisconnected) {
				t.Fatalf("unexpected cause: %v", err)
			}
		})
	}
}

// BlueZ changes Connected before our handler may have seen the reason.
func TestWatchPrefersReasonOfSignal(t *testing.T) {
	service, node, connection, _ := watchNode(t, testTimeout)
	var once sync.Once
	service.OnStateRead(node, func() *dbus.Error {
		once.Do(func() {
			time.AfterFunc(100*time.Millisecond, func() { service.DropFor(node, bluezfake.ReasonTimeout) })
		})

		return nil
	})
	service.SetSilently(node, "Connected", false)

	reason := new(DisconnectError)
	if err := waitForLoss(t, connection); !errors.As(err, reason) || reason.Reason != "Timeout" {
		t.Fatalf("unexpected cause: %v", err)
	}
}

func TestWatchIgnoresFailedChecks(t *testing.T) {
	tests := []struct {
		name  string
		limit time.Duration
		// slow keeps the read unanswered instead of failing it.
		slow bool
		// once expects no second request while the first one runs.
		once bool
	}{
		{name: "error", limit: testTimeout},
		{name: "no answer in time", limit: 2 * testWatchInterval, slow: true},
		{name: "slow answer", limit: testTimeout, slow: true, once: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service, node, connection, _ := watchNode(t, tc.limit)
			var reads atomic.Int32
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			service.OnStateRead(node, func() *dbus.Error {
				reads.Add(1)
				if tc.slow {
					<-release
				}

				return dbus.NewError("org.bluez.Error.InProgress", []any{"busy"})
			})

			expectAlive(t, connection)

			if got := reads.Load(); tc.once != (got == 1) || got == 0 {
				t.Fatalf("the state was read %d times", got)
			}
		})
	}
}

func TestWatchStopEndsChecks(t *testing.T) {
	service, node, connection, stop := watchNode(t, time.Minute)
	var reads atomic.Int32
	asked := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	service.OnStateRead(node, func() *dbus.Error {
		reads.Add(1)
		select {
		case asked <- struct{}{}:
		default:
		}
		<-release

		return nil
	})
	select {
	case <-asked:
	case <-time.After(testTimeout):
		t.Fatal("the state is not checked")
	}

	started := time.Now()
	stop()
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("stop took %s", elapsed)
	}
	expectNoCheck(t)
	if got := reads.Load(); got != 1 {
		t.Fatalf("the state was read %d times", got)
	}
	if err := context.Cause(connection); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cause: %v", err)
	}
}

func TestWatchEndsChecksWithClient(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	service.AddNode(node)
	client := openClient(t)
	client.watchInterval, client.watchLimit = testWatchInterval, time.Minute
	connection, stop := connectNode(t, client, node).Watch()
	t.Cleanup(stop)
	asked := make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	service.OnStateRead(node, func() *dbus.Error {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-release

		return nil
	})
	select {
	case <-asked:
	case <-time.After(testTimeout):
		t.Fatal("the state is not checked")
	}

	client.Close()

	if err := waitForLoss(t, connection); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("unexpected cause: %v", err)
	}
	expectNoCheck(t)
}
