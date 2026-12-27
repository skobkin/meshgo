package mqttproxy

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"golang.org/x/net/proxy"
)

const (
	dialTimeout       = 15 * time.Second
	brokerKeepAlive   = 30 * time.Second
	brokerPingTimeout = 10 * time.Second
	brokerWriteLimit  = 10 * time.Second
	brokerPacketLimit = 1 << 20
	// brokerCloseWait is how long closing waits for DISCONNECT to be written, in
	// milliseconds.
	brokerCloseWait = 100

	protocolMQTT311          = 4
	atLeastOnce         byte = 1
	subscriptionRefused byte = 0x80
)

var (
	errLoginRefused         = errors.New("broker refused the login")
	errUntrustedCertificate = errors.New("broker's certificate is not trusted")
	errNoAnswer             = errors.New("the broker doesn't answer")
	errClosedByBroker       = errors.New("the broker closed the connection")
	errNotConnected         = errors.New("not connected to the broker")
	errHandshake            = errors.New("TLS")
)

type brokerMessage struct {
	Topic    string
	Payload  []byte
	Retained bool
}

// brokerConn is one connection to a broker. It doesn't connect again.
type brokerConn interface {
	// Subscribe returns how many of the filters the broker has refused.
	Subscribe(ctx context.Context, filters []string) (refused int, err error)
	// Publish waits until the broker confirms the message. It returns
	// errNotConnected if the message was not sent because the connection has
	// broken. Lost tells about that as well, but maybe a little later.
	Publish(ctx context.Context, message brokerMessage) error
	// Lost gets one error when the connection breaks, but not after Close.
	Lost() <-chan error
	Close()
}

type pahoDialer struct {
	timeout time.Duration // of a whole attempt
	// rootCAs are those of the system if nil. Only tests set it.
	rootCAs *x509.CertPool
	// keepAlive and pingTimeout are the usual ones if zero. Only tests set them.
	keepAlive, pingTimeout time.Duration
}

// dial connects to a broker. onMessage must not block.
func (d pahoDialer) dial(ctx context.Context, settings brokerSettings, onMessage func(brokerMessage)) (brokerConn, error) {
	clientID, err := newClientID()
	if err != nil {
		return nil, err
	}
	attempt, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	conn := &pahoConn{lost: make(chan error, 1)}
	// Set by the function below, before the token of Connect is done.
	var (
		openErr error
		detach  = func() bool { return true }
	)
	options := mqtt.NewClientOptions().
		// The address is only used by the function below.
		AddBroker("tcp://broker").
		SetClientID(clientID).
		SetUsername(settings.Username).
		SetPassword(settings.Password).
		SetCleanSession(true).
		SetProtocolVersion(protocolMQTT311).
		// The session does it, with a new client each time.
		SetAutoReconnect(false).
		SetConnectRetry(false).
		// Only a second limit, because the attempt ends by its context.
		SetConnectTimeout(2 * d.timeout).
		SetKeepAlive(cmp.Or(d.keepAlive, brokerKeepAlive)).
		SetPingTimeout(cmp.Or(d.pingTimeout, brokerPingTimeout)).
		SetWriteTimeout(brokerWriteLimit).
		SetMaxIncomingPacketSize(brokerPacketLimit).
		SetDefaultPublishHandler(func(_ mqtt.Client, message mqtt.Message) {
			onMessage(brokerMessage{Topic: message.Topic(), Payload: message.Payload(), Retained: message.Retained()})
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			conn.lost <- readable(err)
		}).
		// Paho gives its own dialer no context, so that it can't be canceled.
		SetCustomOpenConnectionFn(func(*url.URL, mqtt.ClientOptions) (net.Conn, error) {
			var opened net.Conn
			if opened, openErr = d.open(attempt, settings); openErr != nil {
				return nil, openErr
			}
			// Also ends the wait for the answer to CONNECT.
			detach = context.AfterFunc(attempt, func() { _ = opened.Close() })

			return opened, nil
		})
	conn.client = mqtt.NewClient(options)

	token := conn.client.Connect()
	select {
	case <-token.Done():
	case <-attempt.Done():
		// The attempt ends soon, because its connection is closed.
		conn.Close()

		return nil, attemptError(ctx, attempt)
	}
	err = token.Error()
	if !detach() || err != nil {
		conn.Close()
		if attempt.Err() != nil {
			return nil, attemptError(ctx, attempt)
		}
		if openErr != nil {
			err = openErr
		}

		return nil, classify(err)
	}

	return conn, nil
}

// open makes the network connection, through a proxy if the system has one set.
func (d pahoDialer) open(ctx context.Context, settings brokerSettings) (net.Conn, error) {
	conn, err := proxy.Dial(ctx, "tcp", settings.Address)
	if err != nil || !settings.TLS {
		return conn, err
	}
	host, _, err := net.SplitHostPort(settings.Address)
	if err != nil {
		_ = conn.Close()

		return nil, err
	}
	secured := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: d.rootCAs})
	if err := secured.HandshakeContext(ctx); err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("%w: %w", errHandshake, err)
	}

	return secured, nil
}

// attemptError tells why an attempt has been given up.
func attemptError(ctx, attempt context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return fmt.Errorf("%w: %w", errNoAnswer, attempt.Err())
}

// classify marks the errors which the user can do something about.
func classify(err error) error {
	if errors.Is(err, packets.ErrorRefusedBadUsernameOrPassword) || errors.Is(err, packets.ErrorRefusedNotAuthorised) {
		return fmt.Errorf("%w: %w", errLoginRefused, err)
	}
	if certificate := new(tls.CertificateVerificationError); errors.As(err, &certificate) {
		return fmt.Errorf("%w: %w", errUntrustedCertificate, err)
	}

	return readable(err)
}

// readable replaces an error which means nothing to a user.
func readable(err error) error {
	if errors.Is(err, io.EOF) {
		// The end of a handshake stays marked as such.
		if errors.Is(err, errHandshake) {
			return fmt.Errorf("%w: %w", errHandshake, errClosedByBroker)
		}

		return errClosedByBroker
	}
	// Paho has no type for a ping without an answer.
	if err != nil && strings.HasPrefix(err.Error(), "pingresp not received") {
		return fmt.Errorf("%w: %w", errNoAnswer, err)
	}

	return err
}

// newClientID makes an ID which tells the broker nothing about the node. Two
// clients with the same one would throw each other out.
func newClientID() (string, error) {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("make client ID: %w", err)
	}

	return "meshgo-" + hex.EncodeToString(raw[:]), nil
}

type pahoConn struct {
	client mqtt.Client
	lost   chan error
}

func (c *pahoConn) Subscribe(ctx context.Context, filters []string) (int, error) {
	if len(filters) == 0 {
		return 0, nil
	}
	wanted := make(map[string]byte, len(filters))
	for _, filter := range filters {
		wanted[filter] = atLeastOnce
	}
	token, err := await(ctx, func() mqtt.Token { return c.client.SubscribeMultiple(wanted, nil) })
	if err != nil && ctx.Err() == nil && !c.client.IsConnectionOpen() {
		// The loss of the connection has ended the request, but its error doesn't
		// tell why. The reason follows. The session ends without asking for it.
		select {
		case err = <-c.lost:
		case <-ctx.Done():
		}
	}
	if err != nil {
		return 0, fmt.Errorf("subscribe: %w", err)
	}
	var refused int
	if result, ok := token.(*mqtt.SubscribeToken); ok {
		for _, code := range result.Result() {
			if code == subscriptionRefused {
				refused++
			}
		}
	}

	return refused, nil
}

func (c *pahoConn) Publish(ctx context.Context, message brokerMessage) error {
	_, err := await(ctx, func() mqtt.Token {
		return c.client.Publish(message.Topic, atLeastOnce, message.Retained, message.Payload)
	})
	if errors.Is(err, mqtt.ErrNotConnected) {
		err = errNotConnected
	}
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}

	return nil
}

// await runs an operation of the client until it is done or ctx ends. Starting it
// can block as well, up to brokerWriteLimit.
func await(ctx context.Context, start func() mqtt.Token) (mqtt.Token, error) {
	started := make(chan mqtt.Token, 1)
	go func() { started <- start() }()
	var token mqtt.Token
	select {
	case token = <-started:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-token.Done():
		return token, token.Error()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *pahoConn) Lost() <-chan error { return c.lost }

func (c *pahoConn) Close() {
	c.client.Disconnect(brokerCloseWait)
}
