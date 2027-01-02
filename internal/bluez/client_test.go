//go:build linux

package bluez

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/skobkin/meshgo/internal/bluez/bluezfake"
)

const testTimeout = 5 * time.Second

func openClient(t *testing.T) *Client {
	t.Helper()
	client, err := Open(t.Context())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(client.Close)

	return client
}

func newNode() *bluezfake.Node {
	return &bluezfake.Node{Address: "AA:BB:CC:DD:EE:FF", Name: "Meshtastic_eeff"}
}

func testContext(t *testing.T, timeout time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)

	return ctx
}

func findNode(t *testing.T, client *Client, node *bluezfake.Node) *Device {
	t.Helper()
	ctx := testContext(t, testTimeout)
	adapter, err := client.Adapter(ctx, "")
	if err != nil {
		t.Fatalf("adapter: %v", err)
	}
	device, err := client.FindDevice(ctx, adapter, node.Address)
	if err != nil {
		t.Fatalf("find device: %v", err)
	}

	return device
}

func connectNode(t *testing.T, client *Client, node *bluezfake.Node) *Device {
	t.Helper()
	device := findNode(t, client, node)
	ctx := testContext(t, testTimeout)
	if err := device.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := device.WaitForServices(ctx); err != nil {
		t.Fatalf("wait for services: %v", err)
	}

	return device
}

func TestAdapterErrors(t *testing.T) {
	t.Run("no BlueZ", func(t *testing.T) {
		bluezfake.StartBus(t)
		if _, err := openClient(t).Adapter(t.Context(), ""); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("no adapter", func(t *testing.T) {
		bluezfake.Start(t).RemoveAdapter()
		if _, err := openClient(t).Adapter(t.Context(), ""); !errors.Is(err, ErrNoAdapter) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("unknown adapter", func(t *testing.T) {
		bluezfake.Start(t)
		if _, err := openClient(t).Adapter(t.Context(), "hci7"); !errors.Is(err, ErrNoAdapter) {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("turned off", func(t *testing.T) {
		bluezfake.Start(t).SetPowered(false)
		client := openClient(t)
		for _, id := range []string{"", "hci0"} {
			if _, err := client.Adapter(t.Context(), id); !errors.Is(err, ErrAdapterOff) {
				t.Fatalf("adapter %q: unexpected error: %v", id, err)
			}
		}
	})
}

func TestFindDevice(t *testing.T) {
	tests := []struct {
		name       string
		node       *bluezfake.Node
		discovered int
		want       error
	}{
		{name: "known", node: newNode()},
		{name: "needs discovery", node: &bluezfake.Node{Address: "AA:BB:CC:DD:EE:FF", Hidden: true}, discovered: 1},
		{name: "not nearby", node: &bluezfake.Node{Address: "AA:BB:CC:DD:EE:FF", Unreachable: true}, discovered: 1, want: ErrDeviceNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			service.AddNode(tc.node)
			client := openClient(t)
			adapter, err := client.Adapter(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.FindDevice(testContext(t, 300*time.Millisecond), adapter, "aa:bb:cc:dd:ee:ff")
			if !errors.Is(err, tc.want) {
				t.Fatalf("got error %v, want %v", err, tc.want)
			}
			if got := service.Calls("StartDiscovery"); got != tc.discovered {
				t.Fatalf("discovery started %d times, want %d", got, tc.discovered)
			}
			if got := service.Calls("StopDiscovery"); got != tc.discovered {
				t.Fatalf("discovery stopped %d times, want %d", got, tc.discovered)
			}
		})
	}
}

func TestConnectIsAbortedWithContext(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	node.ConnectHangs = true
	service.AddNode(node)
	device := findNode(t, openClient(t), node)

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	started := time.Now()
	if err := device.Connect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(started); elapsed > testTimeout {
		t.Fatalf("canceling took %s", elapsed)
	}
	if service.Calls("Disconnect") != 1 {
		t.Fatal("the pending connection was not aborted in BlueZ")
	}
}

func TestGATT(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	node.OnWrite = func(payload []byte) [][]byte { return [][]byte{append([]byte("re:"), payload...)} }
	service.AddNode(node)
	device := connectNode(t, openClient(t), node)
	ctx := testContext(t, testTimeout)

	chars, err := device.Characteristics(ctx, bluezfake.UUIDs.Service,
		bluezfake.UUIDs.ToRadio, bluezfake.UUIDs.FromRadio, bluezfake.UUIDs.FromNum)
	if err != nil {
		t.Fatalf("characteristics: %v", err)
	}
	toRadio, fromRadio, fromNum := chars[0], chars[1], chars[2]

	notified := make(chan struct{}, 8)
	if err := fromNum.Notify(ctx, func() { notified <- struct{}{} }); err != nil {
		t.Fatalf("notify: %v", err)
	}
	if err := toRadio.Write(ctx, []byte("hi")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got, err := fromRadio.Read(ctx); err != nil || string(got) != "re:hi" {
		t.Fatalf("read: %q, %v", got, err)
	}
	service.Queue(node, []byte("news"))
	select {
	case <-notified:
	case <-ctx.Done():
		t.Fatal("no notification")
	}

	service.Drop(node)
	if err := device.WaitForServices(ctx); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("unexpected error after disconnect: %v", err)
	}
	if _, err := device.Characteristics(ctx, "00000000-0000-0000-0000-000000000000"); err == nil {
		t.Fatal("expected an error for a missing service")
	}
}

func TestAccessDenied(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	node.Refuse = true
	service.AddNode(node)
	device := connectNode(t, openClient(t), node)
	chars, err := device.Characteristics(t.Context(), bluezfake.UUIDs.Service, bluezfake.UUIDs.FromNum)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chars[0].Read(t.Context()); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("unexpected read error: %v", err)
	}
	if err := chars[0].Notify(t.Context(), func() {}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("unexpected notify error: %v", err)
	}
}

func TestWatchReportsLostConnection(t *testing.T) {
	tests := []struct {
		name string
		lose func(service *bluezfake.Service, node *bluezfake.Node)
		want error
	}{
		{name: "node times out", want: DisconnectError{Reason: "Timeout"}, lose: func(s *bluezfake.Service, n *bluezfake.Node) { s.DropFor(n, bluezfake.ReasonTimeout) }},
		{name: "node disconnects without a reason", want: ErrDisconnected, lose: func(s *bluezfake.Service, n *bluezfake.Node) { s.DropFor(n, "") }},
		{name: "node disconnects", want: DisconnectError{Reason: "Remote"}, lose: func(s *bluezfake.Service, n *bluezfake.Node) { s.Drop(n) }},
		{name: "adapter turned off", want: ErrAdapterOff, lose: func(s *bluezfake.Service, _ *bluezfake.Node) { s.SetPowered(false) }},
		{name: "BlueZ stops", want: ErrNotRunning, lose: func(s *bluezfake.Service, _ *bluezfake.Node) { s.Stop() }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			service := bluezfake.Start(t)
			node := newNode()
			service.AddNode(node)
			connection, stop := connectNode(t, openClient(t), node).Watch()
			defer stop()
			tc.lose(service, node)
			select {
			case <-connection.Done():
				if err := context.Cause(connection); !errors.Is(err, tc.want) {
					t.Fatalf("got %v, want %v", err, tc.want)
				}
			case <-time.After(testTimeout):
				t.Fatal("lost connection was not reported")
			}
		})
	}
}

func TestCloseLeavesNoGoroutines(t *testing.T) {
	service := bluezfake.Start(t)
	node := newNode()
	service.AddNode(node)
	cycle := func() {
		client, err := Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		device := connectNode(t, client, node)
		_, stop := device.Watch()
		defer stop()
		if err := device.Disconnect(testContext(t, testTimeout)); err != nil {
			t.Fatal(err)
		}
	}
	cycle()
	before := runtime.NumGoroutine()
	for range 20 {
		cycle()
	}
	deadline := time.Now().Add(testTimeout)
	for runtime.NumGoroutine() > before+2 {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines grew from %d to %d", before, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDisconnectError(t *testing.T) {
	seen := make(map[string]string)
	for _, reason := range []string{"Timeout", "Remote", "Local", "Suspend", "Authentication", "Unknown", "Something new"} {
		err := DisconnectError{Reason: reason}
		if !errors.Is(err, ErrDisconnected) {
			t.Errorf("%s is not ErrDisconnected", reason)
		}
		if other, ok := seen[err.Error()]; ok {
			t.Errorf("%s and %s have the same text %q", reason, other, err)
		}
		seen[err.Error()] = reason
	}
}

// BlueZ has a D-Bus error of its own for ATT Request Not Supported.
func TestGATTErrorRequestNotSupported(t *testing.T) {
	for _, unsupported := range []dbus.Error{
		{Name: "org.bluez.Error.NotSupported", Body: []any{"Operation is not supported"}},
		{Name: errorFailed, Body: []any{"Operation failed with ATT error: 0x06"}},
	} {
		err := gattError("do it", unsupported)
		if !errors.Is(err, ErrRequestNotSupported) || errors.Is(err, ErrAccessDenied) ||
			!strings.Contains(err.Error(), unsupported.Error()) {
			t.Errorf("%v: got %v", unsupported, err)
		}
		// Elsewhere these mean other things.
		if err := describeError("do it", unsupported); errors.Is(err, ErrRequestNotSupported) {
			t.Errorf("%v: got %v", unsupported, err)
		}
	}
}

// "In Progress" alone tells a user nothing.
func TestGATTErrorInProgress(t *testing.T) {
	cause := dbus.Error{Name: errorInProgress, Body: []any{"In Progress"}}
	err := gattError("read from the node", cause)
	const want = "read from the node: Bluetooth on this computer is still busy with an earlier request (In Progress)"
	if !isErrorName(err, errorInProgress) || err.Error() != want {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDescribeError(t *testing.T) {
	tests := []struct {
		err  error
		want error
	}{
		{err: dbus.Error{Name: errorNotPermitted, Body: []any{"Not paired"}}, want: ErrAccessDenied},
		{err: dbus.NewError(errorNotAuthorized, nil), want: ErrAccessDenied},
		{err: dbus.Error{Name: errorFailed, Body: []any{"Operation failed with ATT error: 0x0f"}}, want: ErrAccessDenied},
		{err: dbus.Error{Name: errorNotReady}, want: ErrAdapterOff},
		{err: dbus.Error{Name: errorNotConnected}, want: ErrDisconnected},
		{err: dbus.Error{Name: errorServiceUnknown}, want: ErrNotRunning},
		{err: dbus.ErrClosed, want: ErrNotRunning},
		{err: fmt.Errorf("wrapped: %w", context.DeadlineExceeded), want: context.DeadlineExceeded},
	}
	for _, tc := range tests {
		if got := describeError("do it", tc.err); !errors.Is(got, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.err, got, tc.want)
		}
	}

	known := []error{ErrAccessDenied, ErrAdapterOff, ErrDisconnected, ErrNotRunning}
	for _, unrelated := range []dbus.Error{
		{Name: errorFailed, Body: []any{"Operation failed with ATT error: 0x0e"}},
		// Request Not Supported.
		{Name: errorFailed, Body: []any{"Operation failed with ATT error: 0x06"}},
		{Name: errorNotPermitted, Body: []any{"Notify acquired"}},
		{Name: errorNotPermitted, Body: []any{"Write acquired"}},
	} {
		other := describeError("do it", unrelated)
		if slices.ContainsFunc(known, func(err error) bool { return errors.Is(other, err) }) {
			t.Errorf("unrelated failure got a specific meaning: %v", other)
		}
	}
}
