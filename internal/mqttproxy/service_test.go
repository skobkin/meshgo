package mqttproxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

var errTest = errors.New("test failure")

// fakeConn is a connection to fakeBroker.
type fakeConn struct {
	broker    *fakeBroker
	settings  brokerSettings
	onMessage func(brokerMessage)
	lost      chan error

	// Guarded by the broker's mutex.
	published []brokerMessage
	broken    bool // but not reported as lost yet
	// publishErr fails every publish, if it is set.
	publishErr error
	closed     bool
}

func (c *fakeConn) Subscribe(ctx context.Context, _ []string) (int, error) {
	c.broker.mu.Lock()
	silent, refused := c.broker.ignoresSubscribe, c.broker.refused
	c.broker.mu.Unlock()
	if silent {
		<-ctx.Done()

		return 0, ctx.Err()
	}

	return refused, nil
}

func (c *fakeConn) Publish(_ context.Context, message brokerMessage) error {
	c.broker.mu.Lock()
	defer c.broker.mu.Unlock()
	if c.broken {
		return errNotConnected
	}
	if c.publishErr != nil {
		return c.publishErr
	}
	c.published = append(c.published, message)

	return nil
}

func (c *fakeConn) Lost() <-chan error { return c.lost }

func (c *fakeConn) Close() {
	c.broker.mu.Lock()
	defer c.broker.mu.Unlock()
	c.closed = true
}

// fakeBroker hands out connections as a test tells it to.
type fakeBroker struct {
	started time.Time

	mu      sync.Mutex
	refused int
	// ignoresSubscribe makes subscriptions wait for an answer which never comes.
	ignoresSubscribe bool
	// onDial decides about an attempt, if it is set.
	onDial func(ctx context.Context, attempt int) error
	dials  []time.Duration // since the start
	asked  []brokerSettings
	conns  []*fakeConn
}

func (b *fakeBroker) dial(ctx context.Context, settings brokerSettings, onMessage func(brokerMessage)) (brokerConn, error) {
	b.mu.Lock()
	b.dials = append(b.dials, time.Since(b.started))
	b.asked = append(b.asked, settings)
	onDial, attempt := b.onDial, len(b.dials)
	b.mu.Unlock()
	if onDial != nil {
		if err := onDial(ctx, attempt); err != nil {
			return nil, err
		}
	}
	conn := &fakeConn{broker: b, settings: settings, onMessage: onMessage, lost: make(chan error, 1)}
	b.mu.Lock()
	b.conns = append(b.conns, conn)
	b.mu.Unlock()

	return conn, nil
}

func (b *fakeBroker) set(onDial func(ctx context.Context, attempt int) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onDial = onDial
}

func (b *fakeBroker) dialCount() int {
	synctest.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()

	return len(b.dials)
}

func (b *fakeBroker) published(conn *fakeConn) []brokerMessage {
	synctest.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()

	return slices.Clone(conn.published)
}

func (b *fakeBroker) isClosed(conn *fakeConn) bool {
	synctest.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()

	return conn.closed
}

type sentMessage struct {
	link    radio.LinkID
	message *generated.MqttClientProxyMessage
	at      time.Time
}

// fakeSender takes the messages for the node.
type fakeSender struct {
	mu   sync.Mutex
	sent []sentMessage
	// onSend decides about a message, if it is set.
	onSend func(ctx context.Context, message *generated.MqttClientProxyMessage) error
}

func (f *fakeSender) SendMQTTProxy(ctx context.Context, link radio.LinkID, message *generated.MqttClientProxyMessage) error {
	f.mu.Lock()
	onSend := f.onSend
	f.mu.Unlock()
	if onSend != nil {
		if err := onSend(ctx, message); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentMessage{link: link, message: message, at: time.Now()})

	return nil
}

func (f *fakeSender) messages() []sentMessage {
	synctest.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.sent)
}

// proxyRun is a service with a scripted node and broker.
type proxyRun struct {
	t       *testing.T
	bus     *bus.PubSubBus
	service *Service
	broker  *fakeBroker
	node    *fakeSender
}

func startProxy(t *testing.T, allowed bool) *proxyRun {
	t.Helper()
	run := &proxyRun{
		t: t, bus: bus.New(slog.New(slog.DiscardHandler)),
		broker: &fakeBroker{started: time.Now()}, node: &fakeSender{},
	}
	run.service = NewService(slog.New(slog.DiscardHandler), run.node, allowed)
	run.service.dial = run.broker.dial
	ctx, cancel := context.WithCancel(t.Context())
	run.service.Start(ctx, run.bus)
	t.Cleanup(func() {
		cancel()
		synctest.Wait()
		run.bus.Close()
	})

	return run
}

func (r *proxyRun) connStatus(state busmsg.ConnectionState) {
	r.bus.Publish(bus.TopicConnStatus, busmsg.ConnectionStatus{State: state})
}

func (r *proxyRun) setup(setup *radio.MQTTProxySetup) {
	r.bus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{WantConfigReady: true, MQTTProxySetup: setup})
}

// connectNode makes a node connect and complete its download.
func (r *proxyRun) connectNode(setup *radio.MQTTProxySetup) {
	r.connStatus(busmsg.ConnectionStateConnected)
	r.setup(setup)
	synctest.Wait()
}

func (r *proxyRun) fromNode(topic, body string) {
	r.bus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{MQTTProxyMessage: &generated.MqttClientProxyMessage{
		Topic: topic, PayloadVariant: &generated.MqttClientProxyMessage_Data{Data: []byte(body)},
	}})
}

// conn returns the last of so many connections.
func (r *proxyRun) conn(count int) *fakeConn {
	r.t.Helper()
	synctest.Wait()
	r.broker.mu.Lock()
	defer r.broker.mu.Unlock()
	if len(r.broker.conns) != count {
		r.t.Fatalf("got %d connections to the broker, want %d", len(r.broker.conns), count)
	}

	return r.broker.conns[count-1]
}

func (r *proxyRun) expectState(want busmsg.MQTTProxyState) busmsg.MQTTProxyStatus {
	r.t.Helper()
	synctest.Wait()
	status := r.service.Status()
	if status.State != want {
		r.t.Fatalf("got %+v, want state %s", status, want)
	}

	return status
}

// asking makes the setup of a node which asks for the proxy.
func asking(change ...func(*generated.ModuleConfig_MQTTConfig)) *radio.MQTTProxySetup {
	config := &generated.ModuleConfig_MQTTConfig{
		Enabled: true, ProxyToClientEnabled: true, Address: "broker.lan", Username: "me", Password: "mine",
	}
	for _, apply := range change {
		apply(config)
	}

	return &radio.MQTTProxySetup{NodeNum: testNodeNum, Config: config, DownlinkChannels: []string{"LongFast"}}
}

func TestServiceRelaysBothWays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		conn := run.conn(1)
		if got := conn.settings.Address; got != "broker.lan:1883" {
			t.Fatalf("connected to %s", got)
		}

		run.fromNode("msh/2/e/LongFast/!0000abcd", "packet")
		run.bus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{MQTTProxyMessage: &generated.MqttClientProxyMessage{
			Topic: "msh/2/stat/!0000abcd", Retained: true, PayloadVariant: &generated.MqttClientProxyMessage_Text{Text: "online"},
		}})
		run.fromNode("", "no topic")
		run.fromNode("no/payload", "")
		// A broker drops the connection because of these.
		run.fromNode("msh/2/e/#local/!0000abcd", "channel with a wildcard")
		run.fromNode("msh/2/e/a+b/!0000abcd", "channel with a wildcard")
		published := run.broker.published(conn)
		if len(published) != 2 {
			t.Fatalf("published %+v", published)
		}
		if got := published[0]; got.Topic != "msh/2/e/LongFast/!0000abcd" || string(got.Payload) != "packet" || got.Retained {
			t.Errorf("first: %+v", got)
		}
		if got := published[1]; string(got.Payload) != "online" || !got.Retained {
			t.Errorf("second: %+v", got)
		}

		payload := envelope(2, otherNodeID)
		conn.onMessage(brokerMessage{Topic: "msh/2/e/LongFast/" + otherNodeID, Payload: payload, Retained: true})
		sent := run.node.messages()
		if len(sent) != 1 {
			t.Fatalf("the node got %d messages", len(sent))
		}
		got := sent[0].message
		if got.GetTopic() != "msh/2/e/LongFast/"+otherNodeID || !slices.Equal(got.GetData(), payload) || !got.GetRetained() {
			t.Errorf("the node got %v", got)
		}
	})
}

func TestServicePassesOnlyUsefulMessagesToTheNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		conn := run.conn(1)
		conn.onMessage(brokerMessage{Topic: "confirmation", Payload: envelope(testNodeNum, testNodeID)})
		conn.onMessage(brokerMessage{Topic: "heard elsewhere", Payload: envelope(testNodeNum, otherNodeID)})
		conn.onMessage(brokerMessage{Topic: "relayed by us", Payload: envelope(2, testNodeID)})
		time.Sleep(time.Second)
		sent := run.node.messages()
		if len(sent) != 1 || sent[0].message.GetTopic() != "confirmation" {
			t.Fatalf("the node got %+v", sent)
		}
	})
}

func TestServiceStartsOnlyWhenTheConnectedNodeAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.expectState(busmsg.MQTTProxyNoNode)
		run.connStatus(busmsg.ConnectionStateConnecting)
		run.expectState(busmsg.MQTTProxyNoNode)
		run.connStatus(busmsg.ConnectionStateConnected)
		run.expectState(busmsg.MQTTProxyLoading)
		run.setup(asking(func(c *generated.ModuleConfig_MQTTConfig) { c.ProxyToClientEnabled = false }))
		run.expectState(busmsg.MQTTProxyNotRequested)
		run.setup(&radio.MQTTProxySetup{NodeNum: testNodeNum})
		run.expectState(busmsg.MQTTProxyNotRequested)
		if got := run.broker.dialCount(); got != 0 {
			t.Fatalf("dialed %d times", got)
		}
		run.setup(asking())
		if status := run.expectState(busmsg.MQTTProxyConnected); status.Broker != "broker.lan:1883" || status.Subscriptions != 2 {
			t.Fatalf("status: %+v", status)
		}
	})
}

func TestServiceKeepsTheConnectionWhileTheSetupIsTheSame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		run.setup(asking())
		if conn := run.conn(1); run.broker.isClosed(conn) {
			t.Fatal("the connection was closed")
		}
	})
}

// The next connection may be to another node, also if it wants the same and the
// end of the last one was not heard of.
func TestServiceStartsAnewForAnotherLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		onLink := func(link radio.LinkID) *radio.MQTTProxySetup {
			setup := asking()
			setup.Link = link

			return setup
		}
		run.connectNode(onLink(1))
		first := run.conn(1)
		run.setup(onLink(3))
		second := run.conn(2)
		if !run.broker.isClosed(first) {
			t.Error("the first connection is still open")
		}
		second.onMessage(brokerMessage{Topic: "a", Payload: envelope(2, otherNodeID)})
		if sent := run.node.messages(); len(sent) != 1 || sent[0].link != 3 {
			t.Fatalf("the node got %+v", sent)
		}
	})
}

func TestServiceReconnectsForAnotherChannel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		first := run.conn(1)
		setup := asking()
		setup.DownlinkChannels = []string{"LongFast", "Friends"}
		run.setup(setup)
		second := run.conn(2)
		if !run.broker.isClosed(first) {
			t.Error("the first connection is still open")
		}
		want := []string{"msh/2/e/Friends/+", "msh/2/e/LongFast/+", "msh/2/e/PKI/+"}
		if !slices.Equal(second.settings.Filters, want) {
			t.Errorf("got %q, want %q", second.settings.Filters, want)
		}
	})
}

func TestServiceSetAllowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, false)
		run.expectState(busmsg.MQTTProxyDisallowed)
		run.connectNode(asking())
		run.expectState(busmsg.MQTTProxyDisallowed)
		run.fromNode("a", "while off")
		synctest.Wait()

		run.service.SetAllowed(true)
		run.expectState(busmsg.MQTTProxyConnected)
		conn := run.conn(1)
		if got := run.broker.published(conn); len(got) != 0 {
			t.Fatalf("published %+v", got)
		}

		started := time.Now()
		run.service.SetAllowed(false)
		run.expectState(busmsg.MQTTProxyDisallowed)
		if !run.broker.isClosed(conn) || time.Since(started) > 0 {
			t.Fatalf("not closed at once, after %v", time.Since(started))
		}
	})
}

func TestServiceStopsAHangingAttempt(t *testing.T) {
	for name, stop := range map[string]func(*proxyRun){
		"turned off":           func(run *proxyRun) { run.service.SetAllowed(false) },
		"the node has gone":    func(run *proxyRun) { run.connStatus(busmsg.ConnectionStateReconnecting) },
		"the node is set anew": func(run *proxyRun) { run.setup(&radio.MQTTProxySetup{NodeNum: testNodeNum}) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startProxy(t, true)
				var ended bool
				run.broker.set(func(ctx context.Context, _ int) error {
					<-ctx.Done()
					run.broker.mu.Lock()
					defer run.broker.mu.Unlock()
					ended = true

					return ctx.Err()
				})
				run.connectNode(asking())
				run.expectState(busmsg.MQTTProxyConnecting)
				started := time.Now()
				stop(run)
				synctest.Wait()
				run.broker.mu.Lock()
				defer run.broker.mu.Unlock()
				if !ended || time.Since(started) > 0 {
					t.Fatal("the attempt goes on")
				}
			})
		})
	}
}

func TestServiceForgetsTheNodeWhenItDisconnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		conn := run.conn(1)
		run.connStatus(busmsg.ConnectionStateReconnecting)
		run.expectState(busmsg.MQTTProxyNoNode)
		if !run.broker.isClosed(conn) {
			t.Fatal("the connection is still open")
		}
		run.connStatus(busmsg.ConnectionStateConnected)
		run.expectState(busmsg.MQTTProxyLoading)
	})
}

func TestServiceKeepsTheNodesApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		// The first message for the node hangs in the write, as with a dead link.
		run.node.onSend = func(ctx context.Context, message *generated.MqttClientProxyMessage) error {
			if message.GetTopic() == "second" {
				return nil
			}
			<-ctx.Done()
			time.Sleep(5 * time.Second)

			return ctx.Err()
		}
		run.broker.set(func(context.Context, int) error { return errTest })
		run.connectNode(asking())
		run.fromNode("a", "of the first")
		synctest.Wait()
		run.broker.set(nil)
		time.Sleep(initialRetryDelay)
		first := run.conn(1)
		for range 3 {
			first.onMessage(brokerMessage{Topic: "first", Payload: envelope(2, otherNodeID)})
		}
		synctest.Wait()

		run.broker.set(func(context.Context, int) error { return errTest })
		run.fromNode("b", "of the first")
		run.connStatus(busmsg.ConnectionStateReconnecting)
		run.fromNode("c", "of nobody")
		other := asking()
		other.NodeNum = 7
		run.connectNode(other)
		run.broker.set(nil)
		run.fromNode("d", "of the second")
		time.Sleep(time.Minute)

		second := run.conn(2)
		if second.settings.NodeNum != 7 {
			t.Fatalf("settings: %+v", second.settings)
		}
		second.onMessage(brokerMessage{Topic: "second", Payload: envelope(2, otherNodeID)})
		// What the old connection still delivers has nowhere to go.
		first.onMessage(brokerMessage{Topic: "first", Payload: envelope(2, otherNodeID)})
		time.Sleep(time.Minute)
		if got := run.broker.published(second); len(got) != 1 || got[0].Topic != "d" {
			t.Errorf("published for the second node: %+v", got)
		}
		if sent := run.node.messages(); len(sent) != 1 || sent[0].message.GetTopic() != "second" {
			t.Errorf("the second node got %+v", sent)
		}
	})
}

func TestSessionWarnsOfWhatTheNodeDoesNotTake(t *testing.T) {
	tests := map[string]struct {
		err  error
		warn bool
	}{
		"the connection is gone": {err: fmt.Errorf("wait for the node: %w", radio.ErrNotConnected)},
		"too large":              {err: radio.ErrMQTTProxyTooLarge},
		"cut off":                {err: radio.ErrWriteInterrupted, warn: true},
		"another failure":        {err: errTest, warn: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var log strings.Builder
				sender := &fakeSender{onSend: func(context.Context, *generated.MqttClientProxyMessage) error { return tt.err }}
				session := newSession(slog.New(slog.NewTextHandler(&log, nil)), brokerSettings{}, 1, sender, nil, nil, nil)
				session.toNode.put(&generated.MqttClientProxyMessage{Topic: "a"})
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				go func() {
					defer close(done)
					session.feedNode(ctx)
				}()
				synctest.Wait()
				cancel()
				<-done
				if got := strings.Contains(log.String(), "level=WARN"); got != tt.warn {
					t.Fatalf("warned %v, want %v: %s", got, tt.warn, log.String())
				}
			})
		})
	}
}

func TestServiceRetriesLessAndLessOften(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.set(func(context.Context, int) error { return errTest })
		run.connectNode(asking())
		time.Sleep(4 * time.Minute)
		status := run.expectState(busmsg.MQTTProxyRetrying)
		if status.Err != errTest.Error() || status.Problem != busmsg.MQTTProxyProblemNone || status.Broker == "" {
			t.Errorf("status: %+v", status)
		}
		want := []time.Duration{0, 1, 3, 7, 15, 31, 63, 123, 183}
		run.broker.mu.Lock()
		defer run.broker.mu.Unlock()
		if len(run.broker.dials) != len(want) {
			t.Fatalf("dials: %v", run.broker.dials)
		}
		for i, at := range run.broker.dials {
			if at != want[i]*time.Second {
				t.Fatalf("dials: %v", run.broker.dials)
			}
		}
	})
}

func TestServiceRetriesAfterALoss(t *testing.T) {
	for name, tt := range map[string]struct {
		lasts time.Duration
		want  time.Duration // between the third loss and the fourth attempt
	}{
		"at once":        {lasts: 0, want: 4 * time.Second},
		"after a while":  {lasts: 30 * time.Second, want: 4 * time.Second},
		"after a minute": {lasts: time.Minute + time.Second, want: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startProxy(t, true)
				run.connectNode(asking())
				for i := range 3 {
					conn := run.conn(i + 1)
					time.Sleep(tt.lasts)
					conn.lost <- errTest
					if status := run.expectState(busmsg.MQTTProxyRetrying); status.Err != errTest.Error() {
						t.Fatalf("status: %+v", status)
					}
					if !run.broker.isClosed(conn) {
						t.Fatal("a lost connection was not closed")
					}
					if i < 2 {
						time.Sleep(4 * time.Second)
					}
				}
				time.Sleep(tt.want - time.Millisecond)
				run.conn(3)
				time.Sleep(time.Millisecond)
				run.conn(4)
			})
		})
	}
}

func TestServiceTriesAgainIfSubscriptionsGetNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.ignoresSubscribe = true
		run.connectNode(asking())
		run.expectState(busmsg.MQTTProxyConnecting)
		conn := run.conn(1)

		time.Sleep(subscribeTimeout)
		status := run.expectState(busmsg.MQTTProxyRetrying)
		if status.Err != errNoAnswer.Error() {
			t.Fatalf("unexpected error text %q", status.Err)
		}
		if !run.broker.isClosed(conn) {
			t.Fatal("the connection was left open")
		}
		time.Sleep(initialRetryDelay)
		if got := run.broker.dialCount(); got != 2 {
			t.Fatalf("expected another attempt, got %d", got)
		}
	})
}

func TestServiceKeepsTheLatestMessagesDuringAnOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.set(func(context.Context, int) error { return errTest })
		run.connectNode(asking())
		for i := range 500 {
			run.fromNode("t", strconv.Itoa(i))
		}
		time.Sleep(3 * time.Hour)
		run.broker.set(nil)
		time.Sleep(maxRetryDelay)
		published := run.broker.published(run.conn(1))
		if len(published) != queueSize {
			t.Fatalf("published %d messages", len(published))
		}
		for i, message := range published {
			if want := strconv.Itoa(500 - queueSize + i); string(message.Payload) != want {
				t.Fatalf("message %d is %s, want %s", i, message.Payload, want)
			}
		}
	})
}

// The client knows of a loss a little earlier than the session does.
func TestServiceKeepsWhatABrokenConnectionDidNotTake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		first := run.conn(1)
		run.broker.mu.Lock()
		first.broken = true
		run.broker.mu.Unlock()
		want := []string{"1", "2", "3"}
		for _, body := range want {
			run.fromNode("t", body)
		}
		synctest.Wait()
		first.lost <- errTest
		time.Sleep(initialRetryDelay)
		var got []string
		for _, message := range run.broker.published(run.conn(2)) {
			got = append(got, string(message.Payload))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("published %q, want %q", got, want)
		}
	})
}

func TestServiceGivesUpOnARefusedLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.set(func(context.Context, int) error { return fmt.Errorf("%w: test", errLoginRefused) })
		run.connectNode(asking())
		time.Sleep(time.Hour)
		if status := run.expectState(busmsg.MQTTProxyFailed); status.Problem != busmsg.MQTTProxyProblemLogin || status.Broker == "" {
			t.Fatalf("status: %+v", status)
		}
		run.setup(asking())
		if got := run.broker.dialCount(); got != 1 {
			t.Fatalf("dialed %d times", got)
		}
		run.setup(asking(func(c *generated.ModuleConfig_MQTTConfig) { c.Password = "another" }))
		if got := run.broker.dialCount(); got != 2 {
			t.Fatalf("dialed %d times after the change", got)
		}
		run.connStatus(busmsg.ConnectionStateReconnecting)
		run.broker.set(nil)
		run.connectNode(asking())
		run.expectState(busmsg.MQTTProxyConnected)
	})
}

func TestServiceTellsAboutBadSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking(func(c *generated.ModuleConfig_MQTTConfig) { c.Address = "ws://me:secret@broker.lan" }))
		status := run.expectState(busmsg.MQTTProxyFailed)
		if status != (busmsg.MQTTProxyStatus{State: busmsg.MQTTProxyFailed, Problem: busmsg.MQTTProxyProblemAddress}) {
			t.Errorf("status: %+v", status)
		}
		run.setup(asking(func(c *generated.ModuleConfig_MQTTConfig) { c.Root = "a/#" }))
		if status := run.expectState(busmsg.MQTTProxyFailed); status.Problem != busmsg.MQTTProxyProblemRootTopic {
			t.Errorf("status: %+v", status)
		}
		if got := run.broker.dialCount(); got != 0 {
			t.Errorf("dialed %d times", got)
		}
		run.setup(asking())
		run.expectState(busmsg.MQTTProxyConnected)
	})
}

func TestServiceKeepsTryingWithABadCertificate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.set(func(_ context.Context, attempt int) error {
			if attempt == 1 {
				return fmt.Errorf("%w: test", errUntrustedCertificate)
			}

			return nil
		})
		run.connectNode(asking())
		if status := run.expectState(busmsg.MQTTProxyRetrying); status.Problem != busmsg.MQTTProxyProblemCertificate {
			t.Fatalf("status: %+v", status)
		}
		time.Sleep(initialRetryDelay)
		if status := run.expectState(busmsg.MQTTProxyConnected); status.Problem != busmsg.MQTTProxyProblemNone || status.Err != "" {
			t.Fatalf("status: %+v", status)
		}
	})
}

func TestServiceCountsWhatIsNotReceived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.broker.refused = 1
		setup := asking()
		setup.DownlinkChannels = []string{"LongFast", "", "a+b"}
		run.connectNode(setup)
		status := run.expectState(busmsg.MQTTProxyConnected)
		if status.Subscriptions != 1 || status.Refused != 1 || status.Skipped != 2 {
			t.Fatalf("status: %+v", status)
		}
		// One more channel without a usable name changes no subscription.
		setup = asking()
		setup.DownlinkChannels = []string{"LongFast", "", "a+b", "c#"}
		run.setup(setup)
		if status := run.expectState(busmsg.MQTTProxyConnected); status.Skipped != 3 {
			t.Fatalf("status: %+v", status)
		}
		run.conn(1)
	})
}

func TestServiceDoesNotHoldUpTheBus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.node.onSend = func(ctx context.Context, _ *generated.MqttClientProxyMessage) error {
			<-ctx.Done()

			return ctx.Err()
		}
		run.connectNode(asking())
		conn := run.conn(1)
		started := time.Now()
		for range 1000 {
			conn.onMessage(brokerMessage{Topic: "t", Payload: envelope(2, otherNodeID)})
			run.fromNode("t", "x")
		}
		synctest.Wait()
		if took := time.Since(started); took > 0 {
			t.Fatalf("took %v", took)
		}
	})
}

func TestServiceSparesTheNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.node.onSend = func(_ context.Context, message *generated.MqttClientProxyMessage) error {
			if message.GetTopic() == "large" {
				return radio.ErrMQTTProxyTooLarge
			}

			return nil
		}
		run.connectNode(asking())
		conn := run.conn(1)
		for _, topic := range []string{"a", "large", "b", "c"} {
			conn.onMessage(brokerMessage{Topic: topic, Payload: envelope(2, otherNodeID)})
		}
		time.Sleep(time.Second)
		sent := run.node.messages()
		if len(sent) != 3 {
			t.Fatalf("the node got %d messages", len(sent))
		}
		for i := range sent[1:] {
			if gap := sent[i+1].at.Sub(sent[i].at); gap < 50*time.Millisecond {
				t.Errorf("message %d came after %v", i+1, gap)
			}
		}
	})
}

func TestServiceTellsWhereItConnects(t *testing.T) {
	const (
		off = busmsg.MQTTProxyTLSOff
		on  = busmsg.MQTTProxyTLSOn
	)
	for name, tt := range map[string]struct {
		address string
		tls     bool
		root    string
		broker  string
		wantTLS busmsg.MQTTProxyTLS
	}{
		"defaults":             {address: "broker.example.invalid", broker: "broker.example.invalid:1883", wantTLS: off},
		"own root":             {address: "broker.example.invalid", root: "msh/demo", broker: "broker.example.invalid:1883", wantTLS: off},
		"TLS":                  {address: "broker.example.invalid", tls: true, broker: "broker.example.invalid:8883", wantTLS: on},
		"scheme turns TLS off": {address: "mqtt://broker.example.invalid", tls: true, broker: "broker.example.invalid:1883", wantTLS: off},
		"scheme turns TLS on":  {address: "mqtts://broker.example.invalid", broker: "broker.example.invalid:8883", wantTLS: on},
		"IPv6":                 {address: "2001:db8::10", broker: "[2001:db8::10]:1883", wantTLS: off},
		"IPv6 with a port":     {address: "[2001:db8::10]:2000", tls: true, broker: "[2001:db8::10]:2000", wantTLS: on},
		"default host":         {broker: "mqtt.meshtastic.org:8883", wantTLS: on},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startProxy(t, true)
				run.connectNode(asking(func(c *generated.ModuleConfig_MQTTConfig) {
					c.Address, c.TlsEnabled, c.Root = tt.address, tt.tls, tt.root
					c.Username, c.Password = "demo_user", "demo_secret"
				}))
				status := run.expectState(busmsg.MQTTProxyConnected)
				wantRoot := tt.root
				if wantRoot == "" {
					wantRoot = "msh"
				}
				if status.Broker != tt.broker || status.TLS != tt.wantTLS || status.Root != wantRoot {
					t.Errorf("status: %+v, want %s, TLS %s, root %s", status, tt.broker, tt.wantTLS, wantRoot)
				}
				expectNoLogin(t, status)
			})
		})
	}
}

// expectNoLogin checks the logins of the tests, and the public one.
func expectNoLogin(t *testing.T, status busmsg.MQTTProxyStatus) {
	t.Helper()
	text := fmt.Sprintf("%+v", status)
	for _, secret := range []string{"demo_user", "demo_secret", defaultUsername, defaultPassword} {
		if strings.Contains(text, secret) {
			t.Errorf("the status shows the login: %s", text)
		}
	}
}

func TestServiceKeepsTheSessionForARootWithoutSubscriptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		changes := run.bus.Subscribe(bus.TopicMQTTProxyStatus)
		withRoot := func(root string) *radio.MQTTProxySetup {
			setup := asking(func(c *generated.ModuleConfig_MQTTConfig) { c.Root = root })
			setup.DownlinkChannels = nil

			return setup
		}
		run.connectNode(withRoot(""))
		conn := run.conn(1)
		if status := run.expectState(busmsg.MQTTProxyConnected); status.Root != "msh" || status.Subscriptions != 0 {
			t.Fatalf("status: %+v", status)
		}
		for len(changes) > 0 {
			<-changes
		}

		run.setup(withRoot("msh/demo"))
		if status := run.expectState(busmsg.MQTTProxyConnected); status.Root != "msh/demo" {
			t.Fatalf("status: %+v", status)
		}
		if got := len(changes); got != 1 {
			t.Errorf("announced %d times", got)
		}
		if run.conn(1) != conn || run.broker.isClosed(conn) || run.broker.dialCount() != 1 {
			t.Error("the session was not kept")
		}
	})
}

func TestServiceTellsWhereItConnectsWhileNotConnected(t *testing.T) {
	for name, tt := range map[string]struct {
		dial func(ctx context.Context, attempt int) error
		want busmsg.MQTTProxyState
	}{
		"connecting": {func(ctx context.Context, _ int) error {
			<-ctx.Done()

			return ctx.Err()
		}, busmsg.MQTTProxyConnecting},
		"retrying": {func(context.Context, int) error { return errTest }, busmsg.MQTTProxyRetrying},
		"bad certificate": {func(context.Context, int) error {
			return fmt.Errorf("%w: test", errUntrustedCertificate)
		}, busmsg.MQTTProxyRetrying},
		"refused login": {func(context.Context, int) error {
			return fmt.Errorf("%w: test", errLoginRefused)
		}, busmsg.MQTTProxyFailed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startProxy(t, true)
				run.broker.set(tt.dial)
				changes := run.bus.Subscribe(bus.TopicMQTTProxyStatus)
				withRoot := func(root string) *radio.MQTTProxySetup {
					setup := asking(func(c *generated.ModuleConfig_MQTTConfig) {
						c.Address, c.TlsEnabled, c.Root = "broker.example.invalid", true, root
					})
					setup.DownlinkChannels = nil

					return setup
				}
				expect := func(root string) {
					t.Helper()
					status := run.expectState(tt.want)
					if status.Broker != "broker.example.invalid:8883" || status.TLS != busmsg.MQTTProxyTLSOn ||
						status.Root != root {
						t.Fatalf("status: %+v, want root %s", status, root)
					}
				}
				run.connectNode(withRoot(""))
				expect("msh")
				for len(changes) > 0 {
					<-changes
				}

				// No time passes, so a retry is not due yet.
				run.setup(withRoot("msh/demo"))
				expect("msh/demo")
				if got := len(changes); got != 1 {
					t.Errorf("announced %d times", got)
				}
				if got := run.broker.dialCount(); got != 1 {
					t.Errorf("dialed %d times", got)
				}
			})
		})
	}
}

func TestServiceReconnectsForAnotherRoot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking())
		first := run.conn(1)
		run.setup(asking(func(c *generated.ModuleConfig_MQTTConfig) { c.Root = "msh/demo" }))
		second := run.conn(2)
		if !run.broker.isClosed(first) {
			t.Error("the first connection is still open")
		}
		want := []string{"msh/demo/2/e/LongFast/+", "msh/demo/2/e/PKI/+"}
		if !slices.Equal(second.settings.Filters, want) {
			t.Errorf("got %q, want %q", second.settings.Filters, want)
		}
		if status := run.expectState(busmsg.MQTTProxyConnected); status.Root != "msh/demo" {
			t.Errorf("status: %+v", status)
		}
	})
}

func TestServiceForgetsWhereItConnected(t *testing.T) {
	invalid := func(change func(*generated.ModuleConfig_MQTTConfig)) func(*proxyRun) {
		return func(run *proxyRun) { run.setup(asking(change)) }
	}
	for name, tt := range map[string]struct {
		change func(*proxyRun)
		want   busmsg.MQTTProxyState
	}{
		"turned off":    {func(run *proxyRun) { run.service.SetAllowed(false) }, busmsg.MQTTProxyDisallowed},
		"no node":       {func(run *proxyRun) { run.connStatus(busmsg.ConnectionStateReconnecting) }, busmsg.MQTTProxyNoNode},
		"not requested": {func(run *proxyRun) { run.setup(&radio.MQTTProxySetup{NodeNum: testNodeNum}) }, busmsg.MQTTProxyNotRequested},
		"loading": {func(run *proxyRun) {
			run.connStatus(busmsg.ConnectionStateReconnecting)
			run.connStatus(busmsg.ConnectionStateConnected)
		}, busmsg.MQTTProxyLoading},
		"bad address": {invalid(func(c *generated.ModuleConfig_MQTTConfig) {
			c.Address = "ws://demo_user:demo_secret@broker.example.invalid" //nolint:gosec // not a real login
		}), busmsg.MQTTProxyFailed},
		"bad root": {invalid(func(c *generated.ModuleConfig_MQTTConfig) { c.Root = "msh/#" }), busmsg.MQTTProxyFailed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startProxy(t, true)
				run.connectNode(asking())
				run.expectState(busmsg.MQTTProxyConnected)
				tt.change(run)
				status := run.expectState(tt.want)
				if status.Broker != "" || status.TLS != busmsg.MQTTProxyTLSUnknown || status.Root != "" {
					t.Errorf("status: %+v", status)
				}
				expectNoLogin(t, status)
			})
		})
	}
}

func TestServiceTellsAboutTheNextNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		run.connectNode(asking(func(c *generated.ModuleConfig_MQTTConfig) { c.TlsEnabled, c.Root = true, "msh/demo" }))
		run.expectState(busmsg.MQTTProxyConnected)
		run.connStatus(busmsg.ConnectionStateDisconnected)
		other := asking(func(c *generated.ModuleConfig_MQTTConfig) { c.Address = "192.0.2.10" })
		other.NodeNum = 7
		run.connectNode(other)
		status := run.expectState(busmsg.MQTTProxyConnected)
		if status.Broker != "192.0.2.10:1883" || status.TLS != busmsg.MQTTProxyTLSOff || status.Root != "msh" {
			t.Errorf("status: %+v", status)
		}
	})
}

func TestServiceAnnouncesStatusChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startProxy(t, true)
		changes := run.bus.Subscribe(bus.TopicMQTTProxyStatus)
		expect := func(what string, want bool) {
			t.Helper()
			synctest.Wait()
			got := false
			for len(changes) > 0 {
				if _, ok := (<-changes).(busmsg.MQTTProxyStatusChanged); !ok {
					t.Fatal("unexpected message")
				}
				got = true
			}
			if got != want {
				t.Fatalf("%s: announced %v, want %v", what, got, want)
			}
		}
		run.connectNode(asking())
		expect("connected", true)
		run.setup(asking())
		run.fromNode("a", "b")
		expect("nothing new", false)
		run.conn(1).lost <- errTest
		expect("lost", true)
		run.service.SetAllowed(false)
		expect("turned off", true)
		run.service.SetAllowed(false)
		expect("off again", false)
	})
}
