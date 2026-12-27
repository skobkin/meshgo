package mqttproxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"

	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

func TestFailureCause(t *testing.T) {
	dial := func(err error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: err} }
	lookup := &net.DNSError{Err: "timeout", Name: "broker.example.invalid", Server: "192.0.2.53:53", IsTimeout: true}
	for name, tt := range map[string]struct {
		err  error
		want busmsg.MQTTProxyCause
	}{
		"lookup":    {dial(lookup), busmsg.MQTTProxyCauseLookup},
		"no answer": {attemptError(context.Background(), expiredContext(t)), busmsg.MQTTProxyCauseNoAnswer},
		"timeout":   {dial(syscall.ETIMEDOUT), busmsg.MQTTProxyCauseNoAnswer},
		"closed":    {readable(io.EOF), busmsg.MQTTProxyCauseClosed},
		"reset":     {&net.OpError{Op: "read", Err: syscall.ECONNRESET}, busmsg.MQTTProxyCauseClosed},
		"refused":   {dial(syscall.ECONNREFUSED), busmsg.MQTTProxyCauseRefused},
		// Such as a server which picks a version the client didn't offer.
		"handshake": {
			fmt.Errorf("%w: %w", errHandshake, errors.New("tls: server selected unsupported protocol version 301")),
			busmsg.MQTTProxyCauseTLS,
		},
		"cut short":   {io.ErrUnexpectedEOF, busmsg.MQTTProxyCauseClosed},
		"broken pipe": {&net.OpError{Op: "write", Err: syscall.EPIPE}, busmsg.MQTTProxyCauseClosed},
		// Such as one after the handshake.
		"bad record":   {tls.RecordHeaderError{Msg: "oversized record received"}, busmsg.MQTTProxyCauseTLS},
		"busy":         {classify(packets.ErrorRefusedServerUnavailable), busmsg.MQTTProxyCauseRejected},
		"client ID":    {classify(packets.ErrorRefusedIDRejected), busmsg.MQTTProxyCauseRejected},
		"old protocol": {classify(packets.ErrorRefusedBadProtocolVersion), busmsg.MQTTProxyCauseRejected},
		"no ping":      {readable(errors.New("pingresp not received, disconnecting")), busmsg.MQTTProxyCauseNoAnswer},
		"unreachable":  {dial(syscall.ENETUNREACH), busmsg.MQTTProxyCauseUnreachable},
		"anything":     {errors.New("boom"), busmsg.MQTTProxyCauseUnknown},
		"subscription": {fmt.Errorf("subscribe: %w", context.DeadlineExceeded), busmsg.MQTTProxyCauseNoAnswer},
	} {
		if got := failureCause(tt.err); got != tt.want {
			t.Errorf("%s: expected %q, got %q", name, tt.want, got)
		}
	}
}

// refusingTLS is a server whose handshake fails, or which answers with
// something else.
func refusingTLS(t *testing.T, answer func(net.Conn)) string {
	t.Helper()
	listener := listen(t)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				answer(conn)
				// Closing with unread data would reset the connection, and lose
				// what has been said.
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()

	return listener.Addr().String()
}

func TestFailureCauseOfRealTLSFailures(t *testing.T) {
	config, pool := testCertificate(t, "")
	handshake := func(change func(*tls.Config)) func(net.Conn) {
		server := config.Clone()
		change(server)

		return func(conn net.Conn) {
			_ = tls.Server(conn, server).Handshake()
		}
	}
	certificateWanted := func(version uint16) func(net.Conn) {
		return handshake(func(c *tls.Config) {
			c.ClientAuth, c.MinVersion, c.MaxVersion = tls.RequireAnyClientCert, version, version
		})
	}
	for name, answer := range map[string]func(net.Conn){
		"old protocol only": handshake(func(c *tls.Config) {
			c.MinVersion, c.MaxVersion = tls.VersionTLS10, tls.VersionTLS11 //nolint:gosec // the point of the test
		}),
		"client certificate, TLS 1.2": certificateWanted(tls.VersionTLS12),
		"client certificate, TLS 1.3": certificateWanted(tls.VersionTLS13),
		// As a port for plain MQTT does, which can't read the greeting.
		"closed during the handshake": func(conn net.Conn) {
			_, _ = conn.Read(make([]byte, 1))
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.CloseWrite()
			}
		},
		"reset during the handshake": func(conn net.Conn) {
			_, _ = conn.Read(make([]byte, 1))
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetLinger(0)
				_ = tcp.Close()
			}
		},
		"not TLS": func(conn net.Conn) {
			_, _ = conn.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			settings := brokerSettings{Address: refusingTLS(t, answer), TLS: true}
			conn, err := testDialer(pool).dial(t.Context(), settings, func(brokerMessage) {})
			if err == nil {
				conn.Close()
				t.Fatal("connected")
			}
			if got := failureCause(err); got != busmsg.MQTTProxyCauseTLS {
				t.Fatalf("got %q for %v", got, err)
			}
		})
	}
}

func TestFailureCauseOfARealPingWithoutAnswer(t *testing.T) {
	broker := startTestBroker(t, nil, func(b *testBroker) { b.ignorePings = true })
	dialer := testDialer(nil)
	dialer.keepAlive, dialer.pingTimeout = time.Second, time.Second
	conn, _ := connectTo(t, dialer, brokerSettings{Address: broker.address()})
	if err := receive(t, conn.Lost()); failureCause(err) != busmsg.MQTTProxyCauseNoAnswer {
		t.Fatalf("got %q for %v", failureCause(err), err)
	}
}

// Brokers do that to a client which may not subscribe to a topic.
func TestFailureCauseOfAConnectionClosedWhileSubscribing(t *testing.T) {
	broker := startTestBroker(t, nil, func(b *testBroker) { b.dropsSubscribers = true })
	conn, _ := connectTo(t, testDialer(nil), brokerSettings{Address: broker.address()})
	_, err := conn.Subscribe(t.Context(), []string{"msh/#"})
	if got := failureCause(err); got != busmsg.MQTTProxyCauseClosed {
		t.Fatalf("got %q for %v", got, err)
	}
}

func expiredContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	t.Cleanup(cancel)

	return ctx
}

func TestServiceReportsTheCauseOfARetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.set(func(context.Context, int) error {
			return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})
		run.connectNode(asking())
		if status := run.expectState(busmsg.MQTTProxyRetrying); status.Cause != busmsg.MQTTProxyCauseRefused {
			t.Fatalf("unexpected cause %q", status.Cause)
		}
	})
}
