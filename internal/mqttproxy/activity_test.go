package mqttproxy

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

// startProxyActivity runs a proxy for a node which asks for it. The check which
// it returns counts the events since the last call.
func startProxyActivity(t *testing.T, prepare func(broker *fakeBroker)) (*proxyRun, func(want int)) {
	t.Helper()
	run := startProxy(t, true)
	events := run.bus.Subscribe(bus.TopicPacketActivity)
	prepare(run.broker)
	run.connectNode(asking())

	return run, func(want int) {
		t.Helper()
		// Enough for nothing to be held back.
		time.Sleep(time.Second)
		synctest.Wait()
		got := len(events)
		for range got {
			event, _ := (<-events).(busmsg.PacketActivity)
			if event.Kind != busmsg.ActivityBrokerData {
				t.Fatalf("got %+v", event)
			}
		}
		if got != want {
			t.Fatalf("%d events, want %d", got, want)
		}
	}
}

func TestServiceSignalsWhatTheBrokerTakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, expect := startProxyActivity(t, func(*fakeBroker) {})
		conn := run.conn(1)
		time.Sleep(time.Hour)
		expect(0)

		run.fromNode("msh/demo", "packet")
		expect(1)

		run.broker.mu.Lock()
		conn.publishErr = errTest
		run.broker.mu.Unlock()
		run.fromNode("msh/demo", "packet")
		expect(0)

		// Stays in the queue for the next connection.
		run.broker.mu.Lock()
		conn.publishErr, conn.broken = nil, true
		run.broker.mu.Unlock()
		run.fromNode("msh/demo", "packet")
		expect(0)
		if got := run.broker.published(conn); len(got) != 1 {
			t.Fatalf("published %d messages", len(got))
		}
	})
}

func TestServiceSignalsNothingForWhatIsOnlyQueued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, expect := startProxyActivity(t, func(broker *fakeBroker) {
			broker.set(func(context.Context, int) error { return errTest })
		})
		run.fromNode("msh/demo", "packet")
		expect(0)
	})
}

func TestServiceSignalsWhatTheNodeWantsOfTheBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, expect := startProxyActivity(t, func(*fakeBroker) {})
		conn := run.conn(1)
		for _, payload := range [][]byte{
			envelope(testNodeNum, otherNodeID), // the node's own, heard elsewhere
			envelope(2, testNodeID),            // what it has passed on itself
			[]byte("not a message"),
		} {
			conn.onMessage(brokerMessage{Topic: "msh/demo", Payload: payload})
		}
		expect(0)

		conn.onMessage(brokerMessage{Topic: "msh/demo", Payload: envelope(2, otherNodeID)})
		expect(1)
		// The return of its own message confirms the delivery.
		conn.onMessage(brokerMessage{Topic: "msh/demo", Payload: envelope(testNodeNum, testNodeID)})
		expect(1)
	})
}
