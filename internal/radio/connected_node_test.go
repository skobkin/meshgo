package radio

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	generated "github.com/skobkin/meshgo/internal/radio/meshtasticpb"
)

const (
	firstNode  = "!00000001"
	secondNode = "!00000002"
)

func (r *syncRun) sendThrough(node, chatKey string) <-chan SendResult {
	return r.svc.SendText(chatKey, "hi", TextSendOptions{LocalNodeID: node})
}

func expectRefusals(t *testing.T, run *syncRun, node *fakeNode, want error, chatKeys ...string) {
	t.Helper()
	for _, chatKey := range chatKeys {
		if got := <-run.sendThrough(firstNode, chatKey); !errors.Is(got.Err, want) {
			t.Fatalf("send to %s: got %v, want %v", chatKey, got.Err, want)
		}
	}
	if texts := node.texts(); len(texts) != 0 {
		t.Fatalf("expected nothing to be written, got %v", texts)
	}
	if published := run.published(); len(published) != 0 {
		t.Fatalf("expected nothing to be published, got %+v", published)
	}
}

func TestServiceRefusesMessagesForAReplacedNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		for _, chatKey := range []string{"dm:!00000009", "channel:0"} {
			if got := <-run.sendThrough(firstNode, chatKey); got.Err != nil {
				t.Fatalf("send to %s: %v", chatKey, got.Err)
			}
		}
		run.published()
		node.mu.Lock()
		node.packets = nil
		node.mu.Unlock()

		// Another device answers at the same address and says nothing at first. The
		// codec still has the ID of the one before.
		node.answer(nil)
		node.fail <- errors.New("unplugged")
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		if node.connectCount() != 2 || run.svc.LocalNodeID() != firstNode {
			t.Fatalf("connects %d, node %s", node.connectCount(), run.svc.LocalNodeID())
		}
		expectRefusals(t, run, node, ErrNodeUnknown, "dm:!00000009")

		// It has the same channels, so their revision stays.
		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 2}}})
		node.send(wireChannel(0, generated.Channel_PRIMARY, "A"))
		node.send(wireChannel(1, generated.Channel_SECONDARY, "B"))
		node.send(wireLoRa(generated.Config_LoRaConfig_LONG_FAST))
		requests := node.sent()
		node.sendConfigComplete(requests[len(requests)-1].id)
		synctest.Wait()
		expectRefusals(t, run, node, ErrNodeChanged, "dm:!00000009", "channel:0")

		if got := <-run.sendThrough(secondNode, "channel:0"); got.Err != nil {
			t.Fatalf("send through the new node: %v", got.Err)
		}
	})
}

// The second message was accepted while the first device was connected, and its
// turn comes when that is gone.
func TestServiceRefusesAQueuedMessageAfterTheConnectionIsLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		release := make(chan struct{})
		node.onPacket = func(*generated.MeshPacket) { <-release }
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()

		first := run.sendThrough(firstNode, "dm:!00000009")
		second := run.sendThrough(firstNode, "dm:!00000009")
		synctest.Wait()
		node.fail <- errors.New("unplugged")
		// No new connection starts under a message which is being written.
		time.Sleep(initialRetryDelay)
		synctest.Wait()
		if node.connectCount() != 1 {
			t.Fatalf("expected the reconnect to wait, got %d connects", node.connectCount())
		}
		close(release)

		if got := <-first; got.Err != nil {
			t.Fatalf("first message: %v", got.Err)
		}
		if got := <-second; !errors.Is(got.Err, ErrNodeUnknown) {
			t.Fatalf("second message: %v", got.Err)
		}
		if texts := node.texts(); len(texts) != 1 {
			t.Fatalf("expected one message to be written, got %v", texts)
		}
	})
}

// A reply and a reaction wait in the outbox while another device takes over.
func TestServiceRefusesQueuedMessagesAfterTheNodeWasReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		// A channel message waits for this lock and holds up the ones behind it.
		if !run.svc.channels.lock.lock(t.Context()) {
			t.Fatal("expected the lock")
		}
		run.sendThrough(firstNode, "channel:0")
		var queued []<-chan SendResult
		for _, opts := range []TextSendOptions{
			{LocalNodeID: firstNode, ReplyToDeviceMessageID: "5"},
			{LocalNodeID: firstNode, ReplyToDeviceMessageID: "5", Emoji: 1},
		} {
			queued = append(queued, run.svc.SendText("dm:!00000009", "hi", opts))
		}
		synctest.Wait()

		node.answer(nil)
		node.fail <- errors.New("unplugged")
		time.Sleep(initialRetryDelay)
		node.send(&generated.FromRadio{PayloadVariant: &generated.FromRadio_MyInfo{MyInfo: &generated.MyNodeInfo{MyNodeNum: 2}}})
		synctest.Wait()
		if got := run.svc.LocalNodeID(); got != secondNode {
			t.Fatalf("expected the new node to be known, got %s", got)
		}
		run.svc.channels.lock.unlock()

		for i, result := range queued {
			if got := <-result; !errors.Is(got.Err, ErrNodeChanged) {
				t.Fatalf("message %d: got %v, want %v", i, got.Err, ErrNodeChanged)
			}
		}
		if texts := node.texts(); len(texts) != 0 {
			t.Fatalf("expected nothing to be written, got %v", texts)
		}
	})
}

func TestServiceReconnectsToTheSameNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeNode()
		node.onWantConfig = downloadAB
		run := startSynced(t, node, &fakeSync{})
		synctest.Wait()
		node.fail <- errors.New("unplugged")
		time.Sleep(initialRetryDelay)
		synctest.Wait()

		if got := <-run.sendThrough(firstNode, "dm:!00000009"); got.Err != nil {
			t.Fatalf("send after the reconnect: %v", got.Err)
		}
	})
}
