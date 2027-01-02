package mqttproxy

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

// NodeSender hands messages to the node of a connection.
type NodeSender interface {
	SendMQTTProxy(ctx context.Context, link radio.LinkID, msg *generated.MqttClientProxyMessage) error
}

// dialFunc connects to a broker. onMessage must not block.
type dialFunc func(ctx context.Context, settings brokerSettings, onMessage func(brokerMessage)) (brokerConn, error)

// Service runs a session with the broker while the connected node asks for it and
// the user allows it.
type Service struct {
	logger *slog.Logger
	node   NodeSender
	dial   dialFunc
	// changes asks to announce the status, and wake to look at current again.
	changes chan struct{}
	wake    chan struct{}
	// activity tells about the data which goes to and from the broker.
	activity bus.Activity
	// confirmed has the packets whose gateway is still to be published.
	confirmed chan busmsg.GatewayPacket

	mu        sync.Mutex
	allowed   bool
	connected bool
	// setup is what the node has asked for since it connected, or nil.
	setup *radio.MQTTProxySetup
	// current is the session which should be running, or nil.
	current *session
	// serving is the status of the current session, or of settings which are of
	// no use.
	serving busmsg.MQTTProxyStatus
	// root and skipped are of the current session's setup. They can change while
	// the session stays.
	root    string
	skipped int
}

func NewService(logger *slog.Logger, node NodeSender, allowed bool) *Service {
	return &Service{
		logger: logger, node: node, allowed: allowed,
		dial:    pahoDialer{timeout: dialTimeout}.dial,
		changes: make(chan struct{}, 1),
		wake:    make(chan struct{}, 1),

		confirmed: make(chan busmsg.GatewayPacket, 16),
	}
}

// Start follows the bus. It has subscribed when it returns.
func (s *Service) Start(ctx context.Context, messageBus bus.MessageBus) {
	// One subscription keeps the order of publishing, so that a message of one
	// node can't be taken for one of the next.
	sub := messageBus.Subscribe(bus.TopicRadioFrom, bus.TopicConnStatus)
	s.activity.Start(ctx, messageBus)
	// Publishing from the handler below could deadlock the bus.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.changes:
				if ctx.Err() != nil {
					return
				}
				messageBus.Publish(bus.TopicMQTTProxyStatus, busmsg.MQTTProxyStatusChanged{})
			case packet := <-s.confirmed:
				if ctx.Err() != nil {
					return
				}
				messageBus.Publish(bus.TopicGatewayPacket, packet)
			}
		}
	}()
	go s.runSessions(ctx)
	go func() {
		defer messageBus.Unsubscribe(sub, bus.TopicRadioFrom, bus.TopicConnStatus)
		for {
			select {
			case <-ctx.Done():
				return
			case raw, ok := <-sub:
				if !ok {
					return
				}
				switch message := raw.(type) {
				case radio.DecodedFrame:
					s.handleFrame(message)
				case busmsg.ConnectionStatus:
					s.handleConn(message)
				}
			}
		}
	}()
}

// SetAllowed applies the user's setting. It doesn't wait for a session to end.
func (s *Service) SetAllowed(allowed bool) {
	s.update(func() {
		s.allowed = allowed
		s.reconcile()
	})
}

// Status tells what the proxy is doing. bus.TopicMQTTProxyStatus tells when to
// read it again.
func (s *Service) Status() busmsg.MQTTProxyStatus {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.status()
}

func (s *Service) status() busmsg.MQTTProxyStatus {
	switch {
	case !s.allowed:
		return busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyDisallowed}
	case !s.connected:
		return busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyNoNode}
	case s.setup == nil:
		return busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyLoading}
	case !requested(s.setup):
		return busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyNotRequested}
	}
	status := s.serving
	if s.current != nil {
		status.Broker, status.Skipped = s.current.settings.Address, s.skipped
		status.Root, status.TLS = s.root, busmsg.MQTTProxyTLSOff
		if s.current.settings.TLS {
			status.TLS = busmsg.MQTTProxyTLSOn
		}
	}

	return status
}

// update changes the state and announces the status if that has changed with it.
func (s *Service) update(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.status()
	change()
	if s.status() != before {
		signal(s.changes)
	}
}

func (s *Service) handleConn(status busmsg.ConnectionStatus) {
	s.update(func() {
		s.connected = status.State == busmsg.ConnectionStateConnected
		if !s.connected {
			// The next connection may be to another node.
			s.setup = nil
			s.reconcile()
		}
	})
}

func (s *Service) handleFrame(frame radio.DecodedFrame) {
	if setup := frame.MQTTProxySetup; setup != nil {
		s.update(func() {
			s.setup = setup
			s.reconcile()
		})
	}
	if frame.Heard != nil && frame.Heard.ViaMQTT {
		s.confirmGateway(*frame.Heard)
	}
	if frame.MQTTProxyMessage != nil {
		s.fromNode(frame.MQTTProxyMessage)
	}
}

// confirmGateway tells which gateway a packet came from, if it came through us.
func (s *Service) confirmGateway(packet busmsg.PacketHeard) {
	current := s.wanted()
	if current == nil {
		return
	}
	gateway, ok := current.gateways.take(packet.From, packet.ID, time.Now())
	if !ok {
		return
	}
	select {
	case s.confirmed <- busmsg.GatewayPacket{Gateway: gateway, From: packet.From, At: packet.At}:
	default:
		// It only drives a picture.
	}
}

func (s *Service) fromNode(message *generated.MqttClientProxyMessage) {
	payload := message.GetData()
	if text := message.GetText(); text != "" {
		payload = []byte(text)
	}
	if message.GetTopic() == "" || len(payload) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil || s.serving.State == busmsg.MQTTProxyFailed {
		return
	}
	if strings.ContainsAny(message.GetTopic(), wildcards) {
		// A broker has to drop the connection because of such a topic. The name of
		// a channel can cause it.
		s.logger.Warn("message from the node has a wildcard in its topic, not publishing it")
		s.logger.Debug("topic with a wildcard", "topic", message.GetTopic())

		return
	}
	s.current.toBroker.put(brokerMessage{Topic: message.GetTopic(), Payload: payload, Retained: message.GetRetained()})
}

// reconcile works out which session should be running. The lock is held, so it
// leaves starting and stopping to runSessions.
func (s *Service) reconcile() {
	if !s.allowed || !requested(s.setup) {
		s.replace(nil, busmsg.MQTTProxyStatus{})

		return
	}
	settings, root, skipped, err := newBrokerSettings(s.setup)
	if err != nil {
		s.logger.Warn("the node's MQTT settings can't be used", "error", err)
		problem := busmsg.MQTTProxyProblemAddress
		if errors.Is(err, errBadRootTopic) {
			problem = busmsg.MQTTProxyProblemRootTopic
		}
		s.replace(nil, busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyFailed, Problem: problem})

		return
	}
	s.root, s.skipped = root, skipped
	// A session is of one connection, even if the next one wants the same.
	if s.current != nil && s.current.link == s.setup.Link && s.current.settings.equal(settings) {
		return
	}
	var next *session
	onData := func() { s.activity.Signal(busmsg.ActivityBrokerData) }
	next = newSession(s.logger, settings, s.setup.Link, s.node, s.dial, onData, func(status busmsg.MQTTProxyStatus) {
		s.update(func() {
			// A session which is being stopped has nothing to tell any more.
			if s.current == next {
				s.serving = status
			}
		})
	})
	s.replace(next, busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyConnecting})
}

func (s *Service) replace(next *session, status busmsg.MQTTProxyStatus) {
	s.serving = status
	if s.current != next {
		s.current = next
		signal(s.wake)
	}
}

// runSessions keeps the current session running, one at a time.
func (s *Service) runSessions(ctx context.Context) {
	var running *session
	stop := func() {}
	for {
		select {
		case <-ctx.Done():
			stop()

			return
		case <-s.wake:
		}
		if s.wanted() == running {
			continue
		}
		stop()
		// Read again, because stopping can take a while.
		next := s.wanted()
		running, stop = next, func() {}
		if next == nil {
			continue
		}
		sessionCtx, cancel := context.WithCancel(ctx)
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			next.run(sessionCtx)
		}()
		stop = func() {
			cancel()
			<-ended
		}
	}
}

func (s *Service) wanted() *session {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.current
}

func signal(to chan struct{}) {
	select {
	case to <- struct{}{}:
	default:
	}
}
