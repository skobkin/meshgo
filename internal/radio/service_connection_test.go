package radio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/transport"
)

type wantConfigRequest struct {
	id uint32
	at time.Duration // since the node was created
}

// fakeNode is a transport to a node which sends only what a test tells it to.
type fakeNode struct {
	transport.Transport
	started time.Time
	frames  chan []byte
	fail    chan error
	// onWantConfig answers a request; nil means that the node ignores it.
	onWantConfig func(node *fakeNode, id uint32)
	// answersHeartbeats makes the node reply to them as firmware does, even when
	// it isn't sending anything else.
	answersHeartbeats bool

	// onPacket is called with every packet written to the node.
	onPacket func(packet *generated.MeshPacket)
	// packetErr, if set, fails the write of every packet. It is guarded by mu.
	packetErr error

	mu         sync.Mutex
	packets    []*generated.MeshPacket
	target     string
	connects   int
	connectErr error
	// onConnect, if set, decides the outcome of an attempt instead of connectErr.
	onConnect func(attempt int) error
	requests  []wantConfigRequest
}

func newFakeNode() *fakeNode {
	return &fakeNode{
		started: time.Now(),
		frames:  make(chan []byte, 64),
		fail:    make(chan error, 1),
		target:  "node",
	}
}

func (n *fakeNode) Name() string { return "fake" }

func (n *fakeNode) StatusTarget() string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.target
}

func (n *fakeNode) Connect(context.Context) error {
	n.mu.Lock()
	n.connects++
	attempt, onConnect, err := n.connects, n.onConnect, n.connectErr
	n.mu.Unlock()
	if onConnect != nil {
		return onConnect(attempt)
	}

	return err
}

func (n *fakeNode) Close() error { return nil }

func (n *fakeNode) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case frame := <-n.frames:
		return frame, nil
	case err := <-n.fail:
		return nil, err
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %w", transport.ErrIdle, ctx.Err())
		}

		return nil, ctx.Err()
	}
}

func (n *fakeNode) WriteFrame(_ context.Context, payload []byte) error {
	var wire generated.ToRadio
	if err := proto.Unmarshal(payload, &wire); err != nil {
		return err
	}
	if wire.GetHeartbeat() != nil && n.answersHeartbeats {
		n.sendQueueStatus()
	}
	if packet := wire.GetPacket(); packet != nil {
		n.mu.Lock()
		onPacket, packetErr := n.onPacket, n.packetErr
		n.mu.Unlock()
		if packetErr != nil {
			return packetErr
		}
		if onPacket != nil {
			onPacket(packet)
		}
		n.mu.Lock()
		n.packets = append(n.packets, packet)
		n.mu.Unlock()
	}
	id := wire.GetWantConfigId()
	if id == 0 {
		return nil
	}
	n.mu.Lock()
	n.requests = append(n.requests, wantConfigRequest{id: id, at: time.Since(n.started)})
	answer := n.onWantConfig
	n.mu.Unlock()
	if answer != nil {
		answer(n, id)
	}

	return nil
}

func (n *fakeNode) send(wire *generated.FromRadio) {
	payload, err := proto.Marshal(wire)
	if err != nil {
		panic(err)
	}
	n.frames <- payload
}

func (n *fakeNode) sendConfigComplete(id uint32) {
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: id}})
}

// sendMyInfo starts a download of a node database with this many entries.
func (n *fakeNode) sendMyInfo(nodes uint32) {
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 1, NodedbCount: nodes}}})
}

// sendNodeInfo sends a node database entry; number 1 is the node itself.
func (n *fakeNode) sendNodeInfo(num uint32) {
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{NodeInfo: &generated.NodeInfo{Num: num}}})
}

func (n *fakeNode) sendQueueStatus() {
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_QueueStatus{QueueStatus: &generated.QueueStatus{}}})
}

func (n *fakeNode) requestTimes() []time.Duration {
	var times []time.Duration
	for _, request := range n.sent() {
		times = append(times, request.at)
	}

	return times
}

func expectRequestTimes(t *testing.T, node *fakeNode, want ...time.Duration) {
	t.Helper()
	if got := node.requestTimes(); !slices.Equal(got, want) {
		t.Fatalf("requests at %v, want %v", got, want)
	}
}

func (n *fakeNode) reboot() {
	n.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Rebooted{Rebooted: true}})
}

func (n *fakeNode) sent() []wantConfigRequest {
	n.mu.Lock()
	defer n.mu.Unlock()

	return append([]wantConfigRequest(nil), n.requests...)
}

func (n *fakeNode) connectCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.connects
}

func answerEveryRequest(node *fakeNode, id uint32) { node.sendConfigComplete(id) }

type serviceRun struct {
	svc *Service

	mu       sync.Mutex
	statuses []busmsg.ConnectionStatus
	log      bytes.Buffer
}

// runService runs the connection loop against node until the test ends. It must
// be called in a synctest bubble.
func runService(t *testing.T, node *fakeNode) *serviceRun {
	t.Helper()
	codec, err := NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	run := &serviceRun{}
	ctx, cancel := context.WithCancel(t.Context())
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
	logger := slog.New(slog.NewTextHandler(&run.log, nil))
	run.svc = NewService(logger, messageBus, node, codec)
	done := make(chan struct{})
	go func() {
		defer close(done)
		run.svc.runTransport(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		messageBus.Close()
		synctest.Wait()
	})

	return run
}

func (r *serviceRun) all() []busmsg.ConnectionStatus {
	synctest.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]busmsg.ConnectionStatus(nil), r.statuses...)
}

// states lists the published states, each with its error if it has one.
func (r *serviceRun) states() []string {
	var states []string
	for _, status := range r.all() {
		state := string(status.State)
		if status.Err != "" {
			state += ": " + status.Err
		}
		states = append(states, state)
	}

	return states
}

func expectStates(t *testing.T, run *serviceRun, want ...string) {
	t.Helper()
	if got := run.states(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("states:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const notResponding = "node is not responding"

func TestServiceNeverReportsConnectedToASilentNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		run := runService(t, node)

		time.Sleep(4*time.Minute + 30*time.Second)
		expectStates(t, run,
			"connecting",
			"reconnecting: "+notResponding,
			"connecting: "+notResponding,
			"reconnecting: "+notResponding,
			"connecting: "+notResponding,
		)
	})
}

func TestServiceClearsTheSilenceErrorOnceTheNodeIsHeard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		run := runService(t, node)
		time.Sleep(2*time.Minute + 30*time.Second)

		node.mu.Lock()
		node.onWantConfig = answerEveryRequest
		node.mu.Unlock()
		node.sendMyInfo(0)
		synctest.Wait()
		node.fail <- errors.New("cable pulled")
		time.Sleep(2 * time.Second)

		expectStates(t, run,
			"connecting",
			"reconnecting: "+notResponding,
			"connecting: "+notResponding,
			"connected",
			"reconnecting: cable pulled",
			"connecting",
			"connected",
		)
	})
}

func TestServiceDropsTheSilenceErrorForAnotherReason(t *testing.T) {
	tests := []struct {
		name   string
		change func(node *fakeNode)
		want   []string
	}{
		{
			name:   "other target",
			change: func(node *fakeNode) { node.target = "other" },
			want:   []string{"connecting"},
		},
		{
			name:   "connect fails",
			change: func(node *fakeNode) { node.connectErr = errors.New("refused") },
			want:   []string{"connecting: " + notResponding, "reconnecting: refused", "connecting"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				run := runService(t, node)
				time.Sleep(2*time.Minute + 500*time.Millisecond)
				node.mu.Lock()
				tc.change(node)
				node.mu.Unlock()
				time.Sleep(4 * time.Second)

				want := append([]string{"connecting", "reconnecting: " + notResponding}, tc.want...)
				got := run.states()
				if len(got) < len(want) {
					t.Fatalf("states: %q, want %q", got, want)
				}
				if strings.Join(got[:len(want)], "\n") != strings.Join(want, "\n") {
					t.Fatalf("states: %q, want %q", got, want)
				}
			})
		})
	}
}

func TestServiceKeepsAQuietConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = answerEveryRequest
		run := runService(t, node)

		time.Sleep(time.Hour)
		expectStates(t, run, "connecting", "connected")
		requests := node.sent()
		if node.connectCount() != 1 || len(requests) < 2 {
			t.Fatalf("connects %d, requests %d", node.connectCount(), len(requests))
		}
		if requests[0].id == configOnlyWantConfigID {
			t.Fatal("the first request must ask for everything")
		}
		for i, request := range requests[1:] {
			if request.id != configOnlyWantConfigID || request.at-requests[i].at != 90*time.Second {
				t.Fatalf("probe %d: id %d at %s", i, request.id, request.at)
			}
		}
	})
}

func TestServiceCountsOnlyIdleReadsInARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = answerEveryRequest
		run := runService(t, node)
		for range 10 {
			node.sendMyInfo(0)
			time.Sleep(80 * time.Second)
		}

		expectStates(t, run, "connecting", "connected")
		if requests := node.sent(); len(requests) != 1 {
			t.Fatalf("got %d requests, want no probe", len(requests))
		}
	})
}

func TestServiceReconnectsWhenAProbeIsNotAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = func(node *fakeNode, id uint32) {
			if id != configOnlyWantConfigID {
				node.sendConfigComplete(id)
			}
		}
		run := runService(t, node)

		time.Sleep(2*time.Minute - time.Second)
		expectStates(t, run, "connecting", "connected")
		requests := node.sent()
		if len(requests) != 2 || requests[1].id != configOnlyWantConfigID || requests[1].at != 90*time.Second {
			t.Fatalf("requests: %+v", requests)
		}
		time.Sleep(time.Second)
		expectStates(t, run, "connecting", "connected", "reconnecting: "+notResponding)
		if log := run.log.String(); !strings.Contains(log, "silence=2m0s frames=1") {
			t.Fatalf("dropped connection is not described in the log:\n%s", log)
		}
	})
}

func TestServiceRepeatsTheFullRequestUntilADownloadCompletes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		// The download starts and never ends.
		node.onWantConfig = func(node *fakeNode, _ uint32) { node.sendMyInfo(0) }
		runService(t, node)

		time.Sleep(31 * time.Second)
		requests := node.sent()
		if len(requests) != 2 || requests[1].id == configOnlyWantConfigID || requests[1].id == requests[0].id {
			t.Fatalf("requests: %+v", requests)
		}
	})
}

func TestServiceRequestsConfigAgainAfterAReboot(t *testing.T) {
	tests := []struct {
		name           string
		downloaded     bool
		wantConfigOnly bool
	}{
		{name: "before the first full download"},
		{name: "after the first full download", downloaded: true, wantConfigOnly: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				if tc.downloaded {
					node.onWantConfig = answerEveryRequest
				}
				runService(t, node)
				time.Sleep(time.Second)

				node.reboot()
				synctest.Wait()
				requests := node.sent()
				if len(requests) != 2 || requests[1].at != time.Second {
					t.Fatalf("requests: %+v", requests)
				}
				if got := requests[1].id == configOnlyWantConfigID; got != tc.wantConfigOnly {
					t.Fatalf("config only: %t, want %t", got, tc.wantConfigOnly)
				}
			})
		})
	}
}

func TestServiceAsksForEverythingOnANewConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = answerEveryRequest
		run := runService(t, node)
		synctest.Wait()

		node.fail <- errors.New("cable pulled")
		synctest.Wait()
		expectStates(t, run, "connecting", "connected", "reconnecting: cable pulled")
		time.Sleep(time.Second)
		synctest.Wait()

		requests := node.sent()
		if len(requests) != 2 || requests[1].id == configOnlyWantConfigID {
			t.Fatalf("requests: %+v", requests)
		}
	})
}

func TestServiceRepeatsAnIgnoredRequestWhileHeartbeatsAreAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		var asked int
		node.onWantConfig = func(node *fakeNode, id uint32) {
			asked++
			if asked > 1 {
				node.sendMyInfo(0)
				node.sendConfigComplete(id)
			}
		}
		run := runService(t, node)

		time.Sleep(time.Hour)
		requests := node.sent()
		if len(requests) != 2 || requests[1].id == configOnlyWantConfigID || requests[1].id == requests[0].id {
			t.Fatalf("requests: %+v", requests)
		}
		// The check follows a read, and heartbeats are answered every 25 s.
		expectRequestTimes(t, node, 0, 50*time.Second)
		expectStates(t, run, "connecting", "connected")
		if !strings.Contains(run.log.String(), "download is incomplete") {
			t.Fatalf("the repeated request is not logged:\n%s", run.log.String())
		}
	})
}

func TestServiceWaitsForADownloadWhichMakesProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		runService(t, node)
		for range 30 {
			time.Sleep(20 * time.Second)
			node.sendNodeInfo(2)
		}
		expectRequestTimes(t, node, 0)

		// It stops half way.
		time.Sleep(31 * time.Second)
		expectRequestTimes(t, node, 0, 630*time.Second)
	})
}

func TestServiceWaitsLongerAfterEveryRepeatedRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		run := runService(t, node)
		// Frames which are not a part of a download keep the connection.
		tick := func(times int) {
			for range times {
				time.Sleep(10 * time.Second)
				node.sendQueueStatus()
				synctest.Wait()
			}
		}

		tick(105)
		want := []time.Duration{0, 30, 90, 210, 450, 750, 1050}
		for i := range want {
			want[i] *= time.Second
		}
		expectRequestTimes(t, node, want...)

		node.fail <- errors.New("cable pulled")
		time.Sleep(time.Second)
		synctest.Wait()
		tick(10)
		want = append(want, 1051*time.Second, 1081*time.Second, 1141*time.Second)
		expectRequestTimes(t, node, want...)
		expectStates(t, run, "connecting", "connected", "reconnecting: cable pulled", "connecting", "connected")
	})
}

func TestServiceSendsOneRequestWhenBothRulesAreDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		runService(t, node)

		time.Sleep(2*time.Minute - time.Second)
		// The request is repeated at 30 s; at 90 s the probe is due as well.
		expectRequestTimes(t, node, 0, 30*time.Second, 90*time.Second)
		time.Sleep(time.Second)
		expectRequestTimes(t, node, 0, 30*time.Second, 90*time.Second)
	})
}

func TestServiceRepeatsAnIgnoredRequestAfterAReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.answersHeartbeats = true
		node.onWantConfig = func(node *fakeNode, id uint32) {
			if id != configOnlyWantConfigID {
				node.sendConfigComplete(id)
			}
		}
		runService(t, node)
		time.Sleep(time.Second)
		node.reboot()

		time.Sleep(time.Minute)
		requests := node.sent()
		if len(requests) != 3 || requests[2].id != configOnlyWantConfigID {
			t.Fatalf("requests: %+v", requests)
		}
	})
}
