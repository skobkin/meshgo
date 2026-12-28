package radio

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/radio/busmsg"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	nodeDownload = busmsg.ActivityNodeDownload
	nodeData     = busmsg.ActivityNodeData
)

type sourceRun struct {
	svc    *Service
	node   *fakeNode
	events bus.Subscription
}

// startSources runs a service on node. It must be called in a synctest bubble.
func startSources(t *testing.T, node *fakeNode) *sourceRun {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	messageBus := bus.New(slog.New(slog.DiscardHandler))
	run := &sourceRun{node: node, events: messageBus.Subscribe(bus.TopicPacketActivity)}
	run.svc = NewService(slog.New(slog.DiscardHandler), messageBus, node, newTestCodec(t))
	run.svc.Start(ctx)
	t.Cleanup(func() {
		cancel()
		time.Sleep(time.Minute)
		synctest.Wait()
		messageBus.Close()
		synctest.Wait()
	})
	synctest.Wait()

	return run
}

// expect checks what has been published since the last call. It lets enough
// time pass for nothing to be held back.
func (r *sourceRun) expect(t *testing.T, want ...busmsg.ActivityKind) {
	t.Helper()
	time.Sleep(time.Second)
	synctest.Wait()
	var got []busmsg.ActivityKind
	for len(r.events) > 0 {
		event, _ := (<-r.events).(busmsg.PacketActivity)
		got = append(got, event.Kind)
		synctest.Wait()
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("activity %v, want %v", got, want)
	}
}

// lastRequest is the id of the latest want_config.
func (r *sourceRun) lastRequest(t *testing.T) uint32 {
	t.Helper()
	synctest.Wait()
	sent := r.node.sent()
	if len(sent) == 0 {
		t.Fatal("nothing was asked for")
	}

	return sent[len(sent)-1].id
}

func (n *fakeNode) sendLoraConfig() {
	n.send(loraFrame(&generated.Config_LoRaConfig{UsePreset: true}))
}

func TestServiceSignalsTheDownloadWhichIsAwaited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startSources(t, newFakeNode())
		node := run.node

		// Nothing before the node starts its answer.
		node.sendNodeInfo(2)
		node.sendLoraConfig()
		node.sendQueueStatus()
		run.expect(t)

		node.sendMyInfo(2)
		run.expect(t, nodeDownload)
		node.sendNodeInfo(1)
		run.expect(t, nodeDownload)
		node.sendLoraConfig()
		run.expect(t, nodeDownload)
		node.sendQueueStatus()
		run.expect(t)
		node.sendConfigComplete(run.lastRequest(t))
		run.expect(t, nodeDownload)

		// What a node sends on its own is no download.
		node.sendNodeInfo(2)
		node.sendLoraConfig()
		node.sendMyInfo(2)
		node.sendNodeInfo(2)
		run.expect(t)
	})
}

func TestServiceSignalsNoDownloadBetweenARequestAndItsAnswer(t *testing.T) {
	tests := map[string]func(t *testing.T, run *sourceRun){
		"repeated request": func(t *testing.T, run *sourceRun) {
			time.Sleep(initialRepeatWait)
			run.node.sendQueueStatus()
		},
		"reboot": func(_ *testing.T, run *sourceRun) { run.node.reboot() },
		"full config asked for": func(_ *testing.T, run *sourceRun) {
			run.svc.RequestFullConfig()
		},
	}
	for name, ask := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startSources(t, newFakeNode())
				run.node.sendMyInfo(2)
				run.expect(t, nodeDownload)
				requests := len(run.node.sent())

				ask(t, run)
				run.expect(t)
				if got := len(run.node.sent()); got != requests+1 {
					t.Fatalf("%d requests, want %d", got, requests+1)
				}
				// The rest of the old download.
				run.node.sendNodeInfo(2)
				run.expect(t)

				run.node.sendMyInfo(2)
				run.expect(t, nodeDownload)
			})
		})
	}
}

func TestDownloadStateTellsWhatBelongsToTheDownload(t *testing.T) {
	var epoch atomic.Uint64
	begun := func() *downloadState {
		d := &downloadState{}
		d.reset()
		d.requested(7, &epoch)
		d.progressed(true)

		return d
	}
	tests := map[string]func(d *downloadState){
		"completed":           func(d *downloadState) { d.completed(d.number) },
		"of no use":           func(d *downloadState) { d.failed() },
		"asked again":         func(d *downloadState) { d.requested(8, &epoch) },
		"expected again":      func(d *downloadState) { d.expect() },
		"everything required": func(d *downloadState) { d.requireFull() },
		"new connection":      func(d *downloadState) { d.reset() },
	}
	if !begun().progressed(false) {
		t.Fatal("a part of the awaited download doesn't count")
	}
	for name, end := range tests {
		t.Run(name, func(t *testing.T) {
			d := begun()
			end(d)
			if d.progressed(false) {
				t.Fatal("a later frame still counts")
			}
		})
	}
}

func TestDecodeMarksNodeData(t *testing.T) {
	packet := func(packet *generated.MeshPacket) *generated.FromRadio {
		packet.From, packet.To, packet.Id = 2, 1, 5

		return &generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: packet}}
	}
	decoded := func(port generated.PortNum, payload []byte) *generated.FromRadio {
		return packet(&generated.MeshPacket{PayloadVariant: &generated.MeshPacket_Decoded{
			Decoded: &generated.Data{Portnum: port, Payload: payload},
		}})
	}
	tests := []struct {
		name string
		want bool
		wire *generated.FromRadio
	}{
		{"text", true, decoded(generated.PortNum_TEXT_MESSAGE_APP, []byte("hi"))},
		{"routing", true, decoded(generated.PortNum_ROUTING_APP, nil)},
		{"unreadable payload", true, decoded(generated.PortNum_ADMIN_APP, []byte{0xff})},
		{"unknown port", true, decoded(generated.PortNum_PRIVATE_APP, []byte{1})},
		{"encrypted", true, packet(&generated.MeshPacket{PayloadVariant: &generated.MeshPacket_Encrypted{Encrypted: []byte{1, 2}}})},
		{"empty packet", true, packet(&generated.MeshPacket{})},
		{"MQTT proxy message", true, &generated.FromRadio{PayloadVariant: &generated.FromRadio_MqttClientProxyMessage{
			MqttClientProxyMessage: proxyMessage("msh/demo", 1),
		}}},
		{"queue status", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_QueueStatus{
			QueueStatus: &generated.QueueStatus{MeshPacketId: 5},
		}}},
		{"config complete", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_ConfigCompleteId{ConfigCompleteId: 7}}},
		{"client notification", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_ClientNotification{
			ClientNotification: &generated.ClientNotification{Message: "demo"},
		}}},
		{"log record", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_LogRecord{
			LogRecord: &generated.LogRecord{Message: "demo"},
		}}},
		{"rebooted", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_Rebooted{Rebooted: true}}},
		{"my info", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 1}}}},
		{"node info", false, &generated.FromRadio{PayloadVariant: &generated.FromRadio_NodeInfo{NodeInfo: &generated.NodeInfo{Num: 2}}}},
		{"config", false, loraFrame(&generated.Config_LoRaConfig{})},
	}
	codec := newTestCodec(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, err := proto.Marshal(tt.wire)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			frame, err := codec.DecodeFromRadio(payload)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if frame.NodeData != tt.want {
				t.Fatalf("NodeData = %t, want %t", frame.NodeData, tt.want)
			}
		})
	}
}

func TestServiceSignalsDataFromTheNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = answerEveryRequest
		run := startSources(t, node)
		run.expect(t)

		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
			From: 2, PayloadVariant: &generated.MeshPacket_Encrypted{Encrypted: []byte{1}},
		}}})
		run.expect(t, nodeData)
		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MqttClientProxyMessage{
			MqttClientProxyMessage: proxyMessage("msh/demo", 1),
		}})
		run.expect(t, nodeData)
		node.sendQueueStatus()
		node.frames <- []byte{0xff}
		run.expect(t)
	})
}

func TestServiceSignalsDataWrittenToTheNode(t *testing.T) {
	sends := map[string]func(t *testing.T, svc *Service) error{
		"text": func(_ *testing.T, svc *Service) error {
			return (<-svc.SendText("channel:0", "hi", TextSendOptions{})).Err
		},
		"admin": func(_ *testing.T, svc *Service) error {
			_, err := svc.SendAdmin(1, 0, false, &generated.AdminMessage{
				PayloadVariant: &generated.AdminMessage_GetConfigRequest{},
			}, "")

			return err
		},
		"traceroute": func(_ *testing.T, svc *Service) error {
			_, err := svc.SendTraceroute(2, 0, "")

			return err
		},
		"MQTT proxy": func(t *testing.T, svc *Service) error {
			return svc.SendMQTTProxy(t.Context(), currentLink(svc), proxyMessage("msh/demo", 1))
		},
	}
	for name, send := range sends {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = answerEveryRequest
				run := startSources(t, node)
				run.expect(t)

				if err := send(t, run.svc); err != nil {
					t.Fatalf("send: %v", err)
				}
				run.expect(t, nodeData)
			})
		})
	}
}

func TestServiceSignalsNothingForWritesWhichAreNotData(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = answerEveryRequest
		run := startSources(t, node)
		run.expect(t)

		// Heartbeats and another want_config, which the node doesn't answer here.
		node.mu.Lock()
		node.onWantConfig = nil
		node.mu.Unlock()
		run.svc.RequestFullConfig()
		time.Sleep(time.Minute)
		run.expect(t)

		failure := errors.New("write failed")
		node.mu.Lock()
		node.packetErr = failure
		node.mu.Unlock()
		if _, err := run.svc.SendTraceroute(2, 0, ""); !errors.Is(err, failure) {
			t.Fatalf("got %v", err)
		}
		run.expect(t)

		node.mu.Lock()
		node.packetErr = nil
		node.mu.Unlock()
		run.svc.Disconnect()
		if _, err := run.svc.SendTraceroute(2, 0, ""); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("got %v", err)
		}
		run.expect(t)
	})
}

func TestServiceWhichWasNotStartedSignalsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		messageBus := bus.New(slog.New(slog.DiscardHandler))
		events := messageBus.Subscribe(bus.TopicPacketActivity)
		svc := NewService(slog.New(slog.DiscardHandler), messageBus, newFakeNode(), newTestCodec(t))
		if _, err := svc.SendTraceroute(2, 0, ""); err != nil {
			t.Fatalf("send: %v", err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(events) != 0 {
			t.Fatal("activity was published")
		}
		messageBus.Close()
	})
}
