package radio

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestNodeIdentityRecognise(t *testing.T) {
	type step struct {
		num      uint32
		deviceID string
		previous uint32
		want     uint64
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"reconnect", []step{{1, "a", 0, 1}, {1, "a", 0, 1}}},
		{"reconnect, ID missing, then new number", []step{{1, "a", 0, 1}, {1, "", 0, 1}, {2, "a", 0, 1}}},
		{"ID appears later", []step{{1, "", 0, 1}, {1, "a", 0, 1}, {2, "a", 0, 1}}},
		{"new number with ID", []step{{1, "a", 0, 1}, {2, "a", 0, 1}}},
		{"new number without ID, live", []step{{1, "", 0, 1}, {2, "", 1, 1}}},
		{"new number without ID, after a reconnect", []step{{1, "", 0, 1}, {2, "", 0, 2}}},
		{"live new number keeps the known ID", []step{{1, "a", 0, 1}, {2, "", 1, 1}, {3, "a", 0, 1}}},
		{"the ID kept that way still decides", []step{{1, "a", 0, 1}, {2, "", 1, 1}, {2, "b", 0, 2}}},
		{"same number, no IDs", []step{{1, "", 0, 1}, {1, "", 0, 1}}},
		{"another device, same number", []step{{1, "a", 0, 1}, {1, "b", 0, 2}}},
		{"another device, after a missing ID", []step{{1, "a", 0, 1}, {1, "", 0, 1}, {1, "b", 0, 2}}},
		// The service never sends the next two.
		{"IDs win over a live change", []step{{1, "a", 0, 1}, {2, "b", 1, 2}}},
		{"previous number isn't the known one", []step{{1, "", 0, 1}, {3, "", 2, 2}}},
		{"ID isn't inherited", []step{{1, "a", 0, 1}, {2, "", 0, 2}, {3, "a", 0, 3}}},
		{"back to the first node", []step{{1, "a", 0, 1}, {2, "b", 0, 2}, {1, "a", 0, 3}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var identity nodeIdentity
			for i, s := range tc.steps {
				got := identity.recognise(MyInfo{NodeNum: s.num, DeviceID: []byte(s.deviceID)}, s.previous)
				if got != s.want {
					t.Fatalf("step %d %+v: identity %d", i, s, got)
				}
			}
		})
	}
}

func TestNodeIdentityKeepsItsOwnDeviceID(t *testing.T) {
	var identity nodeIdentity
	id := []byte("a")
	identity.recognise(MyInfo{NodeNum: 1, DeviceID: id}, 0)
	id[0] = 'b'

	if got := identity.recognise(MyInfo{NodeNum: 2, DeviceID: []byte("a")}, 0); got != 1 {
		t.Fatalf("identity %d", got)
	}
}

func TestServiceIdentifiesTheNodeAcrossConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		run := runService(t, node)
		events := run.svc.bus.Subscribe(bus.TopicLocalNode)
		synctest.Wait()

		lose := func() {
			connects := node.connectCount()
			node.fail <- errors.New("lost")
			for node.connectCount() == connects {
				time.Sleep(time.Second)
			}
			synctest.Wait()
		}
		tell := func(num uint32, deviceID string) {
			node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{
				MyInfo: &generated.MyNodeInfo{MyNodeNum: num, DeviceId: []byte(deviceID)},
			}})
			synctest.Wait()
		}

		if got := run.svc.NodeIdentity(); got != 0 {
			t.Fatalf("identity %d before any node", got)
		}
		steps := []struct {
			name     string
			lost     bool
			num      uint32
			deviceID string
			want     busmsg.LocalNodeInfo
		}{
			{"first", false, 1, "", busmsg.LocalNodeInfo{NodeNum: 1, Identity: 1}},
			{"new number, live", false, 2, "", busmsg.LocalNodeInfo{NodeNum: 2, PreviousNum: 1, Identity: 1}},
			{"reconnect", true, 2, "", busmsg.LocalNodeInfo{NodeNum: 2, Identity: 1}},
			{"another node", true, 3, "a", busmsg.LocalNodeInfo{NodeNum: 3, Identity: 2}},
			// Firmware 2.8 can change the number while the app is away.
			{"renumbered while away", true, 4, "a", busmsg.LocalNodeInfo{NodeNum: 4, Identity: 2}},
			{"another device", true, 4, "b", busmsg.LocalNodeInfo{NodeNum: 4, Identity: 3}},
		}
		for _, step := range steps {
			if step.lost {
				lose()
			}
			tell(step.num, step.deviceID)
			select {
			case got := <-events:
				if got != step.want {
					t.Fatalf("%s: got %+v, want %+v", step.name, got, step.want)
				}
			default:
				t.Fatalf("%s: no event", step.name)
			}
			if got := run.svc.NodeIdentity(); got != step.want.Identity {
				t.Fatalf("%s: NodeIdentity %d", step.name, got)
			}
		}

		tell(0, "b")
		select {
		case got := <-events:
			t.Fatalf("without a number: got %+v", got)
		default:
		}
		if got := run.svc.NodeIdentity(); got != 3 {
			t.Fatalf("without a number: NodeIdentity %d", got)
		}
	})
}
