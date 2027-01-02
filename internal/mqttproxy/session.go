package mqttproxy

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	initialRetryDelay = time.Second
	maxRetryDelay     = time.Minute
	// stableAfter is how long a connection must last for the delays to start over.
	stableAfter = time.Minute

	subscribeTimeout = 15 * time.Second
	publishTimeout   = 10 * time.Second
	// nodeSendInterval keeps a burst from filling the connection to the node ahead
	// of what the user sends.
	nodeSendInterval = 50 * time.Millisecond
)

// session serves one connection to a node with one set of settings. It has its
// own queues, so that nothing gets from one node to another.
type session struct {
	logger   *slog.Logger
	settings brokerSettings
	// link is the connection to the node which the session was made for.
	link radio.LinkID
	node NodeSender
	dial dialFunc
	// onData is called for a message which the broker has taken from us, and for
	// one of its own which the node wants. It must not block.
	onData func()
	// report tells about a new status.
	report func(busmsg.MQTTProxyStatus)

	toBroker *queue[brokerMessage]
	toNode   *queue[*generated.MqttClientProxyMessage]
	gateways uplinks
}

func newSession(
	logger *slog.Logger, settings brokerSettings, link radio.LinkID, node NodeSender, dial dialFunc,
	onData func(), report func(busmsg.MQTTProxyStatus),
) *session {
	logger = logger.With("broker", settings.Address)

	return &session{
		logger: logger, settings: settings, link: link, node: node, dial: dial, onData: onData, report: report,
		toBroker: newQueue[brokerMessage](logger, "to the broker"),
		toNode:   newQueue[*generated.MqttClientProxyMessage](logger, "to the node"),
	}
}

// run keeps the session connected until ctx ends or trying makes no sense.
func (s *session) run(ctx context.Context) {
	var wait sync.WaitGroup
	defer wait.Wait()
	wait.Go(func() { s.feedNode(ctx) })

	for delay := initialRetryDelay; ; delay = min(2*delay, maxRetryDelay) {
		lasted, err := s.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errLoginRefused) {
			s.logger.Warn("MQTT broker refused the login", "error", err)
			s.report(busmsg.MQTTProxyStatus{
				State: busmsg.MQTTProxyFailed, Problem: busmsg.MQTTProxyProblemLogin, Err: err.Error(),
			})

			return
		}
		if lasted > stableAfter {
			delay = initialRetryDelay
		}
		s.logger.Warn("no connection to the MQTT broker, trying again", "error", err, "delay", delay, "lasted", lasted)
		status := busmsg.MQTTProxyStatus{
			State: busmsg.MQTTProxyRetrying, Err: err.Error(), Cause: failureCause(err),
		}
		if errors.Is(err, errUntrustedCertificate) {
			status.Problem = busmsg.MQTTProxyProblemCertificate
		}
		s.report(status)
		if !sleep(ctx, delay) {
			return
		}
	}
}

// connect serves one connection to the broker until it ends, and returns how long
// it has lasted.
func (s *session) connect(ctx context.Context) (time.Duration, error) {
	conn, err := s.dial(ctx, s.settings, s.fromBroker)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	connected := time.Now()

	subscribeCtx, cancelSubscribe := context.WithTimeout(ctx, subscribeTimeout)
	refused, err := conn.Subscribe(subscribeCtx, s.settings.Filters)
	cancelSubscribe()
	if errors.Is(err, context.DeadlineExceeded) {
		err = errNoAnswer
	}
	if err != nil {
		return time.Since(connected), err
	}
	accepted := len(s.settings.Filters) - refused
	s.logger.Info("connected to the MQTT broker", "tls", s.settings.TLS, "subscriptions", accepted, "refused", refused)
	s.report(busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnected, Subscriptions: accepted, Refused: refused})

	connCtx, cancel := context.WithCancel(ctx)
	var wait sync.WaitGroup
	defer wait.Wait()
	defer cancel()
	wait.Go(func() { s.feedBroker(ctx, connCtx, conn) })
	select {
	case err = <-conn.Lost():
	case <-ctx.Done():
		err = ctx.Err()
	}

	return time.Since(connected), err
}

// fromBroker must not block.
func (s *session) fromBroker(message brokerMessage) {
	envelope, wanted := wantedByNode(message.Payload, s.settings.NodeNum)
	if !wanted {
		return
	}
	// Before the message is queued, as the node can give the packet back at once.
	packet := envelope.GetPacket()
	gateway, ok := gatewayNum(envelope.GetGatewayId())
	if ok && packet.GetId() != 0 && gateway != s.settings.NodeNum {
		s.gateways.note(packet.GetFrom(), packet.GetId(), gateway, time.Now())
	}
	s.toNode.put(&generated.MqttClientProxyMessage{
		Topic: message.Topic, Retained: message.Retained,
		PayloadVariant: &generated.MqttClientProxyMessage_Data{Data: message.Payload},
	})
	s.onData()
}

// feedBroker publishes until connCtx ends or the connection breaks. What was not
// sent is left to the next connection. A message which gets no confirmation is
// not repeated: a broker may drop the connection because of it, over and over.
func (s *session) feedBroker(ctx, connCtx context.Context, conn brokerConn) {
	for {
		message, ok := s.toBroker.take(connCtx)
		if !ok {
			return
		}
		publishCtx, cancel := context.WithTimeout(connCtx, publishTimeout)
		err := conn.Publish(publishCtx, message)
		cancel()
		if errors.Is(err, errNotConnected) {
			s.toBroker.putBack(message)

			return
		}
		if err == nil {
			s.onData()
		}
		if err != nil && ctx.Err() == nil {
			s.logger.Warn("message was not published to the MQTT broker", "error", err)
		}
		s.logger.Debug("message from the node", "topic", message.Topic, "size", len(message.Payload), "published", err == nil)
	}
}

func (s *session) feedNode(ctx context.Context) {
	for {
		message, ok := s.toNode.take(ctx)
		if !ok {
			return
		}
		err := s.node.SendMQTTProxy(ctx, s.link, message)
		// A lost connection is refused before the session is stopped.
		expected := errors.Is(err, radio.ErrMQTTProxyTooLarge) || errors.Is(err, radio.ErrNotConnected)
		if err != nil && ctx.Err() == nil && !expected {
			s.logger.Warn("message from the MQTT broker was not sent to the node", "error", err)
		}
		s.logger.Debug("message from the broker", "topic", message.GetTopic(), "size", len(message.GetData()), "sent", err == nil)
		if !sleep(ctx, nodeSendInterval) {
			return
		}
	}
}

// sleep reports false if ctx has ended first.
func sleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
