package transport

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	bluetoothTestAddress = "AA:BB:CC:DD:EE:FF"
	bluetoothTestTimeout = 5 * time.Second
)

// fakeBluetoothNode behaves like a Meshtastic node: replies are queued by writes
// and handed out by reads, and nothing is announced unless notify is called.
type fakeBluetoothNode struct {
	mu       sync.Mutex
	pending  [][]byte
	written  [][]byte
	onWrite  func(payload []byte) [][]byte
	writeErr error
	readErr  error
	lostErr  error
	reads    int
	closes   int

	notifications chan struct{}
	done          chan struct{}
}

func newFakeBluetoothNode() *fakeBluetoothNode {
	return &fakeBluetoothNode{
		notifications: make(chan struct{}, 1),
		done:          make(chan struct{}),
	}
}

func (n *fakeBluetoothNode) Write(_ context.Context, payload []byte) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.writeErr != nil {
		return n.writeErr
	}
	n.written = append(n.written, payload)
	if n.onWrite != nil {
		n.pending = append(n.pending, n.onWrite(payload)...)
	}

	return nil
}

func (n *fakeBluetoothNode) Read(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.reads++
	if n.readErr != nil {
		return nil, n.readErr
	}
	if len(n.pending) == 0 {
		return nil, nil
	}
	frame := n.pending[0]
	n.pending = n.pending[1:]

	return frame, nil
}

func (n *fakeBluetoothNode) Notifications() <-chan struct{} { return n.notifications }

func (n *fakeBluetoothNode) Done() <-chan struct{} { return n.done }

func (n *fakeBluetoothNode) Err() error {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.lostErr
}

func (n *fakeBluetoothNode) Close(_ context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closes++

	return nil
}

func (n *fakeBluetoothNode) queue(frames ...[]byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.pending = append(n.pending, frames...)
}

func (n *fakeBluetoothNode) notify() {
	n.notifications <- struct{}{}
}

func (n *fakeBluetoothNode) lose(err error) {
	n.mu.Lock()
	n.lostErr = err
	n.mu.Unlock()
	close(n.done)
}

func (n *fakeBluetoothNode) stats() (reads, closes int) {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.reads, n.closes
}

type bluetoothDialerFunc func(ctx context.Context) (bluetoothLink, error)

func (f bluetoothDialerFunc) Dial(ctx context.Context) (bluetoothLink, error) { return f(ctx) }

func newTestBluetoothTransport(dial bluetoothDialerFunc) *BluetoothTransport {
	return &BluetoothTransport{address: bluetoothTestAddress, dialer: dial}
}

func connectFakeNode(t *testing.T, node *fakeBluetoothNode) *BluetoothTransport {
	t.Helper()
	tr := newTestBluetoothTransport(func(context.Context) (bluetoothLink, error) { return node, nil })
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })

	return tr
}

func readBluetoothFrame(t *testing.T, tr *BluetoothTransport) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), bluetoothTestTimeout)
	defer cancel()

	return tr.ReadFrame(ctx)
}

func testFrames(count int) [][]byte {
	frames := make([][]byte, count)
	for i := range frames {
		frames[i] = fmt.Appendf(nil, "frame-%d", i)
	}

	return frames
}

func expectFrames(t *testing.T, tr *BluetoothTransport, want [][]byte) {
	t.Helper()
	for i, frame := range want {
		got, err := readBluetoothFrame(t, tr)
		if err != nil {
			t.Fatalf("read frame %d of %d: %v", i, len(want), err)
		}
		if string(got) != string(frame) {
			t.Fatalf("frame %d: got %q, want %q", i, got, frame)
		}
	}
}

func waitUntil(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(bluetoothTestTimeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitForInitialDrain(t *testing.T, node *fakeBluetoothNode) {
	t.Helper()
	waitUntil(t, "the initial drain", func() bool {
		reads, _ := node.stats()

		return reads > 0
	})
}

func TestValidateBluetoothAddress(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid upper", input: "AA:BB:CC:DD:EE:FF"},
		{name: "valid lower", input: "aa:bb:cc:dd:ee:ff"},
		{name: "empty", input: "   ", wantErr: true},
		{name: "without colons", input: "AABBCCDDEE0F"},
		{name: "too short", input: "AA:BB:CC:DD:EE", wantErr: true},
		{name: "too long", input: "AA:BB:CC:DD:EE:FF:00", wantErr: true},
		{name: "invalid", input: "not-a-mac", wantErr: true},
	}

	for _, tc := range tests {
		err := validateBluetoothAddress(strings.TrimSpace(tc.input))
		if tc.wantErr && err == nil {
			t.Fatalf("%s: expected error, got nil", tc.name)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
	}
}

func TestBluetoothTransportReadsRepliesThatAreNotAnnounced(t *testing.T) {
	node := newFakeBluetoothNode()
	node.onWrite = func(payload []byte) [][]byte {
		return [][]byte{append([]byte("reply to "), payload...)}
	}
	tr := connectFakeNode(t, node)
	waitForInitialDrain(t, node)

	for _, request := range []string{"want_config", "heartbeat 1", "heartbeat 2"} {
		if err := tr.WriteFrame(t.Context(), []byte(request)); err != nil {
			t.Fatalf("write %q: %v", request, err)
		}
		expectFrames(t, tr, [][]byte{[]byte("reply to " + request)})
	}
}

func TestBluetoothTransportReadsFramesWaitingAtConnect(t *testing.T) {
	node := newFakeBluetoothNode()
	frames := testFrames(3)
	node.queue(frames...)

	expectFrames(t, connectFakeNode(t, node), frames)
}

func TestBluetoothTransportReadsOnNotification(t *testing.T) {
	node := newFakeBluetoothNode()
	tr := connectFakeNode(t, node)
	waitForInitialDrain(t, node)

	frames := testFrames(2)
	node.queue(frames...)
	node.notify()
	expectFrames(t, tr, frames)
}

func TestBluetoothTransportKeepsAllFramesOfLargeConfig(t *testing.T) {
	node := newFakeBluetoothNode()
	frames := testFrames(3 * defaultBluetoothFrameQueueSize)
	node.onWrite = func([]byte) [][]byte { return frames }
	tr := connectFakeNode(t, node)

	if err := tr.WriteFrame(t.Context(), []byte("want_config")); err != nil {
		t.Fatalf("write: %v", err)
	}
	// The queue is full before anything is read from it.
	waitUntil(t, "a full queue", func() bool {
		conn, err := tr.currentConn()

		return err == nil && len(conn.frames) == cap(conn.frames)
	})
	expectFrames(t, tr, frames)
}

func TestBluetoothTransportReportsRejectedWrite(t *testing.T) {
	node := newFakeBluetoothNode()
	node.writeErr = errors.New("rejected")
	tr := connectFakeNode(t, node)

	if err := tr.WriteFrame(t.Context(), []byte("x")); !errors.Is(err, node.writeErr) {
		t.Fatalf("unexpected write error: %v", err)
	}
}

func TestBluetoothTransportReportsWhyConnectionEnded(t *testing.T) {
	reason := errors.New("node went away")
	tests := []struct {
		name string
		fail func(node *fakeBluetoothNode)
	}{
		{name: "link lost", fail: func(node *fakeBluetoothNode) { node.lose(reason) }},
		{name: "read failed", fail: func(node *fakeBluetoothNode) {
			node.mu.Lock()
			node.readErr = reason
			node.mu.Unlock()
			node.notify()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			node := newFakeBluetoothNode()
			tr := connectFakeNode(t, node)
			waitForInitialDrain(t, node)
			tc.fail(node)

			// The reason is available no matter when the reader asks.
			for range 2 {
				if _, err := readBluetoothFrame(t, tr); !errors.Is(err, reason) {
					t.Fatalf("unexpected read error: %v", err)
				}
			}
			if err := tr.WriteFrame(t.Context(), []byte("x")); !errors.Is(err, reason) {
				t.Fatalf("unexpected write error: %v", err)
			}
			if err := tr.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			if _, closes := node.stats(); closes != 1 {
				t.Fatalf("link closed %d times, want 1", closes)
			}
		})
	}
}

func TestBluetoothTransportLosesLinkWithFullQueue(t *testing.T) {
	node := newFakeBluetoothNode()
	node.queue(testFrames(2 * defaultBluetoothFrameQueueSize)...)
	tr := connectFakeNode(t, node)
	conn, err := tr.currentConn()
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a full queue", func() bool { return len(conn.frames) == cap(conn.frames) })

	node.lose(nil)
	select {
	case <-conn.ctx.Done():
	case <-time.After(bluetoothTestTimeout):
		t.Fatal("lost link was not noticed while the queue was full")
	}
}

func TestBluetoothTransportReconnectsAfterLostLink(t *testing.T) {
	first, second := newFakeBluetoothNode(), newFakeBluetoothNode()
	nodes := []*fakeBluetoothNode{first, second}
	tr := newTestBluetoothTransport(func(context.Context) (bluetoothLink, error) {
		node := nodes[0]
		nodes = nodes[1:]

		return node, nil
	})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	first.lose(nil)
	if _, err := readBluetoothFrame(t, tr); err == nil {
		t.Fatal("expected a read error after the link was lost")
	}
	_ = tr.Close()

	frames := testFrames(1)
	second.queue(frames...)
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	expectFrames(t, tr, frames)
}

func TestBluetoothTransportCloseCancelsConnect(t *testing.T) {
	started := make(chan struct{})
	cleaned := make(chan struct{})
	tr := newTestBluetoothTransport(func(ctx context.Context) (bluetoothLink, error) {
		close(started)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond) // disconnecting takes a while
		close(cleaned)

		return nil, ctx.Err()
	})
	result := make(chan error, 1)
	go func() { result <- tr.Connect(t.Context()) }()
	<-started

	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	select {
	case <-cleaned:
	default:
		t.Fatal("close returned before the attempt cleaned up")
	}
	if err := <-result; !errors.Is(err, errBluetoothTransportClosed) {
		t.Fatalf("unexpected connect error: %v", err)
	}
}

func TestBluetoothTransportClosesLinkOpenedAfterCancel(t *testing.T) {
	node := newFakeBluetoothNode()
	started := make(chan struct{})
	tr := newTestBluetoothTransport(func(ctx context.Context) (bluetoothLink, error) {
		close(started)
		<-ctx.Done()

		return node, nil
	})
	result := make(chan error, 1)
	go func() { result <- tr.Connect(t.Context()) }()
	<-started
	_ = tr.Close()
	if err := <-result; err == nil {
		t.Fatal("canceled connect succeeded")
	}
	if _, closes := node.stats(); closes != 1 {
		t.Fatalf("link closed %d times, want 1", closes)
	}
}

func TestBluetoothTransportCloseWhenAnAttemptSucceeds(t *testing.T) {
	for i := range 300 {
		node := newFakeBluetoothNode()
		started := make(chan struct{})
		tr := newTestBluetoothTransport(func(context.Context) (bluetoothLink, error) {
			close(started)
			// Let Close come at different moments around the success.
			for wait := time.Now(); time.Since(wait) < time.Duration(i)*100*time.Nanosecond; {
				runtime.Gosched()
			}

			return node, nil
		})
		connected := make(chan struct{})
		go func() {
			_ = tr.Connect(t.Context())
			close(connected)
		}()
		<-started
		_ = tr.Close()
		<-connected
		node.mu.Lock()
		closes := node.closes
		node.mu.Unlock()
		if closes != 1 {
			t.Fatalf("try %d: the node was disconnected %d times, want 1", i, closes)
		}
	}
}

func TestNormalizeBluetoothAddress(t *testing.T) {
	for address, want := range map[string]string{
		" aa:bb:cc:dd:ee:0f ": "AA:BB:CC:DD:EE:0F",
		"AABBCCDDEE0F":        "AA:BB:CC:DD:EE:0F",
		"not an address":      "NOT AN ADDRESS",
		"":                    "",
	} {
		if got := NormalizeBluetoothAddress(address); got != want {
			t.Errorf("NormalizeBluetoothAddress(%q) = %q, want %q", address, got, want)
		}
	}
}
