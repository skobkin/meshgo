package mqttproxy

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
)

const (
	gatewayID        = "!11111111"
	gatewayID2       = "!22222222"
	gatewaySender    = uint32(2)
	gatewayPacketID  = uint32(7) // what envelope() uses
	gatewaySenderHex = "!00000002"
)

func TestServiceTellsTheGatewayOfAPacketWhichTheNodeReceives(t *testing.T) {
	heard := func(from, id uint32, viaMQTT bool) busmsg.PacketHeard {
		return busmsg.PacketHeard{From: from, ID: id, ViaMQTT: viaMQTT, At: time.Unix(100, 0)}
	}
	back := heard(gatewaySender, gatewayPacketID, true)
	tests := []struct {
		name     string
		gateways []string
		wait     time.Duration
		back     busmsg.PacketHeard
		want     int
	}{
		{"confirmed", []string{gatewayID}, 0, back, 1},
		{"the first of two gateways", []string{gatewayID, gatewayID2}, 0, back, 1},
		{"dropped by the node", []string{gatewayID}, 0, heard(gatewaySender, gatewayPacketID+1, true), 0},
		{"another sender", []string{gatewayID}, 0, heard(3, gatewayPacketID, true), 0},
		{"heard over the air", []string{gatewayID}, 0, heard(gatewaySender, gatewayPacketID, false), 0},
		{"too late", []string{gatewayID}, gatewayWait + time.Second, back, 0},
		{"the sender is the gateway", []string{gatewaySenderHex}, 0, back, 1},
		{"unreadable gateway", []string{"gateway"}, 0, back, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startProxy(t, true)
				events := run.bus.Subscribe(bus.TopicGatewayPacket)
				run.connectNode(asking())
				conn := run.conn(1)
				for _, gateway := range tt.gateways {
					conn.onMessage(brokerMessage{Topic: "msh/demo", Payload: envelope(gatewaySender, gateway)})
				}
				time.Sleep(tt.wait)

				// Twice: one packet makes one event.
				for range 2 {
					run.bus.Publish(bus.TopicRadioFrom, radio.DecodedFrame{Heard: &tt.back})
				}
				time.Sleep(time.Second)
				synctest.Wait()

				if len(events) != tt.want {
					t.Fatalf("%d events, want %d", len(events), tt.want)
				}
				if tt.want == 0 {
					return
				}
				got, _ := (<-events).(busmsg.GatewayPacket)
				gateway, _ := gatewayNum(tt.gateways[0])
				want := busmsg.GatewayPacket{Gateway: gateway, From: gatewaySender, At: tt.back.At}
				if got != want {
					t.Fatalf("got %+v, want %+v", got, want)
				}
			})
		})
	}
}

func TestUplinksAreBounded(t *testing.T) {
	var u uplinks
	now := time.Unix(100, 0)
	for id := range uint32(3 * gatewayLimit) {
		u.note(2, id, 5, now.Add(time.Duration(id)*time.Millisecond))
	}
	if len(u.waiting) != gatewayLimit {
		t.Fatalf("%d entries", len(u.waiting))
	}
	if _, ok := u.take(2, 0, now); ok {
		t.Fatal("the oldest is still there")
	}
	if _, ok := u.take(2, 3*gatewayLimit-1, now.Add(time.Second)); !ok {
		t.Fatal("the newest is gone")
	}
}
