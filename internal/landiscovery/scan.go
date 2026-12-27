// Package landiscovery finds Meshtastic nodes in the local network.
//
// It only asks: a small mDNS client which neither answers nor announces. The
// queries come from an ephemeral port, so that responders reply to the sender
// directly ("legacy unicast", RFC 6762 section 6.7), and port 5353, which Avahi or
// Windows may hold, is never bound.
//
// Known limits: only IPv4; only the networks this computer is attached to, as
// multicast doesn't pass routers; a strict firewall can drop the replies, because
// they don't come from the address the query was sent to.
//
// A router which reflects mDNS between networks (such as Avahi with
// enable-reflector) passes answers on from its own address, so it is listed
// instead of the node. A reply with a dot within a name, such as of a service
// called "Meshtastic 2.8", can't be read and is ignored.
package landiscovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

const (
	mdnsPort      = 5353
	maxPacketSize = 9000 // RFC 6762 section 17
	// maxReadErrors is how many times in a row a socket may fail before it is given up.
	maxReadErrors = 10
)

// ErrNoNetwork is returned if no interface can be searched.
var ErrNoNetwork = errors.New("there is no network to search")

var (
	mdnsGroup = netip.AddrPortFrom(netip.AddrFrom4([4]byte{224, 0, 0, 251}), mdnsPort)
	// queryOffsets repeat the query, as multicast packets get lost.
	queryOffsets = []time.Duration{0, time.Second, 3 * time.Second}

	logger = slog.With("component", "landiscovery")
)

// packetConn is the part of *net.UDPConn which a scan uses.
type packetConn interface {
	ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error)
	WriteToUDPAddrPort(b []byte, addr netip.AddrPort) (int, error)
	Close() error
}

type packet struct {
	conn packetConn
	from netip.Addr
	data []byte
}

// Scan reports nodes until ctx ends, the same node many times; see Merge. It calls
// onNode from the calling goroutine. Reaching the deadline of ctx is not an error.
func Scan(ctx context.Context, onNode func(Node)) error {
	return run(ctx, listen, onNode)
}

func run(ctx context.Context, open func() ([]packetConn, error), onNode func(Node)) error {
	conns, err := open()
	if err != nil {
		return fmt.Errorf("search the local network: %w", err)
	}
	if err := scan(ctx, conns, queryOffsets, onNode); err != nil {
		return fmt.Errorf("search the local network: %w", err)
	}

	return nil
}

// listen opens a socket on every interface which can be searched.
func listen() ([]packetConn, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	var conns []packetConn
	var failures []error
	for _, iface := range interfaces {
		if !usableInterface(iface.Flags) {
			continue
		}
		address, ok := interfaceIPv4(iface)
		if !ok {
			continue
		}
		conn, err := listenOn(iface, address)
		if err != nil {
			logger.Debug("skipping network interface", "interface", iface.Name, "error", err)
			failures = append(failures, fmt.Errorf("%s: %w", iface.Name, err))

			continue
		}
		conns = append(conns, conn)
	}
	if len(conns) == 0 {
		if len(failures) == 0 {
			return nil, ErrNoNetwork
		}

		return nil, errors.Join(failures...)
	}

	return conns, nil
}

// usableInterface reports whether nodes can be behind an interface. Virtual ones
// are searched too: the results are merged.
func usableInterface(flags net.Flags) bool {
	return flags&net.FlagUp != 0 && flags&net.FlagMulticast != 0 && flags&net.FlagLoopback == 0
}

func interfaceIPv4(iface net.Interface) (net.IP, bool) {
	addresses, err := iface.Addrs()
	if err != nil {
		logger.Debug("reading interface addresses failed", "interface", iface.Name, "error", err)

		return nil, false
	}
	for _, address := range addresses {
		if network, ok := address.(*net.IPNet); ok {
			if ip := network.IP.To4(); ip != nil {
				return ip, true
			}
		}
	}

	return nil, false
}

func listenOn(iface net.Interface, address net.IP) (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: address})
	if err != nil {
		return nil, fmt.Errorf("open socket: %w", err)
	}
	if err := ipv4.NewPacketConn(conn).SetMulticastInterface(&iface); err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("select multicast interface: %w", err)
	}

	return conn, nil
}

// scan takes ownership of conns.
func scan(ctx context.Context, conns []packetConn, offsets []time.Duration, onNode func(Node)) error {
	packets := make(chan packet)
	stop := make(chan struct{})
	var readers sync.WaitGroup
	defer func() {
		close(stop)
		for _, conn := range conns {
			_ = conn.Close()
		}
		readers.Wait()
	}()
	for _, conn := range conns {
		readers.Go(func() { read(conn, packets, stop) })
	}

	query, err := buildQuery(dnsmessage.MustNewName(serviceName), dnsmessage.TypePTR)
	if err != nil {
		return err
	}
	// sendQuery fails only if no interface could send.
	sendQuery := func() error {
		var failures []error
		for _, conn := range conns {
			if _, err := conn.WriteToUDPAddrPort(query, mdnsGroup); err != nil {
				logger.Debug("sending query failed", "error", err)
				failures = append(failures, err)
			}
		}
		if len(failures) == len(conns) {
			return fmt.Errorf("send query: %w", errors.Join(failures...))
		}

		return nil
	}

	start := time.Now()
	timer := time.NewTimer(offsets[0])
	defer timer.Stop()
	sent := 0
	var found collector
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil
			}

			return ctx.Err()
		case <-timer.C:
			// A later failure doesn't matter: the first query is out.
			if err := sendQuery(); err != nil && sent == 0 {
				return err
			}
			sent++
			if sent < len(offsets) {
				timer.Reset(time.Until(start.Add(offsets[sent])))
			}
		case p := <-packets:
			nodes, ask := found.add(p.from, p.data)
			for _, node := range nodes {
				onNode(node)
			}
			for _, name := range ask {
				askForRecords(p.conn, p.from, name)
			}
		}
	}
}

func read(conn packetConn, packets chan<- packet, stop <-chan struct{}) {
	buf := make([]byte, maxPacketSize)
	failures := 0
	for failures < maxReadErrors {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			logger.Debug("reading reply failed", "error", err)
			failures++

			continue
		}
		failures = 0
		select {
		case packets <- packet{conn: conn, from: from.Addr().Unmap(), data: append([]byte(nil), buf[:n]...)}:
		case <-stop:
			return
		}
	}
}

// askForRecords asks the sender itself for what it left out.
func askForRecords(conn packetConn, to netip.Addr, name dnsmessage.Name) {
	// One question each: lwIP (as on RP2040) drops a query with more if it isn't
	// from port 5353.
	for _, recordType := range []dnsmessage.Type{dnsmessage.TypeSRV, dnsmessage.TypeTXT} {
		query, err := buildQuery(name, recordType)
		if err == nil {
			_, err = conn.WriteToUDPAddrPort(query, netip.AddrPortFrom(to, mdnsPort))
		}
		if err != nil {
			logger.Debug("asking for service records failed", "type", recordType, "error", err)
		}
	}
}

func buildQuery(name dnsmessage.Name, recordType dnsmessage.Type) ([]byte, error) {
	msg := dnsmessage.Message{
		Questions: []dnsmessage.Question{{Name: name, Type: recordType, Class: dnsmessage.ClassINET}},
	}
	query, err := msg.Pack()
	if err != nil {
		return nil, fmt.Errorf("build query: %w", err)
	}

	return query, nil
}
