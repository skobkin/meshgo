package mqttproxy

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
	"github.com/skobkin/meshgo/internal/radio/radiotest"
	"github.com/skobkin/meshgo/internal/transport"
)

// nodeSwap is a transport which reaches the next node with each connection, and
// the last one from then on.
type nodeSwap struct {
	transport.Transport

	mu      sync.Mutex
	next    []*radiotest.Node
	current *radiotest.Node
}

func (s *nodeSwap) Name() string         { return "test" }
func (s *nodeSwap) StatusTarget() string { return "test-node" }
func (s *nodeSwap) Close() error         { return nil }

func (s *nodeSwap) Connect(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = s.next[0]
	if len(s.next) > 1 {
		s.next = s.next[1:]
	}

	return nil
}

func (s *nodeSwap) node() *radiotest.Node {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.current
}

func (s *nodeSwap) ReadFrame(ctx context.Context) ([]byte, error) { return s.node().ReadFrame(ctx) }

func (s *nodeSwap) WriteFrame(ctx context.Context, payload []byte) error {
	return s.node().WriteFrame(ctx, payload)
}

// lateSender holds back the message with the topic "of A" until release is
// closed, and ignores the cancellation of its session.
type lateSender struct {
	node    NodeSender
	release chan struct{}
	result  chan error
}

func (s *lateSender) SendMQTTProxy(ctx context.Context, link radio.LinkID, msg *generated.MqttClientProxyMessage) error {
	if msg.GetTopic() != "of A" {
		return s.node.SendMQTTProxy(ctx, link, msg)
	}
	<-s.release
	err := s.node.SendMQTTProxy(context.WithoutCancel(ctx), link, msg)
	s.result <- err

	return err
}

func scriptedProxyNode(broker string) *radiotest.Node {
	node := radiotest.NewNode("LongFast")
	node.SetMQTT(&generated.ModuleConfig_MQTTConfig{Enabled: true, ProxyToClientEnabled: true, Address: broker})
	node.SetDownlink(0)

	return node
}

func downlink(topic string) brokerMessage {
	return brokerMessage{Topic: topic, Payload: envelope(2, otherNodeID)}
}

func proxiedTopics(node *radiotest.Node) []string {
	var topics []string
	for _, message := range node.ProxyMessages() {
		topics = append(topics, message.GetTopic())
	}

	return topics
}

func TestDownlinkStaysWithItsNode(t *testing.T) {
	brokers := map[string]string{"another broker": "b.lan", "the same broker settings": "a.lan"}
	for name, brokerOfB := range brokers {
		for moment, afterB := range map[string]bool{"between the nodes": false, "once B is ready": true} {
			t.Run(name+", "+moment, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					checkDownlinkOfA(t, brokerOfB, afterB)
				})
			})
		}
	}
}

// checkDownlinkOfA replaces node A with node B while a message for A is on its
// way to the radio service.
func checkDownlinkOfA(t *testing.T, brokerOfB string, afterB bool) {
	t.Helper()
	a, b := scriptedProxyNode("a.lan"), scriptedProxyNode(brokerOfB)
	codec, err := radio.NewMeshtasticCodec()
	if err != nil {
		t.Fatalf("create codec: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	messageBus := bus.New(logger)
	node := radio.NewService(logger, messageBus, &nodeSwap{next: []*radiotest.Node{a, b}}, codec)
	sender := &lateSender{node: node, release: make(chan struct{}), result: make(chan error, 1)}
	broker := &fakeBroker{started: time.Now()}
	proxy := NewService(logger, sender, true)
	proxy.dial = broker.dial
	ctx, cancel := context.WithCancel(t.Context())
	proxy.Start(ctx, messageBus)
	node.Start(ctx)
	defer func() {
		cancel()
		time.Sleep(time.Minute)
		synctest.Wait()
		messageBus.Close()
	}()
	lastConn := func() *fakeConn {
		synctest.Wait()
		broker.mu.Lock()
		defer broker.mu.Unlock()

		return broker.conns[len(broker.conns)-1]
	}

	lastConn().onMessage(downlink("of A"))
	synctest.Wait()
	a.Drop()
	synctest.Wait()
	if afterB {
		// Past the delay before the next attempt.
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if len(b.Requests()) == 0 {
			t.Fatal("B is not connected")
		}
	}
	close(sender.release)
	time.Sleep(time.Minute)

	select {
	case err := <-sender.result:
		if !errors.Is(err, radio.ErrNotConnected) {
			t.Errorf("the message of A: got %v, want ErrNotConnected", err)
		}
	default:
		t.Error("the message of A is still waiting")
	}
	lastConn().onMessage(downlink("of B"))
	time.Sleep(time.Second)
	synctest.Wait()
	if got := proxiedTopics(a); len(got) != 0 {
		t.Errorf("A got %q", got)
	}
	if got := proxiedTopics(b); !slices.Equal(got, []string{"of B"}) {
		t.Errorf("B got %q, want only its own message", got)
	}
}
