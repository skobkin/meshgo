package mqttproxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

// testBroker is an MQTT broker which answers one client at a time and records
// what it gets.
type testBroker struct {
	listener net.Listener
	// connack is the answer to CONNECT.
	connack byte
	// refused are the filters which it doesn't let anyone subscribe to.
	refused []string
	// ignorePings leaves pings without an answer.
	ignorePings bool
	// dropsSubscribers ends the connection instead of answering SUBSCRIBE.
	dropsSubscribers bool

	published chan *packets.PublishPacket
	// left gets a value for each connection which has ended.
	left chan struct{}

	mu         sync.Mutex
	conns      []net.Conn
	connects   []*packets.ConnectPacket
	subscribed []string
}

// startTestBroker makes a broker which speaks TLS if it is given a config.
func startTestBroker(t *testing.T, tlsConfig *tls.Config, options ...func(*testBroker)) *testBroker {
	t.Helper()
	broker := &testBroker{listener: listen(t), published: make(chan *packets.PublishPacket, 16), left: make(chan struct{}, 16)}
	if tlsConfig != nil {
		broker.listener = tls.NewListener(broker.listener, tlsConfig)
	}
	for _, option := range options {
		option(broker)
	}
	var wait sync.WaitGroup
	wait.Go(func() {
		for {
			conn, err := broker.listener.Accept()
			if err != nil {
				return
			}
			broker.mu.Lock()
			broker.conns = append(broker.conns, conn)
			broker.mu.Unlock()
			wait.Go(func() { broker.serve(conn) })
		}
	})
	t.Cleanup(func() {
		_ = broker.listener.Close()
		broker.dropAll()
		wait.Wait()
	})

	return broker
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	return listener
}

func (b *testBroker) address() string { return b.listener.Addr().String() }

func (b *testBroker) dropAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, conn := range b.conns {
		_ = conn.Close()
	}
}

// send publishes a message to every client.
func (b *testBroker) send(message brokerMessage) {
	packet, _ := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	packet.TopicName, packet.Payload, packet.Retain = message.Topic, message.Payload, message.Retained
	packet.Qos, packet.MessageID = 1, 1
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, conn := range b.conns {
		_ = packet.Write(conn)
	}
}

func (b *testBroker) serve(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		b.left <- struct{}{}
	}()
	for {
		packet, err := packets.ReadPacket(conn)
		if err != nil {
			return
		}
		var answer packets.ControlPacket
		switch packet := packet.(type) {
		case *packets.ConnectPacket:
			b.mu.Lock()
			b.connects = append(b.connects, packet)
			b.mu.Unlock()
			connack, _ := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
			connack.ReturnCode = b.connack
			answer = connack
		case *packets.SubscribePacket:
			if b.dropsSubscribers {
				return
			}
			suback, _ := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			suback.MessageID = packet.MessageID
			b.mu.Lock()
			for i, topic := range packet.Topics {
				if slices.Contains(b.refused, topic) {
					suback.ReturnCodes = append(suback.ReturnCodes, 0x80)

					continue
				}
				b.subscribed = append(b.subscribed, topic)
				suback.ReturnCodes = append(suback.ReturnCodes, packet.Qoss[i])
			}
			b.mu.Unlock()
			answer = suback
		case *packets.PublishPacket:
			b.published <- packet
			puback, _ := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
			puback.MessageID = packet.MessageID
			answer = puback
		case *packets.PingreqPacket:
			if b.ignorePings {
				continue
			}
			answer = packets.NewControlPacket(packets.Pingresp)
		case *packets.DisconnectPacket:
			return
		default:
			continue
		}
		b.mu.Lock()
		err = answer.Write(conn)
		b.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// silentListener accepts connections and never answers. closed gets a value for
// each one which the client closes.
func silentListener(t *testing.T) (address string, closed <-chan struct{}) {
	t.Helper()
	listener := listen(t)
	ended := make(chan struct{}, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				buffer := make([]byte, 1024)
				for {
					if _, err := conn.Read(buffer); err != nil {
						ended <- struct{}{}

						return
					}
				}
			}()
		}
	}()

	return listener.Addr().String(), ended
}

// testCertificate makes a certificate for 127.0.0.1, or for a host name if it is
// given, and the pool which it is trusted by.
func testCertificate(t *testing.T, host string) (*tls.Config, *x509.CertPool) {
	t.Helper()
	caKey := newKey(t)
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	server := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test broker"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if host == "" {
		server.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	} else {
		server.DNSNames = []string{host}
	}
	caRaw, err := x509.CreateCertificate(rand.Reader, ca, ca, caKey.Public(), caKey)
	if err != nil {
		t.Fatalf("create CA: %v", err)
	}
	key := newKey(t)
	raw, err := x509.CreateCertificate(rand.Reader, server, ca, key.Public(), caKey)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(caRaw)
	if err != nil {
		t.Fatalf("parse CA: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)

	return &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}},
	}, pool
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return key
}
