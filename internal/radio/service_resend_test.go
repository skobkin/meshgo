package radio

import (
	"errors"
	"testing"
	"testing/synctest"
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
