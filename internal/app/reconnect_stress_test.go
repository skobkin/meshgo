package app

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/config"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
)

// tcpNode serves a scripted node over the framing of the IP transport.
type tcpNode struct {
	host     string
	listener net.Listener

	mu       sync.Mutex
	open     int
	accepted map[string]bool // by the address of the client
}

// countedTransport counts the attempts which are made with a live context, and
// those which are running.
type countedTransport struct {
	*SwitchableTransport
	attempts, running atomic.Int32
}

func (t *countedTransport) Connect(ctx context.Context) error {
	t.running.Add(1)
	defer t.running.Add(-1)
	if ctx.Err() == nil {
		t.attempts.Add(1)
	}

	return t.SwitchableTransport.Connect(ctx)
}

func startTCPNode(t *testing.T, host string) *tcpNode {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(host, strconv.Itoa(DefaultIPPort)))
	if err != nil {
		t.Skipf("the node's port is not free here: %v", err)
	}
	node := &tcpNode{host: host, listener: listener, accepted: make(map[string]bool)}
	var served sync.WaitGroup
	served.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			node.count(1, conn.RemoteAddr().String())
			served.Go(func() {
				defer node.count(-1, "")
				serveNode(t.Context(), conn)
			})
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		served.Wait()
	})

	return node
}

func (n *tcpNode) count(open int, client string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.open += open
	if client != "" {
		n.accepted[client] = true
	}
}

func (n *tcpNode) connections() int {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.open
}

// catchUp waits until every connection made so far has been accepted. The kernel
// completes them on its own and hands them out in order, so a canceled attempt
// can turn up long after the client has given it up.
func (n *tcpNode) catchUp(t *testing.T) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", n.listener.Addr().String())
	if err != nil {
		t.Fatalf("dial %s: %v", n.host, err)
	}
	client := conn.LocalAddr().String()
	_ = conn.Close()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		n.mu.Lock()
		accepted := n.accepted[client]
		n.mu.Unlock()
		if accepted {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s accepts nothing", n.host)
		}
	}
}

// serveNode returns once the client has closed the connection.
func serveNode(ctx context.Context, conn net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	node := radiotest.NewNode("Demo")
	var writer sync.WaitGroup
	writer.Go(func() {
		for {
			frame, err := node.ReadFrame(ctx)
			if err != nil {
				return
			}
			head := binary.BigEndian.AppendUint16([]byte{0x94, 0xc3}, uint16(len(frame))) //nolint:gosec // a small test frame
			if _, err := conn.Write(append(head, frame...)); err != nil {
				return
			}
		}
	})
	defer func() {
		cancel()
		_ = conn.Close()
		writer.Wait()
	}()
	head := make([]byte, 4)
	for {
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		frame := make([]byte, binary.BigEndian.Uint16(head[2:]))
		if _, err := io.ReadFull(conn, frame); err != nil {
			return
		}
		if err := node.WriteFrame(ctx, frame); err != nil {
			return
		}
	}
}

// Disconnect, Connect, saving and sending in any order, with the real IP
// transport: one connection after Connect, none after Disconnect.
func TestConnectionUnderRandomRequests(t *testing.T) {
	nodes := []*tcpNode{startTCPNode(t, "127.0.0.1"), startTCPNode(t, "127.0.0.2")}
	cfg := config.Default().Connection
	cfg.Transport, cfg.Host = config.TransportIP, nodes[0].host
	connTr, err := NewConnectionTransport(cfg)
	if err != nil {
		t.Fatalf("create transport: %v", err)
	}
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	var (
		mu   sync.Mutex
		last busmsg.ConnectionStatus
	)
	statuses := messageBus.Subscribe(bus.TopicConnStatus)
	var watcher sync.WaitGroup
	watcher.Go(func() {
		for raw := range statuses {
			mu.Lock()
			last, _ = raw.(busmsg.ConnectionStatus)
			mu.Unlock()
		}
	})
	counted := &countedTransport{SwitchableTransport: connTr}
	svc := radio.NewService(slog.New(slog.DiscardHandler), messageBus, counted, codec)
	svc.Start(ctx)
	t.Cleanup(func() {
		svc.Disconnect()
		cancel()
		_ = connTr.Close()
		messageBus.Close()
		watcher.Wait()
	})

	seed := rand.Uint64() //nolint:gosec // only the order of calls
	t.Logf("seed %d", seed)
	random := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // as above
	saved := 0
	save := func(node int) {
		saved, cfg.Host = node, nodes[node].host
		if err := connTr.Apply(cfg); err != nil {
			t.Errorf("save: %v", err)
		}
		svc.RetryNow()
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				mu.Lock()
				defer mu.Unlock()
				first, second := nodes[0].connections(), nodes[1].connections()
				t.Fatalf("%s: last status %+v, saved %s, open %d and %d", what, last, nodes[saved].host, first, second)
			}
		}
	}
	status := func(state busmsg.ConnectionState, paused busmsg.ConnectionPause) bool {
		mu.Lock()
		defer mu.Unlock()

		return last.State == state && last.Paused == paused && last.Target == net.JoinHostPort(nodes[saved].host, strconv.Itoa(DefaultIPPort))
	}

	for range 15 {
		var sends sync.WaitGroup
		for range 30 {
			switch random.IntN(6) {
			case 0:
				svc.Disconnect()
			case 1:
				svc.Connect(nil)
			case 2:
				save(random.IntN(len(nodes)))
			case 3:
				sends.Go(func() { <-svc.SendText("dm:!abcd0001", "hi", radio.TextSendOptions{}) })
			case 4:
				sends.Go(func() {
					_, _ = svc.SendAdmin(1, 0, false, &generated.AdminMessage{
						PayloadVariant: &generated.AdminMessage_RebootSeconds{RebootSeconds: 1},
					}, "")
				})
			default:
				time.Sleep(time.Duration(random.IntN(5)) * time.Millisecond)
			}
		}
		sends.Wait()

		svc.Disconnect()
		if random.IntN(2) == 0 {
			save(random.IntN(len(nodes)))
		}
		wait("after Disconnect", func() bool {
			return counted.running.Load() == 0 && status(busmsg.ConnectionStateDisconnected, busmsg.ConnectionPauseManual)
		})
		attempts := counted.attempts.Load()
		time.Sleep(20 * time.Millisecond)
		if got := counted.attempts.Load(); got != attempts {
			t.Fatalf("%d attempts while offline", got-attempts)
		}
		// What the attempts have left behind has to be closed.
		for _, node := range nodes {
			node.catchUp(t)
		}
		wait("offline", func() bool {
			return nodes[0].connections() == 0 && nodes[1].connections() == 0 &&
				status(busmsg.ConnectionStateDisconnected, busmsg.ConnectionPauseManual)
		})

		svc.Connect(nil)
		connected := func() bool {
			return nodes[saved].connections() == 1 && nodes[1-saved].connections() == 0 && status(busmsg.ConnectionStateConnected, busmsg.ConnectionPauseNone)
		}
		wait("after Connect", connected)
		time.Sleep(20 * time.Millisecond)
		if !connected() {
			t.Fatal("the connection did not last")
		}
	}
}
