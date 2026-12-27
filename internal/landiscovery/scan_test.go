package landiscovery

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

type sentPacket struct {
	data []byte
	to   netip.AddrPort
}

type receivedPacket struct {
	data []byte
	from netip.AddrPort
}

// fakeConn plays a socket of one interface.
type fakeConn struct {
	writeErr error
	received chan receivedPacket
	closed   chan struct{}
	once     sync.Once

	mu   sync.Mutex
	sent []sentPacket
}

func newFakeConn() *fakeConn {
	return &fakeConn{received: make(chan receivedPacket, 10), closed: make(chan struct{})}
}

func (c *fakeConn) ReadFromUDPAddrPort(buf []byte) (int, netip.AddrPort, error) {
	select {
	case p := <-c.received:
		return copy(buf, p.data), p.from, nil
	case <-c.closed:
		return 0, netip.AddrPort{}, net.ErrClosed
	}
}

func (c *fakeConn) WriteToUDPAddrPort(data []byte, to netip.AddrPort) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, sentPacket{data: append([]byte(nil), data...), to: to})

	return len(data), nil
}

func (c *fakeConn) Close() error {
	c.once.Do(func() { close(c.closed) })

	return nil
}

// questions lists what was asked and whom.
func (c *fakeConn) questions(t *testing.T) []string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var asked []string
	for _, p := range c.sent {
		var msg dnsmessage.Message
		if err := msg.Unpack(p.data); err != nil {
			t.Fatalf("unpack a query: %v", err)
		}
		if msg.Response {
			t.Fatal("the search answered")
		}
		// lwIP drops a query from our kind of port which asks more.
		if len(msg.Questions) != 1 {
			t.Fatalf("%d questions in one query", len(msg.Questions))
		}
		for _, q := range msg.Questions {
			asked = append(asked, q.Type.String()+" "+q.Name.String()+" "+p.to.String())
		}
	}

	return asked
}

var testOffsets = []time.Duration{0, time.Millisecond, 3 * time.Millisecond}

func TestScan(t *testing.T) {
	failing := newFakeConn()
	failing.writeErr = errors.New("no route")
	working := newFakeConn()
	working.received <- receivedPacket{
		data: response(t, ptrRecord(serviceName, meshInstance)),
		from: netip.AddrPortFrom(firstAddr, 5353),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var nodes []Node
	// The race detector sees a call of onNode which comes too late.
	err := scan(ctx, []packetConn{failing, working}, testOffsets, func(n Node) { nodes = append(nodes, n) })
	if err != nil {
		t.Fatalf("the end of the time is an error: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Address != firstAddr {
		t.Fatalf("unexpected nodes: %+v", nodes)
	}
	for _, c := range []*fakeConn{failing, working} {
		select {
		case <-c.closed:
		default:
			t.Fatal("a socket is left open")
		}
	}

	query := "TypePTR " + serviceName + " 224.0.0.251:5353"
	follow := meshInstance + " " + firstAddr.String() + ":5353"
	count := map[string]int{}
	for _, q := range working.questions(t) {
		count[q]++
	}
	if count[query] != 3 || count["TypeSRV "+follow] != 1 || count["TypeTXT "+follow] != 1 || len(count) != 3 {
		t.Fatalf("unexpected questions: %v", count)
	}
}

func TestScanCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	err := scan(ctx, []packetConn{newFakeConn()}, testOffsets, func(Node) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestScanFailsWhenNoInterfaceWorks(t *testing.T) {
	first, second := newFakeConn(), newFakeConn()
	first.writeErr = errors.New("no route")
	second.writeErr = errors.New("not permitted")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := scan(ctx, []packetConn{first, second}, testOffsets, func(Node) {})
	if !errors.Is(err, first.writeErr) || !errors.Is(err, second.writeErr) {
		t.Fatalf("got %v", err)
	}
}

func TestScanWithoutNetwork(t *testing.T) {
	err := run(context.Background(), func() ([]packetConn, error) { return nil, ErrNoNetwork }, func(Node) {})
	if !errors.Is(err, ErrNoNetwork) {
		t.Fatalf("got %v", err)
	}
}

func TestUsableInterface(t *testing.T) {
	good := net.FlagUp | net.FlagMulticast
	for flags, want := range map[net.Flags]bool{
		good:                    true,
		good | net.FlagLoopback: false,
		net.FlagMulticast:       false,
		net.FlagUp:              false,
	} {
		if got := usableInterface(flags); got != want {
			t.Errorf("%v: got %v", flags, got)
		}
	}
}
