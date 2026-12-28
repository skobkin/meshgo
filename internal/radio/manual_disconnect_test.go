package radio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
	"github.com/skobkin/meshgo/internal/transport"
)

var errNoTransport = errors.New("transport is not connected")

// linkedNode is radiotest.Node behind a transport which has connections of its
// own: it can be slow to dial and to close, and can block writes.
type linkedNode struct {
	*radiotest.Node

	mu     sync.Mutex
	target string
	dials  []string // the target of every attempt
	// link is the number of the open connection, or 0.
	link   int
	links  int
	closed chan struct{}
	// doubled counts the attempts made while a connection was open.
	doubled int

	dialErr error
	// dialGate holds attempts back until it is closed. An uninterruptible one
	// doesn't react to its context.
	dialGate        chan struct{}
	uninterruptible bool
	closeTime       time.Duration
	// blockData holds back writes of packets until the context ends, or, if
	// ignoresContext is set, until the connection is closed, as a socket does.
	blockData      bool
	ignoresContext bool
	// written has the connection of every packet and MQTT message.
	written []int
	// stuck, if set, holds back writes of packets until it is closed, whatever
	// happens to the context and the connection.
	stuck chan struct{}
	// onFrame, if set, is called once, before the next frame is handed out.
	onFrame func()
}

func newLinkedNode() *linkedNode {
	return &linkedNode{Node: radiotest.NewNode("Demo"), target: "demo_0001", closed: make(chan struct{})}
}

func (n *linkedNode) set(change func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	change()
}

func (n *linkedNode) StatusTarget() string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.target
}

func (n *linkedNode) Connect(ctx context.Context) error {
	n.mu.Lock()
	n.dials = append(n.dials, n.target)
	if n.link != 0 {
		n.doubled++
	}
	gate, uninterruptible := n.dialGate, n.uninterruptible
	n.mu.Unlock()
	if gate != nil {
		done := ctx.Done()
		if uninterruptible {
			done = nil
		}
		select {
		case <-gate:
		case <-done:
			return ctx.Err()
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.dialErr != nil {
		return n.dialErr
	}
	n.links++
	n.link = n.links
	n.closed = make(chan struct{})

	return nil
}

func (n *linkedNode) Close() error {
	n.mu.Lock()
	open, closed, wait := n.link != 0, n.closed, n.closeTime
	n.mu.Unlock()
	if !open {
		return nil
	}
	time.Sleep(wait)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed == closed && n.link != 0 {
		n.link = 0
		close(closed)
	}

	return nil
}

func (n *linkedNode) ReadFrame(ctx context.Context) ([]byte, error) {
	n.mu.Lock()
	open, closed, ignores := n.link != 0, n.closed, n.ignoresContext
	n.mu.Unlock()
	if !open {
		return nil, errNoTransport
	}
	readCtx := ctx
	if ignores {
		deadline, _ := ctx.Deadline()
		var cancel context.CancelFunc
		readCtx, cancel = context.WithDeadline(context.Background(), deadline)
		defer cancel()
	}
	readCtx, cancel := context.WithCancel(readCtx)
	defer cancel()
	go func() {
		select {
		case <-closed:
			cancel()
		case <-readCtx.Done():
		}
	}()

	frame, err := n.Node.ReadFrame(readCtx)
	n.mu.Lock()
	hook := n.onFrame
	n.onFrame = nil
	n.mu.Unlock()
	if hook != nil && err == nil {
		hook()
	}

	return frame, err
}

func (n *linkedNode) WriteFrame(ctx context.Context, payload []byte) error {
	var wire generated.ToRadio
	if err := proto.Unmarshal(payload, &wire); err != nil {
		return err
	}
	data := wire.GetPacket() != nil || wire.GetMqttClientProxyMessage() != nil
	n.mu.Lock()
	link, closed, block, ignores, stuck := n.link, n.closed, n.blockData && data, n.ignoresContext, n.stuck
	n.mu.Unlock()
	if link == 0 {
		return errNoTransport
	}
	if stuck != nil && data {
		<-stuck

		return errNoTransport
	}
	if block {
		done := ctx.Done()
		if ignores {
			done = nil
		}
		select {
		case <-closed:
			return errNoTransport
		case <-done:
			return ctx.Err()
		}
	}
	if data {
		n.set(func() { n.written = append(n.written, link) })
	}

	return n.Node.WriteFrame(ctx, payload)
}

func (n *linkedNode) dialCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()

	return len(n.dials)
}

// expectWritten checks the connections which data has been written to.
func (n *linkedNode) expectWritten(t *testing.T, want ...int) {
	t.Helper()
	synctest.Wait()
	n.mu.Lock()
	defer n.mu.Unlock()
	if !slices.Equal(n.written, want) {
		t.Fatalf("data written to the connections %v, want %v", n.written, want)
	}
}

type manualRun struct {
	svc  *Service
	node *linkedNode

	mu       sync.Mutex
	statuses []busmsg.ConnectionStatus
	log      bytes.Buffer
	seen     int
	// lost is set if the connection is lost rather than disconnected.
	lost bool
}

// expectRefused checks the error of a send which the end of the connection has
// caught. Closing a lost one may fail a write before the loss is known.
func (r *manualRun) expectRefused(t *testing.T, err error) {
	t.Helper()
	if r.lost && errors.Is(err, errNoTransport) {
		return
	}
	expectNotConnected(t, err)
}

// startManual runs the whole service against node until the test ends. It must
// be called in a synctest bubble.
func startManual(t *testing.T, node *linkedNode, options ...ServiceOption) *manualRun {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())

	return startManualIn(ctx, t, cancel, node, options...)
}

func startManualIn(
	ctx context.Context, t *testing.T, cancel func(), node *linkedNode, options ...ServiceOption,
) *manualRun {
	t.Helper()
	run := &manualRun{node: node}
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	statuses := messageBus.Subscribe(bus.TopicConnStatus)
	go func() {
		for raw := range statuses {
			status, _ := raw.(busmsg.ConnectionStatus)
			run.mu.Lock()
			run.statuses = append(run.statuses, status)
			run.mu.Unlock()
		}
	}()
	run.svc = NewService(slog.New(slog.NewTextHandler(&run.log, nil)), messageBus, node, newTestCodec(t), options...)
	run.svc.Start(ctx)
	t.Cleanup(func() {
		node.set(func() {
			if node.dialGate != nil && node.uninterruptible {
				select {
				case <-node.dialGate:
				default:
					close(node.dialGate)
				}
			}
		})
		cancel()
		time.Sleep(time.Minute)
		synctest.Wait()
		messageBus.Close()
		synctest.Wait()
	})

	return run
}

// expect checks the statuses published since the last call. Each is written as
// "state target", with the pause reason and the error, if any.
func (r *manualRun) expect(t *testing.T, want ...string) {
	t.Helper()
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	var got []string
	for _, status := range r.statuses[r.seen:] {
		line := string(status.State) + " " + status.Target
		if status.Paused != busmsg.ConnectionPauseNone {
			line += " (" + string(status.Paused) + ")"
		}
		if status.Err != "" {
			line += ": " + status.Err
		}
		got = append(got, line)
	}
	r.seen = len(r.statuses)
	if !slices.Equal(got, want) {
		t.Fatalf("statuses %q, want %q", got, want)
	}
}

const (
	connecting = "connecting demo_0001"
	connected  = "connected demo_0001"
	offline    = "disconnected demo_0001 (manual)"
)

func closedGate() chan struct{} {
	gate := make(chan struct{})
	close(gate)

	return gate
}

// expectStaysOffline checks that nothing connects until Connect.
func (r *manualRun) expectStaysOffline(t *testing.T) {
	t.Helper()
	dials := r.node.dialCount()
	r.svc.Disconnect()
	time.Sleep(3 * time.Hour)
	r.expect(t)
	// Nothing has changed, so there is nothing to publish.
	r.svc.RetryNow()
	r.expect(t)
	time.Sleep(3 * time.Hour)
	r.expect(t)
	if got := r.node.dialCount(); got != dials {
		t.Fatalf("%d attempts while offline", got-dials)
	}
}

func TestDisconnect(t *testing.T) {
	tests := []struct {
		name  string
		setup func(node *linkedNode)
		// busy, if set, keeps the service busy while it is disconnected.
		busy   func(t *testing.T, run *manualRun)
		before []string
	}{
		{
			name:   "while dialing",
			setup:  func(node *linkedNode) { node.dialGate = make(chan struct{}) },
			before: []string{connecting},
		},
		{
			name: "while dialing without a way to interrupt",
			setup: func(node *linkedNode) {
				node.dialGate, node.uninterruptible = make(chan struct{}), true
			},
			before: []string{connecting},
		},
		{
			name:   "while downloading",
			setup:  func(node *linkedNode) { node.Hold() },
			before: []string{connecting, connected},
		},
		{name: "when ready", before: []string{connecting, connected}},
		{
			name:   "when reading ignores the context",
			setup:  func(node *linkedNode) { node.ignoresContext = true },
			before: []string{connecting, connected},
		},
		{
			name: "while relaying MQTT",
			busy: func(t *testing.T, run *manualRun) {
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				go func() {
					// It goes on for a second after the disconnect.
					for range 200 {
						_ = run.svc.SendMQTTProxy(ctx, currentLink(run.svc), proxyMessage("msh/demo", 1))
						time.Sleep(10 * time.Millisecond)
					}
				}()
				time.Sleep(time.Second)
			},
			before: []string{connecting, connected},
		},
		{
			name:  "during the backoff",
			setup: func(node *linkedNode) { node.dialErr = errors.New("refused") },
			before: []string{
				connecting, "reconnecting demo_0001: refused",
			},
		},
		{
			name: "while waiting for the user",
			setup: func(node *linkedNode) {
				node.dialErr = &transport.UserActionError{Err: transport.ErrPairingNeeded}
			},
			before: []string{
				connecting, "disconnected demo_0001 (failed): " + transport.ErrPairingNeeded.Error(),
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				if tc.setup != nil {
					tc.setup(node)
				}
				run := startManual(t, node)
				synctest.Wait()
				if tc.busy != nil {
					tc.busy(t, run)
				}
				run.expect(t, tc.before...)
				logged := run.log.Len()

				started := time.Now()
				run.svc.Disconnect()
				run.expect(t, offline)
				if !time.Now().Equal(started) {
					t.Fatal("disconnecting took time")
				}
				if tail := run.log.String()[logged:]; strings.Contains(tail, "level=ERROR") || strings.Contains(tail, "level=WARN") {
					t.Fatalf("logged as a failure:\n%s", tail)
				}
				if node.uninterruptible {
					close(node.dialGate)
					synctest.Wait()
				}
				node.set(func() {
					if node.link != 0 {
						t.Error("the connection stays open")
					}
				})
				written := len(node.ProxyMessages())
				if tc.busy != nil && written == 0 {
					t.Fatal("nothing was relayed")
				}
				run.expectStaysOffline(t)
				if got := len(node.ProxyMessages()); got != written {
					t.Fatalf("%d messages written while offline", got-written)
				}
			})
		})
	}
}

func TestDisconnectBeforeStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		statuses := messageBus.Subscribe(bus.TopicConnStatus)
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t))
		svc.Disconnect()
		svc.Start(ctx)
		time.Sleep(time.Hour)
		if node.dialCount() != 0 || len(statuses) != 1 {
			t.Fatalf("%d attempts, %d statuses", node.dialCount(), len(statuses))
		}
		cancel()
		synctest.Wait()
		messageBus.Close()
	})
}

func TestConnect(t *testing.T) {
	for _, times := range []int{1, 2} {
		synctest.Test(t, func(t *testing.T) {
			node := newLinkedNode()
			run := startManual(t, node)
			run.expect(t, connecting, connected)
			run.svc.Disconnect()
			run.expect(t, offline)

			// The second call may already come during the attempt.
			prepared := make(chan int, times)
			for range times {
				run.svc.Connect(func() { prepared <- node.dialCount() })
			}
			run.expect(t, connecting, connected)
			if len(prepared) == 0 || node.dialCount() != 2 || node.doubled != 0 {
				t.Fatalf("prepared %d times, %d attempts", len(prepared), node.dialCount())
			}
			if before := <-prepared; before != 1 {
				t.Fatalf("prepared after %d attempts", before)
			}
			// Nothing is left to happen later.
			run.svc.Connect(func() { t.Error("prepared while connected") })
			node.Drop()
			time.Sleep(time.Minute)
			run.expect(t, "reconnecting demo_0001: connection dropped", connecting, connected)
		})
	}
}

// The running attempt can still use the permission. Another one follows at once
// only if this one fails in a way which shows that the request came too late.
func TestConnectWhileConnecting(t *testing.T) {
	offering := fmt.Errorf("dropped; %w", transport.ErrPairingMayBeNeeded)
	tests := map[string]struct {
		err    error
		status string
		// follows tells that the next attempt doesn't wait.
		follows bool
	}{
		"success":        {status: connected},
		"offers a retry": {err: offering, status: "reconnecting demo_0001: " + offering.Error(), follows: true},
		"needs pairing":  {err: &transport.UserActionError{Err: transport.ErrPairingNeeded}, follows: true},
		"other error":    {err: errors.New("refused"), status: "reconnecting demo_0001: refused"},
		"canceled": {
			err:    &transport.UserActionError{Err: transport.ErrPairingCanceled},
			status: "disconnected demo_0001 (canceled): " + transport.ErrPairingCanceled.Error(),
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				gate := make(chan struct{})
				node.dialGate, node.dialErr = gate, tc.err
				run := startManual(t, node)
				run.expect(t, connecting)

				prepared := 0
				run.svc.Connect(func() { prepared++ })
				if prepared != 1 {
					t.Fatalf("prepared %d times for the running attempt", prepared)
				}
				node.set(func() { node.dialGate = make(chan struct{}) })
				close(gate)
				var want []string
				if tc.status != "" {
					want = append(want, tc.status)
				}
				attempts := 1
				if tc.follows {
					attempts = 2
					next := connecting
					if errors.Is(tc.err, transport.ErrPairingMayBeNeeded) {
						next += ": " + offering.Error()
					}
					want = append(want, next)
				}
				run.expect(t, want...)
				if prepared != 1 || node.dialCount() != attempts {
					t.Fatalf("prepared %d times, %d attempts, want %d", prepared, node.dialCount(), attempts)
				}
			})
		})
	}
}

// An offer to retry belongs to the attempts which Disconnect ends.
func TestDisconnectDropsTheOffer(t *testing.T) {
	offering := fmt.Errorf("dropped; %w", transport.ErrPairingMayBeBroken)
	for name, wait := range map[string]time.Duration{"while waiting": 0, "during the next attempt": initialRetryDelay} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				node.dialErr = offering
				run := startManual(t, node)
				run.expect(t, connecting, "reconnecting demo_0001: "+offering.Error())
				if wait > 0 {
					node.set(func() { node.dialGate = make(chan struct{}) })
					time.Sleep(wait)
					run.expect(t, connecting+": "+offering.Error())
				}
				run.svc.Connect(func() {})
				if wait == 0 {
					// It has made an attempt, which has failed the same way.
					run.expect(t, connecting+": "+offering.Error(), "reconnecting demo_0001: "+offering.Error())
				}

				run.svc.Disconnect()
				run.expect(t, offline)
				run.expectStaysOffline(t)
				node.set(func() { node.dialErr, node.dialGate = nil, nil })
				run.svc.Connect(nil)
				run.expect(t, connecting, connected)

				run.mu.Lock()
				defer run.mu.Unlock()
				for _, status := range run.statuses[len(run.statuses)-3:] {
					if status.OfferRetry {
						t.Errorf("a retry is still offered: %+v", status)
					}
				}
			})
		})
	}
}

// betweenRounds is a context which calls a function once when the connection loop
// asks whether to go on.
type betweenRounds struct {
	context.Context

	call atomic.Pointer[func()]
}

func (c *betweenRounds) Err() error {
	if call := c.call.Swap(nil); call != nil {
		(*call)()
	}

	return c.Context.Err()
}

// The wait is over and the next attempt hasn't begun, so Disconnect ends neither.
func TestDisconnectBetweenTwoAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		offering := fmt.Errorf("dropped; %w", transport.ErrPairingMayBeBroken)
		node := newLinkedNode()
		node.dialErr = offering
		inner, cancel := context.WithCancel(t.Context())
		ctx := &betweenRounds{Context: inner}
		run := startManualIn(ctx, t, cancel, node)
		run.expect(t, connecting, "reconnecting demo_0001: "+offering.Error())

		disconnect := run.svc.Disconnect
		ctx.call.Store(&disconnect)
		time.Sleep(initialRetryDelay)
		run.expect(t, offline)
		node.set(func() { node.dialErr = errors.New("refused") })
		run.svc.Connect(nil)
		run.expect(t, connecting, "reconnecting demo_0001: refused")
		// The delay starts over too.
		time.Sleep(initialRetryDelay)
		run.expect(t, connecting, "reconnecting demo_0001: refused")
	})
}

func TestConnectReplacesTheWait(t *testing.T) {
	tests := map[string]struct {
		err    error
		status string
	}{
		"backoff": {err: errors.New("refused"), status: "reconnecting demo_0001: refused"},
		"user": {
			err:    &transport.UserActionError{Err: transport.ErrPairingCanceled},
			status: "disconnected demo_0001 (canceled): " + transport.ErrPairingCanceled.Error(),
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				node.dialErr = tc.err
				run := startManual(t, node)
				run.expect(t, connecting, tc.status)
				node.set(func() { node.dialErr = nil })
				prepared := 0
				started := time.Now()
				run.svc.Connect(func() { prepared++ })
				run.expect(t, connecting, connected)
				if prepared != 1 || !time.Now().Equal(started) {
					t.Fatalf("prepared %d times", prepared)
				}
			})
		})
	}
}

func TestConnectWhileTheOldConnectionIsClosing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		run := startManual(t, node)
		run.expect(t, connecting, connected)

		started := time.Now()
		run.svc.Disconnect()
		run.expect(t, offline)
		var preparedAt time.Duration
		run.svc.Connect(func() { preparedAt = time.Since(started) })
		run.svc.Connect(func() { preparedAt = time.Since(started) })
		// The answer comes at once, the attempt when the old connection is closed.
		run.expect(t, connecting)
		time.Sleep(5*time.Second - time.Millisecond)
		run.expect(t)
		time.Sleep(time.Millisecond)
		run.expect(t, connected)
		if preparedAt != 5*time.Second || node.dialCount() != 2 || node.doubled != 0 {
			t.Fatalf("prepared after %s, %d attempts, %d over an open one", preparedAt, node.dialCount(), node.doubled)
		}
	})
}

func TestConnectWhileTheOldAttemptIsRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		gate := make(chan struct{})
		node.dialGate, node.uninterruptible = gate, true
		run := startManual(t, node)
		run.expect(t, connecting)
		run.svc.Disconnect()
		run.expect(t, offline)

		prepared := 0
		run.svc.Connect(func() { prepared++ })
		run.svc.Connect(func() { prepared++ })
		run.expect(t, connecting)
		if prepared != 0 {
			t.Fatal("the old attempt has taken the permission")
		}
		close(gate)
		run.expect(t, connected)
		if prepared != 1 || node.dialCount() != 2 || node.doubled != 0 {
			t.Fatalf("prepared %d times, %d attempts, %d over an open one", prepared, node.dialCount(), node.doubled)
		}
	})
}

// The attempt can't be interrupted and succeeds after all.
func TestDisconnectClosesALateConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		gate := make(chan struct{})
		node.dialGate, node.uninterruptible = gate, true
		run := startManual(t, node)
		run.expect(t, connecting)
		run.svc.Disconnect()
		run.expect(t, offline)
		time.Sleep(time.Minute)
		close(gate)
		run.expect(t)
		node.set(func() {
			if node.links != 1 || node.link != 0 {
				t.Errorf("connections made %d, open %d", node.links, node.link)
			}
		})
		if requests := node.Requests(); len(requests) != 0 {
			t.Fatalf("the closed connection was used: %v", requests)
		}
		run.expectStaysOffline(t)
	})
}

func TestDisconnectDuringASlowCloseAfterALoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		node.Drop()
		run.expect(t)
		started := time.Now()
		run.svc.Disconnect()
		run.expect(t, offline)
		if !time.Now().Equal(started) {
			t.Fatal("disconnecting took time")
		}
		time.Sleep(time.Minute)
		run.expect(t)
	})
}

// The loop may or may not have started the attempt in between: either it has
// announced it and taken that back, or nothing shows.
func TestDisconnectRightAfterConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.dialGate = make(chan struct{})
		run := startManual(t, node)
		run.expect(t, connecting)
		run.svc.Disconnect()
		run.expect(t, offline)
		dials := node.dialCount()

		run.svc.Connect(func() {})
		run.svc.Disconnect()
		synctest.Wait()
		run.mu.Lock()
		after := run.statuses[run.seen:]
		silent := len(after) == 0
		run.mu.Unlock()
		if silent {
			if got := node.dialCount(); got != dials {
				t.Fatalf("%d attempts which no status tells of", got-dials)
			}
			run.expect(t)
		} else {
			run.expect(t, connecting, offline)
		}
		close(node.dialGate)
		run.expectStaysOffline(t)
		node.set(func() {
			if node.links != 0 {
				t.Errorf("%d connections made", node.links)
			}
		})
	})
}

func TestConnectUsesTheTargetSavedOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node)
		run.expect(t, connecting, connected)
		run.svc.Disconnect()
		run.expect(t, offline)

		node.set(func() { node.target = "192.0.2.10" })
		run.svc.RetryNow()
		run.expect(t, "disconnected 192.0.2.10 (manual)")
		if node.dialCount() != 1 {
			t.Fatal("saving settings has connected")
		}
		prepared := 0
		run.svc.Connect(func() { prepared++ })
		run.expect(t, "connecting 192.0.2.10", "connected 192.0.2.10")
		if prepared != 1 || !slices.Equal(node.dials, []string{"demo_0001", "192.0.2.10"}) {
			t.Fatalf("prepared %d times, attempts %v", prepared, node.dials)
		}
	})
}

// A save while an attempt which was disconnected is still running.
func TestRetryNowWhileAStoppedAttemptRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		gate := make(chan struct{})
		node.dialGate, node.uninterruptible = gate, true
		run := startManual(t, node)
		run.expect(t, connecting)
		run.svc.Disconnect()
		run.expect(t, offline)
		node.set(func() { node.target, node.dialErr = "192.0.2.10", transport.ErrReplaced })
		run.svc.RetryNow()
		close(gate)
		run.expect(t, "disconnected 192.0.2.10 (manual)")
		if node.dialCount() != 1 {
			t.Fatalf("%d attempts", node.dialCount())
		}
	})
}

func TestRetryNowAroundConnect(t *testing.T) {
	tests := map[string]func(svc *Service){
		"before": func(svc *Service) { svc.RetryNow(); svc.Connect(nil) },
		"after":  func(svc *Service) { svc.Connect(nil); svc.RetryNow() },
		"both":   func(svc *Service) { svc.RetryNow(); svc.Connect(nil); svc.RetryNow() },
	}
	for name, act := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newLinkedNode()
				run := startManual(t, node)
				run.svc.Disconnect()
				time.Sleep(time.Second)
				act(run.svc)
				time.Sleep(time.Hour)

				run.mu.Lock()
				last := run.statuses[len(run.statuses)-1]
				run.mu.Unlock()
				if last.State != busmsg.ConnectionStateConnected || node.doubled != 0 {
					t.Fatalf("last status %+v", last)
				}
				node.set(func() {
					if node.link == 0 || node.links > 2 {
						t.Errorf("connections made %d, open %d", node.links, node.link)
					}
				})
			})
		})
	}
}

func sendAdmin(svc *Service, message *generated.AdminMessage) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := svc.SendAdmin(1, 0, false, message, "")
		done <- err
	}()

	return done
}

func rebootMessage() *generated.AdminMessage {
	return &generated.AdminMessage{PayloadVariant: &generated.AdminMessage_RebootSeconds{RebootSeconds: 1}}
}

func expectNotConnected(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("got %v, want %v", err, ErrNotConnected)
	}
}

// expectCutOff checks the error of a send whose write was running when the
// connection ended.
func (r *manualRun) expectCutOff(t *testing.T, err error) {
	t.Helper()
	if r.lost && errors.Is(err, errNoTransport) {
		return
	}
	if !errors.Is(err, ErrWriteInterrupted) || errors.Is(err, ErrNotConnected) {
		t.Fatalf("got %v, want %v", err, ErrWriteInterrupted)
	}
}

// The ways to lose a connection and to get the next one.
var reconnections = map[string]func(run *manualRun){
	"disconnect": func(run *manualRun) {
		run.svc.Disconnect()
		synctest.Wait()
		run.svc.Connect(nil)
		synctest.Wait()
	},
	"disconnect and connect at once": func(run *manualRun) {
		run.svc.Disconnect()
		run.svc.Connect(nil)
		synctest.Wait()
	},
	"loss": func(run *manualRun) {
		run.lost = true
		run.node.Drop()
		time.Sleep(initialRetryDelay)
		synctest.Wait()
	},
}

func TestNothingIsWrittenToTheNextConnection(t *testing.T) {
	tests := map[string]func(t *testing.T, run *manualRun, reconnect func()){
		"a blocked write and a queued message": func(t *testing.T, run *manualRun, reconnect func()) {
			run.node.set(func() { run.node.blockData = true })
			first := run.svc.SendText("dm:!abcd0001", "first", TextSendOptions{})
			synctest.Wait()
			second := run.svc.SendText("dm:!abcd0001", "second", TextSendOptions{})
			admin := sendAdmin(run.svc, rebootMessage())
			synctest.Wait()
			run.node.set(func() { run.node.blockData = false })
			started := time.Now()
			reconnect()
			run.expectCutOff(t, (<-first).Err)
			run.expectRefused(t, (<-second).Err)
			run.expectRefused(t, <-admin)
			if time.Since(started) > initialRetryDelay {
				t.Fatalf("a write has held up the connection for %s", time.Since(started))
			}
			run.node.expectWritten(t)
		},
		"a write which only closing interrupts": func(t *testing.T, run *manualRun, reconnect func()) {
			run.node.set(func() { run.node.blockData, run.node.ignoresContext = true, true })
			admin := sendAdmin(run.svc, rebootMessage())
			synctest.Wait()
			run.node.set(func() { run.node.blockData = false })
			started := time.Now()
			reconnect()
			run.expectCutOff(t, <-admin)
			if time.Since(started) > initialRetryDelay {
				t.Fatalf("a write has held up the connection for %s", time.Since(started))
			}
			run.node.expectWritten(t)
		},
		"an MQTT message at the gate": func(t *testing.T, run *manualRun, reconnect func()) {
			run.node.Hold()
			run.node.Reboot()
			synctest.Wait()
			done := sendProxy(t.Context(), run.svc)
			synctest.Wait()
			reconnect()
			// The next connection has asked for its download, which opens the gate.
			run.node.Release()
			expectNotConnected(t, <-done)
			run.node.expectWritten(t)
		},
		"a channel write waiting for a lock": func(t *testing.T, run *manualRun, reconnect func()) {
			if !run.svc.channels.lock.lock(t.Context()) {
				t.Fatal("no channel lock")
			}
			admin := sendAdmin(run.svc, setChannelMessage())
			synctest.Wait()
			started := time.Now()
			reconnect()
			expectNotConnected(t, <-admin)
			if time.Since(started) > initialRetryDelay {
				t.Fatalf("the lock was waited for %s", time.Since(started))
			}
			run.svc.channels.lock.unlock()
			run.node.expectWritten(t)
		},
	}
	for name, test := range tests {
		for how, reconnect := range reconnections {
			t.Run(name+"/"+how, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					node := newLinkedNode()
					run := startManual(t, node)
					synctest.Wait()
					test(t, run, func() { reconnect(run) })
					node.set(func() {
						if node.link != 2 {
							t.Errorf("open connection %d, want the second", node.link)
						}
					})
					// The next connection works.
					if err := <-sendAdmin(run.svc, rebootMessage()); err != nil {
						t.Fatalf("send on the next connection: %v", err)
					}
					node.expectWritten(t, 2)
				})
			})
		}
	}
}

// Some transports hold a write back until they are connected.
func TestNothingIsWrittenDuringAnAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.dialGate = closedGate()
		run := startManual(t, node)
		synctest.Wait()
		gate := make(chan struct{})
		node.set(func() { node.dialGate = gate })
		node.Drop()
		time.Sleep(initialRetryDelay)
		synctest.Wait()

		expectNotConnected(t, <-sendAdmin(run.svc, rebootMessage()))
		expectNotConnected(t, (<-run.svc.SendText("dm:!abcd0001", "hi", TextSendOptions{})).Err)
		close(gate)
		node.expectWritten(t)
	})
}

func TestNothingIsWrittenAfterDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = 5 * time.Second
		run := startManual(t, node)
		synctest.Wait()
		old := currentLink(run.svc)
		run.svc.Disconnect()
		// The connection is still open here.
		expectNotConnected(t, <-sendAdmin(run.svc, setChannelMessage()))
		expectNotConnected(t, (<-run.svc.SendText("dm:!abcd0001", "hi", TextSendOptions{})).Err)
		_, err := run.svc.SendTraceroute(2, 0, "")
		expectNotConnected(t, err)
		expectNotConnected(t, run.svc.SendMQTTProxy(t.Context(), old, proxyMessage("msh/demo", 1)))
		node.expectWritten(t)
	})
}

// An MQTT message of a lost connection is not kept for the next one, also not
// through an attempt which has failed.
func TestMQTTMessageOfALostConnectionIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		run := startManual(t, node)
		synctest.Wait()
		old := currentLink(run.svc)
		node.set(func() { node.dialErr = errors.New("refused") })
		node.Drop()
		synctest.Wait()
		expectNotConnected(t, proxyResult(t, sendProxyTo(t.Context(), run.svc, old)))
		time.Sleep(time.Minute)
		node.set(func() { node.dialErr = nil })
		run.svc.RetryNow()
		synctest.Wait()
		expectNotConnected(t, proxyResult(t, sendProxyTo(t.Context(), run.svc, old)))
		node.expectWritten(t)
		if err := proxyResult(t, sendProxy(t.Context(), run.svc)); err != nil {
			t.Fatalf("send: %v", err)
		}
		node.expectWritten(t, 2)
	})
}

func TestConcurrentDisconnectAndConnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		node.closeTime = time.Millisecond
		run := startManual(t, node)

		seed := rand.Uint64() //nolint:gosec // only the order of calls
		t.Logf("seed %d", seed)
		var workers sync.WaitGroup
		for worker := range 4 {
			random := rand.New(rand.NewPCG(seed, uint64(worker))) //nolint:gosec // as above
			workers.Go(func() {
				for range 200 {
					switch random.IntN(7) {
					case 0:
						run.svc.Disconnect()
					case 1:
						run.svc.Connect(func() {})
					case 2:
						run.svc.RetryNow()
					case 3:
						_, _ = run.svc.SendAdmin(1, 0, false, rebootMessage(), "")
					case 4:
						<-run.svc.SendText("dm:!abcd0001", "hi", TextSendOptions{})
					case 5:
						node.set(func() {
							if node.link != 0 {
								select {
								case node.closed <- struct{}{}:
								default:
								}
							}
						})
						run.svc.RequestFullConfig()
					default:
						ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
						_ = run.svc.SendMQTTProxy(ctx, currentLink(run.svc), proxyMessage("msh/demo", 1))
						cancel()
					}
					time.Sleep(time.Duration(random.IntN(3)) * time.Millisecond)
				}
			})
		}
		workers.Wait()
		synctest.Wait()
		run.svc.Connect(nil)
		time.Sleep(time.Minute)
		synctest.Wait()

		run.mu.Lock()
		last := run.statuses[len(run.statuses)-1]
		run.mu.Unlock()
		if last.State != busmsg.ConnectionStateConnected {
			t.Fatalf("last status %+v", last)
		}
		node.set(func() {
			if node.link == 0 || node.link != node.links || node.doubled != 0 {
				t.Errorf("open %d of %d, %d attempts over an open one", node.link, node.links, node.doubled)
			}
		})
		if err := <-sendAdmin(run.svc, rebootMessage()); err != nil {
			t.Fatalf("send: %v", err)
		}
	})
}

// A frame which is read while the connection is being ended.
func TestNoConnectedAfterDisconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		gate := make(chan struct{})
		node.dialGate = gate
		run := startManual(t, node)
		run.expect(t, connecting)
		node.set(func() { node.onFrame = run.svc.Disconnect })
		close(gate)
		run.expect(t, offline)
	})
}

// hookBus calls onPublish before a connection status goes out, and onTopic, if
// set, before anything else does.
type hookBus struct {
	bus.MessageBus
	onPublish func(status busmsg.ConnectionStatus)
	onTopic   func(topic string)
}

func (b *hookBus) Publish(topic string, msg any) {
	if status, ok := msg.(busmsg.ConnectionStatus); ok && b.onPublish != nil {
		b.onPublish(status)
	}
	if b.onTopic != nil {
		b.onTopic(topic)
	}
	b.MessageBus.Publish(topic, msg)
}

// Disconnect and Connect come before the attempt of the stopped round has begun.
// What Connect wants done is for the next one.
func TestStoppedRoundLeavesThePermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newLinkedNode()
		ctx, cancel := context.WithCancel(t.Context())
		messageBus := &hookBus{MessageBus: bus.New(slog.New(slog.DiscardHandler))}
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t))
		var preparedBefore []int
		once := false
		messageBus.onPublish = func(status busmsg.ConnectionStatus) {
			if status.State == busmsg.ConnectionStateConnecting && !once {
				once = true
				svc.Disconnect()
				svc.Connect(func() { preparedBefore = append(preparedBefore, node.dialCount()) })
			}
		}
		svc.Start(ctx)
		synctest.Wait()

		// The stopped round dials with a context which has ended.
		if !slices.Equal(preparedBefore, []int{1}) || node.dialCount() != 2 {
			t.Fatalf("prepared before the attempts %v of %d", preparedBefore, node.dialCount())
		}
		cancel()
		synctest.Wait()
		messageBus.Close()
		synctest.Wait()
	})
}
