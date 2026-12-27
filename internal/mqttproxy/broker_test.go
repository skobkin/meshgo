package mqttproxy

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

const testTimeout = 5 * time.Second

func testDialer(rootCAs *x509.CertPool) pahoDialer {
	return pahoDialer{timeout: testTimeout, rootCAs: rootCAs}
}

// connectTo dials a broker and returns the connection with what arrives on it.
func connectTo(t *testing.T, dialer pahoDialer, settings brokerSettings) (brokerConn, <-chan brokerMessage) {
	t.Helper()
	received := make(chan brokerMessage, 4)
	conn, err := dialer.dial(t.Context(), settings, func(message brokerMessage) { received <- message })
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(conn.Close)

	return conn, received
}

func receive[T any](t *testing.T, from <-chan T) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(testTimeout):
		t.Fatal("nothing has arrived")
		panic("unreachable")
	}
}

// checkRelay sends a message each way.
func checkRelay(t *testing.T, broker *testBroker, conn brokerConn, received <-chan brokerMessage) {
	t.Helper()
	if refused, err := conn.Subscribe(t.Context(), []string{"in/+"}); err != nil || refused != 0 {
		t.Fatalf("subscribe: refused %d, %v", refused, err)
	}
	for _, retained := range []bool{false, true} {
		out := brokerMessage{Topic: "out/a", Payload: []byte{0, 1, 255}, Retained: retained}
		if err := conn.Publish(t.Context(), out); err != nil {
			t.Fatalf("publish: %v", err)
		}
		got := receive(t, broker.published)
		if got.TopicName != out.Topic || !bytes.Equal(got.Payload, out.Payload) || got.Retain != retained || got.Qos != 1 {
			t.Errorf("the broker got %v", got)
		}

		in := brokerMessage{Topic: "in/b", Payload: []byte{255, 0}, Retained: retained}
		broker.send(in)
		if got := receive(t, received); got.Topic != in.Topic || !bytes.Equal(got.Payload, in.Payload) || got.Retained != retained {
			t.Errorf("received %+v", got)
		}
	}
}

func TestDialPahoRelays(t *testing.T) {
	broker := startTestBroker(t, nil)
	conn, received := connectTo(t, testDialer(nil), brokerSettings{Address: broker.address(), Username: "me", Password: "mine"})
	checkRelay(t, broker, conn, received)

	broker.mu.Lock()
	defer broker.mu.Unlock()
	connect := broker.connects[0]
	if connect.ProtocolVersion != 4 || !connect.CleanSession || connect.Username != "me" || string(connect.Password) != "mine" {
		t.Errorf("connect: %v", connect)
	}
}

func TestDialPahoUsesAnotherClientIDEachTime(t *testing.T) {
	broker := startTestBroker(t, nil)
	for range 2 {
		connectTo(t, testDialer(nil), brokerSettings{Address: broker.address(), NodeNum: 0xa1b2c3d4})
	}
	broker.mu.Lock()
	defer broker.mu.Unlock()
	first, second := broker.connects[0].ClientIdentifier, broker.connects[1].ClientIdentifier
	if len(first) != len("meshgo-")+12 || first == second {
		t.Fatalf("client IDs %q and %q", first, second)
	}
}

func TestDialPahoTLSRelays(t *testing.T) {
	config, pool := testCertificate(t, "")
	broker := startTestBroker(t, config)
	conn, received := connectTo(t, testDialer(pool), brokerSettings{Address: broker.address(), TLS: true})
	checkRelay(t, broker, conn, received)
}

func TestDialPahoFails(t *testing.T) {
	trusted, pool := testCertificate(t, "")
	otherHost, otherPool := testCertificate(t, "broker.lan")
	refuse := func(code byte) func(*testBroker) {
		return func(b *testBroker) { b.connack = code }
	}
	closed := listen(t)
	closedAddress := closed.Addr().String()
	_ = closed.Close()

	plain := startTestBroker(t, nil).address()
	tests := map[string]struct {
		dialer   pahoDialer
		settings brokerSettings
		want     error // nil for one which is neither of the two
	}{
		"bad login": {
			testDialer(nil), brokerSettings{Address: startTestBroker(t, nil, refuse(packets.ErrRefusedBadUsernameOrPassword)).address()},
			errLoginRefused,
		},
		"not authorized": {
			testDialer(nil), brokerSettings{Address: startTestBroker(t, nil, refuse(packets.ErrRefusedNotAuthorised)).address()},
			errLoginRefused,
		},
		"server unavailable": {
			testDialer(nil), brokerSettings{Address: startTestBroker(t, nil, refuse(packets.ErrRefusedServerUnavailable)).address()}, nil,
		},
		"self-signed": {
			testDialer(nil), brokerSettings{Address: startTestBroker(t, trusted).address(), TLS: true}, errUntrustedCertificate,
		},
		"wrong host name": {
			testDialer(otherPool), brokerSettings{Address: startTestBroker(t, otherHost).address(), TLS: true}, errUntrustedCertificate,
		},
		"TLS to a plain broker": {testDialer(pool), brokerSettings{Address: plain, TLS: true}, nil},
		"plain to a TLS broker": {testDialer(nil), brokerSettings{Address: startTestBroker(t, trusted).address()}, nil},
		"nobody listens":        {testDialer(nil), brokerSettings{Address: closedAddress}, nil},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			conn, err := tt.dialer.dial(t.Context(), tt.settings, func(brokerMessage) {})
			if err == nil {
				conn.Close()
				t.Fatal("connected")
			}
			for _, sentinel := range []error{errLoginRefused, errUntrustedCertificate} {
				if got, want := errors.Is(err, sentinel), errors.Is(tt.want, sentinel); got != want {
					t.Errorf("%v: is %q: %v, want %v", err, sentinel, got, want)
				}
			}
			if bytes.Contains([]byte(err.Error()), []byte("%!")) {
				t.Errorf("broken text: %v", err)
			}
		})
	}
}

func TestDialPahoReportsRefusedSubscriptions(t *testing.T) {
	broker := startTestBroker(t, nil, func(b *testBroker) { b.refused = []string{"b/+"} })
	conn, _ := connectTo(t, testDialer(nil), brokerSettings{Address: broker.address()})
	refused, err := conn.Subscribe(t.Context(), []string{"a/+", "b/+", "c/+"})
	if err != nil || refused != 1 {
		t.Fatalf("refused %d, %v", refused, err)
	}
	if refused, err := conn.Subscribe(t.Context(), nil); err != nil || refused != 0 {
		t.Fatalf("no filters: refused %d, %v", refused, err)
	}
}

func TestDialPahoReportsALostConnection(t *testing.T) {
	broker := startTestBroker(t, nil)
	conn, _ := connectTo(t, testDialer(nil), brokerSettings{Address: broker.address()})
	broker.dropAll()
	if err := receive(t, conn.Lost()); err == nil {
		t.Fatal("no reason")
	}
	if err := conn.Publish(t.Context(), brokerMessage{Topic: "a"}); !errors.Is(err, errNotConnected) {
		t.Fatalf("publish without a connection: %v", err)
	}
}

func TestDialPahoClosesTheConnection(t *testing.T) {
	broker := startTestBroker(t, nil)
	conn, _ := connectTo(t, testDialer(nil), brokerSettings{Address: broker.address()})
	conn.Close()
	receive(t, broker.left)
	select {
	case err := <-conn.Lost():
		t.Fatalf("closing was reported as a loss: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestDialPahoCanBeCanceled(t *testing.T) {
	for name, useTLS := range map[string]bool{"during the TLS handshake": true, "while waiting for CONNACK": false} {
		t.Run(name, func(t *testing.T) {
			address, closed := silentListener(t)
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(50*time.Millisecond, cancel)
			started := time.Now()
			_, err := testDialer(nil).dial(ctx, brokerSettings{Address: address, TLS: useTLS}, func(brokerMessage) {})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v", err)
			}
			if took := time.Since(started); took > time.Second {
				t.Fatalf("took %v", took)
			}
			receive(t, closed)
		})
	}
}

func TestDialPahoGivesUp(t *testing.T) {
	for name, useTLS := range map[string]bool{"during the TLS handshake": true, "while waiting for CONNACK": false} {
		t.Run(name, func(t *testing.T) {
			address, closed := silentListener(t)
			dialer := pahoDialer{timeout: 50 * time.Millisecond}
			_, err := dialer.dial(t.Context(), brokerSettings{Address: address, TLS: useTLS}, func(brokerMessage) {})
			if !errors.Is(err, errNoAnswer) {
				t.Fatalf("got %v", err)
			}
			receive(t, closed)
		})
	}
}
