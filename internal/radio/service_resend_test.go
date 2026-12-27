package radio

import (
	"errors"
	"testing"
	"testing/synctest"

	"github.com/skobkin/meshgo/internal/bus"
	"github.com/skobkin/meshgo/internal/domain"
	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

func TestServiceResendPublishesANewAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, nil)
		synctest.Wait()
		send := func(opts TextSendOptions) SendResult {
			return <-run.svc.SendText("dm:!00000002", "hi", opts)
		}
		first := send(TextSendOptions{})
		if first.Err != nil {
			t.Fatalf("send: %v", first.Err)
		}
		oldID := first.Message.DeviceMessageID
		run.published()
		replace := TextSendOptions{ReplacesDeviceMessageID: oldID, ReplyToDeviceMessageID: "5"}

		// Nothing is published or forgotten if the write fails.
		node.mu.Lock()
		node.packetErr = errors.New("unplugged")
		node.mu.Unlock()
		if got := send(replace); got.Err == nil {
			t.Fatal("expected the write to fail")
		}
		if published := run.published(); len(published) != 0 {
			t.Fatalf("expected nothing to be published, got %+v", published)
		}
		if _, tracked := run.svc.ackTrackStateFor(oldID); !tracked {
			t.Fatal("expected the old packet to stay tracked")
		}

		node.mu.Lock()
		node.packetErr = nil
		node.mu.Unlock()
		if got := send(replace); got.Err != nil {
			t.Fatalf("resend: %v", got.Err)
		}
		published := run.published()
		if len(published) != 1 {
			t.Fatalf("expected one message, got %+v", published)
		}
		msg := published[0]
		if msg.ReplacesDeviceMessageID != oldID || msg.DeviceMessageID == oldID || msg.ReplyToDeviceMessageID != "5" {
			t.Fatalf("unexpected message: %+v", msg)
		}
		if _, tracked := run.svc.ackTrackStateFor(oldID); tracked {
			t.Fatal("expected the old packet to be forgotten")
		}
		if _, tracked := run.svc.ackTrackStateFor(msg.DeviceMessageID); !tracked {
			t.Fatal("expected the new packet to be tracked")
		}
	})
}

// A transport can return from a write only after the node has already answered it.
func TestServiceKnowsThePacketWhichIsAnsweredDuringItsWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		chatKey string
		from    uint32
		want    domain.MessageStatus
	}{
		"broadcast":                    {chatKey: "channel:0", from: 1, want: domain.MessageStatusSent},
		"direct, relayed by another":   {chatKey: "dm:!00000002", from: 1, want: domain.MessageStatusSent},
		"direct, received by the peer": {chatKey: "dm:!00000002", from: 2, want: domain.MessageStatusAcked},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				node := newFakeNode()
				node.onWantConfig = downloadAB
				release := make(chan struct{})
				node.onPacket = func(packet *generated.MeshPacket) {
					node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_Packet{Packet: &generated.MeshPacket{
						From: tc.from, To: 1,
						PayloadVariant: &generated.MeshPacket_Decoded{Decoded: &generated.Data{
							Portnum: generated.PortNum_ROUTING_APP, RequestId: packet.GetId(),
						}},
					}}})
					<-release
				}
				run := startSynced(t, node, nil)
				statuses := run.bus.Subscribe(bus.TopicMessageStatus)
				synctest.Wait()

				sent := run.svc.SendText(tc.chatKey, "hi", TextSendOptions{})
				got, _ := (<-statuses).(domain.MessageStatusUpdate)
				close(release)
				if res := <-sent; res.Err != nil {
					t.Fatalf("send: %v", res.Err)
				}
				if got.Status != tc.want {
					t.Fatalf("got status %v, want %v", got.Status, tc.want)
				}
			})
		})
	}
}

func TestServiceForgetsAPacketWhichWasNotWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		node.packetErr = errors.New("unplugged")
		run := startSynced(t, node, nil)
		synctest.Wait()
		if got := <-run.svc.SendText("dm:!00000002", "hi", TextSendOptions{}); got.Err == nil {
			t.Fatal("expected the write to fail")
		}
		run.svc.ackTrackMu.Lock()
		defer run.svc.ackTrackMu.Unlock()
		if len(run.svc.ackTrack) != 0 {
			t.Fatalf("expected no packet to be tracked, got %+v", run.svc.ackTrack)
		}
	})
}
